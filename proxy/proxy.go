// Package proxy gives each function an address that stays the same across
// deploys, so a new container can take over from the old one without
// anyone noticing.
package proxy

import "context"

// Route sends the requests that arrive on Listen to Target.
type Route struct {
	Function string // the function's name
	Listen   string // the function's own address, such as 127.0.0.1:8081
	Target   string // the container that serves it now, such as 127.0.0.1:41234
}

// Router sends each function's requests to the container that serves it.
// Yōkify has a built-in one. Others, such as nginx or Caddy, can implement
// the same interface by writing their configuration and reloading it.
type Router interface {
	// Set starts routing a function, or points its route at a new target.
	// Requests already in flight finish on the old target.
	Set(ctx context.Context, r Route) error
	// Remove stops routing a function. Removing one that isn't routed is not
	// an error.
	Remove(ctx context.Context, function string) error
}

// Counter is a Router that counts the requests it sends on. The built-in
// router is one; a router that hands the traffic to another program, such as
// nginx, may not be.
type Counter interface {
	// TakeRequests returns how many requests each function got since the
	// last call, leaving out those with none, and counts from zero again.
	TakeRequests() map[string]int64
}

type httpsKey struct{}

// WithHTTPS marks a request the visitor made over HTTPS before it reached
// Yōkify, such as at a tunnel, so the container sees X-Forwarded-Proto: https.
func WithHTTPS(ctx context.Context) context.Context {
	return context.WithValue(ctx, httpsKey{}, true)
}

// viaHTTPS reports whether WithHTTPS marked ctx.
func viaHTTPS(ctx context.Context) bool {
	v, _ := ctx.Value(httpsKey{}).(bool)
	return v
}
