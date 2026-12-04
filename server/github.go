package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"html/template"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"Yokify/github"
	"Yokify/store"
)

// stateLife is how long a connect flow has to come back from GitHub.
const stateLife = 10 * time.Minute

// githubResponse is the GitHub connection as Settings shows it.
type githubResponse struct {
	Connected    bool   `json:"connected"`              // the app exists and is installed
	Account      string `json:"account,omitempty"`      // the GitHub login that owns the app
	Repositories *int   `json:"repositories,omitempty"` // how many it can read
	InstallURL   string `json:"installUrl,omitempty"`   // to finish installing it: a Yōkify route that goes on to GitHub
	ManageURL    string `json:"manageUrl,omitempty"`    // to change which repositories it can read
	AppURL       string `json:"appUrl,omitempty"`       // where its owner can delete it
	Error        string `json:"error,omitempty"`        // why its repositories can't be counted
}

// GetGitHub get-github
// @Summary get-github
// @Description Whether GitHub is connected: the account, how many repositories Yōkify can read, and links to
// @Description finish installing the app, change its repositories or delete it.
// @Tags GitHub
// @Router /api/github [GET]
func (s *Server) GetGitHub(w http.ResponseWriter, r *http.Request) {
	g, err := s.db.GetGitHub(r.Context())
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, githubResponse{}, nil)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	response := githubResponse{Account: g.Account, AppURL: s.gh.AppSettingsURL(g.Slug)}
	if g.InstallationID == 0 {
		response.InstallURL = "/api/github/connect"
		writeJSON(w, response, nil)
		return
	}
	response.Connected = true
	response.ManageURL = s.gh.ManageURL(g.InstallationID)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if n, err := s.gh.RepositoryCount(ctx, appOf(g), g.InstallationID); err != nil {
		response.Error = err.Error()
	} else {
		response.Repositories = &n
	}
	writeJSON(w, response, nil)
}

// connectPage posts the manifest to GitHub as soon as it loads.
var connectPage = template.Must(template.New("connect").Parse(`<!doctype html>
<meta charset="utf-8">
<title>Connecting GitHub…</title>
<form id="connect" method="post" action="{{.Action}}">
<input type="hidden" name="manifest" value="{{.Manifest}}">
<noscript><button>Continue to GitHub</button></noscript>
</form>
<script>document.getElementById("connect").submit()</script>
`))

