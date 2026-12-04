package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"Yokify/podman"
	"Yokify/store"
)

// maxHistory is how many deployments a rollback looks through.
const maxHistory = 1000

// RollbackFunction rollback-function
// @Summary rollback-function
// @Description Deploys an earlier version of the function again, with its current settings: the deployment
// @Description asked for, or else the newest one it can return to. The rollback setting decides which those are.
// @Description The swap is blue-green, so the running version keeps serving if the old one doesn't come up.
// @Tags Server
// @Param name path string true "function name"
// @Param deployment query int false "the deployment to return to"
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
	target, status, err := s.rollbackTarget(r.Context(), fn.Name, r.URL.Query().Get("deployment"))
	if err != nil {
		http.Error(w, err.Error(), status)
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
	deployment, err := s.startDeployment(r.Context(), fn.Name, fn.Source, target.Image, settings,
		store.Origin{Trigger: store.TriggerRollback, Commit: target.Commit, CommitMessage: target.CommitMessage, Repo: target.Repo})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Like any deploy, it goes on if the browser leaves halfway.
	output := &deployLog{}
	ctx := s.follow(r.Context(), deployment, output)
	logf := output.Log
	logf(fmt.Sprintf("Rolling %s back to deployment #%d (image %s)", fn.Name, target.ID, shortID(target.ImageID)))
	response, err := s.deployContainer(ctx, target.ImageID,
		podman.CreateContainerOptions{Name: fn.Name, Ports: ports, Env: settings.Env}, settings.Address, logf)
	if err = deployError(ctx, err); err != nil {
		logf(err.Error())
	} else {
		logf("Rolled " + fn.Name + " back")
	}
	s.finishDeployment(ctx, deployment, fn.Name, err, output.Output())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, response, nil)
}

// rollbackTarget is the deployment to return to: the one asked for, or else
// the newest one there is. With an error comes the status to answer with.
func (s *Server) rollbackTarget(ctx context.Context, name, asked string) (store.Deployment, int, error) {
	choice, err := s.rollbackChoice(ctx, name)
	if err != nil {
		return store.Deployment{}, http.StatusInternalServerError, err
	}
	if asked == "" {
		if len(choice.targets) == 0 {
			return store.Deployment{}, http.StatusConflict, errors.New("there is no earlier version of " + name + " to roll back to")
		}
		return choice.targets[0], 0, nil
	}
	id, err := strconv.ParseInt(asked, 10, 64)
	if err != nil {
		return store.Deployment{}, http.StatusBadRequest, fmt.Errorf("invalid deployment: %s", asked)
	}
	for _, d := range choice.targets {
		if d.ID == id {
			return d, 0, nil
		}
	}
	return store.Deployment{}, http.StatusConflict, fmt.Errorf("%s can't be rolled back to deployment #%d", name, id)
}

// rollbackChoice is where a function stands for a rollback.
type rollbackChoice struct {
	running string             // the ID of the image its container runs, "" if none
	live    int64              // the deployment that image came from, 0 if not known
	targets []store.Deployment // the deployments it can return to, newest first
}

// rollbackChoice works out where a function stands: a successful deployment
// can be returned to while Podman still has its image and it isn't the one
// running. With the "last" rollback setting only the newest such one counts.
func (s *Server) rollbackChoice(ctx context.Context, name string) (rollbackChoice, error) {
	var choice rollbackChoice
	settings, err := s.db.GetSettings(ctx)
	if err != nil {
		return choice, err
	}
	if choice.running, err = s.containerImage(ctx, name); err != nil {
		return choice, err
	}
	images, err := s.imageTags(ctx)
	if err != nil {
		return choice, err
	}
	list, err := s.db.ListDeployments(ctx, name, maxHistory)
	if err != nil {
		return choice, err
	}
	for _, d := range list {
		_, kept := images[d.ImageID]
		switch {
		case d.Result != store.Success || d.ImageID == "":
		case d.ImageID == choice.running:
			if choice.live == 0 {
				choice.live = d.ID
			}
		case kept && (settings.Rollback == store.RollbackEvery || len(choice.targets) == 0):
			choice.targets = append(choice.targets, d)
		}
	}
	return choice, nil
}

// pruneImages removes the images that the "last" rollback setting no longer
// keeps for the function: those of its deployments other than the running
// one and the one before it. Images with a tag, and images another function
// deployed, are left alone. It returns a line for the deployment's log, ""
// when nothing was removed.
func (s *Server) pruneImages(ctx context.Context, name string) string {
	settings, err := s.db.GetSettings(ctx)
	if err != nil || settings.Rollback != store.RollbackLast {
		return ""
	}
	remove, err := s.unkeptImages(ctx, name)
	if err != nil {
		log.Printf("prune images of %s: %v", name, err)
		return ""
	}
	removed := s.dropImages(ctx, remove, "prune images of "+name)
	if removed == 0 {
		return ""
	}
	return fmt.Sprintf("Removed %d older image(s) of %s, keeping the previous version to roll back to", removed, name)
}

// unkeptImages lists the images pruneImages removes.
func (s *Server) unkeptImages(ctx context.Context, name string) ([]string, error) {
	choice, err := s.rollbackChoice(ctx, name)
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{choice.running: true}
	for _, d := range choice.targets {
		keep[d.ImageID] = true
	}
	return s.droppableImages(ctx, name, keep)
}

// droppableImages lists the untagged images of the function's deployments
// that Podman still has, leaving out those in keep and those another function
// deployed.
func (s *Server) droppableImages(ctx context.Context, name string, keep map[string]bool) ([]string, error) {
	images, err := s.imageTags(ctx)
	if err != nil {
		return nil, err
	}
	all, err := s.db.ListDeployments(ctx, "", maxHistory)
	if err != nil {
		return nil, err
	}
	for _, d := range all {
		if d.Function != name {
			keep[d.ImageID] = true
		}
	}
	var remove []string
	for _, d := range all {
		tags, exists := images[d.ImageID]
		if d.Function == name && d.ImageID != "" && exists && !keep[d.ImageID] && untagged(tags) {
			remove = append(remove, d.ImageID)
			keep[d.ImageID] = true // once
		}
	}
	return remove, nil
}

// dropImages removes images one at a time, so one still in use doesn't stop
// the rest, and returns how many went. job names the work in the log.
func (s *Server) dropImages(ctx context.Context, ids []string, job string) int {
	removed := 0
	for _, id := range ids {
		if err := s.rt.RemoveImages(ctx, []string{id}); err != nil {
			log.Printf("%s: %v", job, err)
			continue
		}
		removed++
	}
	return removed
}

// imageTags returns the tags of every image Podman has, by image ID.
func (s *Server) imageTags(ctx context.Context) (map[string][]string, error) {
	list, err := s.rt.GetImages(ctx)
	if err != nil {
		return nil, err
	}
	tags := make(map[string][]string, len(list))
	for _, img := range list {
		tags[strings.TrimPrefix(img.ID, "sha256:")] = img.RepoTags
	}
	return tags, nil
}

// untagged reports whether an image has no tag, only "<none>".
func untagged(tags []string) bool {
	for _, t := range tags {
		if t != "<none>:<none>" && t != "" {
			return false
		}
	}
	return true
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
			return strings.TrimPrefix(c.ImageID, "sha256:"), nil
		}
	}
	return "", nil
}

// shortID is the start of an image ID, the way Podman shows it.
func shortID(id string) string {
	return id[:min(12, len(id))]
}
