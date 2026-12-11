// Package tailscale serves public links through Tailscale Funnel: each public
// name gets its own device on your tailnet, such as web.tail1234.ts.net, that
// answers visitors from the internet.
package tailscale

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"Yokify/publish"
)

// Settings are the Tailscale provider's settings.
type Settings struct {
	AuthKey string `json:"authKey,omitempty"` // reusable, ideally tagged; never sent to the browser
}

// Device is one Tailscale device that serves one name.
type Device interface {
	// Up joins the tailnet and returns the device's name on it, such as
	// web.tail1234.ts.net.
	Up(ctx context.Context) (string, error)
	// Funnel listens on port 443 for visitors from the internet. Each
	// connection's RemoteAddr is the visitor's address.
	Funnel() (net.Listener, error)
	// Ready waits until visitors can reach host: its certificate is ready, so
	// the first visitor doesn't wait for it, and public DNS knows the name.
	Ready(ctx context.Context, host string) error
	// Logout takes the device off the tailnet for good.
	Logout(ctx context.Context) error
	// Close disconnects the device. It keeps its state for next time.
	Close() error
}

// Joiner makes the device for a name, keeping its state in dir.
type Joiner func(name, dir, authKey string) Device

const (
	// joinTimeout is how long a device has to join the tailnet and listen.
	joinTimeout = 2 * time.Minute
	// readyTimeout is how long a link stays pending while the name reaches
	// public DNS. It is shown anyway after that.
	readyTimeout = 10 * time.Minute
)

// Provider gives each public name its own device.
type Provider struct {
	settings Settings
	dir      string // each device's state goes in dir/tailscale/<name>
	join     Joiner

	mu      sync.Mutex
	gw      *publish.Gateway
	life    context.Context // ended by Stop
	stop    context.CancelFunc
	devices map[string]*device
	gone    map[string]chan struct{} // closed once a name's old device has left
	forget  map[string]bool          // names whose device leaves the tailnet when it goes
	leaving sync.WaitGroup
}

type device struct {
	dev     Device
	cancel  context.CancelFunc // ends the join and the wait for it to be ready
	done    chan struct{}      // closed once the join and that wait have finished, either way
	started bool               // Up was called, so Close may be
	joined  bool               // Up succeeded, so Logout may be
	link    publish.Link
	server  *http.Server
}

var (
	_ publish.Provider  = (*Provider)(nil)
	_ publish.Linker    = (*Provider)(nil)
	_ publish.Forgetter = (*Provider)(nil)
)

// New returns the provider for s, keeping device state under dir.
func New(s Settings, dir string, join Joiner) (*Provider, error) {
	s.AuthKey = strings.TrimSpace(s.AuthKey)
	if s.AuthKey == "" {
		return nil, errors.New("enter a Tailscale auth key")
	}
	life, stop := context.WithCancel(context.Background())
	return &Provider{settings: s, dir: dir, join: join, life: life, stop: stop,
		devices: map[string]*device{}, gone: map[string]chan struct{}{}, forget: map[string]bool{}}, nil
}

// Start implements publish.Provider. Devices join as names are synced, so
// there's nothing to wait for here.
func (p *Provider) Start(_ context.Context, gw *publish.Gateway) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.life.Err() != nil {
		return errors.New("stopped before it started")
	}
	p.gw = gw
	return nil
}

// Sync implements publish.Provider: a device joins for each new name, in the
// background, and the device of a name that went private disconnects. It
// keeps its place on the tailnet, so the name gets the same link next time.
func (p *Provider) Sync(_ context.Context, sites []publish.Site) map[string]publish.Link {
	names := publish.Names(sites)
	p.mu.Lock()
	defer p.mu.Unlock()
	links := make(map[string]publish.Link, len(names))
	if p.life.Err() != nil {
		return links
	}
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[n] = true
		d, ok := p.devices[n]
		if !ok {
			d = p.startDevice(n)
		}
		links[n] = d.link
	}
	for n, d := range p.devices {
		if !want[n] {
			p.retire(n, d)
		}
	}
	return links
}

// retire disconnects name's device in the background, and takes it off the
// tailnet if name was forgotten. The caller holds mu.
func (p *Provider) retire(name string, d *device) {
	delete(p.devices, name)
	forget := p.forget[name]
	delete(p.forget, name)
	go p.leave(name, d, forget, p.leaveStarts(name))
}

// leaveStarts records that name's device is going, and returns the channel
// to close once it has. The caller holds mu.
func (p *Provider) leaveStarts(name string) chan struct{} {
	done := make(chan struct{})
	p.gone[name] = done
	p.leaving.Add(1)
	return done
}

// left records that name's device has gone.
func (p *Provider) left(name string, done chan struct{}) {
	close(done)
	p.mu.Lock()
	if p.gone[name] == done {
		delete(p.gone, name)
	}
	p.mu.Unlock()
	p.leaving.Done()
}

// startDevice makes name's device and joins it in the background. The caller
// holds mu.
func (p *Provider) startDevice(name string) *device {
	ctx, cancel := context.WithCancel(p.life)
	d := &device{
		dev:    p.join(name, p.stateDir(name), p.settings.AuthKey),
		cancel: cancel,
		done:   make(chan struct{}),
		link:   publish.Link{Pending: true},
	}
	p.devices[name] = d
	go p.run(ctx, name, d, p.gone[name])
	return d
}

func (p *Provider) stateDir(name string) string {
	return filepath.Join(p.dir, "tailscale", name)
}

