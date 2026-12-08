package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"Yokify/publish"
	"Yokify/publish/domain"
	"Yokify/publish/tailscale"
	"Yokify/store"
)

// providerFor makes each provider from its settings in cfg, keeping
// certificates and state under dir.
func providerFor(dir string) publish.Factory {
	return func(cfg publish.Config) (publish.Provider, error) {
		switch cfg.Provider {
		case publish.StateOff:
			return nil, nil
		case "domain":
			s, err := providerSettings[domain.Settings](cfg.Settings, "domain")
			if err != nil {
				return nil, err
			}
			return domain.New(s, dir)
		case "tailscale":
			s, err := providerSettings[tailscale.Settings](cfg.Settings, "tailscale")
			if err != nil {
				return nil, err
			}
			return tailscale.New(s, dir, tailscale.TSNet)
		}
		return nil, fmt.Errorf("unknown provider %q", cfg.Provider)
	}
}

// providerSettings reads one provider's settings out of every provider's.
func providerSettings[T any](raw json.RawMessage, key string) (T, error) {
	var v T
	all := map[string]json.RawMessage{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &all); err != nil {
			return v, fmt.Errorf("read public link settings: %w", err)
		}
	}
	if s, ok := all[key]; ok {
		if err := json.Unmarshal(s, &v); err != nil {
			return v, fmt.Errorf("read %s settings: %w", key, err)
		}
	}
	return v, nil
}

// withProviderSettings replaces one provider's settings among every provider's.
func withProviderSettings(raw json.RawMessage, key string, v any) (json.RawMessage, error) {
	all := map[string]json.RawMessage{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &all); err != nil {
			return nil, fmt.Errorf("read public link settings: %w", err)
		}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	all[key] = b
	return json.Marshal(all)
}

// StartPublishing starts the saved public-link provider in the background.
// dir is where providers keep certificates and state.
func (s *Server) StartPublishing(ctx context.Context, dir string) {
	s.startPublishingWith(ctx, providerFor(dir))
}

func (s *Server) startPublishingWith(ctx context.Context, factory publish.Factory) {
	fwd, ok := s.router.(publish.Forwarder)
	if !ok {
		log.Print("public links: this router can't serve them")
		return
	}
	s.links = publish.NewManager(publish.NewGateway(fwd, s.Handler()), factory)
	cfg, err := s.publishConfig(ctx)
	if err != nil {
		log.Printf("public links: %v", err)
		return
	}
	names, err := s.db.PublicFunctions(ctx)
	if err == nil {
		err = s.links.Apply(ctx, cfg, names)
	}
	if err != nil {
		log.Printf("public links: %v", err)
	}
}

// StopPublishing takes the public links down.
func (s *Server) StopPublishing(ctx context.Context) {
	if s.links == nil {
		return
	}
	if err := s.links.Close(ctx); err != nil {
		log.Printf("public links: %v", err)
	}
}

func (s *Server) publishConfig(ctx context.Context) (publish.Config, error) {
	p, err := s.db.GetPublish(ctx)
	return publish.Config{Provider: p.Provider, Dashboard: p.DashboardPublic, Settings: json.RawMessage(p.Settings)}, err
}

// syncPublic brings the public links in line with the functions marked public.
func (s *Server) syncPublic(ctx context.Context) {
	if s.links == nil {
		return
	}
	names, err := s.db.PublicFunctions(ctx)
	if err != nil {
		log.Printf("public links: %v", err)
		return
	}
	s.links.Sync(ctx, names)
}

// publicLink is a public function's link, or why it has none, or that it is
// on its way.
func (s *Server) publicLink(name string, public bool) publish.Link {
	if !public {
		return publish.Link{}
	}
	if s.links == nil {
		return publish.Link{Error: "Public links aren't available."}
	}
	if l, ok := s.links.Link(name); ok {
		return l
	}
	switch st := s.links.Status(); st.State {
	case publish.StateOff:
		return publish.Link{Error: "Public links are off. Choose how they're served in Settings."}
	case publish.StateFailed:
		return publish.Link{Error: "Public links failed to start: " + st.Error}
	}
	return publish.Link{Pending: true} // starting, or not synced yet
}

type publishResponse struct {
	Provider         string             `json:"provider"`
	DashboardPublic  bool               `json:"dashboardPublic"`
	Domain           *domain.Settings   `json:"domain,omitempty"`
	Tailscale        *tailscaleResponse `json:"tailscale,omitempty"`
	Status           publish.Status     `json:"status"`
	DashboardURL     string             `json:"dashboardUrl,omitempty"`
	DashboardError   string             `json:"dashboardError,omitempty"`
	DashboardPending bool               `json:"dashboardPending,omitempty"`
}

// tailscaleResponse says whether an auth key is saved, never the key.
type tailscaleResponse struct {
	HasAuthKey bool `json:"hasAuthKey"`
}

type publishRequest struct {
	Provider        string            `json:"provider"`
	DashboardPublic bool              `json:"dashboardPublic"`
	Domain          *domain.Settings  `json:"domain"`
	Tailscale       *tailscaleRequest `json:"tailscale"`
}

// tailscaleRequest brings a new auth key; an empty one keeps the saved key.
type tailscaleRequest struct {
	AuthKey string `json:"authKey"`
}

