package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"

	"Yokify/github"
	"Yokify/podman"
	"Yokify/store"

	"github.com/uchkunovdaniel/yokipack"
	"go.podman.io/podman/v6/pkg/domain/entities/types"
)

// maxEntries is how many files, folders and links a repository may have.
const maxEntries = 100000

// unpackTarball writes a GitHub tarball into dir, without the one top folder
// GitHub puts everything in. os.Root rejects entries that would leave dir, and
// a symlink may only point inside it: it must not sit behind another link, and
// once everything is written each link has to resolve inside dir or be
// dangling. The files may add up to limit bytes, and there may be at most
// maxEntries entries. A failed unpack can leave files in dir, which the caller
// removes.
func unpackTarball(r io.Reader, dir string, limit int64) error {
	return unpack(r, dir, limit, maxEntries)
}

func unpack(r io.Reader, dir string, limit int64, entries int) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("read the download: %w", err)
	}
	defer func() { _ = gz.Close() }()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	tr := tar.NewReader(gz)
	left := limit
	var links []string
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return checkLinks(root, links)
		}
		if err != nil {
			return fmt.Errorf("read the download: %w", err)
		}
		if path.IsAbs(h.Name) {
			return fmt.Errorf("%s leaves the repository", h.Name)
		}
		_, rel, _ := strings.Cut(h.Name, "/")
		if strings.Trim(rel, "/") == "" {
			continue // the top folder itself, or the pax header, which has no folder
		}
		p := path.Clean(rel)
		if p == ".." || strings.HasPrefix(p, "../") {
			return fmt.Errorf("%s leaves the repository", h.Name)
		}
		if h.Typeflag == tar.TypeDir || h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeSymlink {
			if entries--; entries < 0 {
				return fmt.Errorf("the repository has more than %d files and folders", maxEntries)
			}
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(p, 0o750)
		case tar.TypeReg:
			if h.Size > left {
				return fmt.Errorf("the repository is larger than %d MiB", limit>>20)
			}
			left -= h.Size
			err = writeEntry(root, p, h.Mode, tr)
		case tar.TypeSymlink:
			if err = linkEntry(root, p, h.Linkname); err == nil {
				links = append(links, p)
			}
		default:
			continue // hard links, devices and headers aren't part of a project
		}
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
	}
}

// writeEntry writes one file of the tarball. An executable file, such as a
// gradlew script, stays executable.
func writeEntry(root *os.Root, p string, mode int64, r io.Reader) error {
	if err := root.MkdirAll(path.Dir(p), 0o750); err != nil {
		return err
	}
	perm := os.FileMode(0o640)
	if mode&0o111 != 0 {
		perm = 0o750
	}
	f, err := root.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// linkEntry makes one symlink of the tarball, when it points inside the
// repository.
func linkEntry(root *os.Root, p, target string) error {
	to := path.Join(path.Dir(p), target)
	if path.IsAbs(target) || to == ".." || strings.HasPrefix(to, "../") {
		return fmt.Errorf("the link to %s leaves the repository", target)
	}
	if err := root.MkdirAll(path.Dir(p), 0o750); err != nil {
		return err
	}
	// A link behind another link would make the lexical check above wrong.
	parts := strings.Split(path.Dir(p), "/")
	for i := range parts {
		dir := strings.Join(parts[:i+1], "/")
		if fi, err := root.Lstat(dir); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("the link is inside the link %s", dir)
		}
	}
	return root.Symlink(target, p)
}

// checkLinks makes sure every link resolves inside the repository, now that
// all entries are written: a later entry can change where an earlier link
// goes. A link that points at nothing is fine. A link that escapes is removed
// and refused.
func checkLinks(root *os.Root, links []string) error {
	for _, p := range links {
		if _, err := root.Stat(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			_ = root.Remove(p)
			return fmt.Errorf("%s: the link leaves the repository: %w", p, err)
		}
	}
	return nil
}

