package diagnostics

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/alereyleyva/codock/internal/docker"
	"github.com/alereyleyva/codock/internal/platform"
)

func DefaultBoundaries(paths platform.Paths) Boundaries {
	return Boundaries{
		Platform: runtimePlatform,
		Docker: func(ctx context.Context) (DockerState, error) {
			client, err := docker.NewClient(ctx)
			if err != nil {
				return DockerState{}, err
			}
			defer client.Close()
			runtime := client.Runtime()
			local := strings.HasPrefix(runtime.DaemonHost, "unix://") || strings.HasPrefix(runtime.DaemonHost, "npipe://")
			return DockerState{Version: runtime.ServerVersion, Context: runtime.ContextName, Local: local, Rootless: runtime.Rootless}, nil
		},
		Compose: func(ctx context.Context) (string, error) {
			output, err := exec.CommandContext(ctx, "docker", "compose", "version", "--short").Output()
			return strings.TrimSpace(string(output)), err
		},
		Daemon: func(context.Context) error { return nil },
		PrivatePermissions: func(context.Context) error {
			return paths.ValidateExisting(os.Getuid())
		},
		Helper: func(context.Context) error {
			info, err := os.Lstat(filepath.Join(paths.RuntimeDir, "host-helper.sock"))
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSocket == 0 || info.Mode()&os.ModeSymlink != 0 {
				return errors.New("host-helper socket is invalid")
			}
			return nil
		},
		Loopback:      listenProbe("127.80.255.254:0"),
		HTTPPort:      listenProbe("127.0.0.1:80"),
		Resolver:      unavailableProbe,
		Gateway:       unavailableProbe,
		TCP:           unavailableProbe,
		RetainedRoots: func(context.Context) error { return nil },
		Endpoints:     func(context.Context) error { return nil },
		VPN:           vpnOverlap,
	}
}

func vpnOverlap(ctx context.Context) (bool, error) {
	if runtime.GOOS == "darwin" {
		output, err := exec.CommandContext(ctx, "/sbin/route", "-n", "get", "127.80.255.254").Output()
		if err != nil {
			return false, err
		}
		return darwinRouteOverlap(output)
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return false, err
	}
	for _, networkInterface := range interfaces {
		name := strings.ToLower(networkInterface.Name)
		if strings.HasPrefix(name, "utun") || strings.HasPrefix(name, "tun") || strings.HasPrefix(name, "tap") || strings.HasPrefix(name, "wg") {
			return true, nil
		}
	}
	return false, nil
}

func darwinRouteOverlap(output []byte) (bool, error) {
	fields := strings.Fields(string(output))
	for index := 0; index+1 < len(fields); index++ {
		if fields[index] == "interface:" {
			return fields[index+1] != "lo0", nil
		}
	}
	return false, errors.New("route output omitted its interface")
}

func listenProbe(address string) func(context.Context) error {
	return func(context.Context) error {
		listener, err := net.Listen("tcp4", address)
		if err != nil {
			return err
		}
		return listener.Close()
	}
}

func unavailableProbe(context.Context) error {
	return errors.New("capability is unavailable")
}
