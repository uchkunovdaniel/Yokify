package server

import (
	"net/http"
	"os"

	"github.com/uchkunovdaniel/yokipack"
)

type detectResponse struct {
	Containerfile string        `json:"containerfile"` // the folder's own Containerfile or Dockerfile, "" if none
	Detected      bool          `json:"detected"`      // false when Yōkipack doesn't know the project type
	Plan          yokipack.Plan `json:"plan"`
}

type renderResponse struct {
	Dockerfile string `json:"dockerfile"`
}

type renderRequest struct {
	Plan     yokipack.Plan `json:"plan"`
	Port     int           `json:"port"`
	BuildEnv bool          `json:"buildEnv"`
}

// DetectPlan detect-plan
// @Summary detect-plan
// @Description Asks Yōkipack for build settings for the uploaded project folder.
// @Tags Yōkipack
// @Accept multipart/form-data
// @Param files formData file true "project files, repeated"
// @Param paths formData string true "path of each file inside the folder, in the same order as files"
// @Router /api/yokipack/detect [POST]
func (s *Server) DetectPlan(w http.ResponseWriter, r *http.Request) {
	dir, err := receiveFolder(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	defer func() { _ = os.RemoveAll(dir) }()

	fsys := os.DirFS(dir)
	var res detectResponse
	res.Containerfile, _ = yokipack.FindContainerFile(fsys)
	res.Plan, res.Detected = yokipack.Detect(fsys)
	writeJSON(w, res, nil)
}

// RenderDockerfile render-dockerfile
// @Summary render-dockerfile
// @Description Renders a Yōkipack plan as a Dockerfile.
// @Tags Yōkipack
// @Param plan body renderRequest true "plan and port"
// @Router /api/yokipack/render [POST]
func (s *Server) RenderDockerfile(w http.ResponseWriter, r *http.Request) {
	req, err := readJSON[renderRequest](w, r)
	if err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	dockerfile, err := yokipack.Render(req.Plan, yokipack.RenderOptions{Port: req.Port, BuildEnv: req.BuildEnv})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, renderResponse{Dockerfile: string(dockerfile)}, nil)
}
