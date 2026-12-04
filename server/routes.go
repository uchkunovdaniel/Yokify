package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"

	"Yokify/proxy"
	"Yokify/store"
)

// RestoreRoutes points every function's address back at its running
// container. The built-in router keeps routes in memory, so Yōkify calls
// this when it starts. A function that can't be routed is logged and skipped.
func (s *Server) RestoreRoutes(ctx context.Context) {
	functions, err := s.db.ListFunctions(ctx)
	if err != nil {
		log.Printf("restore routes: %v", err)
		return
	}
	for _, fn := range functions {
		if err := s.restoreRoute(ctx, fn); err != nil {
			log.Printf("restore routes: %v", err)
		}
	}
}

// rerouteContainer routes the function that container belongs to, if any,
// after it was started: its port may have changed while it was stopped.
func (s *Server) rerouteContainer(ctx context.Context, container string) {
	list, err := s.rt.GetContainers(ctx)
	if err != nil {
		log.Printf("route %s: %v", container, err)
		return
	}
	for _, c := range list {
		if c.ID != container && !strings.HasPrefix(c.ID, container) && !slices.Contains(c.Names, container) {
			continue
		}
		for _, name := range c.Names {
			fn, err := s.db.GetFunction(ctx, name)
			if err != nil {
				continue // not a function Yōkify deployed
			}
			if err := s.restoreRoute(ctx, fn); err != nil {
				log.Printf("reroute after start: %v", err)
			}
		}
	}
}

// restoreRoute routes one function to its container, when the function has
// an address and its container is running. Its errors name the function.
func (s *Server) restoreRoute(ctx context.Context, fn store.Function) error {
	var settings functionSettings
	if err := json.Unmarshal([]byte(fn.Settings), &settings); err != nil {
		return fmt.Errorf("route %s: read settings: %w", fn.Name, err)
	}
	port := settings.containerPort()
	if settings.Address == "" || port == 0 {
		return nil // not reached through the router
	}
	container, err := s.findContainer(ctx, fn.Name)
	if err != nil {
		return fmt.Errorf("route %s: %w", fn.Name, err)
	}
	if container == "" {
		return nil // nothing deployed now
	}
	state, err := s.rt.InspectContainer(ctx, container)
	if err != nil {
		return fmt.Errorf("route %s: %w", fn.Name, err)
	}
	if !state.Running {
		return nil // routed again when it is started
	}
	target := hostAddress(state.Ports, port)
	if target == "" {
		return fmt.Errorf("route %s: its container publishes no port %d", fn.Name, port)
	}
	return s.router.Set(ctx, proxy.Route{Function: fn.Name, Listen: settings.Address, Target: target})
}

// containerPort is the port inside the container that the function's
// address leads to: the first published port of an image function, the
// app's port of a folder function.
func (f functionSettings) containerPort() uint16 {
	if len(f.Ports) > 0 {
		return f.Ports[0].ContainerPort
	}
	return uint16(f.Port)
}
