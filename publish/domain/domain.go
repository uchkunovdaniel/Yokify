// Package domain serves public links on your own domain: Yōkify listens on
// ports 80 and 443 and gets a Let's Encrypt certificate for each public name
// the first time someone visits it.
package domain

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/caddyserver/certmagic"

	"Yokify/publish"
)

// Settings are the own-domain provider's settings.
type Settings struct {
	Domain    string `json:"domain"`              // the base, such as apps.example.com
	Email     string `json:"email,omitempty"`     // for Let's Encrypt's notices
	HTTPPort  int    `json:"httpPort,omitempty"`  // where Yōkify listens for HTTP; 80 when 0
	HTTPSPort int    `json:"httpsPort,omitempty"` // where Yōkify listens for HTTPS; 443 when 0
}

// A domain of two labels or more, the last one starting with a letter.
var hostname = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

// maxDomain leaves room for a 63-character name and its dot within DNS's 253.
const maxDomain = 189

// Normalize lowercases the domain and fills in the default ports, or says
// what is wrong.
func (s Settings) Normalize() (Settings, error) {
	s.Domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s.Domain)), ".")
	s.Email = strings.TrimSpace(s.Email)
	if s.HTTPPort == 0 {
		s.HTTPPort = 80
	}
	if s.HTTPSPort == 0 {
		s.HTTPSPort = 443
	}
	switch {
	case !hostname.MatchString(s.Domain) || len(s.Domain) > maxDomain:
		return s, errors.New("enter a domain such as apps.example.com")
	case s.Email != "" && !strings.Contains(s.Email, "@"):
		return s, errors.New("enter an email address, or leave it empty")
	case s.HTTPPort < 1 || s.HTTPPort > 65535 || s.HTTPSPort < 1 || s.HTTPSPort > 65535:
		return s, errors.New("ports go from 1 to 65535")
	case s.HTTPPort == s.HTTPSPort:
		return s, errors.New("the HTTP and HTTPS ports must differ")
	}
	return s, nil
}

// Provider serves the gateway on the domain.
type Provider struct {
	settings Settings
	dir      string // certs/ goes here

	CA       string // the ACME directory; Let's Encrypt when empty
	BindHost string // the address to listen on; every interface when empty

	// life lets one Start or Stop run at a time, so Stop returns only once a
	// Start in progress has bound its ports or given up.
	life sync.Mutex

	mu      sync.Mutex
	cache   *certmagic.Cache
	servers []*http.Server
	// listeners are the raw sockets, closed by Stop even if a server hasn't
	// reached Serve yet, when Shutdown wouldn't know about them.
	listeners []net.Listener
	stopped   bool
	problems  map[string]string // name → why its certificate failed
}

var (
	_ publish.Provider = (*Provider)(nil)
	_ publish.Reporter = (*Provider)(nil)
)

// New returns the provider for s, keeping certificates under dir.
func New(s Settings, dir string) (*Provider, error) {
	s, err := s.Normalize()
	if err != nil {
		return nil, err
	}
	return &Provider{settings: s, dir: dir, problems: map[string]string{}}, nil
}

// errStopped is what Start returns when Stop got there first.
var errStopped = errors.New("stopped before it finished starting")

// Start listens on both ports. A Stop that arrives meanwhile waits for it,
// then closes them; after Stop, Start fails.
func (p *Provider) Start(_ context.Context, gw *publish.Gateway) error {
	p.life.Lock()
	defer p.life.Unlock()
	if p.isStopped() {
		return errStopped
	}
	cfg, issuer := p.certmagic(gw)
	httpsLn, err := net.Listen("tcp", net.JoinHostPort(p.BindHost, strconv.Itoa(p.settings.HTTPSPort)))
	if err != nil {
		p.stopCache()
		return listenError(err, p.settings.HTTPSPort)
	}
	httpLn, err := net.Listen("tcp", net.JoinHostPort(p.BindHost, strconv.Itoa(p.settings.HTTPPort)))
	if err != nil {
		_ = httpsLn.Close()
		p.stopCache()
		return listenError(err, p.settings.HTTPPort)
	}
	tlsConfig := cfg.TLSConfig()
	tlsConfig.NextProtos = append([]string{"h2", "http/1.1"}, tlsConfig.NextProtos...)
	secure := &http.Server{Handler: p.serve(gw), ReadHeaderTimeout: 10 * time.Second}
	plain := &http.Server{Handler: issuer.HTTPChallengeHandler(p.redirect(gw)), ReadHeaderTimeout: 10 * time.Second}
	p.mu.Lock()
	p.servers = []*http.Server{secure, plain}
	p.listeners = []net.Listener{httpsLn, httpLn}
	p.mu.Unlock()
	go run(secure, tls.NewListener(httpsLn, tlsConfig))
	go run(plain, httpLn)
	return nil
}

func (p *Provider) isStopped() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stopped
}

func run(s *http.Server, ln net.Listener) {
	if err := s.Serve(ln); !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
		log.Printf("public links: %v", err)
	}
}

