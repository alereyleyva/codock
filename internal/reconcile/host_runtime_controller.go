package reconcile

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"sync"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
	httpgateway "github.com/alereyleyva/codock/internal/proxy/http"
	tcpproxy "github.com/alereyleyva/codock/internal/proxy/tcp"
	"github.com/alereyleyva/codock/internal/resolver"
	"github.com/alereyleyva/codock/internal/state"
)

const (
	httpGatewayListenerID = "http-gateway"
	httpGatewayAddress    = "127.0.0.1:80"
)

type HostHelperClient interface {
	HostResolverHelper
	ListenerAcquirer
	InspectInstallation(context.Context) (hosthelper.InstallationInspection, error)
	Uninstall(context.Context, int64) (hosthelper.UninstallResult, error)
	Close()
}

type HostResolverHelper interface {
	ReconcileLoopback(context.Context, hosthelper.LoopbackRequest) (hosthelper.ReconcileResponse, error)
	ReconcileHosts(context.Context, hosthelper.HostsRequest) (hosthelper.ReconcileResponse, error)
}

type GatewayRuntime interface {
	HTTPRouter
	Health(context.Context) error
	Shutdown(context.Context) error
}

type TCPRuntime interface {
	TCPRouter
	Health(context.Context) error
	Close() error
}

type HostRuntimeState interface {
	ManagedHostStateStore
	DesiredUpEndpoints(context.Context) (map[domain.ID][]domain.Endpoint, error)
}

type HostRuntimeControllerOptions struct {
	InstallationID string
	AuthorizedUID  int
	InstallMode    hosthelper.InstallMode
	GOOS           string
	FilesystemRoot string
	RuntimeDir     string
	State          HostRuntimeState
	DialHelper     func(context.Context, hosthelper.ClientOptions) (HostHelperClient, error)
	StartGateway   func(httpgateway.Options, net.Listener) (GatewayRuntime, error)
	NewTCPManager  func() TCPRuntime
	ReportTCPError func(string, error)
}

type HostRuntimeController struct {
	options             HostRuntimeControllerOptions
	mu                  sync.RWMutex
	active              *activeHostRuntime
	uninstall           *activeHostRuntime
	uninstallGeneration int64
	closed              bool
	problem             error
}

type activeHostRuntime struct {
	host    *ManagedHost
	helper  HostHelperClient
	gateway GatewayRuntime
	tcp     TCPRuntime
}

func NewHostRuntimeController(options HostRuntimeControllerOptions) (*HostRuntimeController, error) {
	if options.InstallationID == "" || options.AuthorizedUID < 0 || options.State == nil {
		return nil, errors.New("host runtime controller requires installation, authorized UID, and state")
	}
	if options.InstallMode != hosthelper.InstallModeRelease && options.InstallMode != hosthelper.InstallModeSourceDevelopment {
		return nil, errors.New("host runtime controller install mode is invalid")
	}
	if options.GOOS == "" {
		options.GOOS = goruntime.GOOS
	}
	if options.FilesystemRoot == "" {
		options.FilesystemRoot = "/"
	}
	if !filepath.IsAbs(options.RuntimeDir) || filepath.Clean(options.RuntimeDir) != options.RuntimeDir {
		return nil, errors.New("host runtime controller runtime directory must be clean and absolute")
	}
	if options.DialHelper == nil {
		options.DialHelper = func(ctx context.Context, clientOptions hosthelper.ClientOptions) (HostHelperClient, error) {
			return hosthelper.Dial(ctx, clientOptions)
		}
	}
	if options.StartGateway == nil {
		options.StartGateway = func(gatewayOptions httpgateway.Options, listener net.Listener) (GatewayRuntime, error) {
			return httpgateway.StartWithListener(gatewayOptions, listener)
		}
	}
	if options.NewTCPManager == nil {
		options.NewTCPManager = func() TCPRuntime { return tcpproxy.NewManager(options.ReportTCPError) }
	}
	return &HostRuntimeController{options: options, problem: errors.New("host runtime setup has not been activated")}, nil
}

