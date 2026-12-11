package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"Yokify/publish"
	"Yokify/publish/cloudflare"
	"Yokify/store"
)

type hostnamesRequest struct {
	Hostnames []string `json:"hostnames"`
}

type hostnamesResponse struct {
	Hostnames   []string           `json:"hostnames"`
	PublicHosts []publish.HostLink `json:"publicHosts,omitempty"`
}

// PutFunctionHostnames put-function-hostnames
// @Summary put-function-hostnames
// @Description Sets the addresses of its own a function has besides its default link, such as shop.com. Cloudflare
// @Description Tunnel serves them, on any domain its token can see. No two functions share an address, and none
// @Description can be the dashboard's link or another function's.
// @Tags Public links
// @Param name path string true "function name"
// @Param hostnames body hostnamesRequest true "hostnames"
// @Router /api/functions/{name}/hostnames [PUT]
func (s *Server) PutFunctionHostnames(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	req, err := readJSON[hostnamesRequest](w, r)
	if err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	all, err := s.db.ListFunctions(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	hosts, err := checkHostnames(name, req.Hostnames, all, s.cloudflareZone(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	err = s.db.SetFunctionHostnames(r.Context(), name, hosts)
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "Yōkify has no record of deploying this function", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.syncPublic(r.Context())
	public := slices.ContainsFunc(all, func(f store.Function) bool { return f.Name == name && f.Public })
	writeJSON(w, hostnamesResponse{Hostnames: hosts, PublicHosts: s.publicLink(name, public).Hosts}, nil)
}

// cloudflareZone is the domain saved for Cloudflare Tunnel, or "" when there
// is none.
func (s *Server) cloudflareZone(ctx context.Context) string {
	cfg, err := s.publishConfig(ctx)
	if err != nil {
		return ""
	}
	c, _ := providerSettings[cloudflare.Settings](cfg.Settings, "cloudflare")
	return c.Zone
}

// checkHostnames returns hosts cleaned and without repeats, or says why one
// can't be an address of name's: another function has it, or it is the
// dashboard's or another function's link under zone, which is "" when there
// is no Cloudflare domain.
func checkHostnames(name string, hosts []string, all []store.Function, zone string) ([]string, error) {
	owner := map[string]string{} // another function's addresses → that function
	names := map[string]bool{}
	for _, f := range all {
		names[f.Name] = true
		if f.Name != name {
			for _, h := range f.Hostnames {
				owner[h] = f.Name
			}
		}
	}
	out := make([]string, 0, len(hosts))
	for _, raw := range hosts {
		h, err := publish.CleanHost(raw)
		if err != nil {
			return nil, err
		}
		if f, ok := owner[h]; ok {
			return nil, fmt.Errorf("%s is already an address of %s", h, f)
		}
		if err := defaultLinkConflict(h, name, names, zone); err != nil {
			return nil, err
		}
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out, nil
}

// defaultLinkConflict says why h can't be name's own address because it is
// the dashboard's link or another function's under zone, or returns nil.
func defaultLinkConflict(h, name string, names map[string]bool, zone string) error {
	if zone == "" {
		return nil
	}
	sub, ok := publish.NameIn(h, zone)
	switch {
	case !ok || sub == name:
		return nil
	case sub == publish.Dashboard:
		return fmt.Errorf("%s is the dashboard's link", h)
	case names[sub]:
		return fmt.Errorf("%s is %s's link", h, sub)
	}
	return nil
}