// gitDeployRequest is what New function sends to deploy a repository.
type gitDeployRequest struct {
	Repo   string `json:"repo"` // owner/name
	Branch string `json:"branch"`
	Name   string `json:"name"`
	Port   int    `json:"port"` // the port the app listens on, 0 for none

	Plan    json.RawMessage    `json:"plan,omitempty" swaggertype:"object"` // Yōkipack's plan as edited; left out, Yōkipack detects it
	Env     map[string]*string `json:"env,omitempty"`                       // left out, the saved variables are kept; null keeps a saved value
	Secrets []string           `json:"secrets,omitempty"`                   // the names in env whose values the API hides
}

// GetRepositories get-repositories
// @Summary get-repositories
// @Description The GitHub repositories Yōkify can read, by name, with their default branch.
// @Tags GitHub
// @Router /api/github/repositories [GET]
func (s *Server) GetRepositories(w http.ResponseWriter, r *http.Request) {
	g, ok := s.installedGitHub(w, r)
	if !ok {
		return
	}
	list, err := s.gh.Repositories(r.Context(), appOf(g), g.InstallationID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, list, nil)
}

// GetRepository get-repository
// @Summary get-repository
// @Description One GitHub repository Yōkify can read, with its default branch: any public repository, and the
// @Description private ones the GitHub App was given. Without the app, Yōkify reads public repositories
// @Description anonymously, which GitHub allows 60 requests an hour.
// @Tags GitHub
// @Param repo query string true "the repository, owner/name"
// @Router /api/github/repository [GET]
func (s *Server) GetRepository(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	if repo == "" {
		http.Error(w, "repo is required", http.StatusBadRequest)
		return
	}
	access, ok := s.githubAccess(w, r)
	if !ok {
		return
	}
	found, err := s.gh.Repo(r.Context(), access, repo)
	if err != nil {
		status, message := repoError(repo, "", err)
		http.Error(w, message, status)
		return
	}
	writeJSON(w, found, nil)
}