func (controller *HostRuntimeController) Activate(ctx context.Context) (result error) {
	if ctx == nil {
		return errors.New("host runtime activation context is required")
	}
	controller.mu.Lock()
	defer controller.mu.Unlock()
	if controller.closed {
		return errors.New("host runtime controller is closed")
	}
	if controller.active != nil {
		return nil
	}

	_, helperPaths, err := hosthelper.LoadRuntimeProfile(hosthelper.RuntimeProfileOptions{
		GOOS: controller.options.GOOS, InstallMode: controller.options.InstallMode, FilesystemRoot: controller.options.FilesystemRoot,
	})
	if err != nil {
		return err
	}
	helper, err := controller.options.DialHelper(ctx, hosthelper.ClientOptions{
		SocketPath: helperPaths.SocketPath, InstallationID: controller.options.InstallationID, EnrolledUID: controller.options.AuthorizedUID,
	})
	if err != nil {
		return fmt.Errorf("connect to enrolled host helper: %w", err)
	}
	var gateway GatewayRuntime
	var tcp TCPRuntime
	defer func() {
		if result != nil {
			if gateway != nil {
				shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				gatewayErr := gateway.Shutdown(shutdownCtx)
				cancel()
				result = errors.Join(result, gatewayErr)
			}
			if tcp != nil {
				result = errors.Join(result, tcp.Close())
			}
			helper.Close()
		}
	}()
	inspection, err := helper.InspectInstallation(ctx)
	if err != nil {
		return fmt.Errorf("inspect enrolled host helper: %w", err)
	}
	if err := controller.validateInspection(inspection); err != nil {
		return err
	}
	snapshots, err := controller.options.State.DesiredUpEndpoints(ctx)
	if err != nil {
		return fmt.Errorf("load desired host endpoints: %w", err)
	}
	if err := validateDesiredEndpointSnapshots(snapshots); err != nil {
		return err
	}
	persisted, err := controller.options.State.ManagedHostState(ctx, domain.ID(controller.options.InstallationID))
	if err != nil {
		return err
	}
	generation := max(persisted.Generation, inspection.CurrentGenerations.Hosts, inspection.CurrentGenerations.Loopback) + 1
	resolverAdapter, err := resolver.New(controller.options.InstallationID, helper)
	if err != nil {
		return err
	}
	resolved, reconcileErr := resolverAdapter.Reconcile(ctx, generation, hostRecords(flattenEndpointSnapshots(snapshots)))
	durable := persisted
	durable.Generation = generation
	durable.Loopback = state.ManagedHostReceiptFromResponse(resolved.Loopback)
	durable.Hosts = state.ManagedHostReceiptFromResponse(resolved.Hosts)
	if err := controller.options.State.SaveManagedHostState(ctx, domain.ID(controller.options.InstallationID), durable); err != nil {
		return errors.Join(reconcileErr, err)
	}
	if reconcileErr != nil {
		return reconcileErr
	}

	listener, _, err := helper.AcquireListener(ctx, hosthelper.ListenerRequest{
		InstallationID: controller.options.InstallationID, Generation: generation,
		ListenerID: httpGatewayListenerID, Purpose: hosthelper.ListenerPurposeHTTPGateway,
		Address: "127.0.0.1", Port: 80, Transport: hosthelper.TransportTCP,
	})
	if err != nil {
		return fmt.Errorf("acquire HTTP gateway listener: %w", err)
	}
	gateway, err = controller.options.StartGateway(httpgateway.Options{
		ListenAddress:   httpGatewayAddress,
		AdminSocketPath: filepath.Join(controller.options.RuntimeDir, "caddy-admin.sock"),
		StoragePath:     filepath.Join(controller.options.RuntimeDir, "caddy-storage"),
	}, listener)
	if err != nil {
		_ = listener.Close()
		return err
	}
	tcp = controller.options.NewTCPManager()
	if tcp == nil {
		return errors.New("TCP runtime factory returned nil")
	}
	observer, err := NewProductionHostObserver(helper, gateway, tcp)
	if err != nil {
		return err
	}
	host, err := NewManagedHost(ManagedHostOptions{
		InstallationID: controller.options.InstallationID, Observer: observer, State: controller.options.State,
		Resolver: resolverAdapter, Listeners: helper, HTTP: gateway, TCP: tcp,
	})
	if err != nil {
		return err
	}
	if err := host.Hydrate(ctx, snapshots); err != nil {
		return err
	}
	if err := host.ReconcileHydrated(ctx); err != nil {
		return err
	}
	controller.active = &activeHostRuntime{host: host, helper: helper, gateway: gateway, tcp: tcp}
	controller.problem = nil
	return nil
}

