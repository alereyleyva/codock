package diagnostics

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

type DockerState struct {
	Version  string
	Context  string
	Local    bool
	Rootless bool
}

type dockerObservation struct {
	state DockerState
	err   error
}

func dockerChecks(dockerBoundary func(context.Context) (DockerState, error), composeBoundary func(context.Context) (string, error)) []Check {
	var once sync.Once
	var observed dockerObservation
	observe := func(ctx context.Context) dockerObservation {
		once.Do(func() { observed.state, observed.err = dockerBoundary(ctx) })
		return observed
	}
	return []Check{
		CheckFunc("docker_engine", func(ctx context.Context) Result {
			value := observe(ctx)
			if value.err != nil {
				return Failed("docker_engine", "docker", "Compose services cannot start or recover", "Docker Engine is unavailable", "Start Docker, wait for it to become ready, then run codock doctor again")
			}
			if !versionAtLeast(value.state.Version, 28, 0, 0) {
				return Failed("docker_engine", value.state.Version, "Compose services cannot be managed safely", "Docker Engine 28 or newer is required", "Upgrade Docker Engine and run codock doctor again")
			}
			return OK("docker_engine", value.state.Version, "Docker Engine is available")
		}),
		CheckFunc("docker_compose", func(ctx context.Context) Result {
			version, err := composeBoundary(ctx)
			if err != nil {
				return Failed("docker_compose", "docker compose", "Effective Compose configuration cannot be evaluated", "Docker Compose is unavailable", "Install Docker Compose 2.24.4 or newer and run codock doctor again")
			}
			if !versionAtLeast(version, 2, 24, 4) {
				return Failed("docker_compose", version, "Compose overrides cannot be applied reliably", "Docker Compose 2.24.4 or newer is required", "Upgrade Docker Compose and run codock doctor again")
			}
			return OK("docker_compose", version, "Docker Compose is available")
		}),
		CheckFunc("docker_context", func(ctx context.Context) Result {
			value := observe(ctx)
			if value.err != nil {
				return Failed("docker_context", "docker", "Codock cannot verify local-only publications", "The Docker context could not be inspected", "Start Docker and select a local Unix-socket context")
			}
			if !value.state.Local {
				return Failed("docker_context", value.state.Context, "Codock cannot safely manage remote host listeners", "The selected Docker context is remote", "Select a local Docker context and run codock doctor again")
			}
			return OK("docker_context", value.state.Context, "Docker context is local")
		}),
		CheckFunc("rootless_docker", func(ctx context.Context) Result {
			value := observe(ctx)
			if value.err != nil {
				return Warning("rootless_docker", "docker", "Rootless listener support could not be verified", "Start Docker, then verify port 80 and canonical TCP listeners", ConfidenceUnknown)
			}
			if value.state.Rootless {
				return Warning("rootless_docker", value.state.Context, "Rootless Docker may restrict host publication behavior", "Verify port 80 and canonical TCP listeners on this host", ConfidenceLikely)
			}
			return OK("rootless_docker", value.state.Context, "Docker is not reporting rootless limitations")
		}),
	}
}

func versionAtLeast(value string, wantMajor, wantMinor, wantPatch int) bool {
	value = strings.TrimSpace(strings.TrimPrefix(value, "v"))
	versionParts := strings.FieldsFunc(value, func(character rune) bool { return character == '-' || character == '+' })
	if len(versionParts) == 0 {
		return false
	}
	value = versionParts[0]
	parts := strings.Split(value, ".")
	if len(parts) < 2 {
		return false
	}
	got := [3]int{}
	for index := 0; index < len(parts) && index < len(got); index++ {
		parsed, err := strconv.Atoi(parts[index])
		if err != nil {
			return false
		}
		got[index] = parsed
	}
	want := [3]int{wantMajor, wantMinor, wantPatch}
	for index := range got {
		if got[index] != want[index] {
			return got[index] > want[index]
		}
	}
	return true
}

func dockerResource(state DockerState) string {
	return fmt.Sprintf("%s/%s", state.Context, state.Version)
}
