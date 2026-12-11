package cloudflare

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"strings"
	"sync"
	"time"

	"go.podman.io/podman/v6/pkg/domain/entities/types"

	"Yokify/podman"
	"Yokify/publish"
)

const (
	// Image is the cloudflared Yōkify runs, pinned so it never changes unasked.
	Image = "docker.io/cloudflare/cloudflared:2026.11.0"
	// Container is the name of the container that runs it.
	Container = "yokify-cloudflared"
	// Comment marks the DNS records Yōkify made: the only ones it changes.
	Comment = "Managed by Yōkify"
)

// Settings are the Cloudflare provider's settings.
type Settings struct {
	Token     string `json:"token,omitempty"` // never sent to the browser
	AccountID string `json:"accountId,omitempty"`
	ZoneID    string `json:"zoneId,omitempty"`
	Zone      string `json:"zone,omitempty"` // such as example.com; links are <name>.<zone>
}

// Runtime is the part of Podman the provider uses.
type Runtime interface {
	PullImage(ctx context.Context, image string) ([]string, error)
	CreateContainerFromImage(ctx context.Context, image string,
		options podman.CreateContainerOptions) (types.ContainerCreateResponse, error)
	RemoveContainer(ctx context.Context, container string, force bool) error
}

// Provider runs one tunnel, and the DNS records that send visitors to it.
type Provider struct {
	settings Settings
	api      *API
	rt       Runtime
	hostNet  bool          // cloudflared shares the host's network (Linux), rather than reaching it through Podman's VM
	every    time.Duration // how often Start asks whether cloudflared has connected

	mu      sync.Mutex
	srv     *http.Server
	tunnel  Tunnel
	stopped bool
}

var (
	_ publish.Provider = (*Provider)(nil)
	_ publish.Retirer  = (*Provider)(nil)
)

// New returns the provider for s, which runs cloudflared on rt and calls
// Cloudflare's API at apiBase.
func New(s Settings, rt Runtime, apiBase string) (*Provider, error) {
	s.Token = strings.TrimSpace(s.Token)
	switch {
	case s.Token == "":
		return nil, errors.New("enter a Cloudflare API token")
	case s.AccountID == "" || s.ZoneID == "" || s.Zone == "":
		return nil, errors.New("choose a domain")
	}
	return &Provider{settings: s, api: NewAPI(apiBase, s.Token), rt: rt,
		hostNet: runtime.GOOS == "linux", every: 2 * time.Second}, nil
}

// tunnelName is the tunnel Yōkify uses for a domain, found again by name.
func tunnelName(zone string) string {
	return "yokify-" + strings.ReplaceAll(zone, ".", "-")
}

// Start implements publish.Provider: it serves the gateway on a port of this
// machine, points the tunnel at it, and runs cloudflared until it has
// connected to Cloudflare.
func (p *Provider) Start(ctx context.Context, gw *publish.Gateway) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: p.handler(gw), ReadHeaderTimeout: 10 * time.Second}
	if !p.serving(srv) {
		_ = ln.Close()
		return errors.New("stopped before it started")
	}
	go serve(srv, ln)
	t, err := p.prepareTunnel(ctx, ln.Addr().(*net.TCPAddr).Port)
	if err != nil {
		return err
	}
	if err := p.ensureWildcard(ctx, t); err != nil {
		return err
	}
	if err := p.runConnector(ctx, t); err != nil {
		return err
	}
	return p.waitHealthy(ctx, t)
}

// serving records srv as the provider's server, unless it was stopped.
func (p *Provider) serving(srv *http.Server) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return false
	}
	p.srv = srv
	return true
}

func serve(s *http.Server, ln net.Listener) {
	if err := s.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		log.Printf("public links: %v", err)
	}
}

