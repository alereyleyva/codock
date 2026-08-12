package support

import (
	"context"
	"fmt"
	"os/exec"
)

func RequireCommand(ctx context.Context, name string, args ...string) error {
	path, err := exec.LookPath(name)
	if err != nil {
		return fmt.Errorf("%s is required: %w", name, err)
	}
	if err := exec.CommandContext(ctx, path, args...).Run(); err != nil {
		return fmt.Errorf("%s capability check failed: %w", name, err)
	}

	return nil
}
