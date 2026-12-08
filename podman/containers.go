package podman

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	nettypes "go.podman.io/common/libnetwork/types"
	"go.podman.io/podman/v6/libpod/define"
	"go.podman.io/podman/v6/pkg/bindings/containers"
	"go.podman.io/podman/v6/pkg/domain/entities/types"
	"go.podman.io/podman/v6/pkg/specgen"
)

// PortMapping publishes a container port on the host.
type PortMapping struct {
	HostIP        string // "" = all interfaces; use "127.0.0.1" for this machine only
	HostPort      uint16 // 0 = Podman picks a free port
	ContainerPort uint16 // required
	Protocol      string // "tcp" (default), "udp" or "sctp"
}

// CreateContainerOptions configures a new container. Every field is optional.
type CreateContainerOptions struct {
	Name        string            // "" = Podman generates one
	Ports       []PortMapping     // published ports
	Env         map[string]string // environment variables
	Command     []string          // replaces the image's command, after its entrypoint; nil keeps it
	HostNetwork bool              // share the host's network, so 127.0.0.1 is the host's own
	Restart     string            // restart policy, such as "always"; "" = never
	Start       bool              // start the container after creating it
}

// GetContainers includes both running and stopped containers.
func (connection *Connection) GetContainers(ctx context.Context) ([]types.ListContainer, error) {
	ctx, done := connection.call(ctx)
	defer done()
	return containers.List(ctx, &containers.ListOptions{All: new(true)})
}

