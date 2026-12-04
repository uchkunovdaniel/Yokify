package server

import (
	"net/http"

	"Yokify/store"
)

// GetSettings get-settings
// @Summary get-settings
// @Description Yōkify's own settings.
// @Tags Server
// @Router /api/settings [GET]
func (s *Server) GetSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.db.GetSettings(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, settings, nil)
}

// SaveSettings save-settings
// @Summary save-settings
// @Description Saves Yōkify's own settings. rollback is "every" to keep each deployment's image to roll back to,
// @Description or "last" to keep only the previous version's.
// @Tags Server
// @Accept json
// @Param settings body store.Settings true "settings"
// @Router /api/settings [PUT]
func (s *Server) SaveSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := readJSON[store.Settings](w, r)
	if err == nil {
		err = settings.Validate()
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.db.SaveSettings(r.Context(), settings); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, settings, nil)
}
