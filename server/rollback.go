package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"Yokify/podman"
	"Yokify/store"
)

// RollbackFunction rollback-function
// @Summary rollback-function
// @Description Deploys the function's previous version again: the image of its newest successful deployment
// @Description that differs from the one running, with the function's current settings. The swap is blue-green,
// @Description so the running version keeps serving if the old one doesn't come up.
// @Tags Server
// @Param name path string true "function name"
// @Router /api/functions/{name}/rollback [POST]
func (s *Server) RollbackFunction(w http.ResponseWriter, r *http.Request) {
	fn, err := s.db.GetFunction(r.Context(), r.PathValue("name"))
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "Yōkify has no record of deploying this function", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	target, err := s.previousDeployment(r.Context(), fn.Name)
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "there is no earlier version of "+fn.Name+" to roll back to", http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var settings functionSettings
	if err := json.Unmarshal([]byte(fn.Settings), &settings); err != nil {
		http.Error(w, "read the function's settings: "+err.Error(), http.StatusInternalServerError)
		return
	}
	ports := settings.Ports
	if fn.Source != "image" && settings.Port != 0 {
		ports = []podman.PortMapping{{HostIP: "127.0.0.1", ContainerPort: uint16(settings.Port)}}
	}
	if settings.Address == "" {
		if settings.Address, err = s.functionAddress(r.Context(), fn.Name, ports); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	deployment, err := s.startDeployment(r.Context(), fn.Name, fn.Source, target.Image, settings)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Like any deploy, it goes on if the browser leaves halfway.
	ctx := context.WithoutCancel(r.Context())
	var output strings.Builder
	logf := func(line string) { output.WriteString(line + "\n") }
	logf(fmt.Sprintf("Rolling %s back to deployment #%d (image %s)", fn.Name, target.ID, shortID(target.ImageID)))
	response, err := s.deployContainer(ctx, target.ImageID,
		podman.CreateContainerOptions{Name: fn.Name, Ports: ports, Env: settings.Env}, settings.Address, logf)
	if err != nil {
		logf(err.Error())
	} else {
		logf("Rolled " + fn.Name + " back")
	}
	s.finishDeployment(ctx, deployment, fn.Name, err, output.String())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, response, nil)
}

// previousDeployment is the deployment a rollback returns to: the newest
// successful one whose image isn't the one running now.
func (s *Server) previousDeployment(ctx context.Context, name string) (store.Deployment, error) {
	running, err := s.containerImage(ctx, name)
	if err != nil {
		return store.Deployment{}, err
	}
	return s.db.LastDeploymentNotOf(ctx, name, running)
}

// containerImage is the ID of the image the function's container runs, or ""
// when it has no container.
func (s *Server) containerImage(ctx context.Context, name string) (string, error) {
	list, err := s.rt.GetContainers(ctx)
	if err != nil {
		return "", err
	}
	for _, c := range list {
		if slices.Contains(c.Names, name) {
			return c.ImageID, nil
		}
	}
	return "", nil
}

// shortID is the start of an image ID, the way Podman shows it.
func shortID(id string) string {
	return id[:min(12, len(id))]
}