func (controller *HostRuntimeController) validateInspection(inspection hosthelper.InstallationInspection) error {
	if inspection.ProtocolVersion != hosthelper.ProtocolVersion || inspection.InstallMode != controller.options.InstallMode ||
		inspection.AuthorizedUID != controller.options.AuthorizedUID || inspection.LoopbackCIDR != "127.80.0.0/16" || inspection.HelperVersion == "" {
		return errors.New("enrolled host helper does not match the daemon runtime profile")
	}
	return nil
}

func (controller *HostRuntimeController) IsActive() bool {
	controller.mu.RLock()
	defer controller.mu.RUnlock()
	return controller.active != nil && !controller.closed
}

func (controller *HostRuntimeController) Observe(ctx context.Context, subsystem Subsystem, request Request) error {
	controller.mu.RLock()
	defer controller.mu.RUnlock()
	if controller.active == nil {
		return controller.unavailableProblem()
	}
	return controller.active.host.Observe(ctx, subsystem, request)
}

func (controller *HostRuntimeController) GatewayHealth(ctx context.Context) error {
	controller.mu.RLock()
	defer controller.mu.RUnlock()
	if controller.active == nil {
		return controller.unavailableProblem()
	}
	return controller.active.host.GatewayHealth(ctx)
}

func (controller *HostRuntimeController) TCPHealth(ctx context.Context) error {
	controller.mu.RLock()
	defer controller.mu.RUnlock()
	if controller.active == nil {
		return controller.unavailableProblem()
	}
	return controller.active.host.TCPHealth(ctx)
}

func (controller *HostRuntimeController) LoopbackHealth(ctx context.Context) error {
	controller.mu.RLock()
	defer controller.mu.RUnlock()
	if controller.active == nil {
		return controller.unavailableProblem()
	}
	if controller.options.GOOS == "darwin" {
		_, err := controller.active.helper.InspectInstallation(ctx)
		return err
	}
	listener, err := net.Listen("tcp4", "127.80.255.254:0")
	if err != nil {
		return err
	}
	return listener.Close()
}

func (controller *HostRuntimeController) HelperHealth(ctx context.Context) error {
	controller.mu.RLock()
	defer controller.mu.RUnlock()
	if controller.active == nil {
		return controller.unavailableProblem()
	}
	_, err := controller.active.helper.InspectInstallation(ctx)
	return err
}

func (controller *HostRuntimeController) ReconcileResolver(ctx context.Context, request Request, endpoints []domain.Endpoint) error {
	controller.mu.RLock()
	defer controller.mu.RUnlock()
	if controller.active == nil {
		return controller.unavailableProblem()
	}
	return controller.active.host.ReconcileResolver(ctx, request, endpoints)
}

func (controller *HostRuntimeController) ReconcileHTTP(ctx context.Context, request Request, endpoints []domain.Endpoint) error {
	controller.mu.RLock()
	defer controller.mu.RUnlock()
	if controller.active == nil {
		return controller.unavailableProblem()
	}
	return controller.active.host.ReconcileHTTP(ctx, request, endpoints)
}

func (controller *HostRuntimeController) ReconcileTCP(ctx context.Context, request Request, endpoints []domain.Endpoint) error {
	controller.mu.RLock()
	defer controller.mu.RUnlock()
	if controller.active == nil {
		return controller.unavailableProblem()
	}
	return controller.active.host.ReconcileTCP(ctx, request, endpoints)
}

func (controller *HostRuntimeController) Reachability(ctx context.Context, request Request, endpoints []domain.Endpoint) map[domain.ID]error {
	controller.mu.RLock()
	defer controller.mu.RUnlock()
	if controller.active == nil {
		problem := controller.unavailableProblem()
		failures := make(map[domain.ID]error, len(endpoints))
		for _, endpoint := range endpoints {
			failures[endpoint.ID] = problem
		}
		return failures
	}
	return controller.active.host.Reachability(ctx, request, endpoints)
}

