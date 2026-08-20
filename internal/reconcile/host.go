package reconcile

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
	httpgateway "github.com/alereyleyva/codock/internal/proxy/http"
	tcpproxy "github.com/alereyleyva/codock/internal/proxy/tcp"
	"github.com/alereyleyva/codock/internal/resolver"
	"github.com/alereyleyva/codock/internal/state"
)

type HostObserver interface {
	Observe(context.Context, Subsystem, Request) error
	InspectInstallation(context.Context) (hosthelper.InstallationInspection, error)
	GatewayHealth(context.Context) error
	TCPHealth(context.Context) error
}

type HostHealth interface {
	GatewayHealth(context.Context) error
	TCPHealth(context.Context) error
}

type ManagedHostStateStore interface {
	ManagedHostState(context.Context, domain.ID) (state.ManagedHostState, error)
	SaveManagedHostState(context.Context, domain.ID, state.ManagedHostState) error
}

type HostResolver interface {
	Reconcile(context.Context, int64, []hosthelper.HostRecord) (resolver.Result, error)
}

type ListenerAcquirer interface {
	AcquireListener(context.Context, hosthelper.ListenerRequest) (net.Listener, hosthelper.ListenerResponse, error)
}

type HTTPRouter interface {
	Reconcile(context.Context, []httpgateway.Route) error
}

type TCPRouter interface {
	Add(context.Context, string, net.Listener, string) error
	SetUpstream(string, string) error
	Remove(string) error
}

type ManagedHostOptions struct {
	InstallationID string
	Observer       HostObserver
	State          ManagedHostStateStore
	Resolver       HostResolver
	Listeners      ListenerAcquirer
	HTTP           HTTPRouter
	TCP            TCPRouter
}

type ManagedHost struct {
	installationID string
	observer       HostObserver
	state          ManagedHostStateStore
	resolver       HostResolver
	listeners      ListenerAcquirer
	http           HTTPRouter
	tcp            TCPRouter
	mu             sync.Mutex
	initialized    bool
	generation     int64
	persisted      state.ManagedHostState
	snapshots      map[domain.ID]map[domain.ID]domain.Endpoint
	activeTCP      map[domain.ID]struct{}
}

func NewManagedHost(options ManagedHostOptions) (*ManagedHost, error) {
	if options.InstallationID == "" || options.Observer == nil || options.State == nil || options.Resolver == nil || options.Listeners == nil || options.HTTP == nil || options.TCP == nil {
		return nil, errors.New("managed host requires installation, observer, state, resolver, listeners, HTTP, and TCP adapters")
	}
	return &ManagedHost{
		installationID: options.InstallationID, observer: options.Observer, resolver: options.Resolver,
		state: options.State, listeners: options.Listeners, http: options.HTTP, tcp: options.TCP,
		snapshots: make(map[domain.ID]map[domain.ID]domain.Endpoint), activeTCP: make(map[domain.ID]struct{}),
	}, nil
}

func (host *ManagedHost) Observe(ctx context.Context, subsystem Subsystem, request Request) error {
	return host.observer.Observe(ctx, subsystem, request)
}

func (host *ManagedHost) GatewayHealth(ctx context.Context) error {
	return host.observer.GatewayHealth(ctx)
}

func (host *ManagedHost) TCPHealth(ctx context.Context) error {
	return host.observer.TCPHealth(ctx)
}

func (host *ManagedHost) Hydrate(ctx context.Context, snapshots map[domain.ID][]domain.Endpoint) error {
	host.mu.Lock()
	defer host.mu.Unlock()
	if err := host.initialize(ctx); err != nil {
		return err
	}
	hydrated := make(map[domain.ID]map[domain.ID]domain.Endpoint, len(snapshots))
	for environmentID, endpoints := range snapshots {
		desired, err := endpointSnapshot(environmentID, endpoints)
		if err != nil {
			return err
		}
		hydrated[environmentID] = desired
	}
	host.snapshots = hydrated
	return nil
}