// RemoveContainer deletes a container identified by its name or ID.
func (connection *Connection) RemoveContainer(ctx context.Context, container string, force bool) error {
	ctx, done := connection.call(ctx)
	defer done()

	rmReports, err := containers.Remove(ctx, container, &containers.RemoveOptions{
		Force: &force,
	})
	if err != nil {
		return fmt.Errorf("remove container %s: %w", container, err)
	}

	var errs []error
	for _, r := range rmReports {
		if r.Err != nil {
			errs = append(errs, fmt.Errorf("container %s: %w", r.Id, r.Err))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("remove container %s: %w", container, err)
	}
	return nil
}

// StartContainer starts a non-running container.
// The argument can be a container name or a partial/full ID.
func (connection *Connection) StartContainer(ctx context.Context, container string) error {
	ctx, done := connection.call(ctx)
	defer done()
	return containers.Start(ctx, container, nil)
}

// StopContainer stops a running container.
// The argument can be a container name or a partial/full ID.
func (connection *Connection) StopContainer(ctx context.Context, container string, timeout uint) error {
	ctx, done := connection.call(ctx)
	defer done()
	return containers.Stop(ctx, container, new(containers.StopOptions).WithTimeout(timeout))
}

// KillContainer force stops a container. DANGEROUS!
func (connection *Connection) KillContainer(ctx context.Context, container string) error {
	ctx, done := connection.call(ctx)
	defer done()
	return containers.Kill(ctx, container, new(containers.KillOptions).WithSignal("SIGKILL"))
}

// RestartContainer restarts a running container.
// The argument can be a container name or a partial/full ID.
func (connection *Connection) RestartContainer(ctx context.Context, container string) error {
	ctx, done := connection.call(ctx)
	defer done()
	return containers.Restart(ctx, container, nil)
}

// CreateContainerFromImage creates a new container from an existing image.
// It takes the image name or ID as an argument and returns a ContainerCreateResponse containing details about the newly created container.
func (connection *Connection) CreateContainerFromImage(ctx context.Context, image string,
	options CreateContainerOptions,
) (types.ContainerCreateResponse, error) {
	spec, err := containerSpec(image, options)
	if err != nil {
		return types.ContainerCreateResponse{}, err
	}
	ctx, done := connection.call(ctx)
	defer done()

	resp, err := containers.CreateWithSpec(ctx, spec, nil)
	if err != nil {
		return resp, fmt.Errorf("create container from %s: %w", image, err)
	}
	if options.Start {
		if errStart := containers.Start(ctx, resp.ID, nil); errStart != nil {
			return resp, fmt.Errorf("start container %s: %w", resp.ID, errStart)
		}
	}
	return resp, nil
}

// containerSpec is the container options ask for, made from image.
func containerSpec(image string, options CreateContainerOptions) (*specgen.SpecGenerator, error) {
	spec := specgen.NewSpecGenerator(image, false)
	spec.Name = options.Name
	spec.Env = options.Env
	spec.Init = new(true)
	spec.Command = options.Command
	spec.RestartPolicy = options.Restart
	if options.HostNetwork {
		spec.NetNS = specgen.Namespace{NSMode: specgen.Host}
	}
	for _, p := range options.Ports {
		if p.ContainerPort == 0 {
			return nil, fmt.Errorf("port mapping %+v: container port is required", p)
		}
		spec.PortMappings = append(spec.PortMappings, nettypes.PortMapping{
			HostIP:        p.HostIP,
			HostPort:      p.HostPort,
			ContainerPort: p.ContainerPort,
			Protocol:      p.Protocol,
		})
	}
	return spec, nil
}

// CreateContainerFromFile creates a new container from a Dockerfile/Containerfile.
// It takes the project root directory as an argument and returns a
// ContainerCreateResponse containing details about the newly created container.
func (connection *Connection) CreateContainerFromFile(ctx context.Context, projectRoot string, name string,
	containerOptions CreateContainerOptions, imageOptions CreateImageOptions,
) (types.ContainerCreateResponse, error) {
	img, err := connection.CreateImage(ctx, projectRoot, name, imageOptions)
	if err != nil {
		return types.ContainerCreateResponse{}, err
	}
	return connection.CreateContainerFromImage(ctx, img.ID, containerOptions)
}

// ContainerState is what a container is doing now.
type ContainerState struct {
	Running  bool
	ExitCode int32
	Error    string        // why it stopped, when Podman knows
	Ports    []PortMapping // published ports, with the host port Podman picked
}

// InspectContainer reports whether a container is running and which host
// ports it was given.
func (connection *Connection) InspectContainer(ctx context.Context, container string) (ContainerState, error) {
	ctx, done := connection.call(ctx)
	defer done()

	data, err := containers.Inspect(ctx, container, nil)
	if err != nil {
		return ContainerState{}, fmt.Errorf("inspect container %s: %w", container, err)
	}
	var state ContainerState
	if data.State != nil {
		state.Running = data.State.Running
		state.ExitCode = data.State.ExitCode
		state.Error = data.State.Error
	}
	if data.NetworkSettings != nil {
		state.Ports = publishedPorts(data.NetworkSettings.Ports)
	}
	return state, nil
}

// publishedPorts turns Podman's "80/tcp" -> host bindings map into port
// mappings, sorted by container port.
func publishedPorts(ports map[string][]define.InspectHostPort) []PortMapping {
	var list []PortMapping
	for key, bindings := range ports {
		port, protocol, _ := strings.Cut(key, "/")
		containerPort, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			continue
		}
		for _, b := range bindings {
			hostPort, err := strconv.ParseUint(b.HostPort, 10, 16)
			if err != nil {
				continue
			}
			list = append(list, PortMapping{
				HostIP:        b.HostIP,
				HostPort:      uint16(hostPort),
				ContainerPort: uint16(containerPort),
				Protocol:      protocol,
			})
		}
	}
	slices.SortFunc(list, func(a, b PortMapping) int {
		return cmp.Or(cmp.Compare(a.ContainerPort, b.ContainerPort), cmp.Compare(a.Protocol, b.Protocol))
	})
	return list
}

// RenameContainer gives a container a new name.
func (connection *Connection) RenameContainer(ctx context.Context, container string, name string) error {
	ctx, done := connection.call(ctx)
	defer done()

	if err := containers.Rename(ctx, container, new(containers.RenameOptions).WithName(name)); err != nil {
		return fmt.Errorf("rename container %s to %s: %w", container, name, err)
	}
	return nil
}
