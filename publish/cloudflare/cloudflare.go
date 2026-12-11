package cloudflare

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"slices"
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
	port    int               // the gateway's port, which the ingress points at
	routed  []string          // the own hosts the ingress has rules for, sorted
	owners  map[string]string // each own host → the name it belongs to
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
	if err := p.api.SetIngress(ctx, s.AccountID, t.ID, p.ingress(port, nil)); err != nil {
		return t, err
	}
	p.mu.Lock()
	p.tunnel, p.port, p.routed = t, port, nil
	p.mu.Unlock()
	return t, nil
}

// ingress is the tunnel's routing: each own host, then every name under the
// zone, to the gateway on port; anything else gets a 404.
func (p *Provider) ingress(port int, hosts []string) []Ingress {
	host := "host.containers.internal" // the host, as Podman's VM sees it
	if p.hostNet {
		host = "127.0.0.1"
	}
	service := fmt.Sprintf("http://%s:%d", host, port)
	rules := make([]Ingress, 0, len(hosts)+2)
	for _, h := range hosts {
		rules = append(rules, Ingress{Hostname: h, Service: service})
	}
	return append(rules, Ingress{Hostname: "*." + p.settings.Zone, Service: service}, Ingress{Service: "http_status:404"})
}

// routeHosts gives each own host a rule in the tunnel's ingress, when the
// hosts changed.
func (p *Provider) routeHosts(ctx context.Context, t Tunnel, hosts []string) error {
	p.mu.Lock()
	same, port := slices.Equal(p.routed, hosts), p.port
	p.mu.Unlock()
	if same {
		return nil
	}
	if err := p.api.SetIngress(ctx, p.settings.AccountID, t.ID, p.ingress(port, hosts)); err != nil {
		return err
	}
	p.mu.Lock()
	p.routed = slices.Clone(hosts)
	p.mu.Unlock()
	return nil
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
		name, ok := p.nameFor(r.Host)
		if !ok {
			http.NotFound(w, r)
			return
		}
		gw.Serve(w, r, name, publish.Visit{Client: visitor(r), HTTPS: true})
	})
}

// nameFor is the name a request's host asks for: the name an own host
// belongs to, or else the name under the zone.
func (p *Provider) nameFor(host string) (string, bool) {
	h := host
	if hostOnly, _, err := net.SplitHostPort(h); err == nil {
		h = hostOnly
	}
	h = strings.TrimSuffix(strings.ToLower(h), ".")
	p.mu.Lock()
	name, ok := p.owners[h]
	p.mu.Unlock()
	if ok {
		return name, true
	}
	return publish.NameIn(host, p.settings.Zone)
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
// record has it. Each own host gets a record on its zone and a route in the
// tunnel. Records Yōkify made that no longer serve anything are deleted, on
// every zone the token sees; others' records are never touched.
func (p *Provider) Sync(ctx context.Context, sites []publish.Site) map[string]publish.Link {
	p.mu.Lock()
	t, stopped := p.tunnel, p.stopped
	p.mu.Unlock()
	if stopped || t.ID == "" {
		return map[string]publish.Link{}
	}
	owners := ownHosts(sites)
	p.mu.Lock()
	p.owners = owners
	p.mu.Unlock()
	links := p.nameLinks(ctx, publish.Names(sites))
	hosts := slices.Sorted(maps.Keys(owners))
	keep := map[string]bool{"*." + p.settings.Zone: true}
	zones, err := p.api.Zones(ctx)
	if err == nil {
		err = p.routeHosts(ctx, t, hosts)
	}
	hostLinks := make(map[string]publish.HostLink, len(hosts))
	for _, h := range hosts {
		keep[h] = true
		if err != nil {
			hostLinks[h] = publish.HostLink{Host: h, Error: err.Error()}
			continue
		}
		hostLinks[h] = p.ensureHost(ctx, h, zones, t)
	}
	if err == nil {
		err = p.cleanUp(ctx, zones, keep)
	}
	if err != nil {
		log.Printf("public links: %v", err)
	}
	withHosts(links, sites, owners, hostLinks)
	return links
}

// ownHosts maps each site's own hosts to the site's name. The first site to
// name a host keeps it.
func ownHosts(sites []publish.Site) map[string]string {
	owners := map[string]string{}
	for _, s := range sites {
		for _, h := range s.Hosts {
			if _, taken := owners[h]; !taken {
				owners[h] = s.Name
			}
		}
	}
	return owners
}

// withHosts adds each site's own hosts' links to its link, in the site's
// order.
func withHosts(links map[string]publish.Link, sites []publish.Site, owners map[string]string,
	hostLinks map[string]publish.HostLink,
) {
	for _, s := range sites {
		l := links[s.Name]
		for _, h := range s.Hosts {
			if owners[h] == s.Name {
				l.Hosts = append(l.Hosts, hostLinks[h])
			}
		}
		links[s.Name] = l
	}
}

// zoneFor is the longest of zones that is host, or that host ends with
// after a dot.
func zoneFor(host string, zones []Zone) (Zone, bool) {
	var best Zone
	for _, z := range zones {
		if (host == z.Name || strings.HasSuffix(host, "."+z.Name)) && len(z.Name) > len(best.Name) {
			best = z
		}
	}
	return best, best.ID != ""
}

// ensureHost gives host a record that points at t, unless the token can't
// reach its zone, a certificate can't cover it, or someone else's record has
// it, and returns its link.
func (p *Provider) ensureHost(ctx context.Context, host string, zones []Zone, t Tunnel) publish.HostLink {
	fail := func(msg string) publish.HostLink { return publish.HostLink{Host: host, Error: msg} }
	z, ok := zoneFor(host, zones)
	if !ok {
		return fail("The token can't see " + host + ". Give it Zone · Zone · Read and Zone · DNS · Edit for " +
			"that domain, or All zones.")
	}
	if below := strings.TrimSuffix(strings.TrimSuffix(host, z.Name), "."); strings.Contains(below, ".") {
		return fail("Cloudflare's free certificate covers only one level below " + z.Name + ", so " + host +
			" would get certificate errors.")
	}
	rs, err := p.api.RecordsNamed(ctx, z.ID, host)
	if err != nil {
		return fail(err.Error())
	}
	ours, theirs := byMark(rs)
	if len(theirs) > 0 {
		return fail(host + " already has a DNS record.")
	}
	if !pointsAt(ours, t) {
		p.deleteAll(ctx, z.ID, ours) // they point at a tunnel that's gone
		if err := p.api.CreateRecord(ctx, z.ID, cname(host, t)); err != nil {
			return fail(err.Error())
		}
	}
	return publish.HostLink{Host: host, URL: "https://" + host}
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
