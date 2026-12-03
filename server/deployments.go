package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"Yokify/podman"
	"Yokify/store"

	"go.podman.io/podman/v6/pkg/domain/entities/types"
)

// functionSettings is what a function was last deployed with, kept so the
// next deploy can reuse it.
type functionSettings struct {
	Image string               `json:"image,omitempty"` // image functions
	Ports []podman.PortMapping `json:"ports,omitempty"` // image functions
	Env   map[string]string    `json:"env,omitempty"`   // image functions
	Port  int                  `json:"port,omitempty"`  // folder functions: the port the app listens on
	Plan  json.RawMessage      `json:"plan,omitempty"`  // folder functions without their own Containerfile
}

// startDeployment records that a deploy of the named function has begun,
// with the settings it uses, creating the function on its first deploy.
// image is empty when it is not known yet.
func (s *Server) startDeployment(ctx context.Context, name, source, image string, settings functionSettings) (int64, error) {
	saved, err := json.Marshal(settings)
	if err != nil {
		return 0, err
	}
	functionID, err := s.db.SaveFunction(ctx, name, source, string(saved))
	if err != nil {
		return 0, err
	}
	return s.db.StartDeployment(ctx, functionID, image)
}

// finishDeployment records how a deploy ended and its output. It still saves
// when the browser has gone away, and only logs a failure to save, since the
// deploy itself is over either way.
func (s *Server) finishDeployment(ctx context.Context, id int64, deployErr error, output string) {
	result := store.Success
	if deployErr != nil {
		result = store.Failed
	}
	if err := s.db.FinishDeployment(context.WithoutCancel(ctx), id, result, output); err != nil {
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
// @Description one deployment with its build log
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
	writeJSON(w, d, nil)
}

// replaceContainer creates a container from image, first removing the one
// that already has its name, so deploying a function again takes its place.
// It says on logf when it removes one.
func (s *Server) replaceContainer(ctx context.Context, image string, options podman.CreateContainerOptions,
	logf func(string),
) (types.ContainerCreateResponse, error) {
	list, err := s.rt.GetContainers(ctx)
	if err != nil {
		return types.ContainerCreateResponse{}, err
	}
	for _, c := range list {
		if options.Name != "" && slices.Contains(c.Names, options.Name) {
			if err := s.rt.RemoveContainer(ctx, c.ID, true); err != nil {
				return types.ContainerCreateResponse{}, err
			}
			logf("Removed the old " + options.Name + " container")
		}
	}
	return s.rt.CreateContainerFromImage(ctx, image, options)
}

// functionResponse is a function as the API shows it.
type functionResponse struct {
	Name     string          `json:"name"`
	Source   string          `json:"source"`
	Settings json.RawMessage `json:"settings"` // what the last deploy used
}

// GetFunction get-function
// @Summary get-function
// @Description A function's source and the settings of its last deploy.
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
	writeJSON(w, functionResponse{Name: fn.Name, Source: fn.Source, Settings: json.RawMessage(fn.Settings)}, nil)
}

// RedeployFunction redeploy-function
// @Summary redeploy-function
// @Description Deploys an image function again with the settings of its last deploy, pulling the image first.
// @Description Folder functions are deployed again by uploading the folder to /api/containers/build.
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
	if fn.Source != "image" {
		http.Error(w, "a "+fn.Source+" function is deployed again by uploading its folder", http.StatusConflict)
		return
	}
	var settings functionSettings
	if err := json.Unmarshal([]byte(fn.Settings), &settings); err != nil || settings.Image == "" {
		http.Error(w, "the last deploy's settings weren't saved, so deploy it again from New function", http.StatusConflict)
		return
	}
	s.deployImage(w, r, createContainerRequest{
		Image: settings.Image,
		Name:  fn.Name,
		Ports: settings.Ports,
		Env:   settings.Env,
		Start: true,
	}, true)
}
