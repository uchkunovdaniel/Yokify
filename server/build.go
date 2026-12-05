package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"

	"Yokify/podman"
	"Yokify/store"

	"github.com/uchkunovdaniel/yokipack"
	"go.podman.io/podman/v6/pkg/domain/entities/types"
)

const maxUpload = 512 << 20 // 512 MiB for one project folder

// CreateContainerFromFolder create-container-from-folder
// @Summary create-container-from-folder
// @Description Builds the uploaded project folder and creates and starts a container.
// @Description A folder without a Containerfile or Dockerfile is built from the Yōkipack plan.
// @Tags Server
// @Accept multipart/form-data
// @Param files formData file true "project files, repeated"
// @Param paths formData string true "path of each file inside the folder, in the same order as files"
// @Param name formData string true "function name, also used for the image"
// @Param port formData int false "port the app listens on"
// @Param plan formData string false "Yōkipack plan as JSON, required when the folder has no Containerfile or Dockerfile"
// @Param env formData string false "environment variables as a JSON object, where null keeps a saved value; left out, the saved ones are kept"
// @Param secrets formData string false "JSON array of the variable names whose values the API hides"
// @Router /api/containers/build [POST]
func (s *Server) CreateContainerFromFolder(w http.ResponseWriter, r *http.Request) {
	dir, err := receiveFolder(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	defer func() { _ = os.RemoveAll(dir) }()

	name := r.FormValue("name")
	if name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}
	port, err := formPort(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	sent, secrets, err := formEnv(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	env, secrets, err := s.deployEnv(r.Context(), name, sent, secrets)
	if err == nil {
		err = validEnv(env)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	settings := functionSettings{Port: port, Env: env, Secrets: secrets}
	file, ok := yokipack.FindContainerFile(os.DirFS(dir))
	if !ok {
		if file, err = writeDockerfile(dir, r.FormValue("plan"), port, len(env) > 0); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		settings.Plan = json.RawMessage(r.FormValue("plan"))
	}

	ports := portMappings(port)

	if settings.Address, err = s.functionAddress(r.Context(), name, ports); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	deployment, err := s.startDeployment(r.Context(), name, "folder", "", settings, store.Origin{Trigger: store.TriggerManual})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// The deploy goes on if the browser leaves halfway, such as on a reload;
	// its log is kept with the deployment.
	stream := newBuildStream(w)
	ctx := s.follow(r.Context(), deployment, stream)
	response, err := s.buildAndDeploy(ctx, stream, dir, name, file, ports, settings.Address, env)
	if err = deployError(ctx, err); err == nil {
		stream.Log("Started " + name)
	}
	stream.Finish(response, err)
	s.finishDeployment(ctx, deployment, name, err, stream.Output())
}

// buildAndDeploy builds dir with its containerfile into the named function's
// image and swaps the new version in, sending the output to stream. The
// variables reach the build as the secret "env" and the container as its
// environment.
func (s *Server) buildAndDeploy(ctx context.Context, stream *buildStream, dir, name, containerfile string,
	ports []podman.PortMapping, address string, env map[string]string,
) (types.ContainerCreateResponse, error) {
	options := podman.CreateImageOptions{Containerfile: containerfile, Out: io.MultiWriter(os.Stdout, stream)}
	if len(env) > 0 {
		file, remove, err := writeEnvFile(env)
		if err != nil {
			return types.ContainerCreateResponse{}, err
		}
		defer remove()
		options.Secrets = []string{"id=env,src=" + file}
		// Also for a project's own Dockerfile, where it's unused if not declared.
		options.BuildArgs = map[string]string{"YOKIFY_ENV": envArg(env)}
	}
	stream.Log(fmt.Sprintf("Building %s from %s", name, containerfile))
	img, err := s.rt.CreateImage(ctx, dir, name, options)
	if err != nil {
		return types.ContainerCreateResponse{}, err
	}
	// Only now that the build worked does the old container make way.
	return s.deployContainer(ctx, img.ID,
		podman.CreateContainerOptions{Name: name, Ports: ports, Env: env}, address, stream.Log)
}

// portMappings publishes the port a built app listens on, on 127.0.0.1 only.
// Port 0 publishes nothing.
func portMappings(port int) []podman.PortMapping {
	if port == 0 {
		return nil
	}
	return []podman.PortMapping{{HostIP: "127.0.0.1", ContainerPort: uint16(port)}}
}

// writeDockerfile renders the Yōkipack plan into dir, along with a
// .dockerignore when the folder has none.
func writeDockerfile(dir, planJSON string, port int, buildEnv bool) (string, error) {
	var plan yokipack.Plan
	if err := json.Unmarshal([]byte(planJSON), &plan); err != nil {
		return "", fmt.Errorf("the folder has no Containerfile, so a valid plan is required: %w", err)
	}
	dockerfile, err := yokipack.Render(plan, yokipack.RenderOptions{Port: port, BuildEnv: buildEnv})
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), dockerfile, 0o600); err != nil {
		return "", err
	}
	ignore := filepath.Join(dir, ".dockerignore")
	if _, err := os.Stat(ignore); os.IsNotExist(err) {
		content, err := yokipack.RenderIgnore()
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(ignore, content, 0o600); err != nil {
			return "", err
		}
	}
	return "Dockerfile", nil
}

// formPort reads the optional "port" form value. 0 means no port.
func formPort(r *http.Request) (int, error) {
	p := r.FormValue("port")
	if p == "" {
		return 0, nil
	}
	port, err := strconv.ParseUint(p, 10, 16)
	if err != nil || port == 0 {
		return 0, fmt.Errorf("invalid port: %s", p)
	}
	return int(port), nil
}

// receiveFolder saves an uploaded project folder (repeated "files" with
// matching "paths") to a new temporary directory. The caller removes it.
func receiveFolder(w http.ResponseWriter, r *http.Request) (string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return "", fmt.Errorf("invalid upload: %w", err)
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()

	files, paths := r.MultipartForm.File["files"], r.MultipartForm.Value["paths"]
	if len(files) == 0 || len(files) != len(paths) {
		return "", fmt.Errorf("send one path for each file")
	}
	dir, err := os.MkdirTemp("", "yokify-build-")
	if err != nil {
		return "", err
	}
	if err := saveFolder(dir, files, paths); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// saveFolder writes the uploaded files under dir. os.Root rejects paths that
// would leave dir, such as "../x" or absolute paths.
func saveFolder(dir string, files []*multipart.FileHeader, paths []string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	for i, fh := range files {
		p := path.Clean(paths[i])
		if err := root.MkdirAll(path.Dir(p), 0o750); err != nil {
			return fmt.Errorf("%s: %w", paths[i], err)
		}
		if err := saveFile(root, p, fh); err != nil {
			return fmt.Errorf("%s: %w", paths[i], err)
		}
	}
	return nil
}

func saveFile(root *os.Root, p string, fh *multipart.FileHeader) error {
	src, err := fh.Open()
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()

	dst, err := root.Create(p)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return err
	}
	return dst.Close()
}
