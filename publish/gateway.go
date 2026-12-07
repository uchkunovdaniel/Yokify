package publish

import (
	"context"
	"net/http"
	"sync"

	"Yokify/proxy"
)

// Forwarder hands out each function's route: the built-in router does.
type Forwarder interface {
	Handler(function string) (http.Handler, bool)
}

// Visit is what a provider knows about a visitor that the request can't
// tell: who they are, and how they reached the provider.
type Visit struct {
	Client string // the visitor's address as host:port
	HTTPS  bool   // whether they used HTTPS
}

type visitKey struct{}

// Visitor returns the Visit a request came with through the gateway, or
// false for a request that didn't come through it.
func Visitor(r *http.Request) (Visit, bool) {
	v, ok := r.Context().Value(visitKey{}).(Visit)
	return v, ok
}

// Gateway sends public visitors to the function they ask for by name, or to
// the dashboard. Names that aren't public get a plain 404.
type Gateway struct {
	fwd       Forwarder
	dashboard http.Handler

	mu    sync.RWMutex
	names map[string]bool
}

// NewGateway returns a gateway that answers no names yet.
func NewGateway(fwd Forwarder, dashboard http.Handler) *Gateway {
	return &Gateway{fwd: fwd, dashboard: dashboard, names: map[string]bool{}}
}

// SetNames sets the names that answer: the public functions, and Dashboard
// when the dashboard is published.
func (g *Gateway) SetNames(names []string) {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	g.mu.Lock()
	g.names = m
	g.mu.Unlock()
}

// Allowed reports whether name answers now. Providers also use it to decide
// which names may get a certificate.
func (g *Gateway) Allowed(name string) bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.names[name]
}

// Serve answers a visitor of name. The request's RemoteAddr becomes the
// visitor's, so the sign-in lockout and X-Forwarded-For see them, not the
// provider.
func (g *Gateway) Serve(w http.ResponseWriter, r *http.Request, name string, v Visit) {
	if !g.Allowed(name) {
		http.NotFound(w, r)
		return
	}
	ctx := context.WithValue(r.Context(), visitKey{}, v)
	if v.HTTPS {
		ctx = proxy.WithHTTPS(ctx)
	}
	r = r.WithContext(ctx)
	r.RemoteAddr = v.Client
	if name == Dashboard {
		g.dashboard.ServeHTTP(w, r)
		return
	}
	h, ok := g.fwd.Handler(name)
	if !ok {
		http.Error(w, name+" isn't running.", http.StatusServiceUnavailable)
		return
	}
	h.ServeHTTP(w, r)
}
