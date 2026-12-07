package proxy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sync"
	"sync/atomic"
	"time"
)

// Builtin is the router that ships with Yōkify: an HTTP reverse proxy that
// listens on each function's address inside the Yōkify process.
type Builtin struct {
	mu       sync.Mutex
	routes   map[string]*route        // by function name
	requests map[string]*atomic.Int64 // requests since TakeRequests, by function name
}

type route struct {
	listen   string
	target   atomic.Pointer[url.URL]
	server   *http.Server
	handler  http.Handler  // forwards to target and counts, for the listener and the gateway
	requests *atomic.Int64 // the function's count, kept across its routes
}

var (
	_ Router  = (*Builtin)(nil)
	_ Counter = (*Builtin)(nil)
)

// NewBuiltin returns a router with no routes.
func NewBuiltin() *Builtin {
	return &Builtin{routes: map[string]*route{}, requests: map[string]*atomic.Int64{}}
}

// Set implements Router.
func (b *Builtin) Set(ctx context.Context, r Route) error {
	target, err := url.Parse("http://" + r.Target)
	if err != nil || target.Host == "" {
		return fmt.Errorf("route %s: invalid target %q", r.Function, r.Target)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	old := b.routes[r.Function]
	if old != nil && old.listen == r.Listen {
		old.target.Store(target)
		return nil
	}

	// A new address: listen on it before letting go of the old one, so a
	// port that's taken leaves the function as it was.
	ln, err := net.Listen("tcp", r.Listen)
	if err != nil {
		return fmt.Errorf("route %s: %w", r.Function, err)
	}
	requests := b.requests[r.Function]
	if requests == nil {
		requests = new(atomic.Int64)
		b.requests[r.Function] = requests
	}
	rt := &route{listen: r.Listen, requests: requests}
	rt.target.Store(target)
	forward := &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(rt.target.Load())
		pr.SetXForwarded()
		if viaHTTPS(pr.In.Context()) {
			pr.Out.Header.Set("X-Forwarded-Proto", "https")
		}
	}}
	rt.handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		rt.requests.Add(1)
		forward.ServeHTTP(w, req)
	})
	rt.server = &http.Server{Handler: rt.handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := rt.server.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			log.Printf("route %s: %v", r.Function, err)
		}
	}()
	b.routes[r.Function] = rt
	if old != nil {
		return old.server.Shutdown(ctx)
	}
	return nil
}

// Remove implements Router.
func (b *Builtin) Remove(ctx context.Context, function string) error {
	b.mu.Lock()
	rt := b.routes[function]
	delete(b.routes, function)
	b.mu.Unlock()
	if rt == nil {
		return nil
	}
	return rt.server.Shutdown(ctx)
}

// Handler is the function's route as a handler: it forwards to the container
// serving the function now and counts the request, as the function's own
// address does. false when the function isn't routed.
func (b *Builtin) Handler(function string) (http.Handler, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rt := b.routes[function]
	if rt == nil {
		return nil, false
	}
	return rt.handler, true
}

// TakeRequests implements Counter. A removed function's last requests are
// still returned once.
func (b *Builtin) TakeRequests() map[string]int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	counts := map[string]int64{}
	for name, requests := range b.requests {
		if n := requests.Swap(0); n > 0 {
			counts[name] = n
		}
		if b.routes[name] == nil {
			delete(b.requests, name)
		}
	}
	return counts
}

// Close stops every route, letting requests in flight finish until ctx ends.
func (b *Builtin) Close(ctx context.Context) error {
	b.mu.Lock()
	routes := b.routes
	b.routes = map[string]*route{}
	b.mu.Unlock()
	var errs []error
	for _, rt := range routes {
		errs = append(errs, rt.server.Shutdown(ctx))
	}
	return errors.Join(errs...)
}
