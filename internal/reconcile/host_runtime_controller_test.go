package reconcile

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"reflect"
	"testing"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
	httpgateway "github.com/alereyleyva/codock/internal/proxy/http"
	"github.com/alereyleyva/codock/internal/resolver"
	"github.com/alereyleyva/codock/internal/state"
)

func TestHostRuntimeControllerActivatesDesiredHostStateWithoutRestart(t *testing.T) {
	ctx := context.Background()
	endpoint := hostEndpoint("environment-1", "web", domain.EndpointKindHTTP)
	store := &controllerState{
		managed:   state.ManagedHostState{Generation: 4},
		snapshots: map[domain.ID][]domain.Endpoint{"environment-1": {endpoint}},
	}
	helper := &controllerHelper{inspection: hosthelper.InstallationInspection{
		ProtocolVersion:    hosthelper.ProtocolVersion,
		InstallMode:        hosthelper.InstallModeSourceDevelopment,
		AuthorizedUID:      501,
		LoopbackCIDR:       "127.80.0.0/16",
		HelperVersion:      "test",
		CurrentGenerations: hosthelper.InstallationGenerations{Hosts: 6, Loopback: 5},
	}}
	gateway := &controllerGateway{}
	tcp := &controllerTCP{}
	var events []string
	controller, err := NewHostRuntimeController(HostRuntimeControllerOptions{
		InstallationID: "installation-1",
		AuthorizedUID:  501,
		InstallMode:    hosthelper.InstallModeSourceDevelopment,
		GOOS:           "darwin",
		FilesystemRoot: t.TempDir(),
		RuntimeDir:     t.TempDir(),
		State:          store,
		DialHelper: func(context.Context, hosthelper.ClientOptions) (HostHelperClient, error) {
			events = append(events, "dial")
			return helper, nil
		},
		StartGateway: func(options httpgateway.Options, listener net.Listener) (GatewayRuntime, error) {
			events = append(events, "gateway:"+options.ListenAddress)
			if listener != helper.listener {
				t.Fatal("gateway did not receive the helper listener")
			}
			return gateway, nil
		},
		NewTCPManager: func() TCPRuntime {
			events = append(events, "tcp")
			return tcp
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := controller.GatewayHealth(ctx); err == nil {
		t.Fatal("controller was available before activation")
	}
	if err := controller.Activate(ctx); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if helper.listenerRequest.Address != "127.0.0.1" || helper.listenerRequest.Port != 80 || helper.listenerRequest.Generation != 7 || helper.listenerRequest.Purpose != hosthelper.ListenerPurposeHTTPGateway {
		t.Fatalf("listener request = %#v", helper.listenerRequest)
	}
	if len(helper.hostRequests) != 1 || len(helper.loopbackRequests) != 1 || helper.hostRequests[0].Generation != 7 || helper.loopbackRequests[0].Generation != 7 {
		t.Fatalf("resolver requests = hosts:%#v loopback:%#v", helper.hostRequests, helper.loopbackRequests)
	}
	if store.managed.Generation != 7 || store.managed.Hosts == nil || store.managed.Loopback == nil {
		t.Fatalf("durable host state = %#v", store.managed)
	}
	if got, want := events, []string{"dial", "gateway:127.0.0.1:80", "tcp"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("activation events = %v, want %v", got, want)
	}
	if err := controller.ReconcileHTTP(ctx, hostRequest("environment-1"), []domain.Endpoint{endpoint}); err != nil {
		t.Fatalf("live HTTP reconciliation: %v", err)
	}
	if gateway.reconciles == 0 {
		t.Fatal("live runtime did not receive HTTP reconciliation")
	}
}

func TestHostRuntimeControllerCloseStopsGatewayTCPAndHelperInOrder(t *testing.T) {
	var closed []string
	helper := &controllerHelper{inspection: validControllerInspection(), closeEvents: &closed}
	controller, err := NewHostRuntimeController(HostRuntimeControllerOptions{
		InstallationID: "installation-1", AuthorizedUID: 501,
		InstallMode: hosthelper.InstallModeSourceDevelopment, GOOS: "darwin",
		FilesystemRoot: t.TempDir(), RuntimeDir: t.TempDir(), State: &controllerState{},
		DialHelper: func(context.Context, hosthelper.ClientOptions) (HostHelperClient, error) { return helper, nil },
		StartGateway: func(httpgateway.Options, net.Listener) (GatewayRuntime, error) {
			return &controllerGateway{closeEvents: &closed}, nil
		},
		NewTCPManager: func() TCPRuntime { return &controllerTCP{closeEvents: &closed} },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := controller.Activate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := controller.Close(); err != nil {
		t.Fatal(err)
	}
	if got, want := closed, []string{"gateway", "tcp", "helper"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("close order = %v, want %v", got, want)
	}
	if err := controller.TCPHealth(context.Background()); err == nil {
		t.Fatal("closed controller remained healthy")
	}
}

func TestHostRuntimeControllerUninstallAdapterQuiescesBeforeDurableHelperUninstall(t *testing.T) {
	var events []string
	store := &controllerState{managed: state.ManagedHostState{Generation: 8}, saveEvents: &events}
	helper := &controllerHelper{inspection: validControllerInspection(), closeEvents: &events, uninstall: func(generation int64) hosthelper.UninstallResult {
		events = append(events, "uninstall")
		if generation != 10 {
			t.Fatalf("uninstall generation = %d, want 10", generation)
		}
		return hosthelper.UninstallResult{Status: hosthelper.UninstallStatusRemoved, Generation: generation, Removed: []string{"host-helper receipt"}, ReceiptRemoved: true}
	}}
	controller, err := NewHostRuntimeController(HostRuntimeControllerOptions{
		InstallationID: "installation-1", AuthorizedUID: 501,
		InstallMode: hosthelper.InstallModeSourceDevelopment, GOOS: "darwin",
		FilesystemRoot: t.TempDir(), RuntimeDir: t.TempDir(), State: store,
		DialHelper: func(context.Context, hosthelper.ClientOptions) (HostHelperClient, error) { return helper, nil },
		StartGateway: func(httpgateway.Options, net.Listener) (GatewayRuntime, error) {
			return &controllerGateway{closeEvents: &events}, nil
		},
		NewTCPManager: func() TCPRuntime { return &controllerTCP{closeEvents: &events} },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := controller.Activate(context.Background()); err != nil {
		t.Fatal(err)
	}
	events = nil
	result, err := controller.UninstallAdapter().QuiesceAndUninstall(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Removed, []string{"host-helper receipt"}) {
		t.Fatalf("result = %#v", result)
	}
	if got, want := events, []string{"gateway", "tcp", "save:10", "uninstall", "helper"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("uninstall order = %v, want %v", got, want)
	}
	if controller.IsActive() {
		t.Fatal("controller remained active after uninstall")
	}
}

func TestHostRuntimeControllerUninstallAdapterResumesAfterHelperReceiptsWereRemoved(t *testing.T) {
	root := t.TempDir()
	store := &controllerState{managed: state.ManagedHostState{
		Generation: 10,
		Hosts:      &state.ManagedHostReceipt{ReceiptID: "hosts", Generation: 9, ContentDigest: "sha256:hosts"},
		Loopback:   &state.ManagedHostReceipt{ReceiptID: "loopback", Generation: 9, ContentDigest: "sha256:loopback"},
	}}
	controller, err := NewHostRuntimeController(HostRuntimeControllerOptions{
		InstallationID: "installation-1", AuthorizedUID: 501,
		InstallMode: hosthelper.InstallModeSourceDevelopment, GOOS: "linux",
		FilesystemRoot: root, RuntimeDir: t.TempDir(), State: store,
		DialHelper: func(context.Context, hosthelper.ClientOptions) (HostHelperClient, error) {
			return nil, errors.New("helper socket is gone")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := controller.UninstallAdapter().QuiesceAndUninstall(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Removed, []string{"host-helper receipt"}) {
		t.Fatalf("resumed result = %#v", result)
	}
}

type controllerState struct {
	managed    state.ManagedHostState
	snapshots  map[domain.ID][]domain.Endpoint
	saveEvents *[]string
}

func (store *controllerState) ManagedHostState(context.Context, domain.ID) (state.ManagedHostState, error) {
	return store.managed, nil
}

func (store *controllerState) SaveManagedHostState(_ context.Context, _ domain.ID, desired state.ManagedHostState) error {
	store.managed = desired
	if store.saveEvents != nil {
		*store.saveEvents = append(*store.saveEvents, fmt.Sprintf("save:%d", desired.Generation))
	}
	return nil
}

func (store *controllerState) DesiredUpEndpoints(context.Context) (map[domain.ID][]domain.Endpoint, error) {
	if store.snapshots == nil {
		return map[domain.ID][]domain.Endpoint{}, nil
	}
	return store.snapshots, nil
}

type controllerHelper struct {
	inspection       hosthelper.InstallationInspection
	hostRequests     []hosthelper.HostsRequest
	loopbackRequests []hosthelper.LoopbackRequest
	listenerRequest  hosthelper.ListenerRequest
	listener         net.Listener
	closeEvents      *[]string
	uninstall        func(int64) hosthelper.UninstallResult
}

func (helper *controllerHelper) InspectInstallation(context.Context) (hosthelper.InstallationInspection, error) {
	return helper.inspection, nil
}

func (helper *controllerHelper) ReconcileHosts(_ context.Context, request hosthelper.HostsRequest) (hosthelper.ReconcileResponse, error) {
	helper.hostRequests = append(helper.hostRequests, request)
	return hosthelper.ReconcileResponse{ReceiptID: "hosts", Generation: request.Generation, ContentDigest: "sha256:hosts"}, nil
}

func (helper *controllerHelper) ReconcileLoopback(_ context.Context, request hosthelper.LoopbackRequest) (hosthelper.ReconcileResponse, error) {
	helper.loopbackRequests = append(helper.loopbackRequests, request)
	return hosthelper.ReconcileResponse{ReceiptID: "loopback", Generation: request.Generation, ContentDigest: "sha256:loopback"}, nil
}

func (helper *controllerHelper) AcquireListener(_ context.Context, request hosthelper.ListenerRequest) (net.Listener, hosthelper.ListenerResponse, error) {
	helper.listenerRequest = request
	if helper.listener == nil {
		helper.listener = stubListener{}
	}
	return helper.listener, hosthelper.ListenerResponse{ListenerID: request.ListenerID, Address: request.Address, Port: request.Port, Transport: request.Transport, ReceiptID: "hosts"}, nil
}

func (helper *controllerHelper) Close() {
	if helper.closeEvents != nil {
		*helper.closeEvents = append(*helper.closeEvents, "helper")
	}
}

func (helper *controllerHelper) Uninstall(_ context.Context, generation int64) (hosthelper.UninstallResult, error) {
	if helper.uninstall == nil {
		return hosthelper.UninstallResult{Status: hosthelper.UninstallStatusRemoved, Generation: generation, ReceiptRemoved: true}, nil
	}
	return helper.uninstall(generation), nil
}

type controllerGateway struct {
	reconciles  int
	closeEvents *[]string
}

func (gateway *controllerGateway) Reconcile(context.Context, []httpgateway.Route) error {
	gateway.reconciles++
	return nil
}

func (gateway *controllerGateway) Health(context.Context) error { return nil }

func (gateway *controllerGateway) Shutdown(context.Context) error {
	if gateway.closeEvents != nil {
		*gateway.closeEvents = append(*gateway.closeEvents, "gateway")
	}
	return nil
}

type controllerTCP struct {
	closeEvents *[]string
}

func (*controllerTCP) Add(context.Context, string, net.Listener, string) error { return nil }
func (*controllerTCP) SetUpstream(string, string) error                        { return errors.New("not found") }
func (*controllerTCP) Remove(string) error                                     { return nil }
func (*controllerTCP) Health(context.Context) error                            { return nil }
func (tcp *controllerTCP) Close() error {
	if tcp.closeEvents != nil {
		*tcp.closeEvents = append(*tcp.closeEvents, "tcp")
	}
	return nil
}

func validControllerInspection() hosthelper.InstallationInspection {
	return hosthelper.InstallationInspection{
		ProtocolVersion: hosthelper.ProtocolVersion, InstallMode: hosthelper.InstallModeSourceDevelopment,
		AuthorizedUID: 501, LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16").String(), HelperVersion: "test",
	}
}

var _ HostResolver = (*resolver.Resolver)(nil)