// prepareTunnel finds or makes Yōkify's tunnel and points it at port.
func (p *Provider) prepareTunnel(ctx context.Context, port int) (Tunnel, error) {
	s := p.settings
	t, ok, err := p.api.FindTunnel(ctx, s.AccountID, tunnelName(s.Zone))
	if err == nil && !ok {
		t, err = p.api.CreateTunnel(ctx, s.AccountID, tunnelName(s.Zone))
	}
	if err != nil {
		return t, err
	}
	host := "host.containers.internal" // the host, as Podman's VM sees it
	if p.hostNet {
		host = "127.0.0.1"
	}
	rules := []Ingress{
		{Hostname: "*." + s.Zone, Service: fmt.Sprintf("http://%s:%d", host, port)},
		{Service: "http_status:404"},
	}
	if err := p.api.SetIngress(ctx, s.AccountID, t.ID, rules); err != nil {
		return t, err
	}
	p.mu.Lock()
	p.tunnel = t
	p.mu.Unlock()
	return t, nil
}

// runConnector replaces the cloudflared container with one that runs t.
func (p *Provider) runConnector(ctx context.Context, t Tunnel) error {
	token, err := p.api.TunnelToken(ctx, p.settings.AccountID, t.ID)
	if err != nil {
		return err
	}
	p.removeContainer(ctx)
	if _, err := p.rt.PullImage(ctx, Image); err != nil {
		return fmt.Errorf("get cloudflared: %w", err)
	}
	_, err = p.rt.CreateContainerFromImage(ctx, Image, podman.CreateContainerOptions{
		Name:        Container,
		Env:         map[string]string{"TUNNEL_TOKEN": token},
		Command:     []string{"tunnel", "--no-autoupdate", "run"},
		HostNetwork: p.hostNet,
		Restart:     "always",
		Start:       true,
	})
	if err != nil {
		return fmt.Errorf("run cloudflared: %w", err)
	}
	return nil
}

// removeContainer removes the cloudflared container, if there is one.
func (p *Provider) removeContainer(ctx context.Context) {
	err := p.rt.RemoveContainer(ctx, Container, true)
	if err != nil && !strings.Contains(err.Error(), "no such container") {
		log.Printf("public links: %v", err)
	}
}

// waitHealthy waits until cloudflared has connected t to Cloudflare.
func (p *Provider) waitHealthy(ctx context.Context, t Tunnel) error {
	for {
		now, err := p.api.GetTunnel(ctx, p.settings.AccountID, t.ID)
		if err == nil && now.Status == "healthy" {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("cloudflared didn't connect to Cloudflare; see podman logs %s", Container)
		case <-time.After(p.every):
		}
	}
}

// handler sends visitors to the gateway by the name they ask for.
func (p *Provider) handler(gw *publish.Gateway) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, ok := publish.NameIn(r.Host, p.settings.Zone)
		if !ok {
			http.NotFound(w, r)
			return
		}
		gw.Serve(w, r, name, publish.Visit{Client: visitor(r), HTTPS: true})
	})
}

// visitor is the address Cloudflare says the visitor has. The header can be
// trusted: this listener is on 127.0.0.1, which only cloudflared and this
// machine reach.
func visitor(r *http.Request) string {
	if ip, err := netip.ParseAddr(r.Header.Get("CF-Connecting-IP")); err == nil {
		return netip.AddrPortFrom(ip, 0).String()
	}
	return r.RemoteAddr
}

// target is where Yōkify's records point: the tunnel.
func target(t Tunnel) string {
	return t.ID + ".cfargotunnel.com"
}

// cname is Yōkify's record that sends name to the tunnel.
func cname(name string, t Tunnel) Record {
	return Record{Type: "CNAME", Name: name, Content: target(t), Proxied: true, TTL: 1, Comment: Comment}
}

// byMark sorts records into the ones Yōkify made and everyone else's.
func byMark(rs []Record) (ours, theirs []Record) {
	for _, r := range rs {
		if r.Comment == Comment && r.Type == "CNAME" {
			ours = append(ours, r)
		} else {
			theirs = append(theirs, r)
		}
	}
	return ours, theirs
}

// pointsAt reports whether one of rs already sends its name to t.
func pointsAt(rs []Record, t Tunnel) bool {
	for _, r := range rs {
		if r.Content == target(t) && r.Proxied {
			return true
		}
	}
	return false
}

