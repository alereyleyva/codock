package reconcile

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
	httpgateway "github.com/alereyleyva/codock/internal/proxy/http"
	tcpproxy "github.com/alereyleyva/codock/internal/proxy/tcp"
	"github.com/alereyleyva/codock/internal/resolver"
	"github.com/alereyleyva/codock/internal/state"
)

func TestManagedHostRestartsAboveDurableAndHelperGeneration(t *testing.T) {
	ctx := context.Background()
	persistence := &recordingHostState{current: state.ManagedHostState{Generation: 5}}
	observer := &recordingHostObserver{inspection: hosthelper.InstallationInspection{CurrentGenerations: hosthelper.InstallationGenerations{Hosts: 8, Loopback: 7}}}
	resolverAdapter := newRecordingResolver()
	host := newTestManagedHost(t, observer, persistence, resolverAdapter, newRecordingTCP())

	if err := host.Hydrate(ctx, nil); err != nil {
		t.Fatalf("hydrate managed host: %v", err)
	}
	if err := host.ReconcileResolver(ctx, hostRequest("environment-1"), []domain.Endpoint{hostEndpoint("environment-1", "web", domain.EndpointKindHTTP)}); err != nil {
		t.Fatalf("first resolver reconciliation: %v", err)
	}
	if got := resolverAdapter.lastGeneration(); got != 9 {
		t.Fatalf("first resolver generation = %d, want 9", got)
	}

	restartedResolver := newRecordingResolver()
	restarted := newTestManagedHost(t, observer, persistence, restartedResolver, newRecordingTCP())
	if err := restarted.Hydrate(ctx, nil); err != nil {
		t.Fatalf("hydrate restarted managed host: %v", err)
	}
	if err := restarted.ReconcileResolver(ctx, hostRequest("environment-1"), []domain.Endpoint{hostEndpoint("environment-1", "web", domain.EndpointKindHTTP)}); err != nil {
		t.Fatalf("restarted resolver reconciliation: %v", err)
	}
	if got := restartedResolver.lastGeneration(); got != 10 {
		t.Fatalf("restarted resolver generation = %d, want 10", got)
	}
}

func TestManagedHostPersistsResolverReceiptsBeforeAdvancing(t *testing.T) {
	ctx := context.Background()
	persistence := &recordingHostState{saveErr: errors.New("disk unavailable")}
	resolverAdapter := newRecordingResolver()
	host := newTestManagedHost(t, &recordingHostObserver{}, persistence, resolverAdapter, newRecordingTCP())
	if err := host.Hydrate(ctx, nil); err != nil {
		t.Fatal(err)
	}

	err := host.ReconcileResolver(ctx, hostRequest("environment-1"), []domain.Endpoint{hostEndpoint("environment-1", "web", domain.EndpointKindHTTP)})
	if !errors.Is(err, persistence.saveErr) {
		t.Fatalf("resolver persistence error = %v", err)
	}
	persistence.saveErr = nil
	if err := host.ReconcileResolver(ctx, hostRequest("environment-1"), []domain.Endpoint{hostEndpoint("environment-1", "web", domain.EndpointKindHTTP)}); err != nil {
		t.Fatal(err)
	}
	if got := resolverAdapter.generations; len(got) != 2 || got[0] != 1 || got[1] != 1 {
		t.Fatalf("resolver generations = %v, want [1 1]", got)
	}
	if persistence.saved.Loopback == nil || persistence.saved.Hosts == nil {
		t.Fatalf("persisted resolver state = %+v", persistence.saved)
	}
}