// GetPublish get-publish
// @Summary get-publish
// @Description How public links are served: the provider, its settings, how it is doing, and the dashboard's link.
// @Tags Public links
// @Router /api/publish [GET]
func (s *Server) GetPublish(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.publishConfig(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	res := publishResponse{Provider: cfg.Provider, DashboardPublic: cfg.Dashboard,
		Status: publish.Status{State: publish.StateOff}}
	if d, err := providerSettings[domain.Settings](cfg.Settings, "domain"); err == nil && d.Domain != "" {
		res.Domain = &d
	}
	if t, err := providerSettings[tailscale.Settings](cfg.Settings, "tailscale"); err == nil && t.AuthKey != "" {
		res.Tailscale = &tailscaleResponse{HasAuthKey: true}
	}
	if s.links != nil {
		res.Status = s.links.Status() // says why the dashboard has no link yet
		if cfg.Dashboard && res.Status.State == publish.StateRunning {
			l := s.publicLink(publish.Dashboard, true)
			res.DashboardURL, res.DashboardError, res.DashboardPending = l.URL, l.Error, l.Pending
		}
	}
	writeJSON(w, res, nil)
}

// PutPublish put-publish
// @Summary put-publish
// @Description Saves how public links are served, then switches to it: the provider in use stops, and the new one
// @Description starts in the background. Bad settings are refused, and then nothing changes.
// @Tags Public links
// @Param settings body publishRequest true "provider, dashboardPublic, and its settings; an empty tailscale.authKey keeps the saved one"
// @Router /api/publish [PUT]
func (s *Server) PutPublish(w http.ResponseWriter, r *http.Request) {
	req, err := readJSON[publishRequest](w, r)
	if err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	if s.links == nil {
		http.Error(w, "Public links aren't available.", http.StatusServiceUnavailable)
		return
	}
	previous, err := s.db.GetPublish(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	cfg, status, err := s.publishRequestConfig(r.Context(), req)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	names, err := s.db.PublicFunctions(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// Saved first, so the provider running is never one the database doesn't know of.
	saved := store.Publish{Provider: cfg.Provider, DashboardPublic: cfg.Dashboard, Settings: string(cfg.Settings)}
	if err := s.db.SavePublish(r.Context(), saved); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := s.links.Apply(r.Context(), cfg, names); err != nil {
		if err := s.db.SavePublish(r.Context(), previous); err != nil {
			log.Printf("public links: put back the saved settings: %v", err)
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.GetPublish(w, r)
}

// publishRequestConfig is the saved config with req applied, and the status
// to answer with when req won't do.
func (s *Server) publishRequestConfig(ctx context.Context, req publishRequest) (publish.Config, int, error) {
	switch req.Provider {
	case publish.StateOff, "domain", "tailscale":
	default:
		return publish.Config{}, http.StatusBadRequest, errors.New("choose off, domain or tailscale")
	}
	cfg, err := s.publishConfig(ctx)
	if err != nil {
		return cfg, http.StatusInternalServerError, err
	}
	cfg.Provider, cfg.Dashboard = req.Provider, req.DashboardPublic
	if req.Domain != nil {
		d, err := req.Domain.Normalize()
		if err != nil {
			return cfg, http.StatusBadRequest, err
		}
		if cfg.Settings, err = withProviderSettings(cfg.Settings, "domain", d); err != nil {
			return cfg, http.StatusInternalServerError, err
		}
	}
	if key := tailscaleKey(req); key != "" {
		t := tailscale.Settings{AuthKey: key}
		if cfg.Settings, err = withProviderSettings(cfg.Settings, "tailscale", t); err != nil {
			return cfg, http.StatusInternalServerError, err
		}
	}
	return cfg, 0, nil
}

// tailscaleKey is the auth key req brings, or "" to keep the saved one.
func tailscaleKey(req publishRequest) string {
	if req.Tailscale == nil {
		return ""
	}
	return strings.TrimSpace(req.Tailscale.AuthKey)
}

type publicRequest struct {
	Public bool `json:"public"`
}

type publicResponse struct {
	Public        bool   `json:"public"`
	PublicURL     string `json:"publicUrl,omitempty"`
	PublicError   string `json:"publicError,omitempty"`
	PublicPending bool   `json:"publicPending,omitempty"`
}

// PutFunctionPublic put-function-public
// @Summary put-function-public
// @Description Gives a function a public link at <name>.<base>, or takes it away. The name must be lowercase letters,
// @Description digits and hyphens, at most 63 characters, and not yokify, which is kept for the dashboard.
// @Tags Public links
// @Param name path string true "function name"
// @Param public body publicRequest true "public"
// @Router /api/functions/{name}/public [PUT]
func (s *Server) PutFunctionPublic(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	req, err := readJSON[publicRequest](w, r)
	if err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	if req.Public {
		if err := publish.ValidName(name); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	err = s.db.SetFunctionPublic(r.Context(), name, req.Public)
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "Yōkify has no record of deploying this function", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.syncPublic(r.Context())
	l := s.publicLink(name, req.Public)
	writeJSON(w, publicResponse{Public: req.Public, PublicURL: l.URL, PublicError: l.Error, PublicPending: l.Pending}, nil)
}
