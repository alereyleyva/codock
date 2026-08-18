package hosthelper

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

type darwinLoopbackAdapter struct {
	runner CommandRunner
}

func newLoopbackAdapter(runner CommandRunner) loopbackAdapter {
	return &darwinLoopbackAdapter{runner: runner}
}

func (adapter *darwinLoopbackAdapter) Reconcile(ctx context.Context, previous, desired []string) (bool, error) {
	output, err := adapter.runner.Run(ctx, "/sbin/ifconfig", "lo0")
	if err != nil {
		return false, fmt.Errorf("inspect loopback aliases: %w: %s", err, output)
	}
	observed := observedDarwinAliases(string(output))
	changed := false
	for _, address := range previous {
		if address == "127.0.0.1" || slices.Contains(desired, address) || !slices.Contains(observed, address) {
			continue
		}
		if output, err := adapter.runner.Run(ctx, "/sbin/ifconfig", "lo0", "inet", address, "-alias"); err != nil {
			return false, fmt.Errorf("remove loopback alias %s: %w: %s", address, err, output)
		}
		changed = true
	}
	for _, address := range desired {
		if address == "127.0.0.1" || slices.Contains(observed, address) {
			continue
		}
		if output, err := adapter.runner.Run(ctx, "/sbin/ifconfig", "lo0", "inet", address, "alias"); err != nil {
			return false, fmt.Errorf("add loopback alias %s: %w: %s", address, err, output)
		}
		changed = true
	}
	return changed, nil
}

func observedDarwinAliases(output string) []string {
	var addresses []string
	fields := strings.Fields(output)
	for index := 0; index+1 < len(fields); index++ {
		if fields[index] == "inet" {
			addresses = append(addresses, fields[index+1])
		}
	}
	return addresses
}