// GetBranches get-branches
// @Summary get-branches
// @Description The branches of a GitHub repository Yōkify can read, by name in alphabetical order. A repository
// @Description with very many branches lists its first 1000. Like get-repository, it works without the GitHub App
// @Description for public repositories.
// @Tags GitHub
// @Param repo query string true "the repository, owner/name"
// @Router /api/github/branches [GET]
func (s *Server) GetBranches(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	if repo == "" {
		http.Error(w, "repo is required", http.StatusBadRequest)
		return
	}
	access, ok := s.githubAccess(w, r)
	if !ok {
		return
	}
	names, err := s.gh.Branches(r.Context(), access, repo)
	if err != nil {
		status, message := repoError(repo, "", err)
		http.Error(w, message, status)
		return
	}
	slices.SortFunc(names, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	writeJSON(w, names, nil)
}

// DeployRepository deploy-repository
// @Summary deploy-repository
// @Description Downloads the newest commit of a GitHub branch, builds it and deploys it, streaming the build like
// @Description /api/containers/build. A repository without a Containerfile or Dockerfile is built from the plan
// @Description Yōkipack detects, which is saved with the function.
// @Tags GitHub
// @Description A plan in the request replaces the detected one, and env and secrets set the function's variables,
// @Description which are kept when the request leaves env out. A null value keeps that variable's saved value.
// @Description The repository's own Containerfile or Dockerfile wins over a plan. Public repositories deploy
// @Description without the GitHub App too.
// @Param request body gitDeployRequest true "repository, branch, function name, port, and optionally plan, env and secrets"
// @Router /api/functions/git [POST]
func (s *Server) DeployRepository(w http.ResponseWriter, r *http.Request) {
	req, err := readJSON[gitDeployRequest](w, r)
	if err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	req.Repo, req.Branch, req.Name = strings.TrimSpace(req.Repo), strings.TrimSpace(req.Branch), strings.TrimSpace(req.Name)
	if req.Repo == "" || req.Branch == "" || req.Name == "" {
		http.Error(w, "repo, branch and name are required", http.StatusBadRequest)
		return
	}
	if req.Port < 0 || req.Port > 65535 {
		http.Error(w, fmt.Sprintf("invalid port: %d", req.Port), http.StatusBadRequest)
		return
	}
	env, secrets, err := s.deployEnv(r.Context(), req.Name, req.Env, req.Secrets)
	if err == nil {
		err = validEnv(env)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if len(bytes.TrimSpace(req.Plan)) == 0 || string(bytes.TrimSpace(req.Plan)) == "null" {
		req.Plan = nil // absent: Yōkipack detects it
	}
	if req.Plan != nil {
		var plan yokipack.Plan
		if err := json.Unmarshal(req.Plan, &plan); err != nil {
			http.Error(w, "plan: "+err.Error(), http.StatusBadRequest)
			return
		}
		if _, err := yokipack.Render(plan, yokipack.RenderOptions{Port: req.Port, BuildEnv: len(env) > 0}); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	access, ok := s.githubAccess(w, r)
	if !ok {
		return
	}
	head, err := s.gh.BranchHead(r.Context(), access, req.Repo, req.Branch)
	if err != nil {
		status, message := repoError(req.Repo, req.Branch, err)
		http.Error(w, message, status)
		return
	}

	ports := portMappings(req.Port)
	follow := true // the switch comes with polling
	settings := functionSettings{Repo: req.Repo, Branch: req.Branch, Port: req.Port, RedeployOnPush: &follow,
		Plan: req.Plan, Env: env, Secrets: secrets}
	if settings.Address, err = s.functionAddress(r.Context(), req.Name, ports); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// deployCommit records the settings hash once the plan is settled.
	deployment, err := s.startDeployment(r.Context(), req.Name, "git", "", settings,
		store.Origin{Trigger: store.TriggerManual, Commit: head.SHA, CommitMessage: head.Message, Repo: req.Repo})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Like a folder deploy, it goes on if the browser leaves halfway; its log
	// is kept with the deployment.
	stream := newBuildStream(w)
	ctx := s.follow(r.Context(), deployment, stream)
	response, err := s.deployCommit(ctx, stream, access, deployment, req.Name, head, settings, ports)
	if err = deployError(ctx, err); err == nil {
		stream.Log("Started " + req.Name)
	}
	stream.Finish(response, err)
	s.finishDeployment(ctx, deployment, req.Name, err, stream.Output())
}

// deployCommit downloads the commit, builds it and swaps it in. When
// Yōkipack's plan builds it, the plan is saved with the function's settings.
// Once the plan is settled, the deployment records the hash of the settings
// it builds with.
func (s *Server) deployCommit(ctx context.Context, stream *buildStream, access github.Access,
	deployment int64, name string, head github.Commit, settings functionSettings, ports []podman.PortMapping,
) (types.ContainerCreateResponse, error) {
	var none types.ContainerCreateResponse
	stream.Log(fmt.Sprintf("Downloading %s at %s: %s", settings.Repo, shortSHA(head.SHA), head.Message))
	dir, err := s.fetchCommit(ctx, access, settings.Repo, head.SHA)
	if dir != "" {
		defer func() { _ = os.RemoveAll(dir) }()
	}
	if err != nil {
		return none, err
	}

	file, ok := yokipack.FindContainerFile(os.DirFS(dir))
	switch {
	case ok && settings.Plan != nil:
		// The repository's own file wins, so an edited plan isn't kept.
		settings.Plan = nil
		if err := s.saveFunctionSettings(ctx, name, settings); err != nil {
			return none, err
		}
	case !ok:
		if settings.Plan == nil {
			plan, detected := yokipack.Detect(os.DirFS(dir))
			if !detected {
				return none, errors.New("Yōkipack doesn't know this kind of project: enter its build settings, or add a Containerfile or Dockerfile to the repository")
			}
			if settings.Plan, err = json.Marshal(plan); err != nil {
				return none, err
			}
		}
		if file, err = writeDockerfile(dir, string(settings.Plan), settings.Port, len(settings.Env) > 0); err != nil {
			return none, err
		}
		if err := s.saveFunctionSettings(ctx, name, settings); err != nil {
			return none, err
		}
		stream.Log("No Containerfile or Dockerfile, so Yōkipack's plan builds it")
	}
	if err := s.db.SetSettingsHash(ctx, deployment, settingsHash(settings)); err != nil {
		return none, err
	}
	return s.buildAndDeploy(ctx, stream, dir, name, file, ports, settings.Address, settings.Env)
}

// saveFunctionSettings saves the settings of a Git function.
func (s *Server) saveFunctionSettings(ctx context.Context, name string, settings functionSettings) error {
	saved, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	_, err = s.db.SaveFunction(ctx, name, "git", string(saved))
	return err
}

// fetchCommit downloads the commit and unpacks it into a new temporary
// folder. The caller removes the folder, also when an error comes with it.
func (s *Server) fetchCommit(ctx context.Context, access github.Access, repo, sha string) (string, error) {
	dir, err := os.MkdirTemp("", "yokify-git-")
	if err != nil {
		return "", err
	}
	body, err := s.gh.Tarball(ctx, access, repo, sha)
	if err != nil {
		return dir, err
	}
	defer func() { _ = body.Close() }()
	// The download is capped as well as the files it unpacks to.
	return dir, unpackTarball(io.LimitReader(body, maxUpload), dir, maxUpload)
}

// gitDetectResponse is detectResponse for the newest commit of a branch.
type gitDetectResponse struct {
	detectResponse
	Commit        string `json:"commit"`
	CommitMessage string `json:"commitMessage"`
}

// DetectRepository detect-repository
// @Summary detect-repository
// @Description Downloads the newest commit of a GitHub branch and asks Yōkipack for its build settings, as
// @Description /api/yokipack/detect does for a folder. Public repositories work without the GitHub App too.
// @Tags GitHub
// @Param request body object true "repo (owner/name) and branch"
// @Router /api/github/detect [POST]
func (s *Server) DetectRepository(w http.ResponseWriter, r *http.Request) {
	req, err := readJSON[struct {
		Repo   string `json:"repo"`
		Branch string `json:"branch"`
	}](w, r)
	if err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	req.Repo, req.Branch = strings.TrimSpace(req.Repo), strings.TrimSpace(req.Branch)
	if req.Repo == "" || req.Branch == "" {
		http.Error(w, "repo and branch are required", http.StatusBadRequest)
		return
	}
	access, ok := s.githubAccess(w, r)
	if !ok {
		return
	}
	head, err := s.gh.BranchHead(r.Context(), access, req.Repo, req.Branch)
	if err != nil {
		status, message := repoError(req.Repo, req.Branch, err)
		http.Error(w, message, status)
		return
	}
	dir, err := s.fetchCommit(r.Context(), access, req.Repo, head.SHA)
	if dir != "" {
		defer func() { _ = os.RemoveAll(dir) }()
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	fsys := os.DirFS(dir)
	res := gitDetectResponse{Commit: head.SHA, CommitMessage: head.Message}
	res.Containerfile, _ = yokipack.FindContainerFile(fsys)
	res.Plan, res.Detected = yokipack.Detect(fsys)
	writeJSON(w, res, nil)
}

// installedGitHub is the connected app. Without one it answers 409 and
// reports false.
func (s *Server) installedGitHub(w http.ResponseWriter, r *http.Request) (store.GitHub, bool) {
	g, err := s.db.GetGitHub(r.Context())
	switch {
	case err == nil && g.InstallationID != 0:
		return g, true
	case err != nil && !errors.Is(err, store.ErrNotFound):
		http.Error(w, err.Error(), http.StatusInternalServerError)
	default:
		http.Error(w, "Connect GitHub in Settings first.", http.StatusConflict)
	}
	return store.GitHub{}, false
}

// githubAccess is how Yōkify reads repositories: through the installed app,
// or anonymously without one, which reads public repositories only. It
// answers 500 and reports false when the database can't be read.
func (s *Server) githubAccess(w http.ResponseWriter, r *http.Request) (github.Access, bool) {
	g, err := s.db.GetGitHub(r.Context())
	switch {
	case err == nil && g.InstallationID != 0:
		return github.Access{App: appOf(g), Installation: g.InstallationID}, true
	case err != nil && !errors.Is(err, store.ErrNotFound):
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return github.Access{}, false
	default:
		return github.Access{}, true
	}
}

// repoError turns a failure to find a branch's newest commit into an answer.
func repoError(repo, branch string, err error) (int, string) {
	var gh *github.Error
	switch {
	case errors.Is(err, github.ErrBadRepo):
		return http.StatusBadRequest, err.Error()
	case errors.As(err, &gh) && gh.Status == http.StatusUnprocessableEntity:
		return http.StatusNotFound, fmt.Sprintf("%s has no branch %s.", repo, branch)
	case errors.As(err, &gh) && (gh.Status == http.StatusForbidden || gh.Status == http.StatusTooManyRequests) &&
		strings.Contains(strings.ToLower(gh.Message), "rate limit"):
		return http.StatusTooManyRequests, "GitHub's request limit is reached for now; try again later. " +
			"Without the GitHub App it allows 60 requests an hour, and connecting it in Settings raises that."
	case errors.As(err, &gh) && (gh.Status == http.StatusNotFound || gh.Status == http.StatusForbidden):
		return http.StatusNotFound, fmt.Sprintf("Yōkify can't read %s: it doesn't exist, "+
			"or it's private and the GitHub App can't read it.", repo)
	case errors.As(err, &gh) && gh.Status == http.StatusConflict:
		return http.StatusConflict, fmt.Sprintf("%s is empty.", repo)
	default:
		return http.StatusBadGateway, err.Error()
	}
}

// shortSHA is the start of a commit SHA, the way GitHub shows it.
func shortSHA(sha string) string {
	return sha[:min(7, len(sha))]
}

// redeployGit deploys the newest commit of a Git function's branch with its
// saved settings, unless that commit already runs with them.
func (s *Server) redeployGit(w http.ResponseWriter, r *http.Request, fn store.Function) {
	var settings functionSettings
	if err := json.Unmarshal([]byte(fn.Settings), &settings); err != nil || settings.Repo == "" || settings.Branch == "" {
		http.Error(w, "the last deploy's settings weren't saved, so deploy it again from New function", http.StatusConflict)
		return
	}
	access, ok := s.githubAccess(w, r)
	if !ok {
		return
	}
	head, err := s.gh.BranchHead(r.Context(), access, settings.Repo, settings.Branch)
	if err != nil {
		status, message := repoError(settings.Repo, settings.Branch, err)
		http.Error(w, message, status)
		return
	}
	hash := settingsHash(settings)
	if choice, err := s.rollbackChoice(r.Context(), fn.Name); err == nil && choice.live != 0 {
		if live, err := s.db.GetDeployment(r.Context(), choice.live); err == nil &&
			live.Repo == settings.Repo && live.Commit == head.SHA && live.SettingsHash == hash {
			http.Error(w, "Already on "+shortSHA(head.SHA), http.StatusConflict)
			return
		}
	}
	ports := portMappings(settings.Port)
	if settings.Address == "" {
		if settings.Address, err = s.functionAddress(r.Context(), fn.Name, ports); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	deployment, err := s.startDeployment(r.Context(), fn.Name, "git", "", settings, store.Origin{
		Trigger: store.TriggerManual, Commit: head.SHA, CommitMessage: head.Message, Repo: settings.Repo,
		SettingsHash: hash,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	stream := newBuildStream(w)
	ctx := s.follow(r.Context(), deployment, stream)
	response, err := s.deployCommit(ctx, stream, access, deployment, fn.Name, head, settings, ports)
	if err = deployError(ctx, err); err == nil {
		stream.Log("Started " + fn.Name)
	}
	stream.Finish(response, err)
	s.finishDeployment(ctx, deployment, fn.Name, err, stream.Output())
}
