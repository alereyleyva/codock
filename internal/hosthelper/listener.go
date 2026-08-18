package hosthelper

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"slices"

	"github.com/alereyleyva/codock/internal/domain"
)

type listenerManager struct {
	installationID string
	loopbackCIDR   netip.Prefix
	store          *receiptStore
}

func (manager *listenerManager) acquire(ctx context.Context, request ListenerRequest) (net.Listener, ListenerResponse, error) {
	if err := validateListenerRequest(request, manager.installationID, manager.loopbackCIDR); err != nil {
		return nil, ListenerResponse{}, invalidArgumentProblem(err)
	}
	hosts := manager.store.state.Hosts
	if hosts == nil || hosts.Generation != request.Generation {
		return nil, ListenerResponse{}, listenerNotAuthorizedProblem(request.ListenerID)
	}
	if request.Purpose == ListenerPurposeTCPEndpoint {
		authorized := false
		for _, record := range hosts.Records {
			if record.ListenerID == request.ListenerID && record.Address == request.Address && record.Hostname == request.Hostname && record.PublicPort == request.Port && record.Transport == request.Transport {
				authorized = true
				break
			}
		}
		if !authorized {
			return nil, ListenerResponse{}, listenerNotAuthorizedProblem(request.ListenerID)
		}
		if runtime.GOOS == "darwin" {
			loopback := manager.store.state.Loopback
			if loopback == nil || loopback.Generation != request.Generation || !slices.Contains(loopback.Addresses, request.Address) {
				return nil, ListenerResponse{}, listenerNotAuthorizedProblem(request.ListenerID)
			}
		}
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", net.JoinHostPort(request.Address, fmt.Sprint(request.Port)))
	if err != nil {
		return nil, ListenerResponse{}, fmt.Errorf("bind approved listener: %w", err)
	}
	return listener, ListenerResponse{
		ListenerID: request.ListenerID,
		Address:    request.Address,
		Port:       request.Port,
		Transport:  request.Transport,
		ReceiptID:  hosts.ReceiptID,
	}, nil
}

func listenerNotAuthorizedProblem(listenerID string) error {
	return domain.NewProblem(ErrorCodeListenerNotAuthorized, "The listener is not authorized by current host receipts.", listenerID, "Reconcile hosts and loopback state at the same generation before acquiring the listener.", nil)
}
