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
		if address == "127.0.0.1" || slices.Contains(desired, address) {
			continue
		}
		mask, exists := observed[address]
		if !exists {
			continue
		}
		if mask != "0xffffffff" {
			return false, fmt.Errorf("receipt-backed loopback alias %s was modified outside Codock", address)
		}
		if output, err := adapter.runner.Run(ctx, "/sbin/ifconfig", "lo0", "inet", address, "-alias"); err != nil {
			return false, fmt.Errorf("remove loopback alias %s: %w: %s", address, err, output)
		}
		changed = true
	}
	for _, address := range desired {
		if address == "127.0.0.1" {
			continue
		}
		mask, exists := observed[address]
		if exists {
			if !slices.Contains(previous, address) {
				return false, fmt.Errorf("loopback alias %s already exists without a Codock ownership receipt", address)
			}
			if mask != "0xffffffff" {
				return false, fmt.Errorf("receipt-backed loopback alias %s was modified outside Codock", address)
			}
			continue
		}
		if output, err := adapter.runner.Run(ctx, "/sbin/ifconfig", "lo0", "inet", address, "netmask", "255.255.255.255", "alias"); err != nil {
			return false, fmt.Errorf("add loopback alias %s: %w: %s", address, err, output)
		}
		changed = true
	}
	return changed, nil
}

func observedDarwinAliases(output string) map[string]string {
	addresses := make(map[string]string)
	fields := strings.Fields(output)
	for index := 0; index+3 < len(fields); index++ {
		if fields[index] == "inet" {
			mask := ""
			if fields[index+2] == "netmask" {
				mask = fields[index+3]
			}
			addresses[fields[index+1]] = mask
		}
	}
	return addresses
}