func TestManagedHostUsesPerEnvironmentDesiredSnapshots(t *testing.T) {
	ctx := context.Background()
	resolverAdapter := newRecordingResolver()
	httpAdapter := &recordingHTTP{}
	host := newTestManagedHostWithHTTP(t, &recordingHostObserver{}, &recordingHostState{}, resolverAdapter, httpAdapter, newRecordingTCP())
	if err := host.Hydrate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	environmentOneHTTP := hostEndpoint("environment-1", "web", domain.EndpointKindHTTP)
	environmentOneTCP := hostEndpoint("environment-1", "db", domain.EndpointKindTCP)
	environmentTwoHTTP := hostEndpoint("environment-2", "api", domain.EndpointKindHTTP)

	for _, desired := range []struct {
		environment domain.ID
		endpoints   []domain.Endpoint
	}{{"environment-1", []domain.Endpoint{environmentOneHTTP, environmentOneTCP}}, {"environment-2", []domain.Endpoint{environmentTwoHTTP}}, {"environment-1", []domain.Endpoint{environmentOneHTTP}}} {
		request := hostRequest(desired.environment)
		if err := host.ReconcileResolver(ctx, request, desired.endpoints); err != nil {
			t.Fatal(err)
		}
		if err := host.ReconcileHTTP(ctx, request, desired.endpoints); err != nil {
			t.Fatal(err)
		}
	}

	if got, want := resolverAdapter.lastHostnames(), []string{environmentOneHTTP.Hostname, environmentTwoHTTP.Hostname}; !equalStrings(got, want) {
		t.Fatalf("resolver hostnames = %v, want %v", got, want)
	}
	if got, want := httpAdapter.lastHostnames(), []string{environmentOneHTTP.Hostname, environmentTwoHTTP.Hostname}; !equalStrings(got, want) {
		t.Fatalf("HTTP routes = %v, want %v", got, want)
	}
}

func TestManagedHostRemovesOmittedTCPListeners(t *testing.T) {
	ctx := context.Background()
	tcpAdapter := newRecordingTCP()
	host := newTestManagedHost(t, &recordingHostObserver{}, &recordingHostState{}, newRecordingResolver(), tcpAdapter)
	if err := host.Hydrate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	request := hostRequest("environment-1")
	tcpEndpoint := hostEndpoint("environment-1", "db", domain.EndpointKindTCP)
	if err := host.ReconcileTCP(ctx, request, []domain.Endpoint{tcpEndpoint}); err != nil {
		t.Fatal(err)
	}
	if err := host.ReconcileTCP(ctx, request, nil); err != nil {
		t.Fatal(err)
	}
	if got := tcpAdapter.removed; len(got) != 1 || got[0] != string(tcpEndpoint.ID) {
		t.Fatalf("removed TCP proxies = %v", got)
	}
}

func TestManagedHostDownOnlyWithdrawsTargetEnvironment(t *testing.T) {
	ctx := context.Background()
	resolverAdapter := newRecordingResolver()
	httpAdapter := &recordingHTTP{}
	tcpAdapter := newRecordingTCP()
	host := newTestManagedHostWithHTTP(t, &recordingHostObserver{}, &recordingHostState{}, resolverAdapter, httpAdapter, tcpAdapter)
	environmentOne := []domain.Endpoint{hostEndpoint("environment-1", "web", domain.EndpointKindHTTP), hostEndpoint("environment-1", "db", domain.EndpointKindTCP)}
	environmentTwo := []domain.Endpoint{hostEndpoint("environment-2", "api", domain.EndpointKindHTTP), hostEndpoint("environment-2", "cache", domain.EndpointKindTCP)}
	if err := host.Hydrate(ctx, map[domain.ID][]domain.Endpoint{"environment-1": environmentOne, "environment-2": environmentTwo}); err != nil {
		t.Fatal(err)
	}
	if err := host.ReconcileTCP(ctx, hostRequest("environment-1"), environmentOne); err != nil {
		t.Fatal(err)
	}
	if err := host.WithdrawEnvironment(ctx, hostRequest("environment-1"), environmentOne); err != nil {
		t.Fatal(err)
	}

	if got, want := resolverAdapter.lastHostnames(), endpointHostnames(environmentTwo); !equalStrings(got, want) {
		t.Fatalf("resolver hostnames after down = %v, want %v", got, want)
	}
	if got, want := httpAdapter.lastHostnames(), []string{environmentTwo[0].Hostname}; !equalStrings(got, want) {
		t.Fatalf("HTTP routes after down = %v, want %v", got, want)
	}
	if len(tcpAdapter.removed) != 1 || tcpAdapter.removed[0] != string(environmentOne[1].ID) {
		t.Fatalf("removed TCP proxies = %v", tcpAdapter.removed)
	}
	if _, exists := tcpAdapter.active[string(environmentTwo[1].ID)]; !exists {
		t.Fatal("other environment TCP proxy was removed")
	}
}

