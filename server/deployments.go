package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"Yokify/podman"
	"Yokify/publish"
	"Yokify/store"
)

// functionSettings is what a function was last deployed with, kept so the
// next deploy can reuse it.
type functionSettings struct {
	Image   string               `json:"image,omitempty"`   // image functions
	Ports   []podman.PortMapping `json:"ports,omitempty"`   // image functions
	Env     map[string]string    `json:"env,omitempty"`     // the variables every container and build gets
	Secrets []string             `json:"secrets,omitempty"` // the names in Env whose values the API hides
	Port    int                  `json:"port,omitempty"`    // folder and git functions: the port the app listens on
	Plan    json.RawMessage      `json:"plan,omitempty"`    // folder and git functions without their own Containerfile

	Repo           string `json:"repo,omitempty"`           // git functions: owner/name on GitHub
	Branch         string `json:"branch,omitempty"`         // git functions
	RedeployOnPush *bool  `json:"redeployOnPush,omitempty"` // git functions: deploy each new commit on the branch

	Address string `json:"address,omitempty"` // where the function is reached, kept across deploys
}

// startDeployment records that a deploy of the named function has begun,
// with the settings it uses and what started it, creating the function on
// its first deploy. image is empty when it is not known yet.
func (s *Server) startDeployment(ctx context.Context, name, source, image string, settings functionSettings,
	origin store.Origin,
) (int64, error) {
	saved, err := json.Marshal(settings)
	if err != nil {
		return 0, err
	}
	functionID, err := s.db.SaveFunction(ctx, name, source, string(saved))
	if err != nil {
		return 0, err
	}
	return s.db.StartDeployment(ctx, functionID, image, origin)
}

// finishDeployment records how a deploy of the named function ended and its
// output. A successful one also records the image its container runs, so a
// rollback can return to it, and with the "last" rollback setting removes the
// images no longer kept. It still saves when the browser has gone away,
// and only logs a failure to save, since the deploy itself is over either way.
func (s *Server) finishDeployment(ctx context.Context, id int64, name string, deployErr error, output string) {
	defer func() {
		// The saved log takes over, and the deploy can no longer be canceled.
		if d, ok := s.running.LoadAndDelete(id); ok {
			d.(runningDeploy).cancel(nil)
		}
	}()
	ctx = context.WithoutCancel(ctx)
	result, imageID := store.Success, ""
	if deployErr != nil {
		result = store.Failed
	} else if running, err := s.containerImage(ctx, name); err != nil {
		log.Printf("image of deployment %d: %v", id, err)
	} else {
		imageID = running
		if line := s.pruneImages(ctx, name); line != "" {
			output += line + "\n"
		}
	}
	if err := s.db.FinishDeployment(ctx, id, result, imageID, output); err != nil {
		log.Printf("save deployment %d: %v", id, err)
	}
}

// nameFromImage turns an image reference into a function name: the last part
// of its path, without tag or digest, so docker.io/library/nginx:1.27 becomes
// nginx.
func nameFromImage(image string) string {
	image, _, _ = strings.Cut(image, "@")
	image = image[strings.LastIndex(image, "/")+1:]
	image, _, _ = strings.Cut(image, ":")
	return image
}

// GetDeployments get-deployments
// @Summary get-deployments
// @Description the 100 newest deployments, without their logs
// @Tags Server
// @Param function query string false "only this function's deployments"
// @Router /api/deployments [GET]
func (s *Server) GetDeployments(w http.ResponseWriter, r *http.Request) {
	list, err := s.db.ListDeployments(r.Context(), r.URL.Query().Get("function"), 100)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, list, nil)
}

// GetDeployment get-deployment
// @Summary get-deployment
// @Description one deployment with its build log, so far while it still builds
// @Tags Server
// @Param id path int true "id"
// @Router /api/deployments/{id} [GET]
func (s *Server) GetDeployment(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid deployment id", http.StatusBadRequest)
		return
	}
	d, err := s.db.GetDeployment(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "deployment not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if out, ok := s.runningOutput(id); ok && d.Result == store.Building {
		d.Log = out
	}
	writeJSON(w, d, nil)
}

// CancelDeployment cancel-deployment
// @Summary cancel-deployment
// @Description Stops a deploy that still runs, and the deployment fails. A build or pull stops at once, and so
// @Description does the wait for the new version to answer: it is removed and the old version keeps serving.
// @Description Once the switch to the new version has begun it finishes, so the deploy may still succeed.
// @Tags Server
// @Param id path int true "id"
// @Router /api/deployments/{id}/cancel [POST]
func (s *Server) CancelDeployment(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid deployment id", http.StatusBadRequest)
		return
	}
	if s.cancelDeploy(id) {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if _, err := s.db.GetDeployment(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		http.Error(w, "deployment not found", http.StatusNotFound)
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	} else {
		http.Error(w, fmt.Sprintf("deployment #%d isn't running", id), http.StatusConflict)
	}
}