func (host *ManagedHost) ReconcileHydrated(ctx context.Context) error {
	host.mu.Lock()
	defer host.mu.Unlock()
	if err := host.initialize(ctx); err != nil {
		return err
	}
	routes, err := host.httpRoutes()
	if err != nil {
		return err
	}
	if err := host.http.Reconcile(ctx, routes); err != nil {
		return err
	}
	return host.reconcileTCP(ctx)
}

func (host *ManagedHost) ReconcileResolver(ctx context.Context, request Request, endpoints []domain.Endpoint) error {
	host.mu.Lock()
	defer host.mu.Unlock()
	if err := host.initialize(ctx); err != nil {
		return err
	}
	if err := host.replaceSnapshot(request.EnvironmentID, endpoints); err != nil {
		return err
	}
	return host.reconcileResolver(ctx)
}

func (host *ManagedHost) ReconcileHTTP(ctx context.Context, request Request, endpoints []domain.Endpoint) error {
	host.mu.Lock()
	defer host.mu.Unlock()
	if err := host.initialize(ctx); err != nil {
		return err
	}
	if err := host.replaceSnapshot(request.EnvironmentID, endpoints); err != nil {
		return err
	}
	routes, err := host.httpRoutes()
	if err != nil {
		return err
	}
	return host.http.Reconcile(ctx, routes)
}

func (host *ManagedHost) ReconcileTCP(ctx context.Context, request Request, endpoints []domain.Endpoint) error {
	host.mu.Lock()
	defer host.mu.Unlock()
	if err := host.initialize(ctx); err != nil {
		return err
	}
	if err := host.replaceSnapshot(request.EnvironmentID, endpoints); err != nil {
		return err
	}
	return host.reconcileTCP(ctx)
}