// run waits for name's old device to leave, if it is leaving, then joins d to
// the tailnet, serves name on Funnel, and shows the link once it works.
func (p *Provider) run(ctx context.Context, name string, d *device, after <-chan struct{}) {
	defer close(d.done)
	defer d.cancel()
	if after != nil {
		select {
		case <-after:
		case <-ctx.Done():
			return
		}
	}
	p.mu.Lock()
	d.started = true
	p.mu.Unlock()
	joinCtx, cancel := context.WithTimeout(ctx, joinTimeout)
	host, err := d.dev.Up(joinCtx)
	var ln net.Listener
	if err == nil {
		ln, err = d.dev.Funnel()
	}
	cancel()
	if p.joined(ctx, name, d, host, ln, err) {
		p.waitReady(ctx, name, d, host)
	}
}

// joined records how d's join went, and serves name on ln if it worked. It
// reports whether d is serving.
func (p *Provider) joined(ctx context.Context, name string, d *device, host string, ln net.Listener, err error) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	d.joined = err == nil || host != ""
	switch {
	case ctx.Err() != nil: // left, or stopped, while joining
		if ln != nil {
			_ = ln.Close()
		}
		return false
	case err != nil:
		d.link = publish.Link{Error: "Tailscale: " + err.Error()}
		return false
	}
	d.server = &http.Server{Handler: p.handler(name), ReadHeaderTimeout: 10 * time.Second}
	go serve(d.server, ln)
	return true
}

// waitReady keeps d's link pending until visitors can reach host, for
// readyTimeout at most, then shows it.
func (p *Provider) waitReady(ctx context.Context, name string, d *device, host string) {
	readyCtx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	err := d.dev.Ready(readyCtx, host)
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil {
		return // left, or stopped, while waiting
	}
	if err != nil {
		log.Printf("public links: %s may not open yet: %v", name, err)
	}
	d.link = publish.Link{URL: "https://" + host}
}

// handler sends the device's visitors to the gateway as name.
func (p *Provider) handler(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.gw.Serve(w, r, name, publish.Visit{Client: r.RemoteAddr, HTTPS: true})
	})
}

func serve(s *http.Server, ln net.Listener) {
	if err := s.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		log.Printf("public links: %v", err)
	}
}

// leave disconnects the device of a name that went private. When forget is
// set it also takes the device off the tailnet and deletes its state.
func (p *Provider) leave(name string, d *device, forget bool, done chan struct{}) {
	defer p.left(name, done)
	d.cancel()
	<-d.done
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p.mu.Lock()
	srv, started, joined := d.server, d.started, d.joined
	p.mu.Unlock()
	if srv != nil {
		_ = srv.Shutdown(ctx)
	}
	if forget && joined {
		if err := d.dev.Logout(ctx); err != nil {
			log.Printf("public links: %s leaving the tailnet: %v", name, err)
		}
	}
	if started {
		_ = d.dev.Close()
	}
	if forget {
		p.removeState(name)
	}
}

// Forget implements publish.Forgetter: name is gone for good, so its device
// leaves the tailnet and its state is deleted, whether name is public now or
// only was before.
func (p *Provider) Forget(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.life.Err() != nil {
		return
	}
	if _, ok := p.devices[name]; ok {
		p.forget[name] = true // its device leaves once Sync drops the name
		return
	}
	if _, err := os.Stat(p.stateDir(name)); err != nil {
		return // it never had a device
	}
	after := p.gone[name]
	go p.forgetOffline(name, after, p.leaveStarts(name))
}

// forgetOffline brings back the device of a name that isn't public only to
// take it off the tailnet, then deletes its state.
func (p *Provider) forgetOffline(name string, after <-chan struct{}, done chan struct{}) {
	defer p.left(name, done)
	if after != nil {
		<-after
	}
	ctx, cancel := context.WithTimeout(context.Background(), joinTimeout)
	defer cancel()
	dev := p.join(name, p.stateDir(name), p.settings.AuthKey)
	_, err := dev.Up(ctx)
	if err == nil {
		err = dev.Logout(ctx)
	}
	if err != nil {
		log.Printf("public links: %s leaving the tailnet: %v", name, err)
	}
	_ = dev.Close()
	p.removeState(name)
}

func (p *Provider) removeState(name string) {
	if err := os.RemoveAll(p.stateDir(name)); err != nil {
		log.Printf("public links: %v", err)
	}
}

// Link implements publish.Linker: the name's link once its device has
// joined, or why it hasn't.
func (p *Provider) Link(name string) (publish.Link, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d, ok := p.devices[name]
	if !ok {
		return publish.Link{}, false
	}
	return d.link, true
}

// Stop implements publish.Provider. Devices disconnect but keep their place
// on the tailnet, so they come back with the same names. Safe to call twice.
func (p *Provider) Stop(ctx context.Context) error {
	p.mu.Lock()
	p.stop()
	devices := p.devices
	p.devices = map[string]*device{}
	p.mu.Unlock()
	for _, d := range devices {
		select {
		case <-d.done:
		case <-ctx.Done():
			return ctx.Err()
		}
		p.mu.Lock()
		srv, started := d.server, d.started
		p.mu.Unlock()
		if srv != nil {
			_ = srv.Shutdown(ctx)
		}
		if started {
			_ = d.dev.Close()
		}
	}
	left := make(chan struct{})
	go func() {
		p.leaving.Wait()
		close(left)
	}()
	select {
	case <-left:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