// ConnectGitHub connect-github
// @Summary connect-github
// @Description Starts connecting GitHub in the browser: a page that asks GitHub to create a private app for
// @Description this Yōkify. GitHub then sends the browser back to /api/github/manifest. With an app already
// @Description made, it goes on to install it, or back to Settings.
// @Tags GitHub
// @Router /api/github/connect [GET]
func (s *Server) ConnectGitHub(w http.ResponseWriter, r *http.Request) {
	if !loopbackHost(r.Host) {
		http.Error(w, "Connect GitHub from Yōkify on 127.0.0.1 or localhost.", http.StatusBadRequest)
		return
	}
	g, err := s.db.GetGitHub(r.Context())
	switch {
	case err == nil && g.InstallationID == 0:
		// The install may have happened without Yōkify hearing of it: its state expired, or it restarted.
		found, lookupErr := s.gh.Installations(r.Context(), appOf(g))
		if lookupErr != nil {
			log.Printf("connect GitHub: %v", lookupErr)
		} else if len(found) > 0 {
			if err := s.db.SetGitHubInstallation(r.Context(), found[0]); err != nil {
				backToSettings(w, r, err.Error())
				return
			}
			backToSettings(w, r, "")
			return
		}
		http.Redirect(w, r, s.gh.InstallURL(g.Slug, s.newState()), http.StatusSeeOther)
		return
	case err == nil:
		backToSettings(w, r, "")
		return
	case !errors.Is(err, store.ErrNotFound):
		backToSettings(w, r, err.Error())
		return
	}
	manifest, err := github.Manifest("yokify-"+randomHex(3), "http://"+r.Host)
	if err != nil {
		backToSettings(w, r, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = connectPage.Execute(w, struct{ Action, Manifest string }{s.gh.NewAppURL(s.newState()), string(manifest)})
}

// loopbackHost reports whether a Host header names this machine itself. GitHub
// is told to send the browser back to that address, so it must not be one a
// request chose freely.
func loopbackHost(host string) bool {
	name, _, err := net.SplitHostPort(host)
	if err != nil {
		name = strings.Trim(host, "[]")
	}
	return name == "127.0.0.1" || name == "localhost" || name == "::1"
}

// GitHubCreated github-created
// @Summary github-created
// @Description Where GitHub sends the browser once the app is made: saves it and goes on to install it.
// @Tags GitHub
// @Param code query string true "the code to exchange for the app"
// @Param state query string true "the state the flow started with"
// @Router /api/github/manifest [GET]
func (s *Server) GitHubCreated(w http.ResponseWriter, r *http.Request) {
	if !s.takeState(r.URL.Query().Get("state")) {
		backToSettings(w, r, "This GitHub connection was not started here, or took too long. Try again.")
		return
	}
	if _, err := s.db.GetGitHub(r.Context()); err == nil {
		backToSettings(w, r, "Yōkify is already connected to a GitHub App. Disconnect it first to connect another.")
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		backToSettings(w, r, err.Error())
		return
	}
	app, err := s.gh.ConvertManifest(r.Context(), r.URL.Query().Get("code"))
	if err != nil {
		backToSettings(w, r, err.Error())
		return
	}
	err = s.db.SaveGitHub(r.Context(), store.GitHub{AppID: app.ID, Slug: app.Slug, PrivateKey: app.PEM,
		WebhookSecret: app.WebhookSecret, Account: app.Owner})
	if err != nil {
		backToSettings(w, r, err.Error())
		return
	}
	http.Redirect(w, r, s.gh.InstallURL(app.Slug, s.newState()), http.StatusSeeOther)
}

// GitHubInstalled github-installed
// @Summary github-installed
// @Description Where GitHub sends the browser once the app is installed, or its repositories changed: saves
// @Description the installation and goes back to Settings.
// @Tags GitHub
// @Param installation_id query int true "the installation"
// @Param setup_action query string false "install or update"
// @Param state query string false "the state the install started with"
// @Router /api/github/installed [GET]
func (s *Server) GitHubInstalled(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("setup_action") == "update" {
		backToSettings(w, r, "") // the repositories changed on GitHub; nothing to save
		return
	}
	if !s.takeState(q.Get("state")) {
		backToSettings(w, r, "This GitHub installation was not started here, or took too long. Try again.")
		return
	}
	id, err := strconv.ParseInt(q.Get("installation_id"), 10, 64)
	if err != nil || id <= 0 {
		backToSettings(w, r, "GitHub sent no installation.")
		return
	}
	g, err := s.db.GetGitHub(r.Context())
	if err != nil {
		backToSettings(w, r, err.Error())
		return
	}
	// A token only comes for an installation of this app.
	if _, err := s.gh.Token(r.Context(), appOf(g), id); err != nil {
		backToSettings(w, r, err.Error())
		return
	}
	if err := s.db.SetGitHubInstallation(r.Context(), id); err != nil {
		backToSettings(w, r, err.Error())
		return
	}
	backToSettings(w, r, "")
}

// DisconnectGitHub disconnect-github
// @Summary disconnect-github
// @Description Uninstalls the app and forgets it. Only its owner can delete the app itself, on GitHub: the
// @Description answer links there.
// @Tags GitHub
// @Router /api/github [DELETE]
func (s *Server) DisconnectGitHub(w http.ResponseWriter, r *http.Request) {
	g, err := s.db.GetGitHub(r.Context())
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, githubResponse{}, nil)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if g.InstallationID != 0 {
		err := s.gh.Uninstall(r.Context(), appOf(g), g.InstallationID)
		var ghErr *github.Error
		switch {
		case errors.As(err, &ghErr) && ghErr.Status == http.StatusUnauthorized:
			// GitHub no longer accepts the app's key, so the app was deleted there: nothing is left to uninstall.
			log.Printf("disconnect GitHub: %v; forgetting the app anyway", err)
		case err != nil:
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
	}
	if err := s.db.DeleteGitHub(r.Context()); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, githubResponse{AppURL: s.gh.AppSettingsURL(g.Slug)}, nil)
}

// newState issues a value the connect flow carries through GitHub, so only a
// flow started here can finish.
func (s *Server) newState() string {
	s.forgetOldStates()
	state := randomHex(16)
	s.states.Store(state, time.Now())
	return state
}

// takeState reports whether state was issued here in the last ten minutes.
// Each state works once.
func (s *Server) takeState(state string) bool {
	issued, ok := s.states.LoadAndDelete(state)
	return ok && time.Since(issued.(time.Time)) <= stateLife
}

// forgetOldStates drops the states that were never used and can no longer be.
func (s *Server) forgetOldStates() {
	s.states.Range(func(k, v any) bool {
		if time.Since(v.(time.Time)) > stateLife {
			s.states.Delete(k)
		}
		return true
	})
}

// backToSettings ends the browser flow on Settings, saying what went wrong if
// anything did.
func backToSettings(w http.ResponseWriter, r *http.Request, problem string) {
	to := "/settings?github=connected#git"
	if problem != "" {
		log.Printf("connect GitHub: %s", problem)
		to = "/settings?github-error=" + url.QueryEscape(problem) + "#git"
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// appOf is the saved app in the form the GitHub client takes.
func appOf(g store.GitHub) github.App {
	return github.App{ID: g.AppID, Slug: g.Slug, PEM: g.PrivateKey, WebhookSecret: g.WebhookSecret, Owner: g.Account}
}

// randomHex is n random bytes as hex.
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails, per crypto/rand
	return hex.EncodeToString(b)
}
