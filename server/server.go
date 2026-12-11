package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"Yokify/ui"

	"Yokify/github"
	"Yokify/podman"
	"Yokify/proxy"
	"Yokify/publish"
	"Yokify/publish/cloudflare"
	"Yokify/store"

	_ "Yokify/docs" // Add swagger docs

	httpSwagger "github.com/swaggo/http-swagger"
	"go.podman.io/podman/v6/pkg/domain/entities/types"
)

type runtime interface {
	GetContainers(ctx context.Context) ([]types.ListContainer, error)
	RemoveContainer(ctx context.Context, container string, force bool) error
	StartContainer(ctx context.Context, container string) error
	StopContainer(ctx context.Context, container string, timeout uint) error
	KillContainer(ctx context.Context, container string) error
	RestartContainer(ctx context.Context, container string) error
	CreateContainerFromImage(ctx context.Context, image string,
		options podman.CreateContainerOptions) (types.ContainerCreateResponse, error)
	CreateImage(ctx context.Context, projectRoot string, name string, options podman.CreateImageOptions) (*types.BuildReport, error)
	PullImage(ctx context.Context, image string) ([]string, error)
	InspectContainer(ctx context.Context, container string) (podman.ContainerState, error)
	RenameContainer(ctx context.Context, container string, name string) error
	GetImages(ctx context.Context) ([]*types.ImageSummary, error)
	RemoveImages(ctx context.Context, imagesList []string) error
}

type createContainerRequest struct {
	Image   string               `json:"image" validate:"required"`
	Name    string               `json:"name"`
	Ports   []podman.PortMapping `json:"ports"`
	Env     map[string]*string   `json:"env"` // left out, the saved variables are kept; null keeps a saved value
	Secrets []string             `json:"secrets"`
	Start   bool                 `json:"start"`
}

// Server is a REST API server for managing containers and images.
type Server struct {
	rt            runtime
	cloudflareAPI string         // where Cloudflare's API answers; tests point it at a fake
	db            *store.Store   // settings and deployment history
	router        proxy.Router   // gives each function an address that outlives its containers
	gh            *github.Client // talks to GitHub as the app Yōkify created
	states        sync.Map       // connect-flow state → when it was issued

	readyTimeout time.Duration    // how long a new version has to answer before a deploy fails
	running      sync.Map         // deployment ID → runningDeploy, for the deploys still running
	logins       loginGuard       // wrong passwords by address
	links        *publish.Manager // public links; nil until StartPublishing
}

// New creates a new server instance with the given runtime, database and router.
func New(rt runtime, db *store.Store, router proxy.Router) *Server {
	return &Server{rt: rt, db: db, router: router, gh: github.New(), readyTimeout: time.Minute,
		cloudflareAPI: cloudflare.DefaultAPI}
}

// GetContainers get-containers
// @Summary get-containers
// @Description get-containers
// @Tags Server
// @Router /api/containers [GET]
func (s *Server) GetContainers(w http.ResponseWriter, r *http.Request) {
	list, err := s.rt.GetContainers(r.Context())
	writeJSON(w, list, err)
}

// StartContainer start-container
// @Summary start-container
// @Description start-container
// @Tags Server
// @Param id path string true "id"
// @Router /api/containers/{id}/start [POST]
func (s *Server) StartContainer(w http.ResponseWriter, r *http.Request) {
	err := s.rt.StartContainer(r.Context(), r.PathValue("id"))
	if err == nil {
		s.rerouteContainer(r.Context(), r.PathValue("id"))
	}
	writeJSON(w, nil, err)
}

// StopContainer stop-container
// @Summary stop-container
// @Description stop-container
// @Tags Server
// @Param id path string true "id"
// @Router /api/containers/{id}/stop [POST]
func (s *Server) StopContainer(w http.ResponseWriter, r *http.Request) {
	err := s.rt.StopContainer(r.Context(), r.PathValue("id"), 10)
	writeJSON(w, nil, err)
}

// RemoveContainer remove-container
// @Summary remove-container
// @Description remove-container
// @Tags Server
// @Param id path string true "id"
// @Router /api/containers/{id} [DELETE]
func (s *Server) RemoveContainer(w http.ResponseWriter, r *http.Request) {
	err := s.rt.RemoveContainer(r.Context(), r.PathValue("id"), true)
	writeJSON(w, nil, err)
}

// CreateContainerFromImage create-container-from-image
// @Summary create-container-from-image
// @Description create-container-from-image
// @Tags Server
// @Param container body createContainerRequest true "container"
// @Router /api/containers [POST]
func (s *Server) CreateContainerFromImage(w http.ResponseWriter, r *http.Request) {
	req, err := readJSON[createContainerRequest](w, r)
	if err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	if req.Image == "" {
		http.Error(w, "image is required", http.StatusBadRequest)
		return
	}
	if req.Name == "" {
		req.Name = nameFromImage(req.Image)
	}
	env, secrets, err := s.deployEnv(r.Context(), req.Name, req.Env, req.Secrets)
	if err == nil {
		// An image deploy writes no .env file, so only the names matter.
		err = validEnvNames(env)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.deployImage(w, r, req.Name, functionSettings{Image: req.Image, Ports: req.Ports, Env: env, Secrets: secrets}, false)
}

// deployImage runs settings.Image as the named function, with the settings'
// ports and variables, in place of its old container, and records the
// deployment. With pull, it first fetches the newest copy of the image, and a
// failed pull leaves the old container alone.
func (s *Server) deployImage(w http.ResponseWriter, r *http.Request, name string, settings functionSettings, pull bool) {
	address, err := s.functionAddress(r.Context(), name, settings.Ports)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	settings.Address = address
	deployment, err := s.startDeployment(r.Context(), name, "image", settings.Image, settings,
		store.Origin{Trigger: store.TriggerManual})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// The deploy goes on if the browser leaves halfway; its log is kept with
	// the deployment.
	output := &deployLog{}
	ctx := s.follow(r.Context(), deployment, output)
	logf := output.Log
	var response types.ContainerCreateResponse
	if pull && !strings.HasPrefix(settings.Image, "localhost/") {
		// Images built on this machine aren't in any registry; they're used as they are.
		_, err = s.rt.PullImage(ctx, settings.Image)
		if err == nil {
			logf("Pulled " + settings.Image)
		}
	}
	if err == nil {
		response, err = s.deployContainer(ctx, settings.Image, podman.CreateContainerOptions{
			Name:  name,
			Ports: settings.Ports,
			Env:   settings.Env,
		}, address, logf)
	}
	if err = deployError(ctx, err); err != nil {
		logf(err.Error())
	} else {
		logf("Created " + name + " from " + settings.Image)
	}
	s.finishDeployment(ctx, deployment, name, err, output.Output())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, response, err)
}