func TestManagedHostHydratesDesiredEndpointsBeforeReconciliation(t *testing.T) {
	ctx := context.Background()
	httpAdapter := &recordingHTTP{}
	tcpAdapter := newRecordingTCP()
	host := newTestManagedHostWithHTTP(t, &recordingHostObserver{}, &recordingHostState{}, newRecordingResolver(), httpAdapter, tcpAdapter)
	environmentOne := []domain.Endpoint{hostEndpoint("environment-1", "web", domain.EndpointKindHTTP)}
	environmentTwo := []domain.Endpoint{hostEndpoint("environment-2", "cache", domain.EndpointKindTCP)}
	if err := host.Hydrate(ctx, map[domain.ID][]domain.Endpoint{"environment-1": environmentOne, "environment-2": environmentTwo}); err != nil {
		t.Fatal(err)
	}
	if err := host.ReconcileHTTP(ctx, hostRequest("environment-1"), environmentOne); err != nil {
		t.Fatal(err)
	}
	if err := host.ReconcileTCP(ctx, hostRequest("environment-1"), environmentOne); err != nil {
		t.Fatal(err)
	}
	if got := httpAdapter.lastHostnames(); !equalStrings(got, []string{environmentOne[0].Hostname}) {
		t.Fatalf("hydrated HTTP routes = %v", got)
	}
	if _, exists := tcpAdapter.active[string(environmentTwo[0].ID)]; !exists {
		t.Fatal("hydrated TCP endpoint was not started")
	}
}

func TestManagedHostConcurrentEnvironmentSnapshots(t *testing.T) {
	ctx := context.Background()
	resolverAdapter := newRecordingResolver()
	host := newTestManagedHost(t, &recordingHostObserver{}, &recordingHostState{}, resolverAdapter, newRecordingTCP())
	if err := host.Hydrate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var wait sync.WaitGroup
	for _, environmentID := range []domain.ID{"environment-1", "environment-2"} {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			endpoint := hostEndpoint(environmentID, "web", domain.EndpointKindHTTP)
			if err := host.ReconcileResolver(ctx, hostRequest(environmentID), []domain.Endpoint{endpoint}); err != nil {
				t.Errorf("reconcile %s: %v", environmentID, err)
			}
		}()
	}
	close(start)
	wait.Wait()
	if got := resolverAdapter.lastHostnames(); len(got) != 2 {
		t.Fatalf("concurrent resolver hostnames = %v", got)
	}
}

