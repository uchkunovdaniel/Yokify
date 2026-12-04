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
	mu     sync.Mutex
	routes map[string]*route // by function name
}

type route struct {
	listen string
	target atomic.Pointer[url.URL]
	server *http.Server
}

var _ Router = (*Builtin)(nil)

// NewBuiltin returns a router with no routes.
func NewBuiltin() *Builtin {
	return &Builtin{routes: map[string]*route{}}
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
	rt := &route{listen: r.Listen}
	rt.target.Store(target)
	rt.server = &http.Server{
		Handler: &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(rt.target.Load())
			pr.SetXForwarded()
		}},
		ReadHeaderTimeout: 10 * time.Second,
	}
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