func (host *ManagedHost) Reachability(ctx context.Context, _ Request, endpoints []domain.Endpoint) map[domain.ID]error {
	failures := make(map[domain.ID]error)
	client := &http.Client{Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	for _, endpoint := range endpoints {
		address := net.JoinHostPort(endpoint.PublicIP.String(), strconv.Itoa(endpoint.PublicPort))
		if endpoint.Kind == domain.EndpointKindHTTP {
			var response *http.Response
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/", nil)
			if err == nil {
				request.Host = endpoint.Hostname
				response, err = client.Do(request)
				if response != nil {
					_ = response.Body.Close()
				}
			}
			if err != nil || response == nil || response.StatusCode >= http.StatusBadGateway {
				failures[endpoint.ID] = errors.New("HTTP endpoint reachability failed")
			}
			continue
		}
		connection, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp4", address)
		if err == nil {
			_ = connection.Close()
		} else {
			failures[endpoint.ID] = err
		}
	}
	return failures
}

func (host *ManagedHost) WithdrawEnvironment(ctx context.Context, request Request, endpoints []domain.Endpoint) error {
	host.mu.Lock()
	defer host.mu.Unlock()
	if err := host.initialize(ctx); err != nil {
		return err
	}
	target := host.snapshots[request.EnvironmentID]
	if target == nil {
		var err error
		target, err = endpointSnapshot(request.EnvironmentID, endpoints)
		if err != nil {
			return err
		}
	}
	for _, endpoint := range target {
		if _, active := host.activeTCP[endpoint.ID]; active {
			if err := host.tcp.Remove(string(endpoint.ID)); err != nil && !errors.Is(err, tcpproxy.ErrProxyNotFound) {
				return err
			}
			delete(host.activeTCP, endpoint.ID)
		}
	}
	delete(host.snapshots, request.EnvironmentID)
	if err := host.reconcileResolver(ctx); err != nil {
		return err
	}
	routes, err := host.httpRoutes()
	if err != nil {
		return err
	}
	return host.http.Reconcile(ctx, routes)
}

func (host *ManagedHost) initialize(ctx context.Context) error {
	if host.initialized {
		return nil
	}
	persisted, err := host.state.ManagedHostState(ctx, domain.ID(host.installationID))
	if err != nil {
		return err
	}
	inspection, err := host.observer.InspectInstallation(ctx)
	if err != nil {
		return err
	}
	host.persisted = persisted
	host.generation = max(persisted.Generation, inspection.CurrentGenerations.Hosts, inspection.CurrentGenerations.Loopback)
	host.initialized = true
	return nil
}

func (host *ManagedHost) replaceSnapshot(environmentID domain.ID, endpoints []domain.Endpoint) error {
	desired, err := endpointSnapshot(environmentID, endpoints)
	if err != nil {
		return err
	}
	host.snapshots[environmentID] = desired
	return nil
}

func endpointSnapshot(environmentID domain.ID, endpoints []domain.Endpoint) (map[domain.ID]domain.Endpoint, error) {
	if environmentID == "" {
		return nil, errors.New("managed host environment ID is required")
	}
	desired := make(map[domain.ID]domain.Endpoint, len(endpoints))
	for _, endpoint := range endpoints {
		if endpoint.ID == "" || endpoint.EnvironmentID != environmentID {
			return nil, errors.New("managed host endpoint snapshot has inconsistent ownership")
		}
		desired[endpoint.ID] = endpoint
	}
	return desired, nil
}

func (host *ManagedHost) desiredEndpoints() []domain.Endpoint {
	endpoints := make([]domain.Endpoint, 0)
	for _, snapshot := range host.snapshots {
		for _, endpoint := range snapshot {
			endpoints = append(endpoints, endpoint)
		}
	}
	sort.Slice(endpoints, func(left, right int) bool { return endpoints[left].ID < endpoints[right].ID })
	return endpoints
}

func (host *ManagedHost) reconcileResolver(ctx context.Context) error {
	generation := host.generation + 1
	result, reconcileErr := host.resolver.Reconcile(ctx, generation, hostRecords(host.desiredEndpoints()))
	desiredState := host.persisted
	desiredState.Generation = generation
	if receipt := state.ManagedHostReceiptFromResponse(result.Loopback); receipt != nil {
		desiredState.Loopback = receipt
	}
	if receipt := state.ManagedHostReceiptFromResponse(result.Hosts); receipt != nil {
		desiredState.Hosts = receipt
	}
	if err := host.state.SaveManagedHostState(ctx, domain.ID(host.installationID), desiredState); err != nil {
		return errors.Join(reconcileErr, err)
	}
	host.persisted = desiredState
	host.generation = generation
	return reconcileErr
}

func hostRecords(endpoints []domain.Endpoint) []hosthelper.HostRecord {
	records := make([]hosthelper.HostRecord, 0, len(endpoints))
	for _, endpoint := range endpoints {
		record := hosthelper.HostRecord{Address: endpoint.PublicIP.String(), Hostname: endpoint.Hostname}
		if endpoint.Kind == domain.EndpointKindTCP {
			record.ListenerID = "endpoint:" + string(endpoint.ID)
			record.PublicPort = endpoint.PublicPort
			record.Transport = hosthelper.TransportTCP
		}
		records = append(records, record)
	}
	return records
}

func (host *ManagedHost) httpRoutes() ([]httpgateway.Route, error) {
	routes := make([]httpgateway.Route, 0)
	for _, endpoint := range host.desiredEndpoints() {
		if endpoint.Kind != domain.EndpointKindHTTP {
			continue
		}
		if err := validateEndpointBinding(endpoint); err != nil {
			return nil, err
		}
		routes = append(routes, httpgateway.Route{Hostname: endpoint.Hostname, Upstream: netip.AddrPortFrom(*endpoint.UpstreamHostIP, uint16(endpoint.UpstreamHostPort))})
	}
	return routes, nil
}

func (host *ManagedHost) reconcileTCP(ctx context.Context) error {
	desired := make(map[domain.ID]domain.Endpoint)
	for _, endpoint := range host.desiredEndpoints() {
		if endpoint.Kind == domain.EndpointKindTCP {
			desired[endpoint.ID] = endpoint
		}
	}
	for endpointID := range host.activeTCP {
		if _, exists := desired[endpointID]; exists {
			continue
		}
		if err := host.tcp.Remove(string(endpointID)); err != nil && !errors.Is(err, tcpproxy.ErrProxyNotFound) {
			return err
		}
		delete(host.activeTCP, endpointID)
	}
	endpointIDs := make([]domain.ID, 0, len(desired))
	for endpointID := range desired {
		endpointIDs = append(endpointIDs, endpointID)
	}
	sort.Slice(endpointIDs, func(left, right int) bool { return endpointIDs[left] < endpointIDs[right] })
	for _, endpointID := range endpointIDs {
		endpoint := desired[endpointID]
		if err := validateEndpointBinding(endpoint); err != nil {
			return err
		}
		upstream := net.JoinHostPort(endpoint.UpstreamHostIP.String(), strconv.Itoa(endpoint.UpstreamHostPort))
		if _, exists := host.activeTCP[endpoint.ID]; exists {
			err := host.tcp.SetUpstream(string(endpoint.ID), upstream)
			if err == nil {
				continue
			}
			if !errors.Is(err, tcpproxy.ErrProxyNotFound) {
				return err
			}
			delete(host.activeTCP, endpoint.ID)
		}
		listener, _, err := host.listeners.AcquireListener(ctx, hosthelper.ListenerRequest{
			InstallationID: host.installationID, Generation: host.generation,
			ListenerID: "endpoint:" + string(endpoint.ID), Purpose: hosthelper.ListenerPurposeTCPEndpoint,
			Address: endpoint.PublicIP.String(), Port: endpoint.PublicPort, Transport: hosthelper.TransportTCP, Hostname: endpoint.Hostname,
		})
		if err != nil {
			return err
		}
		if err := host.tcp.Add(ctx, string(endpoint.ID), listener, upstream); err != nil {
			_ = listener.Close()
			return err
		}
		host.activeTCP[endpoint.ID] = struct{}{}
	}
	return nil
}

func validateEndpointBinding(endpoint domain.Endpoint) error {
	if !endpoint.PublicIP.IsValid() || !endpoint.PublicIP.IsLoopback() || endpoint.UpstreamHostIP == nil || !endpoint.UpstreamHostIP.IsValid() || !endpoint.UpstreamHostIP.IsLoopback() || endpoint.UpstreamHostPort < 1 || endpoint.UpstreamHostPort > 65535 {
		return fmt.Errorf("endpoint %q must use loopback public and upstream bindings", endpoint.LogicalName)
	}
	return nil
}

type UnavailableHostRuntime struct {
	problem error
}

func NewUnavailableHostRuntime(problem error) *UnavailableHostRuntime {
	if problem == nil {
		problem = errors.New("the enrolled host helper and port 80 gateway are unavailable")
	}
	return &UnavailableHostRuntime{problem: problem}
}

func (host *UnavailableHostRuntime) Observe(context.Context, Subsystem, Request) error {
	return host.problem
}

func (host *UnavailableHostRuntime) GatewayHealth(context.Context) error {
	return host.problem
}

func (host *UnavailableHostRuntime) TCPHealth(context.Context) error {
	return host.problem
}

func (host *UnavailableHostRuntime) ReconcileResolver(context.Context, Request, []domain.Endpoint) error {
	return host.problem
}

func (host *UnavailableHostRuntime) ReconcileHTTP(context.Context, Request, []domain.Endpoint) error {
	return host.problem
}

func (host *UnavailableHostRuntime) ReconcileTCP(context.Context, Request, []domain.Endpoint) error {
	return host.problem
}

func (host *UnavailableHostRuntime) Reachability(_ context.Context, _ Request, endpoints []domain.Endpoint) map[domain.ID]error {
	failures := make(map[domain.ID]error, len(endpoints))
	for _, endpoint := range endpoints {
		failures[endpoint.ID] = host.problem
	}
	return failures
}

func (host *UnavailableHostRuntime) WithdrawEnvironment(context.Context, Request, []domain.Endpoint) error {
	return host.problem
}

var _ TCPRouter = (*tcpproxy.Manager)(nil)