// functionResponse is a function as the API shows it.
type functionResponse struct {
	Name     string          `json:"name"`
	Source   string          `json:"source"`
	Settings json.RawMessage `json:"settings"` // what the last deploy used

	// The requests it got in the last 24 hours, null when the router
	// doesn't count them.
	Requests24h   *int64 `json:"requests24h"`
	Public        bool   `json:"public"`                  // whether it has a public link
	PublicURL     string `json:"publicUrl,omitempty"`     // its link, when it has one
	PublicError   string `json:"publicError,omitempty"`   // why a public function has no working link
	PublicPending bool   `json:"publicPending,omitempty"` // its link is on its way

	Hostnames   []string           `json:"hostnames"`             // its own addresses, such as shop.com
	PublicHosts []publish.HostLink `json:"publicHosts,omitempty"` // each own address's link or error, when public

	// Where the function stands for a rollback. Only GET
	// /api/functions/{name} fills these in.
	Live       int64   `json:"live,omitempty"`       // the deployment running now
	RollbackTo []int64 `json:"rollbackTo,omitempty"` // the deployments it can return to, newest first
}

// withPublic fills in f's public link and own addresses for fn.
func (s *Server) withPublic(f *functionResponse, fn store.Function) {
	l := s.publicLink(fn.Name, fn.Public)
	f.Public, f.Hostnames = fn.Public, fn.Hostnames
	f.PublicURL, f.PublicError, f.PublicPending, f.PublicHosts = l.URL, l.Error, l.Pending, l.Hosts
}

// GetFunctions get-functions
// @Summary get-functions
// @Description Every function Yōkify deployed, by name, with the settings of its last deploy and its
// @Description requests in the last 24 hours.
// @Tags Server
// @Router /api/functions [GET]
func (s *Server) GetFunctions(w http.ResponseWriter, r *http.Request) {
	list, err := s.db.ListFunctions(r.Context())
	requests := s.requests24h(r.Context())
	functions := make([]functionResponse, 0, len(list))
	for _, fn := range list {
		f := functionResponse{Name: fn.Name, Source: fn.Source, Settings: redactJSON(fn.Settings),
			Requests24h: requestsOf(requests, fn.Name)}
		s.withPublic(&f, fn)
		functions = append(functions, f)
	}
	writeJSON(w, functions, err)
}

// GetFunction get-function
// @Summary get-function
// @Description A function's source, the settings of its last deploy, its requests in the last 24 hours, the
// @Description deployment running now and those a rollback can return to.
// @Tags Server
// @Param name path string true "function name"
// @Router /api/functions/{name} [GET]
func (s *Server) GetFunction(w http.ResponseWriter, r *http.Request) {
	fn, err := s.db.GetFunction(r.Context(), r.PathValue("name"))
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "Yōkify has no record of deploying this function", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	response := functionResponse{Name: fn.Name, Source: fn.Source, Settings: redactJSON(fn.Settings),
		Requests24h: requestsOf(s.requests24h(r.Context()), fn.Name)}
	s.withPublic(&response, fn)
	if choice, err := s.rollbackChoice(r.Context(), fn.Name); err != nil {
		log.Printf("rollback choice of %s: %v", fn.Name, err)
	} else {
		response.Live = choice.live
		for _, d := range choice.targets {
			response.RollbackTo = append(response.RollbackTo, d.ID)
		}
	}
	writeJSON(w, response, nil)
}

// RedeployFunction redeploy-function
// @Summary redeploy-function
// @Description Deploys an image function again with the settings of its last deploy, pulling the image first, and a Git
// @Description function from its branch's newest commit, streaming the build. Folder functions are deployed again by
// @Description uploading the folder to /api/containers/build.
// @Tags Server
// @Param name path string true "function name"
// @Router /api/functions/{name}/deploy [POST]
func (s *Server) RedeployFunction(w http.ResponseWriter, r *http.Request) {
	fn, err := s.db.GetFunction(r.Context(), r.PathValue("name"))
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "Yōkify has no record of deploying this function", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if fn.Source == "git" {
		s.redeployGit(w, r, fn)
		return
	}
	if fn.Source != "image" {
		http.Error(w, "a folder function is deployed again by uploading its folder", http.StatusConflict)
		return
	}
	var settings functionSettings
	if err := json.Unmarshal([]byte(fn.Settings), &settings); err != nil || settings.Image == "" {
		http.Error(w, "the last deploy's settings weren't saved, so deploy it again from New function", http.StatusConflict)
		return
	}
	s.deployImage(w, r, fn.Name, functionSettings{
		Image:   settings.Image,
		Ports:   settings.Ports,
		Env:     settings.Env,
		Secrets: settings.Secrets,
	}, true)
}
