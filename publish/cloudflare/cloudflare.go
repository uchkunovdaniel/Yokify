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

// Provider runs one tunnel, and a DNS record for each public name.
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

// Sync implements publish.Provider: each name gets a proxied CNAME to the
// tunnel, and Yōkify's records for names no longer public are deleted.
// Records Yōkify didn't make are never touched.
func (p *Provider) Sync(ctx context.Context, names []string) map[string]publish.Link {
	links := make(map[string]publish.Link, len(names))
	p.mu.Lock()
	t, stopped := p.tunnel, p.stopped
	p.mu.Unlock()
	if stopped || t.ID == "" {
		return links
	}
	all, err := p.api.Records(ctx, p.settings.ZoneID)
	if err != nil {
		for _, n := range names {
			links[n] = publish.Link{Error: err.Error()}
		}
		return links
	}
	ours, theirs := p.split(all)
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[n] = true
		links[n] = p.ensure(ctx, n, ours[n], theirs[n], t.ID+".cfargotunnel.com")
	}
	for n, rs := range ours {
		if !want[n] {
			p.deleteAll(ctx, rs)
		}
	}
	return links
}

// split sorts the zone's records for names directly under it: the ones
// Yōkify made, and everyone else's.
func (p *Provider) split(all []Record) (ours, theirs map[string][]Record) {
	ours, theirs = map[string][]Record{}, map[string][]Record{}
	for _, r := range all {
		name, ok := publish.NameIn(r.Name, p.settings.Zone)
		switch {
		case !ok:
		case r.Comment == Comment && r.Type == "CNAME":
			ours[name] = append(ours[name], r)
		default:
			theirs[name] = append(theirs[name], r)
		}
	}
	return ours, theirs
}

// ensure gives name a record that points at target, unless someone else's
// record has the name, and returns its link.
func (p *Provider) ensure(ctx context.Context, name string, ours, theirs []Record, target string) publish.Link {
	host := name + "." + p.settings.Zone
	if len(theirs) > 0 {
		return publish.Link{Error: host + " already has a DNS record."}
	}
	for _, r := range ours {
		if r.Content == target && r.Proxied {
			return publish.Link{URL: "https://" + host}
		}
	}
	p.deleteAll(ctx, ours) // they point at a tunnel that's gone
	rec := Record{Type: "CNAME", Name: host, Content: target, Proxied: true, TTL: 1, Comment: Comment}
	if err := p.api.CreateRecord(ctx, p.settings.ZoneID, rec); err != nil {
		return publish.Link{Error: err.Error()}
	}
	return publish.Link{URL: "https://" + host}
}

func (p *Provider) deleteAll(ctx context.Context, rs []Record) {
	for _, r := range rs {
		if err := p.api.DeleteRecord(ctx, p.settings.ZoneID, r.ID); err != nil {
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
// provider, Yōkify's DNS records and its tunnel are deleted.
func (p *Provider) Retire(ctx context.Context) error {
	s := p.settings
	all, err := p.api.Records(ctx, s.ZoneID)
	if err != nil {
		return err
	}
	ours, _ := p.split(all)
	for _, rs := range ours {
		p.deleteAll(ctx, rs)
	}
	t, ok, err := p.api.FindTunnel(ctx, s.AccountID, tunnelName(s.Zone))
	if err != nil || !ok {
		return err
	}
	return p.api.DeleteTunnel(ctx, s.AccountID, t.ID)
}