func TestManagedHostReacquiresMissingTCPProxy(t *testing.T) {
	ctx := context.Background()
	tcpAdapter := newRecordingTCP()
	listeners := &recordingListeners{}
	host, err := NewManagedHost(ManagedHostOptions{
		InstallationID: "installation-1", Observer: &recordingHostObserver{}, State: &recordingHostState{},
		Resolver: newRecordingResolver(), Listeners: listeners, HTTP: &recordingHTTP{}, TCP: tcpAdapter,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := host.Hydrate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	request := hostRequest("environment-1")
	endpoint := hostEndpoint("environment-1", "db", domain.EndpointKindTCP)
	if err := host.ReconcileTCP(ctx, request, []domain.Endpoint{endpoint}); err != nil {
		t.Fatal(err)
	}
	delete(tcpAdapter.active, string(endpoint.ID))
	if err := host.ReconcileTCP(ctx, request, []domain.Endpoint{endpoint}); err != nil {
		t.Fatal(err)
	}
	if listeners.acquisitions != 2 {
		t.Fatalf("listener acquisitions = %d, want 2", listeners.acquisitions)
	}
}

func TestManagedHostDelegatesObserverHealth(t *testing.T) {
	gatewayErr := errors.New("gateway unhealthy")
	tcpErr := errors.New("TCP unhealthy")
	observer := &recordingHostObserver{gatewayErr: gatewayErr, tcpErr: tcpErr}
	host := newTestManagedHost(t, observer, &recordingHostState{}, newRecordingResolver(), newRecordingTCP())
	if !errors.Is(host.GatewayHealth(context.Background()), gatewayErr) {
		t.Fatal("gateway health was not delegated")
	}
	if !errors.Is(host.TCPHealth(context.Background()), tcpErr) {
		t.Fatal("TCP health was not delegated")
	}
}

func newTestManagedHost(t *testing.T, observer HostObserver, persistence ManagedHostStateStore, resolverAdapter HostResolver, tcpAdapter TCPRouter) *ManagedHost {
	t.Helper()
	return newTestManagedHostWithHTTP(t, observer, persistence, resolverAdapter, &recordingHTTP{}, tcpAdapter)
}

func newTestManagedHostWithHTTP(t *testing.T, observer HostObserver, persistence ManagedHostStateStore, resolverAdapter HostResolver, httpAdapter HTTPRouter, tcpAdapter TCPRouter) *ManagedHost {
	t.Helper()
	host, err := NewManagedHost(ManagedHostOptions{
		InstallationID: "installation-1", Observer: observer, State: persistence, Resolver: resolverAdapter,
		Listeners: &recordingListeners{}, HTTP: httpAdapter, TCP: tcpAdapter,
	})
	if err != nil {
		t.Fatal(err)
	}
	return host
}

type recordingHostObserver struct {
	inspection hosthelper.InstallationInspection
	gatewayErr error
	tcpErr     error
}

func (*recordingHostObserver) Observe(context.Context, Subsystem, Request) error { return nil }
func (observer *recordingHostObserver) InspectInstallation(context.Context) (hosthelper.InstallationInspection, error) {
	return observer.inspection, nil
}
func (observer *recordingHostObserver) GatewayHealth(context.Context) error {
	return observer.gatewayErr
}
func (observer *recordingHostObserver) TCPHealth(context.Context) error { return observer.tcpErr }

type recordingHostState struct {
	current state.ManagedHostState
	saved   state.ManagedHostState
	saveErr error
}

func (persistence *recordingHostState) ManagedHostState(context.Context, domain.ID) (state.ManagedHostState, error) {
	return persistence.current, nil
}

func (persistence *recordingHostState) SaveManagedHostState(_ context.Context, _ domain.ID, saved state.ManagedHostState) error {
	if persistence.saveErr != nil {
		return persistence.saveErr
	}
	persistence.saved = saved
	persistence.current = saved
	return nil
}

type recordingResolver struct {
	mu          sync.Mutex
	generations []int64
	records     [][]hosthelper.HostRecord
}

func newRecordingResolver() *recordingResolver { return &recordingResolver{} }

func (adapter *recordingResolver) Reconcile(_ context.Context, generation int64, records []hosthelper.HostRecord) (resolver.Result, error) {
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	adapter.generations = append(adapter.generations, generation)
	adapter.records = append(adapter.records, append([]hosthelper.HostRecord(nil), records...))
	return resolver.Result{
		Loopback: hosthelper.ReconcileResponse{ReceiptID: "loopback", Generation: generation, ContentDigest: "loopback-digest"},
		Hosts:    hosthelper.ReconcileResponse{ReceiptID: "hosts", Generation: generation, ContentDigest: "hosts-digest"},
	}, nil
}

func (adapter *recordingResolver) lastGeneration() int64 {
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	return adapter.generations[len(adapter.generations)-1]
}

func (adapter *recordingResolver) lastHostnames() []string {
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	latest := adapter.records[len(adapter.records)-1]
	hostnames := make([]string, 0, len(latest))
	for _, record := range latest {
		hostnames = append(hostnames, record.Hostname)
	}
	sort.Strings(hostnames)
	return hostnames
}

type recordingHTTP struct {
	routes [][]httpgateway.Route
}

func (adapter *recordingHTTP) Reconcile(_ context.Context, routes []httpgateway.Route) error {
	adapter.routes = append(adapter.routes, append([]httpgateway.Route(nil), routes...))
	return nil
}

func (adapter *recordingHTTP) lastHostnames() []string {
	latest := adapter.routes[len(adapter.routes)-1]
	hostnames := make([]string, 0, len(latest))
	for _, route := range latest {
		hostnames = append(hostnames, route.Hostname)
	}
	sort.Strings(hostnames)
	return hostnames
}

type recordingTCP struct {
	active  map[string]string
	removed []string
}

func newRecordingTCP() *recordingTCP { return &recordingTCP{active: make(map[string]string)} }

func (adapter *recordingTCP) Add(_ context.Context, id string, _ net.Listener, upstream string) error {
	adapter.active[id] = upstream
	return nil
}

func (adapter *recordingTCP) SetUpstream(id, upstream string) error {
	if _, exists := adapter.active[id]; !exists {
		return tcpproxy.ErrProxyNotFound
	}
	adapter.active[id] = upstream
	return nil
}

func (adapter *recordingTCP) Remove(id string) error {
	if _, exists := adapter.active[id]; !exists {
		return tcpproxy.ErrProxyNotFound
	}
	delete(adapter.active, id)
	adapter.removed = append(adapter.removed, id)
	return nil
}

type recordingListeners struct {
	acquisitions int
}

func (listeners *recordingListeners) AcquireListener(_ context.Context, request hosthelper.ListenerRequest) (net.Listener, hosthelper.ListenerResponse, error) {
	listeners.acquisitions++
	return stubListener{}, hosthelper.ListenerResponse{ListenerID: request.ListenerID}, nil
}

type stubListener struct{}

func (stubListener) Accept() (net.Conn, error) { return nil, net.ErrClosed }
func (stubListener) Close() error              { return nil }
func (stubListener) Addr() net.Addr            { return stubAddress("127.0.0.1:1") }

type stubAddress string

func (stubAddress) Network() string { return "tcp" }
func (address stubAddress) String() string {
	return string(address)
}

func hostRequest(environmentID domain.ID) Request {
	return Request{InstallationID: "installation-1", EnvironmentID: environmentID, Generation: 1}
}

func hostEndpoint(environmentID domain.ID, name string, kind domain.EndpointKind) domain.Endpoint {
	endpoint := domain.Endpoint{
		ID: domain.ID(string(environmentID) + "-" + name), EnvironmentID: environmentID, LogicalName: name,
		ServiceName: name, Kind: kind, Hostname: name + "." + string(environmentID) + ".dev.test",
		PublicIP: netip.MustParseAddr("127.0.0.1"), PublicPort: 80, TargetPort: 8080, Scheme: "http",
		Status: domain.EndpointStatusAvailable, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	upstream := netip.MustParseAddr("127.0.0.1")
	endpoint.UpstreamHostIP = &upstream
	endpoint.UpstreamHostPort = 49152
	if kind == domain.EndpointKindTCP {
		endpoint.PublicIP = netip.MustParseAddr("127.80.0." + map[domain.ID]string{"environment-1": "2", "environment-2": "3"}[environmentID])
		endpoint.PublicPort = map[string]int{"db": 5432, "cache": 6379}[name]
		if endpoint.PublicPort == 0 {
			endpoint.PublicPort = 5433
		}
		endpoint.Scheme = "tcp"
	}
	return endpoint
}

func endpointHostnames(endpoints []domain.Endpoint) []string {
	hostnames := make([]string, 0, len(endpoints))
	for _, endpoint := range endpoints {
		hostnames = append(hostnames, endpoint.Hostname)
	}
	sort.Strings(hostnames)
	return hostnames
}

func equalStrings(left, right []string) bool {
	sort.Strings(left)
	sort.Strings(right)
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
