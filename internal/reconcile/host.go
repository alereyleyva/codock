package reconcile

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
	httpgateway "github.com/alereyleyva/codock/internal/proxy/http"
	tcpproxy "github.com/alereyleyva/codock/internal/proxy/tcp"
	"github.com/alereyleyva/codock/internal/resolver"
)

type HostObserver interface {
	Observe(context.Context, Subsystem, Request) error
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
	Resolver       HostResolver
	Listeners      ListenerAcquirer
	HTTP           HTTPRouter
	TCP            TCPRouter
}

type ManagedHost struct {
	installationID string
	observer       HostObserver
	resolver       HostResolver
	listeners      ListenerAcquirer
	http           HTTPRouter
	tcp            TCPRouter
	mu             sync.Mutex
	generation     int64
	endpoints      map[domain.ID]domain.Endpoint
	activeTCP      map[domain.ID]struct{}
}

func NewManagedHost(options ManagedHostOptions) (*ManagedHost, error) {
	if options.InstallationID == "" || options.Observer == nil || options.Resolver == nil || options.Listeners == nil || options.HTTP == nil || options.TCP == nil {
		return nil, errors.New("managed host requires installation, observer, resolver, listeners, HTTP, and TCP adapters")
	}
	return &ManagedHost{
		installationID: options.InstallationID, observer: options.Observer, resolver: options.Resolver,
		listeners: options.Listeners, http: options.HTTP, tcp: options.TCP,
		endpoints: make(map[domain.ID]domain.Endpoint), activeTCP: make(map[domain.ID]struct{}),
	}, nil
}

func (host *ManagedHost) Observe(ctx context.Context, subsystem Subsystem, request Request) error {
	return host.observer.Observe(ctx, subsystem, request)
}

func (host *ManagedHost) ReconcileResolver(ctx context.Context, _ Request, endpoints []domain.Endpoint) error {
	host.mu.Lock()
	defer host.mu.Unlock()
	host.merge(endpoints)
	host.generation++
	generation := host.generation
	records := make([]hosthelper.HostRecord, 0, len(host.endpoints))
	for _, endpoint := range host.endpoints {
		record := hosthelper.HostRecord{Address: endpoint.PublicIP.String(), Hostname: endpoint.Hostname}
		if endpoint.Kind == domain.EndpointKindTCP {
			record.ListenerID = "endpoint:" + string(endpoint.ID)
			record.PublicPort = endpoint.PublicPort
			record.Transport = hosthelper.TransportTCP
		}
		records = append(records, record)
	}
	_, err := host.resolver.Reconcile(ctx, generation, records)
	return err
}

func (host *ManagedHost) ReconcileHTTP(ctx context.Context, _ Request, endpoints []domain.Endpoint) error {
	host.mu.Lock()
	defer host.mu.Unlock()
	host.merge(endpoints)
	routes := make([]httpgateway.Route, 0)
	for _, endpoint := range host.endpoints {
		if endpoint.Kind != domain.EndpointKindHTTP {
			continue
		}
		if err := validateEndpointBinding(endpoint); err != nil {
			return err
		}
		routes = append(routes, httpgateway.Route{Hostname: endpoint.Hostname, Upstream: netip.AddrPortFrom(*endpoint.UpstreamHostIP, uint16(endpoint.UpstreamHostPort))})
	}
	return host.http.Reconcile(ctx, routes)
}

func (host *ManagedHost) ReconcileTCP(ctx context.Context, request Request, endpoints []domain.Endpoint) error {
	host.mu.Lock()
	defer host.mu.Unlock()
	host.merge(endpoints)
	for _, endpoint := range endpoints {
		if endpoint.Kind != domain.EndpointKindTCP {
			continue
		}
		if err := validateEndpointBinding(endpoint); err != nil {
			return err
		}
		upstream := net.JoinHostPort(endpoint.UpstreamHostIP.String(), strconv.Itoa(endpoint.UpstreamHostPort))
		if _, exists := host.activeTCP[endpoint.ID]; exists {
			if err := host.tcp.SetUpstream(string(endpoint.ID), upstream); err != nil {
				return err
			}
			continue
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
	_ = request
	return nil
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

func (host *ManagedHost) WithdrawEnvironment(ctx context.Context, _ Request, endpoints []domain.Endpoint) error {
	host.mu.Lock()
	defer host.mu.Unlock()
	for _, endpoint := range endpoints {
		if _, active := host.activeTCP[endpoint.ID]; active {
			if err := host.tcp.Remove(string(endpoint.ID)); err != nil && !errors.Is(err, tcpproxy.ErrProxyNotFound) {
				return err
			}
			delete(host.activeTCP, endpoint.ID)
		}
		delete(host.endpoints, endpoint.ID)
	}
	host.generation++
	records := make([]hosthelper.HostRecord, 0, len(host.endpoints))
	routes := make([]httpgateway.Route, 0)
	for _, endpoint := range host.endpoints {
		record := hosthelper.HostRecord{Address: endpoint.PublicIP.String(), Hostname: endpoint.Hostname}
		if endpoint.Kind == domain.EndpointKindTCP {
			record.ListenerID = "endpoint:" + string(endpoint.ID)
			record.PublicPort = endpoint.PublicPort
			record.Transport = hosthelper.TransportTCP
		} else {
			if err := validateEndpointBinding(endpoint); err != nil {
				return err
			}
			routes = append(routes, httpgateway.Route{Hostname: endpoint.Hostname, Upstream: netip.AddrPortFrom(*endpoint.UpstreamHostIP, uint16(endpoint.UpstreamHostPort))})
		}
		records = append(records, record)
	}
	if _, err := host.resolver.Reconcile(ctx, host.generation, records); err != nil {
		return err
	}
	return host.http.Reconcile(ctx, routes)
}

func (host *ManagedHost) merge(endpoints []domain.Endpoint) {
	for _, endpoint := range endpoints {
		host.endpoints[endpoint.ID] = endpoint
	}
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
