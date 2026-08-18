package resolver

import (
	"context"
	"errors"
	"sort"

	"github.com/alereyleyva/codock/internal/hosthelper"
)

type Helper interface {
	ReconcileLoopback(context.Context, hosthelper.LoopbackRequest) (hosthelper.ReconcileResponse, error)
	ReconcileHosts(context.Context, hosthelper.HostsRequest) (hosthelper.ReconcileResponse, error)
}

type Result struct {
	Loopback hosthelper.ReconcileResponse
	Hosts    hosthelper.ReconcileResponse
}

type Resolver struct {
	installationID string
	helper         Helper
}

func New(installationID string, helper Helper) (*Resolver, error) {
	if installationID == "" {
		return nil, errors.New("resolver installation ID is required")
	}
	if helper == nil {
		return nil, errors.New("resolver host helper is required")
	}
	return &Resolver{installationID: installationID, helper: helper}, nil
}

func (resolver *Resolver) Reconcile(ctx context.Context, generation int64, desired []hosthelper.HostRecord) (Result, error) {
	if generation < 0 {
		return Result{}, errors.New("resolver generation must be non-negative")
	}
	records := append([]hosthelper.HostRecord{}, desired...)
	addressesByValue := make(map[string]struct{})
	for _, record := range records {
		if record.ListenerID != "" && record.Address != "127.0.0.1" {
			addressesByValue[record.Address] = struct{}{}
		}
	}
	addresses := make([]string, 0, len(addressesByValue))
	for address := range addressesByValue {
		addresses = append(addresses, address)
	}
	sort.Strings(addresses)
	loopback, err := resolver.helper.ReconcileLoopback(ctx, hosthelper.LoopbackRequest{
		InstallationID: resolver.installationID,
		Generation:     generation,
		Addresses:      addresses,
	})
	if err != nil {
		return Result{}, err
	}
	hosts, err := resolver.helper.ReconcileHosts(ctx, hosthelper.HostsRequest{
		InstallationID: resolver.installationID,
		Generation:     generation,
		Records:        records,
	})
	if err != nil {
		return Result{Loopback: loopback}, err
	}
	return Result{Loopback: loopback, Hosts: hosts}, nil
}