// GetImages get-images
// @Summary get-images
// @Description get-images
// @Tags Server
// @Router /api/images [GET]
func (s *Server) GetImages(w http.ResponseWriter, r *http.Request) {
	list, err := s.rt.GetImages(r.Context())
	writeJSON(w, list, err)
}

// RemoveImages remove-images
// @Summary remove-images
// @Description remove-images
// @Tags Server
// @Param image path string true "image"
// @Router /api/images/{image} [DELETE]
func (s *Server) RemoveImages(w http.ResponseWriter, r *http.Request) {
	err := s.rt.RemoveImages(r.Context(), []string{r.PathValue("image")})
	writeJSON(w, nil, err)
}

// Handler returns an HTTP handler that serves the REST API and the embedded UI.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", spa(ui.FS()))
	mux.HandleFunc("/api/", http.NotFound)
	mux.HandleFunc("/docs/", httpSwagger.WrapHandler)
	mux.HandleFunc("GET /api/auth", s.GetAuth)
	mux.HandleFunc("POST /api/auth/register", s.Register)
	mux.HandleFunc("POST /api/auth/login", s.Login)
	mux.HandleFunc("POST /api/auth/logout", s.Logout)
	mux.HandleFunc("GET /api/containers", s.GetContainers)
	mux.HandleFunc("POST /api/containers/{id}/start", s.StartContainer)
	mux.HandleFunc("POST /api/containers/{id}/stop", s.StopContainer)
	mux.HandleFunc("DELETE /api/containers/{id}", s.RemoveContainer)
	mux.HandleFunc("POST /api/containers", s.CreateContainerFromImage)
	mux.HandleFunc("GET /api/images", s.GetImages)
	mux.HandleFunc("DELETE /api/images/{image...}", s.RemoveImages)
	mux.HandleFunc("POST /api/containers/build", s.CreateContainerFromFolder)
	mux.HandleFunc("POST /api/yokipack/detect", s.DetectPlan)
	mux.HandleFunc("POST /api/yokipack/render", s.RenderDockerfile)
	mux.HandleFunc("GET /api/deployments", s.GetDeployments)
	mux.HandleFunc("GET /api/deployments/{id}", s.GetDeployment)
	mux.HandleFunc("POST /api/deployments/{id}/cancel", s.CancelDeployment)
	mux.HandleFunc("GET /api/functions", s.GetFunctions)
	mux.HandleFunc("GET /api/functions/{name}", s.GetFunction)
	mux.HandleFunc("DELETE /api/functions/{name}", s.RemoveFunction)
	mux.HandleFunc("POST /api/functions/{name}/deploy", s.RedeployFunction)
	mux.HandleFunc("GET /api/functions/{name}/env/{key}", s.GetVariable)
	mux.HandleFunc("PUT /api/functions/{name}/env", s.PutVariables)
	mux.HandleFunc("PUT /api/functions/{name}/plan", s.PutPlan)
	mux.HandleFunc("PUT /api/functions/{name}/public", s.PutFunctionPublic)
	mux.HandleFunc("PUT /api/functions/{name}/hostnames", s.PutFunctionHostnames)
	mux.HandleFunc("GET /api/publish", s.GetPublish)
	mux.HandleFunc("PUT /api/publish", s.PutPublish)
	mux.HandleFunc("POST /api/publish/cloudflare/zones", s.PostCloudflareZones)
	mux.HandleFunc("POST /api/functions/{name}/rollback", s.RollbackFunction)
	mux.HandleFunc("GET /api/settings", s.GetSettings)
	mux.HandleFunc("PUT /api/settings", s.SaveSettings)
	mux.HandleFunc("GET /api/github", s.GetGitHub)
	mux.HandleFunc("GET /api/github/connect", s.ConnectGitHub)
	mux.HandleFunc("GET /api/github/manifest", s.GitHubCreated)
	mux.HandleFunc("GET /api/github/installed", s.GitHubInstalled)
	mux.HandleFunc("DELETE /api/github", s.DisconnectGitHub)
	mux.HandleFunc("GET /api/github/repositories", s.GetRepositories)
	mux.HandleFunc("GET /api/github/repository", s.GetRepository)
	mux.HandleFunc("GET /api/github/branches", s.GetBranches)
	mux.HandleFunc("POST /api/github/detect", s.DetectRepository)
	mux.HandleFunc("POST /api/functions/git", s.DeployRepository)
	return http.NewCrossOriginProtection().Handler(s.requireLogin(mux))
}

func writeJSON(w http.ResponseWriter, v any, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON[T any](w http.ResponseWriter, r *http.Request) (T, error) {
	var v T
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	err := json.NewDecoder(r.Body).Decode(&v)
	return v, err
}
