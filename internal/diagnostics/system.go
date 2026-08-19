package diagnostics

import (
	"context"
	"errors"
)

type Boundaries struct {
	Platform           func(context.Context) (string, string, error)
	Docker             func(context.Context) (DockerState, error)
	Compose            func(context.Context) (string, error)
	Daemon             func(context.Context) error
	PrivatePermissions func(context.Context) error
	Helper             func(context.Context) error
	Loopback           func(context.Context) error
	HTTPPort           func(context.Context) error
	Resolver           func(context.Context) error
	Gateway            func(context.Context) error
	TCP                func(context.Context) error
	RetainedRoots      func(context.Context) error
	Endpoints          func(context.Context) error
	VPN                func(context.Context) (bool, error)
}

func SystemChecks(boundaries Boundaries) []Check {
	if boundaries.Platform == nil {
		boundaries.Platform = func(context.Context) (string, string, error) {
			return "", "", errors.New("platform probe is unavailable")
		}
	}
	if boundaries.Docker == nil {
		boundaries.Docker = func(context.Context) (DockerState, error) {
			return DockerState{}, errors.New("Docker probe is unavailable")
		}
	}
	if boundaries.Compose == nil {
		boundaries.Compose = func(context.Context) (string, error) { return "", errors.New("Compose probe is unavailable") }
	}
	checks := make([]Check, 0, 17)
	checks = append(checks, platformChecks(boundaries.Platform)...)
	checks = append(checks, dockerChecks(boundaries.Docker, boundaries.Compose)...)
	codock := codockChecks(boundaries)
	checks = append(checks, codock[:3]...)
	checks = append(checks, codock[3])
	network := networkChecks(boundaries)
	checks = append(checks, network[:4]...)
	checks = append(checks, codock[4])
	checks = append(checks, network[4:]...)
	return checks
}
