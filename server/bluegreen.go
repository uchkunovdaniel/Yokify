package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"time"

	"Yokify/podman"
	"Yokify/proxy"

	"go.podman.io/podman/v6/pkg/domain/entities/types"
)

// nextSuffix names the new container while it starts beside the old one.
const nextSuffix = "-next"

// settleTime is how long a container without ports has to keep running to
// count as started.
const settleTime = 3 * time.Second

// deployContainer runs image as the function options.Name without taking the
// running version down first (blue-green). The new container starts under a
// temporary name beside the old one; only once it answers does the
// function's address switch to it and the old one go. If it never comes up
// it is removed, and the old version keeps serving. address is where the
// function is reached, "" for a function without ports. Steps are reported
// on logf. Canceling ctx stops the wait for the new version, which is then
// removed; once the switch has begun it finishes, so nothing is left half done.
func (s *Server) deployContainer(ctx context.Context, image string, options podman.CreateContainerOptions,
	address string, logf func(string),
) (types.ContainerCreateResponse, error) {
	if err := context.Cause(ctx); err != nil {
		return types.ContainerCreateResponse{}, err // canceled before it began
	}
	wait := ctx
	ctx = context.WithoutCancel(ctx)
	name := options.Name
	next := name + nextSuffix

	old, err := s.findContainer(ctx, name)
	if err != nil {
		return types.ContainerCreateResponse{}, err
	}
	// One left over from a deploy that was cut short.
	if leftover, err := s.findContainer(ctx, next); err != nil {
		return types.ContainerCreateResponse{}, err
	} else if leftover != "" {
		if err := s.rt.RemoveContainer(ctx, leftover, true); err != nil {
			return types.ContainerCreateResponse{}, err
		}
	}

	// The function's address belongs to the router; the containers behind it
	// get whatever free port Podman picks, so old and new can run side by side.
	options.Name = next
	options.Ports = privatePorts(options.Ports)
	options.Start = true
	logf("Starting the new version beside the old one")
	response, err := s.rt.CreateContainerFromImage(ctx, image, options)
	if err == nil {
		var target string
		if target, err = s.waitReady(wait, next, options.Ports); err == nil {
			if old, err = s.switchTo(ctx, name, address, target, old, logf); err == nil {
				return response, s.retire(ctx, old, next, name, logf)
			}
		}
	}

	_ = s.rt.RemoveContainer(ctx, next, true)
	if old != "" {
		logf("Kept the previous version of " + name + " running")
	}
	return response, err
}

// switchTo points the function's address at target. A container deployed
// before Yōkify had a router may still hold the address itself; then it has
// to go first, and switchTo returns "" for old because it is gone.
func (s *Server) switchTo(ctx context.Context, name, address, target, old string, logf func(string)) (string, error) {
	if address == "" || target == "" {
		return old, nil
	}
	route := proxy.Route{Function: name, Listen: address, Target: target}
	err := s.router.Set(ctx, route)
	if err != nil && old != "" {
		logf("The previous version holds " + address + " itself, so it stops first")
		if err := s.rt.RemoveContainer(ctx, old, true); err != nil {
			return old, err
		}
		old = ""
		err = s.router.Set(ctx, route)
	}
	if err != nil {
		return old, err
	}
	logf("Switched " + address + " to the new version")
	return old, nil
}

// retire removes the old container and gives the new one the function's name.
func (s *Server) retire(ctx context.Context, old, next, name string, logf func(string)) error {
	if old != "" {
		if err := s.rt.RemoveContainer(ctx, old, true); err != nil {
			return err
		}
		logf("Removed the previous version")
	}
	return s.rt.RenameContainer(ctx, next, name)
}

// findContainer returns the ID of the container with this name, or "".
func (s *Server) findContainer(ctx context.Context, name string) (string, error) {
	list, err := s.rt.GetContainers(ctx)
	if err != nil {
		return "", err
	}
	for _, c := range list {
		if slices.Contains(c.Names, name) {
			return c.ID, nil
		}
	}
	return "", nil
}

// privatePorts publishes each container port on a free port of this machine.
func privatePorts(ports []podman.PortMapping) []podman.PortMapping {
	private := make([]podman.PortMapping, 0, len(ports))
	for _, p := range ports {
		private = append(private, podman.PortMapping{HostIP: "127.0.0.1", ContainerPort: p.ContainerPort, Protocol: p.Protocol})
	}
	return private
}

// waitReady waits until the container answers HTTP on its first port and
// returns where it does. A container without ports only has to keep running
// for a moment. It fails as soon as the container stops, or ctx ends.
func (s *Server) waitReady(ctx context.Context, container string, ports []podman.PortMapping) (string, error) {
	wait := s.readyTimeout
	if len(ports) == 0 {
		wait = min(settleTime, s.readyTimeout)
	}
	deadline := time.Now().Add(wait)
	for {
		target, ready, err := s.checkReady(ctx, container, ports)
		if err != nil || ready {
			return target, err
		}
		if time.Now().After(deadline) {
			if len(ports) == 0 {
				return "", nil // still running after settleTime: started
			}
			return "", fmt.Errorf("the new version didn't answer on port %d within %s", ports[0].ContainerPort, s.readyTimeout)
		}
		select {
		case <-ctx.Done():
			return "", context.Cause(ctx)
		case <-time.After(min(500*time.Millisecond, s.readyTimeout/10)):
		}
	}
}

// checkReady looks at the container once: an error if it stopped, ready
// with its address once it answers on its first port.
func (s *Server) checkReady(ctx context.Context, container string, ports []podman.PortMapping) (string, bool, error) {
	state, err := s.rt.InspectContainer(ctx, container)
	if err != nil {
		return "", false, err
	}
	if !state.Running {
		err := fmt.Errorf("the new version stopped with exit code %d", state.ExitCode)
		if state.Error != "" {
			err = fmt.Errorf("%w: %s", err, state.Error)
		}
		return "", false, err
	}
	if len(ports) == 0 {
		return "", false, nil
	}
	target := hostAddress(state.Ports, ports[0].ContainerPort)
	return target, target != "" && answers(ctx, target), nil
}

// hostAddress is where on this machine Podman published containerPort.
func hostAddress(published []podman.PortMapping, containerPort uint16) string {
	for _, p := range published {
		if p.ContainerPort == containerPort && p.HostPort != 0 {
			ip := p.HostIP
			if ip == "" || ip == "0.0.0.0" {
				ip = "127.0.0.1"
			}
			return net.JoinHostPort(ip, strconv.Itoa(int(p.HostPort)))
		}
	}
	return ""
}

// answers reports whether an HTTP server answers at address. Any answer
// counts, even an error page: the app is up. Podman accepts connections on a
// published port before the app inside listens, so a plain connection proves
// nothing.
func answers(ctx context.Context, address string) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/", nil)
	if err != nil {
		return false
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	_ = res.Body.Close()
	return true
}

// functionAddress is where a function is reached: the host port it asks
// for, else the address it already has, else a free port on this machine.
// It is "" for a function without ports.
func (s *Server) functionAddress(ctx context.Context, name string, ports []podman.PortMapping) (string, error) {
	if len(ports) == 0 {
		return "", nil
	}
	if p := ports[0]; p.HostPort != 0 {
		return net.JoinHostPort(p.HostIP, strconv.Itoa(int(p.HostPort))), nil
	}
	if fn, err := s.db.GetFunction(ctx, name); err == nil {
		var saved functionSettings
		if json.Unmarshal([]byte(fn.Settings), &saved) == nil && saved.Address != "" {
			return saved.Address, nil
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("find a free port: %w", err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String(), nil
}
