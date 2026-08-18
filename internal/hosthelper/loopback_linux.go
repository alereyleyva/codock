package hosthelper

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type linuxLoopbackAdapter struct {
	runner CommandRunner
}

func newLoopbackAdapter(runner CommandRunner) loopbackAdapter {
	return &linuxLoopbackAdapter{runner: runner}
}

func (adapter *linuxLoopbackAdapter) Reconcile(ctx context.Context, _, desired []string) (bool, error) {
	if len(desired) == 0 {
		return false, nil
	}
	output, err := adapter.runner.Run(ctx, "/sbin/ip", "-4", "route", "show", "table", "local", "type", "local")
	if err != nil {
		return false, fmt.Errorf("inspect Linux local route: %w: %s", err, output)
	}
	if !strings.Contains(string(output), "127.0.0.0/8") || !strings.Contains(string(output), "dev lo") {
		return false, errors.New("Linux loopback does not have a local 127.0.0.0/8 route on lo")
	}
	return false, nil
}