func (controller *HostRuntimeController) WithdrawEnvironment(ctx context.Context, request Request, endpoints []domain.Endpoint) error {
	controller.mu.RLock()
	defer controller.mu.RUnlock()
	if controller.active == nil {
		return controller.unavailableProblem()
	}
	return controller.active.host.WithdrawEnvironment(ctx, request, endpoints)
}

func (controller *HostRuntimeController) Close() error {
	if controller == nil {
		return nil
	}
	controller.mu.Lock()
	defer controller.mu.Unlock()
	if controller.closed {
		return nil
	}
	controller.closed = true
	active := controller.active
	controller.active = nil
	uninstall := controller.uninstall
	controller.uninstall = nil
	controller.problem = errors.New("host runtime controller is closed")
	if active == nil && uninstall == nil {
		return nil
	}
	if active == nil {
		uninstall.helper.Close()
		return nil
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	gatewayErr := active.gateway.Shutdown(shutdownCtx)
	tcpErr := active.tcp.Close()
	active.helper.Close()
	return errors.Join(gatewayErr, tcpErr)
}

type hostRuntimeUninstallAdapter struct {
	controller *HostRuntimeController
}

func (controller *HostRuntimeController) UninstallAdapter() HostUninstallAdapter {
	return hostRuntimeUninstallAdapter{controller: controller}
}

func (adapter hostRuntimeUninstallAdapter) QuiesceAndUninstall(ctx context.Context) (HelperUninstallResult, error) {
	if adapter.controller == nil || ctx == nil {
		return HelperUninstallResult{}, errors.New("host runtime uninstall adapter and context are required")
	}
	controller := adapter.controller
	controller.mu.Lock()
	defer controller.mu.Unlock()
	if controller.closed {
		return HelperUninstallResult{}, errors.New("host runtime controller is closed")
	}
	active := controller.uninstall
	if active == nil {
		active = controller.active
		if active == nil {
			persisted, err := controller.options.State.ManagedHostState(ctx, domain.ID(controller.options.InstallationID))
			if err != nil {
				return HelperUninstallResult{}, err
			}
			_, helperPaths, err := hosthelper.LoadRuntimeProfile(hosthelper.RuntimeProfileOptions{
				GOOS: controller.options.GOOS, InstallMode: controller.options.InstallMode, FilesystemRoot: controller.options.FilesystemRoot,
			})
			if err != nil {
				return HelperUninstallResult{}, err
			}
			helper, err := controller.options.DialHelper(ctx, hosthelper.ClientOptions{
				SocketPath: helperPaths.SocketPath, InstallationID: controller.options.InstallationID, EnrolledUID: controller.options.AuthorizedUID,
			})
			if err != nil {
				if uninstallWasReceiptVerified(persisted, helperPaths) {
					return HelperUninstallResult{Removed: []string{"host-helper receipt"}}, nil
				}
				return HelperUninstallResult{}, fmt.Errorf("connect to enrolled host helper for uninstall: %w", err)
			}
			active = &activeHostRuntime{helper: helper}
			controller.uninstall = active
			controller.problem = errors.New("host runtime is quiesced for uninstall")
		} else {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			gatewayErr := active.gateway.Shutdown(shutdownCtx)
			cancel()
			tcpErr := active.tcp.Close()
			if err := errors.Join(gatewayErr, tcpErr); err != nil {
				return HelperUninstallResult{}, fmt.Errorf("quiesce host runtime: %w", err)
			}
			controller.active = nil
			controller.uninstall = active
			controller.problem = errors.New("host runtime is quiesced for uninstall")
		}
	}

	generation := controller.uninstallGeneration
	if generation == 0 {
		persisted, err := controller.options.State.ManagedHostState(ctx, domain.ID(controller.options.InstallationID))
		if err != nil {
			return HelperUninstallResult{}, err
		}
		inspection, err := active.helper.InspectInstallation(ctx)
		if err != nil {
			return HelperUninstallResult{}, err
		}
		receiptGeneration := max(managedReceiptGeneration(persisted.Hosts), managedReceiptGeneration(persisted.Loopback), inspection.CurrentGenerations.Hosts, inspection.CurrentGenerations.Loopback)
		generation = persisted.Generation
		if generation <= receiptGeneration {
			generation = receiptGeneration + 1
			persisted.Generation = generation
			if err := controller.options.State.SaveManagedHostState(ctx, domain.ID(controller.options.InstallationID), persisted); err != nil {
				return HelperUninstallResult{}, err
			}
		}
		controller.uninstallGeneration = generation
	}
	result, err := active.helper.Uninstall(ctx, generation)
	if err != nil {
		return HelperUninstallResult{}, err
	}
	active.helper.Close()
	controller.uninstall = nil
	mapped := HelperUninstallResult{Removed: append([]string(nil), result.Removed...)}
	for _, conflict := range result.Conflicts {
		mapped.ResidualActions = append(mapped.ResidualActions, ResidualAction{
			Resource: conflict.Resource, Message: conflict.Message, Remediation: conflict.Remediation,
		})
	}
	return mapped, nil
}

func managedReceiptGeneration(receipt *state.ManagedHostReceipt) int64 {
	if receipt == nil {
		return 0
	}
	return receipt.Generation
}

func uninstallWasReceiptVerified(persisted state.ManagedHostState, paths hosthelper.RuntimePaths) bool {
	receiptGeneration := max(managedReceiptGeneration(persisted.Hosts), managedReceiptGeneration(persisted.Loopback))
	if persisted.Generation <= receiptGeneration {
		return false
	}
	for _, path := range []string{paths.EnrollmentReceiptPath, paths.ReceiptPath} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return true
}

func (controller *HostRuntimeController) unavailableProblem() error {
	if controller.problem != nil {
		return controller.problem
	}
	return errors.New("host runtime is unavailable")
}

func flattenEndpointSnapshots(snapshots map[domain.ID][]domain.Endpoint) []domain.Endpoint {
	endpoints := make([]domain.Endpoint, 0)
	for _, snapshot := range snapshots {
		endpoints = append(endpoints, snapshot...)
	}
	sort.Slice(endpoints, func(left, right int) bool { return endpoints[left].ID < endpoints[right].ID })
	return endpoints
}

func validateDesiredEndpointSnapshots(snapshots map[domain.ID][]domain.Endpoint) error {
	for environmentID, endpoints := range snapshots {
		if _, err := endpointSnapshot(environmentID, endpoints); err != nil {
			return fmt.Errorf("validate desired host endpoints: %w", err)
		}
	}
	return nil
}

type ProductionHostObserver struct {
	helper  HostHelperClient
	gateway GatewayRuntime
	tcp     TCPRuntime
}

func NewProductionHostObserver(helper HostHelperClient, gateway GatewayRuntime, tcp TCPRuntime) (*ProductionHostObserver, error) {
	if helper == nil || gateway == nil || tcp == nil {
		return nil, errors.New("production host observer requires helper, gateway, and TCP runtime")
	}
	return &ProductionHostObserver{helper: helper, gateway: gateway, tcp: tcp}, nil
}

func (observer *ProductionHostObserver) Observe(ctx context.Context, subsystem Subsystem, _ Request) error {
	if _, err := observer.helper.InspectInstallation(ctx); err != nil {
		return err
	}
	switch subsystem {
	case SubsystemHTTP:
		return observer.gateway.Health(ctx)
	case SubsystemTCP:
		return observer.tcp.Health(ctx)
	default:
		return nil
	}
}

func (observer *ProductionHostObserver) InspectInstallation(ctx context.Context) (hosthelper.InstallationInspection, error) {
	return observer.helper.InspectInstallation(ctx)
}

func (observer *ProductionHostObserver) GatewayHealth(ctx context.Context) error {
	return observer.gateway.Health(ctx)
}

func (observer *ProductionHostObserver) TCPHealth(ctx context.Context) error {
	return observer.tcp.Health(ctx)
}

var _ HostRuntime = (*HostRuntimeController)(nil)
var _ HostHealth = (*HostRuntimeController)(nil)