// certmagic sets up on-demand certificates that only public names can get.
func (p *Provider) certmagic(gw *publish.Gateway) (*certmagic.Config, *certmagic.ACMEIssuer) {
	var cfg *certmagic.Config
	cache := certmagic.NewCache(certmagic.CacheOptions{
		GetConfigForCert: func(certmagic.Certificate) (*certmagic.Config, error) { return cfg, nil },
	})
	cfg = certmagic.New(cache, certmagic.Config{
		Storage:  &certmagic.FileStorage{Path: filepath.Join(p.dir, "certs")},
		OnDemand: &certmagic.OnDemandConfig{DecisionFunc: p.decide(gw)},
		OnEvent: func(_ context.Context, event string, data map[string]any) error {
			p.noteEvent(event, data)
			return nil
		},
	})
	ca := p.CA
	if ca == "" {
		ca = certmagic.LetsEncryptProductionCA
	}
	issuer := certmagic.NewACMEIssuer(cfg, certmagic.ACMEIssuer{
		CA: ca, Email: p.settings.Email, Agreed: true, ListenHost: p.BindHost,
		AltHTTPPort: p.settings.HTTPPort, AltTLSALPNPort: p.settings.HTTPSPort,
	})
	cfg.Issuers = []certmagic.Issuer{issuer}
	p.mu.Lock()
	p.cache = cache
	p.mu.Unlock()
	return cfg, issuer
}

// decide lets only names that are public now get a certificate, so nobody
// can use up the Let's Encrypt limits by pointing other names here.
func (p *Provider) decide(gw *publish.Gateway) func(context.Context, string) error {
	return func(_ context.Context, host string) error {
		if name, ok := publish.NameIn(host, p.settings.Domain); ok && gw.Allowed(name) {
			return nil
		}
		return fmt.Errorf("%s has no public link", host)
	}
}

// serve sends HTTPS visitors to the gateway.
func (p *Provider) serve(gw *publish.Gateway) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, ok := publish.NameIn(r.Host, p.settings.Domain)
		if !ok {
			http.NotFound(w, r)
			return
		}
		gw.Serve(w, r, name, publish.Visit{Client: r.RemoteAddr, HTTPS: true})
	})
}

// redirect sends HTTP visitors of a public name to its HTTPS link.
func (p *Provider) redirect(gw *publish.Gateway) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, ok := publish.NameIn(r.Host, p.settings.Domain)
		if !ok || !gw.Allowed(name) {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "https://"+name+"."+p.settings.Domain+r.URL.RequestURI(), http.StatusPermanentRedirect)
	})
}

// noteEvent remembers why a name's certificate failed, until one is had.
func (p *Provider) noteEvent(event string, data map[string]any) {
	host, _ := data["identifier"].(string)
	name, ok := publish.NameIn(host, p.settings.Domain)
	if !ok {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch event {
	case "cert_failed":
		p.problems[name] = fmt.Sprintf("Couldn't get a certificate for %s: %v", host, data["error"])
	case "cert_obtained":
		delete(p.problems, name)
	}
}

// Problem implements publish.Reporter.
func (p *Provider) Problem(name string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.problems[name]
}

// Sync implements publish.Provider. There's nothing to set up: every name's
// link is under the domain, and its certificate comes on the first visit.
func (p *Provider) Sync(_ context.Context, sites []publish.Site) map[string]publish.Link {
	links := make(map[string]publish.Link, len(sites))
	for _, n := range publish.Names(sites) {
		links[n] = publish.Link{URL: "https://" + n + "." + p.settings.Domain}
	}
	return links
}

// Stop implements publish.Provider. It is safe to call twice and while Start
// is running: it waits for that Start, and when it returns no port is held.
func (p *Provider) Stop(ctx context.Context) error {
	p.life.Lock()
	defer p.life.Unlock()
	p.mu.Lock()
	p.stopped = true
	servers, listeners := p.servers, p.listeners
	p.servers, p.listeners = nil, nil
	p.mu.Unlock()
	var errs []error
	for _, s := range servers {
		errs = append(errs, s.Shutdown(ctx))
	}
	for _, ln := range listeners {
		_ = ln.Close() // already closed by Shutdown, unless Serve hadn't started
	}
	p.stopCache()
	return errors.Join(errs...)
}

func (p *Provider) stopCache() {
	p.mu.Lock()
	cache := p.cache
	p.cache = nil
	p.mu.Unlock()
	if cache != nil {
		cache.Stop()
	}
}

// listenError explains a port Yōkify can't listen on.
func listenError(err error, port int) error {
	if errors.Is(err, syscall.EACCES) && port < 1024 {
		return fmt.Errorf("can't listen on port %d: permission denied. On Linux, allow it with "+
			"sudo setcap cap_net_bind_service=+ep on the Yōkify binary, or use ports above 1023 "+
			"and forward 80 and 443 to them", port)
	}
	return fmt.Errorf("can't listen on port %d: %w", port, err)
}
