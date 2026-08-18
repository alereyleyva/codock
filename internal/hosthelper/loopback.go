package hosthelper

import (
	"context"
	"net/netip"
	"os/exec"
	"slices"
)

type CommandRunner interface {
	Run(context.Context, string, ...string) ([]byte, error)
}

type commandRunner struct{}

func (commandRunner) Run(ctx context.Context, name string, arguments ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, arguments...).CombinedOutput()
}

type loopbackAdapter interface {
	Reconcile(context.Context, []string, []string) (bool, error)
}

type loopbackManager struct {
	installationID string
	loopbackCIDR   netip.Prefix
	store          *receiptStore
	adapter        loopbackAdapter
}

func (manager *loopbackManager) reconcile(ctx context.Context, request LoopbackRequest) (ReconcileResponse, error) {
	addresses, err := validateLoopbackRequest(request, manager.installationID, manager.loopbackCIDR)
	if err != nil {
		return ReconcileResponse{}, invalidArgumentProblem(err)
	}
	desiredDigest, err := digestJSON(addresses)
	if err != nil {
		return ReconcileResponse{}, err
	}
	previous := manager.store.state.Loopback
	if previous != nil {
		if request.Generation < previous.Generation {
			return ReconcileResponse{}, staleGenerationProblem("loopback")
		}
		if request.Generation == previous.Generation && desiredDigest != previous.DesiredDigest {
			return ReconcileResponse{}, generationConflictProblem("loopback")
		}
	}
	var previousAddresses []string
	if previous != nil {
		previousAddresses = previous.Addresses
	}
	adapterChanged, err := manager.adapter.Reconcile(ctx, previousAddresses, addresses)
	if err != nil {
		return ReconcileResponse{}, err
	}
	changed := adapterChanged || !slices.Equal(previousAddresses, addresses)
	if previous != nil && request.Generation == previous.Generation {
		return ReconcileResponse{ReceiptID: previous.ReceiptID, Generation: previous.Generation, Changed: changed, ContentDigest: previous.DesiredDigest}, nil
	}
	receiptID := ""
	if previous != nil {
		receiptID = previous.ReceiptID
	} else {
		receiptID, err = newReceiptID()
		if err != nil {
			return ReconcileResponse{}, err
		}
	}
	manager.store.state.Loopback = &loopbackReceipt{ReceiptID: receiptID, Generation: request.Generation, DesiredDigest: desiredDigest, Addresses: addresses}
	if err := manager.store.save(); err != nil {
		return ReconcileResponse{}, err
	}
	return ReconcileResponse{ReceiptID: receiptID, Generation: request.Generation, Changed: changed, ContentDigest: desiredDigest}, nil
}
