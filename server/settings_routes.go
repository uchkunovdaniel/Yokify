package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"Yokify/store"

	"github.com/uchkunovdaniel/yokipack"
)

// loadSettings reads the named function and its settings. On failure it
// answers and reports false.
func (s *Server) loadSettings(w http.ResponseWriter, r *http.Request) (store.Function, functionSettings, bool) {
	var settings functionSettings
	fn, err := s.db.GetFunction(r.Context(), r.PathValue("name"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		http.Error(w, "Yōkify has no record of deploying this function", http.StatusNotFound)
		return fn, settings, false
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return fn, settings, false
	}
	if err := json.Unmarshal([]byte(fn.Settings), &settings); err != nil {
		http.Error(w, "read the function's settings: "+err.Error(), http.StatusInternalServerError)
		return fn, settings, false
	}
	return fn, settings, true
}

// saveSettings stores new settings for the function without deploying it.
func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request, fn store.Function, settings functionSettings) {
	saved, err := json.Marshal(settings)
	if err == nil {
		_, err = s.db.SaveFunction(r.Context(), fn.Name, fn.Source, string(saved))
	}
	writeJSON(w, settings.redacted(), err)
}

// GetVariable get-variable
// @Summary get-variable
// @Description One environment variable's value, secret or not, as plain text.
// @Tags Server
// @Param name path string true "function name"
// @Param key path string true "variable name"
// @Router /api/functions/{name}/env/{key} [GET]
func (s *Server) GetVariable(w http.ResponseWriter, r *http.Request) {
	_, settings, ok := s.loadSettings(w, r)
	if !ok {
		return
	}
	value, found := settings.Env[r.PathValue("key")]
	if !found {
		http.Error(w, "no variable "+r.PathValue("key"), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(value))
}

// envUpdate replaces a function's variables. A null value keeps the saved one,
// so secrets don't have to be read to save the others.
type envUpdate struct {
	Env     map[string]*string `json:"env"`
	Secrets []string           `json:"secrets"`
}

// PutVariables put-variables
// @Summary put-variables
// @Description Replaces the function's environment variables. They apply on its next deploy.
// @Tags Server
// @Param name path string true "function name"
// @Param variables body envUpdate true "variables; null keeps a saved value"
// @Router /api/functions/{name}/env [PUT]
func (s *Server) PutVariables(w http.ResponseWriter, r *http.Request) {
	fn, settings, ok := s.loadSettings(w, r)
	if !ok {
		return
	}
	req, err := readJSON[envUpdate](w, r)
	if err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	env := make(map[string]string, len(req.Env))
	for name, value := range req.Env {
		if value != nil {
			env[name] = *value
			continue
		}
		saved, found := settings.Env[name]
		if !found {
			http.Error(w, name+" has no saved value", http.StatusBadRequest)
			return
		}
		env[name] = saved
	}
	if err := validEnv(env); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	settings.Env, settings.Secrets = env, req.Secrets
	s.saveSettings(w, r, fn, settings)
}

// PutPlan put-plan
// @Summary put-plan
// @Description Replaces the Yōkipack plan a folder or Git function is built with. It applies on its next deploy.
// @Tags Server
// @Param name path string true "function name"
// @Param plan body object true "the Yōkipack plan"
// @Router /api/functions/{name}/plan [PUT]
func (s *Server) PutPlan(w http.ResponseWriter, r *http.Request) {
	fn, settings, ok := s.loadSettings(w, r)
	if !ok {
		return
	}
	if fn.Source == "image" {
		http.Error(w, fmt.Sprintf("%s is an image function; it has no build settings", fn.Name), http.StatusConflict)
		return
	}
	plan, err := readJSON[yokipack.Plan](w, r)
	if err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := yokipack.Render(plan, yokipack.RenderOptions{Port: settings.Port, BuildEnv: len(settings.Env) > 0}); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if settings.Plan, err = json.Marshal(plan); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.saveSettings(w, r, fn, settings)
}
