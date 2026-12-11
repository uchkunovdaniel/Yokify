package publish

import (
	"context"
	"encoding/json"
	"log"
	"slices"
	"sync"
	"time"
)

// Provider makes the gateway reachable from the internet one way.
type Provider interface {
	// Start gets ready to serve gw. It may take a while, such as to reach an
	// outside service.
	Start(ctx context.Context, gw *Gateway) error
	// Sync makes exactly these sites reachable, and returns each name's link
	// or why it has none. Providers that don't serve a site's own hosts
	// ignore them.
	Sync(ctx context.Context, sites []Site) map[string]Link
	// Stop takes every link down. It is safe to call twice, and while Start
	// is still running.
	Stop(ctx context.Context) error
}

// Reporter is a provider that learns of a name's trouble after Sync, such as
// a certificate that couldn't be had.
type Reporter interface {
	Problem(name string) string
}

// Forgetter is a provider that keeps something for a name even after it goes
// private, such as a device, and lets go of it once the name is gone for good.
type Forgetter interface {
	Forget(name string)
}

// Retirer is a provider that leaves something behind when it stops, such as
// a tunnel and DNS records, so its links come back quickly after a restart.
// Retire removes it, when Yōkify switches to another provider.
type Retirer interface {
	Retire(ctx context.Context) error
}

// Link is a name's public address, or why it has none.
type Link struct {
	URL     string     `json:"url,omitempty"`
	Error   string     `json:"error,omitempty"`
	Pending bool       `json:"pending,omitempty"` // on its way, such as a device still joining
	Hosts   []HostLink `json:"hosts,omitempty"`   // the name's own addresses, when the provider serves them
}

// HostLink is one of a name's own addresses, such as shop.com, and its link
// or why it has none.
type HostLink struct {
	Host  string `json:"host"`
	URL   string `json:"url,omitempty"`
	Error string `json:"error,omitempty"`
}

// Linker is a provider whose links settle after Sync returns, such as one
// whose devices take a while to join. Manager.Link asks it each time.
type Linker interface {
	Link(name string) (Link, bool)
}

// Config is how public links are served.
type Config struct {
	Provider  string          // "off", or a provider such as "domain"
	Dashboard bool            // whether the dashboard has a link too
	Settings  json.RawMessage // every provider's settings, under its name
}

// Factory makes the provider cfg asks for, without starting it, or says why
// its settings won't do. It returns nil for "off".
type Factory func(cfg Config) (Provider, error)

// The states a Status can be in.
const (
	StateOff      = "off"
	StateStarting = "starting"
	StateRunning  = "running"
	StateFailed   = "error"
)

// Status is how the provider in use is doing.
type Status struct {
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// Manager runs one provider at a time and keeps each name's link.
type Manager struct {
	gw           *Gateway
	factory      Factory
	startTimeout time.Duration
	stopTimeout  time.Duration // how long a provider being switched away from has to stop

	applying sync.Mutex // one Apply or Close at a time
	syncing  sync.Mutex // one provider Sync at a time, so the newest sites win; Apply and Close hold it to stop a provider

	mu     sync.Mutex
	gen    int // counts Applies, so a provider that was switched away from is ignored
	p      Provider
	name   string // the provider in use, as Config names it
	status Status
	sites  []Site // the public functions, with their own hosts
	dash   bool
	links  map[string]Link

	startCancel context.CancelFunc // ends the Start in progress, if any
}

// NewManager returns a manager with public links off.
func NewManager(gw *Gateway, f Factory) *Manager {
	return &Manager{gw: gw, factory: f, startTimeout: 2 * time.Minute, stopTimeout: 30 * time.Second,
		status: Status{State: StateOff}, links: map[string]Link{}}
}

// Apply switches to cfg: it stops the provider in use, then starts the new
// one in the background and syncs it with sites. It fails only when cfg's
// settings won't do, and then changes nothing.
func (m *Manager) Apply(ctx context.Context, cfg Config, sites []Site) error {
	p, err := m.factory(cfg)
	if err != nil {
		return err
	}
	m.applying.Lock()
	defer m.applying.Unlock()
	m.syncing.Lock() // so no Sync reaches the old provider once it is stopped
	defer m.syncing.Unlock()
	m.mu.Lock()
	old, oldName, cancelOld := m.p, m.name, m.startCancel
	m.name = cfg.Provider
	m.gen++
	gen := m.gen
	m.p, m.sites, m.dash, m.links = p, slices.Clone(sites), cfg.Dashboard, map[string]Link{}
	m.status, m.startCancel = Status{State: StateOff}, nil
	var startCtx context.Context
	if p != nil {
		m.status = Status{State: StateStarting}
		startCtx, m.startCancel = context.WithTimeout(context.Background(), m.startTimeout)
	}
	cancelStart := m.startCancel
	m.gw.SetNames(Names(m.allSites()))
	m.mu.Unlock()
	if cancelOld != nil {
		cancelOld()
	}
	if old != nil {
		m.stop(ctx, old)
		if oldName != cfg.Provider {
			m.retire(ctx, old)
		}
	}
	if p != nil {
		go m.start(startCtx, cancelStart, gen, p)
	}
	return nil
}

// start starts p, and syncs it if it is still the one in use.
func (m *Manager) start(ctx context.Context, cancel context.CancelFunc, gen int, p Provider) {
	defer cancel()
	err := p.Start(ctx, m.gw)
	m.mu.Lock()
	if gen != m.gen {
		m.mu.Unlock()
		m.stop(context.Background(), p) // switched away while it started
		return
	}
	if err != nil {
		m.status = Status{State: StateFailed, Error: err.Error()}
		m.mu.Unlock()
		return
	}
	m.status = Status{State: StateRunning}
	m.mu.Unlock()
	m.syncProvider(ctx, gen, p)
}

// stop stops p, giving it stopTimeout at most, even when ctx ends sooner.
func (m *Manager) stop(ctx context.Context, p Provider) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), m.stopTimeout)
	defer cancel()
	if err := p.Stop(ctx); err != nil {
		log.Printf("public links: stop: %v", err)
	}
}