// ensureWildcard gives every name under the zone a record that points at t.
// A function's link then works the moment it goes public: there is no record
// to wait for, so no lookup can be cached as "no such name" first.
func (p *Provider) ensureWildcard(ctx context.Context, t Tunnel) error {
	s := p.settings
	name := "*." + s.Zone
	rs, err := p.api.RecordsNamed(ctx, s.ZoneID, name)
	if err != nil {
		return err
	}
	ours, theirs := byMark(rs)
	if len(theirs) > 0 {
		return fmt.Errorf("%s already has a * record; remove it or pick another domain", s.Zone)
	}
	if pointsAt(ours, t) {
		return nil
	}
	p.deleteAll(ctx, s.ZoneID, ours) // they point at a tunnel that's gone
	return p.api.CreateRecord(ctx, s.ZoneID, cname(name, t))
}

// Sync implements publish.Provider: the wildcard record already sends every
// name to the tunnel, so each name gets its link, unless someone else's
// record has it. Records Yōkify made that no longer serve anything are
// deleted, on every zone the token sees; others' records are never touched.
func (p *Provider) Sync(ctx context.Context, sites []publish.Site) map[string]publish.Link {
	p.mu.Lock()
	t, stopped := p.tunnel, p.stopped
	p.mu.Unlock()
	if stopped || t.ID == "" {
		return map[string]publish.Link{}
	}
	links := p.nameLinks(ctx, publish.Names(sites))
	zones, err := p.api.Zones(ctx)
	if err == nil {
		err = p.cleanUp(ctx, zones, map[string]bool{"*." + p.settings.Zone: true})
	}
	if err != nil {
		log.Printf("public links: clean up: %v", err)
	}
	return links
}

// nameLinks is each name's link under the zone, or why it has none.
func (p *Provider) nameLinks(ctx context.Context, names []string) map[string]publish.Link {
	links := make(map[string]publish.Link, len(names))
	taken, err := p.takenNames(ctx)
	for _, n := range names {
		host := n + "." + p.settings.Zone
		switch {
		case err != nil:
			links[n] = publish.Link{Error: err.Error()}
		case taken[n]:
			links[n] = publish.Link{Error: host + " already has a DNS record."}
		default:
			links[n] = publish.Link{URL: "https://" + host}
		}
	}
	return links
}

// takenNames is the names directly under the zone that have someone else's
// record, which wins over the wildcard.
func (p *Provider) takenNames(ctx context.Context) (map[string]bool, error) {
	rs, err := p.api.Records(ctx, p.settings.ZoneID)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, r := range rs {
		if name, ok := publish.NameIn(r.Name, p.settings.Zone); ok && r.Comment != Comment {
			taken[name] = true
		}
	}
	return taken, nil
}

// cleanUp deletes Yōkify's records on every one of zones, except those for
// the names in keep.
func (p *Provider) cleanUp(ctx context.Context, zones []Zone, keep map[string]bool) error {
	for _, z := range zones {
		rs, err := p.api.RecordsMarked(ctx, z.ID, Comment)
		if err != nil {
			return err
		}
		for _, r := range rs {
			if !keep[r.Name] {
				p.deleteAll(ctx, z.ID, []Record{r})
			}
		}
	}
	return nil
}

func (p *Provider) deleteAll(ctx context.Context, zone string, rs []Record) {
	for _, r := range rs {
		if err := p.api.DeleteRecord(ctx, zone, r.ID); err != nil {
			log.Printf("public links: %v", err)
		}
	}
}

// Stop implements publish.Provider: cloudflared stops and the gateway's port
// closes. The tunnel and the DNS records stay, so the links come back quickly
// next time. Safe to call twice.
func (p *Provider) Stop(ctx context.Context) error {
	p.mu.Lock()
	p.stopped = true
	srv := p.srv
	p.mu.Unlock()
	p.removeContainer(ctx)
	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

// Retire implements publish.Retirer: when Yōkify switches to another
// provider, Yōkify's DNS records on every zone and its tunnel are deleted.
func (p *Provider) Retire(ctx context.Context) error {
	s := p.settings
	zones, err := p.api.Zones(ctx)
	if err != nil {
		return err
	}
	if err := p.cleanUp(ctx, zones, nil); err != nil {
		return err
	}
	t, ok, err := p.api.FindTunnel(ctx, s.AccountID, tunnelName(s.Zone))
	if err != nil || !ok {
		return err
	}
	return p.api.DeleteTunnel(ctx, s.AccountID, t.ID)
}
