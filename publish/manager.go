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
	// Sync makes exactly these names reachable, and returns each one's link
	// or why it has none.
	Sync(ctx context.Context, names []string) map[string]Link
	// Stop takes every link down. It is safe to call twice, and while Start
	// is still running.
	Stop(ctx context.Context) error
}

// Reporter is a provider that learns of a name's trouble after Sync, such as
// a certificate that couldn't be had.
type Reporter interface {
	Problem(name string) string
}

// Link is a name's public address, or why it has none.
type Link struct {
	URL   string `json:"url,omitempty"`
	Error string `json:"error,omitempty"`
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

	applying sync.Mutex // one Apply or Close at a time
	syncing  sync.Mutex // one provider Sync at a time, so the newest names win; Apply and Close hold it to stop a provider

	mu     sync.Mutex
	gen    int // counts Applies, so a provider that was switched away from is ignored
	p      Provider
	status Status
	names  []string // the public functions
	dash   bool
	links  map[string]Link
}

// NewManager returns a manager with public links off.
func NewManager(gw *Gateway, f Factory) *Manager {
	return &Manager{gw: gw, factory: f, startTimeout: 2 * time.Minute,
		status: Status{State: StateOff}, links: map[string]Link{}}
}

// Apply switches to cfg: it stops the provider in use, then starts the new
// one in the background and syncs it with names. It fails only when cfg's
// settings won't do, and then changes nothing.
func (m *Manager) Apply(ctx context.Context, cfg Config, names []string) error {
	p, err := m.factory(cfg)
	if err != nil {
		return err
	}
	m.applying.Lock()
	defer m.applying.Unlock()
	m.syncing.Lock() // so no Sync reaches the old provider once it is stopped
	defer m.syncing.Unlock()
	m.mu.Lock()
	old := m.p
	m.gen++
	gen := m.gen
	m.p, m.names, m.dash, m.links = p, slices.Clone(names), cfg.Dashboard, map[string]Link{}
	m.status = Status{State: StateOff}
	if p != nil {
		m.status = Status{State: StateStarting}
	}
	m.gw.SetNames(m.allNames())
	m.mu.Unlock()
	if old != nil {
		if err := old.Stop(ctx); err != nil {
			log.Printf("public links: stop: %v", err)
		}
	}
	if p != nil {
		go m.start(gen, p)
	}
	return nil
}

// start starts p, and syncs it if it is still the one in use.
func (m *Manager) start(gen int, p Provider) {
	ctx, cancel := context.WithTimeout(context.Background(), m.startTimeout)
	defer cancel()
	err := p.Start(ctx, m.gw)
	m.mu.Lock()
	if gen != m.gen {
		m.mu.Unlock()
		_ = p.Stop(context.WithoutCancel(ctx)) // switched away while it started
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

// Sync makes exactly names, the public functions, reachable.
func (m *Manager) Sync(ctx context.Context, names []string) {
	m.mu.Lock()
	m.names = slices.Clone(names)
	m.gw.SetNames(m.allNames())
	p, gen, running := m.p, m.gen, m.status.State == StateRunning
	m.mu.Unlock()
	if running {
		m.syncProvider(ctx, gen, p)
	}
}

// syncProvider gives p the newest names, unless another provider took over.
func (m *Manager) syncProvider(ctx context.Context, gen int, p Provider) {
	m.syncing.Lock()
	defer m.syncing.Unlock()
	m.mu.Lock()
	all, current := m.allNames(), gen == m.gen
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

// allNames is the public functions, and the dashboard when published. The
// caller holds mu.
func (m *Manager) allNames() []string {
	all := slices.Clone(m.names)
	if m.dash {
		all = append(all, Dashboard)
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
	if r, isReporter := p.(Reporter); isReporter {
		if problem := r.Problem(name); problem != "" {
			l.Error = problem
		}
	}
	return l, true
}

// Close stops the provider in use.
func (m *Manager) Close(ctx context.Context) error {
	m.applying.Lock()
	defer m.applying.Unlock()
	m.syncing.Lock()
	defer m.syncing.Unlock()
	m.mu.Lock()
	p := m.p
	m.gen++
	m.p, m.links, m.status = nil, map[string]Link{}, Status{State: StateOff}
	m.gw.SetNames(nil)
	m.mu.Unlock()
	if p == nil {
		return nil
	}
	return p.Stop(ctx)
}