// retire lets p remove what it left behind, giving it stopTimeout at most.
func (m *Manager) retire(ctx context.Context, p Provider) {
	r, ok := p.(Retirer)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), m.stopTimeout)
	defer cancel()
	if err := r.Retire(ctx); err != nil {
		log.Printf("public links: clean up: %v", err)
	}
}

// Sync makes exactly sites, the public functions, reachable.
func (m *Manager) Sync(ctx context.Context, sites []Site) {
	m.mu.Lock()
	m.sites = slices.Clone(sites)
	m.gw.SetNames(Names(m.allSites()))
	p, gen, running := m.p, m.gen, m.status.State == StateRunning
	m.mu.Unlock()
	if running {
		m.syncProvider(ctx, gen, p)
	}
}

// syncProvider gives p the newest sites, unless another provider took over.
func (m *Manager) syncProvider(ctx context.Context, gen int, p Provider) {
	m.syncing.Lock()
	defer m.syncing.Unlock()
	m.mu.Lock()
	all, current := m.allSites(), gen == m.gen
	m.mu.Unlock()
	if !current {
		return
	}
	links := p.Sync(ctx, all)
	m.mu.Lock()
	if gen == m.gen {
		m.links = links
	}
	m.mu.Unlock()
}

// allSites is the public functions, and the dashboard when published. The
// caller holds mu.
func (m *Manager) allSites() []Site {
	all := slices.Clone(m.sites)
	if m.dash {
		all = append(all, Site{Name: Dashboard})
	}
	return all
}

// Status reports how the provider in use is doing.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// Link returns name's link, false when it has none.
func (m *Manager) Link(name string) (Link, bool) {
	m.mu.Lock()
	l, ok := m.links[name]
	p := m.p
	m.mu.Unlock()
	if !ok {
		return Link{}, false
	}
	if lk, isLinker := p.(Linker); isLinker {
		if live, ok := lk.Link(name); ok {
			live.Hosts = l.Hosts
			l = live
		}
	}
	if r, isReporter := p.(Reporter); isReporter {
		if problem := r.Problem(name); problem != "" {
			l.Error = problem
		}
	}
	return l, true
}

// Forget tells the provider in use that name is gone for good, such as a
// removed function. Call it before the Sync that drops name.
func (m *Manager) Forget(name string) {
	m.mu.Lock()
	p := m.p
	m.mu.Unlock()
	if f, ok := p.(Forgetter); ok {
		f.Forget(name)
	}
}

// Close stops the provider in use.
func (m *Manager) Close(ctx context.Context) error {
	m.applying.Lock()
	defer m.applying.Unlock()
	m.syncing.Lock()
	defer m.syncing.Unlock()
	m.mu.Lock()
	p, cancelStart := m.p, m.startCancel
	m.gen++
	m.p, m.links, m.status, m.startCancel = nil, map[string]Link{}, Status{State: StateOff}, nil
	m.gw.SetNames(nil)
	m.mu.Unlock()
	if cancelStart != nil {
		cancelStart()
	}
	if p == nil {
		return nil
	}
	return p.Stop(ctx)
}
