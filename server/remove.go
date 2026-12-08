package server

import (
	"context"
	"errors"
	"log"
	"net/http"

	"Yokify/store"
)

// removeResponse says what removing a function deleted.
type removeResponse struct {
	Deployments int64 `json:"deployments"` // deployments deleted from the history
	Images      int   `json:"images"`      // images deleted from Podman
}

// RemoveFunction remove-function
// @Summary remove-function
// @Description Removes a function Yōkify deployed: its container, its address, its deployment history and the
// @Description images kept to roll back to. Images with a tag, and images another function deployed, stay.
// @Tags Server
// @Param name path string true "function name"
// @Router /api/functions/{name} [DELETE]
func (s *Server) RemoveFunction(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if status, err := s.canRemove(r.Context(), name); err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	// The images are found through the history, so before it goes.
	images, err := s.droppableImages(r.Context(), name, map[string]bool{})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	// Once started, it goes to the end even if the browser leaves.
	ctx := context.WithoutCancel(r.Context())
	for _, container := range []string{name, name + nextSuffix} {
		id, err := s.findContainer(ctx, container)
		if err == nil && id != "" {
			err = s.rt.RemoveContainer(ctx, id, true)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
	}
	if err := s.router.Remove(ctx, name); err != nil {
		log.Printf("remove the route of %s: %v", name, err)
	}
	removed := s.dropImages(ctx, images, "remove "+name)
	deployments, err := s.db.DeleteFunction(ctx, name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if s.links != nil {
		s.links.Forget(name) // a removed function's device leaves the tailnet, not only goes offline
	}
	s.syncPublic(ctx)
	writeJSON(w, removeResponse{Deployments: deployments, Images: removed}, nil)
}

// canRemove reports why the function can't be removed now, with the status
// to answer with: it doesn't exist, or a deploy of it still runs.
func (s *Server) canRemove(ctx context.Context, name string) (int, error) {
	if _, err := s.db.GetFunction(ctx, name); errors.Is(err, store.ErrNotFound) {
		return http.StatusNotFound, errors.New("Yōkify has no record of deploying this function")
	} else if err != nil {
		return http.StatusInternalServerError, err
	}
	latest, err := s.db.ListDeployments(ctx, name, 1)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if len(latest) > 0 && latest[0].Result == store.Building {
		return http.StatusConflict, errors.New("a deploy of " + name + " is still running; remove it once that finishes")
	}
	return 0, nil
}
