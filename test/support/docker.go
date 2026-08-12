package support

import (
	"context"
	"fmt"
	"os/exec"
)

func RequireDocker(ctx context.Context) error {
	if _, err := exec.LookPath("docker"); err != nil {
		return fmt.Errorf("Docker CLI is required: %w", err)
	}
	if output, err := exec.CommandContext(ctx, "docker", "info", "--format", "{{.ServerVersion}}").CombinedOutput(); err != nil {
		return fmt.Errorf("Docker daemon is required: %w: %s", err, output)
	}

	return nil
}
