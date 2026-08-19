//go:build e2e

package e2e_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/docker"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/platform"
	httpgateway "github.com/alereyleyva/codock/internal/proxy/http"
	tcpproxy "github.com/alereyleyva/codock/internal/proxy/tcp"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/internal/state"
	"github.com/jackc/pgx/v5"
)

type injectedHostHarness struct {
	ctx           context.Context
	cancel        context.CancelFunc
	serviceCancel context.CancelFunc
	service       *daemon.OperationService
	store         *state.Store
	docker        *docker.Client
	host          *injectedHost
	projects      map[string]string
	mu            sync.Mutex
	results       map[string]e2eResult
	runner        *recordingUpRunner
	events        bool
	paths         platform.Paths
}

type e2eResult struct {
	Status             domain.EnvironmentStatus
	Endpoints          []daemon.EndpointResponse
	ComposeProjectName string
}

type injectedHost struct {
	mu             sync.Mutex
	gateway        *httpgateway.Gateway
	gatewayAddress string
	tcp            *tcpproxy.Manager
	endpoints      map[domain.ID]domain.Endpoint
	addresses      map[domain.ID]string
}

type recordingUpRunner struct {
	runner daemon.UpRunner
	down   daemon.DownRunner
	mu     sync.Mutex
	errors map[string]error
}

func newInjectedHostHarness(t *testing.T, parent context.Context) *injectedHostHarness {
	return newInjectedHostHarnessOptions(t, parent, false)
}

func newRecoveryHostHarness(t *testing.T, parent context.Context) *injectedHostHarness {
	return newInjectedHostHarnessOptions(t, parent, true)
}

func newInjectedHostHarnessOptions(t *testing.T, parent context.Context, events bool) *injectedHostHarness {
	t.Helper()
	ctx, cancel := context.WithCancel(parent)
	serviceCtx, serviceCancel := context.WithCancel(ctx)
	root := t.TempDir()
	paths := platform.Paths{
		ConfigDir: filepath.Join(root, "config"), StateDir: filepath.Join(root, "state"), RuntimeDir: filepath.Join(root, "runtime"),
		GeneratedDir: filepath.Join(root, "state", "generated"), DaemonSocket: filepath.Join(root, "runtime", "codock.sock"),
	}
	for _, path := range []string{paths.ConfigDir, paths.StateDir, paths.RuntimeDir, paths.GeneratedDir} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	store, err := state.Open(ctx, filepath.Join(paths.StateDir, "e2e.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := store.CreateInstallation(ctx, domain.Installation{
		ID: "e2e-installation", OwnerUID: os.Getuid(), SchemaVersion: 1, Domain: "dev.test",
		LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	dockerClient, err := docker.NewClient(ctx)
	if err != nil {
		t.Fatal(err)
	}
	host := newInjectedHost(t)
	production, err := reconcile.NewProductionAdapter(reconcile.ProductionOptions{Store: store, Paths: paths, Docker: dockerClient, Host: host})
	if err != nil {
		t.Fatal(err)
	}
	recorder := &recordingUpRunner{runner: reconcile.NewUpReconciler(production), down: reconcile.NewDownReconciler(production), errors: make(map[string]error)}
	service, err := daemon.NewOperationService(daemon.OperationServiceOptions{
		Context: serviceCtx, InstallationID: "e2e-installation", Store: store, Reconciler: recorder,
		DownReconciler: recorder, GeneratedRoot: paths.GeneratedDir,
		DockerEvents: eventSource(events, dockerClient),
	})
	if err != nil {
		t.Fatal(err)
	}
	harness := &injectedHostHarness{ctx: ctx, cancel: cancel, serviceCancel: serviceCancel, service: service, store: store, docker: dockerClient, host: host, projects: make(map[string]string), results: make(map[string]e2eResult), runner: recorder, events: events, paths: paths}
	t.Cleanup(func() {
		serviceCancel()
		cancel()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cleanupCancel()
		for project, projectRoot := range harness.projects {
			command := exec.CommandContext(cleanupCtx, "docker", "compose", "--project-name", project, "--file", filepath.Join(projectRoot, "compose.yaml"), "down", "--volumes", "--remove-orphans")
			_, _ = command.CombinedOutput()
		}
		_ = harness.host.close()
		_ = dockerClient.Close()
		_ = store.Close()
	})
	return harness
}

func eventSource(enabled bool, client *docker.Client) reconcile.DockerEventSource {
	if !enabled {
		return nil
	}
	return client
}

func (harness *injectedHostHarness) RestartDaemon(t *testing.T) {
	t.Helper()
	harness.serviceCancel()
	if err := harness.host.close(); err != nil {
		t.Fatal(err)
	}
	host := newInjectedHost(t)
	production, err := reconcile.NewProductionAdapter(reconcile.ProductionOptions{Store: harness.store, Paths: harness.paths, Docker: harness.docker, Host: host})
	if err != nil {
		t.Fatal(err)
	}
	recorder := &recordingUpRunner{runner: reconcile.NewUpReconciler(production), errors: make(map[string]error)}
	serviceCtx, serviceCancel := context.WithCancel(harness.ctx)
	service, err := daemon.NewOperationService(daemon.OperationServiceOptions{
		Context: serviceCtx, InstallationID: "e2e-installation", Store: harness.store, Reconciler: recorder,
		DockerEvents: eventSource(harness.events, harness.docker),
	})
	if err != nil {
		serviceCancel()
		t.Fatal(err)
	}
	harness.host = host
	harness.runner = recorder
	harness.service = service
	harness.serviceCancel = serviceCancel
}

func newInjectedHost(t *testing.T) *injectedHost {
	t.Helper()
	probe, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gatewayAddress := probe.Addr().String()
	_ = probe.Close()
	adminDir, err := os.MkdirTemp("/tmp", "cde-gateway-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(adminDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(adminDir) })
	gateway, err := httpgateway.Start(httpgateway.Options{ListenAddress: gatewayAddress, AdminSocketPath: filepath.Join(adminDir, "admin.sock")})
	if err != nil {
		t.Fatal(err)
	}
	return &injectedHost{gateway: gateway, gatewayAddress: gatewayAddress, tcp: tcpproxy.NewManager(), endpoints: make(map[domain.ID]domain.Endpoint), addresses: make(map[domain.ID]string)}
}

func (harness *injectedHostHarness) Up(ctx context.Context, root string) (e2eResult, error) {
	return harness.UpEnvironment(ctx, root, "main")
}

func (harness *injectedHostHarness) UpEnvironment(ctx context.Context, root, environment string) (e2eResult, error) {
	accepted, err := harness.service.SubmitUp(ctx, daemon.UpRequest{
		RequestID: "request-" + environment + "-" + filepath.Base(root) + "-" + strconv.FormatInt(time.Now().UnixNano(), 36), ProjectRoot: root, ManifestPath: filepath.Join(root, "codock.yaml"), Environment: environment,
	})
	if err != nil {
		return e2eResult{}, err
	}
	composeProjectName, err := domain.ComposeProjectName(accepted.Project, accepted.Environment)
	if err != nil {
		return e2eResult{}, err
	}
	harness.mu.Lock()
	harness.projects[composeProjectName] = root
	harness.mu.Unlock()
	deadline := time.Now().Add(7 * time.Minute)
	for time.Now().Before(deadline) {
		operation, err := harness.service.Operation(ctx, accepted.OperationID)
		if err != nil {
			return e2eResult{}, err
		}
		if operation.Status == domain.OperationStatusSucceeded || operation.Status == domain.OperationStatusFailed {
			if operation.Result == nil {
				return e2eResult{}, errors.New("terminal operation omitted its result")
			}
			result := e2eResult{Status: operation.Result.EnvironmentStatus, Endpoints: operation.Result.Endpoints, ComposeProjectName: operation.ComposeProjectName}
			harness.mu.Lock()
			harness.projects[operation.ComposeProjectName] = root
			key := operation.Project
			if operation.Environment != "main" {
				key += "/" + operation.Environment
			}
			harness.results[key] = result
			harness.mu.Unlock()
			if operation.Status == domain.OperationStatusFailed {
				if recorded := harness.runner.errorFor(environment); recorded != nil {
					return result, recorded
				}
				return result, operation.Problem
			}
			return result, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return e2eResult{}, errors.New("up operation did not finish")
}

func (runner *recordingUpRunner) Up(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	result, err := runner.runner.Up(ctx, request)
	if err != nil {
		runner.mu.Lock()
		runner.errors[request.Environment] = err
		runner.mu.Unlock()
	}
	return result, err
}

func (runner *recordingUpRunner) Down(ctx context.Context, request reconcile.Request, options reconcile.DownOptions) (reconcile.DownResult, error) {
	result, err := runner.down.Down(ctx, request, options)
	if err != nil {
		runner.mu.Lock()
		runner.errors[request.Environment] = err
		runner.mu.Unlock()
	}
	return result, err
}

func (harness *injectedHostHarness) Down(ctx context.Context, request daemon.DownRequest) (daemon.OperationResponse, error) {
	accepted, err := harness.service.SubmitDown(ctx, request)
	if err != nil {
		return daemon.OperationResponse{}, err
	}
	deadline := time.Now().Add(4 * time.Minute)
	for time.Now().Before(deadline) {
		operation, err := harness.service.Operation(ctx, accepted.OperationID)
		if err != nil {
			return daemon.OperationResponse{}, err
		}
		if operation.Status == domain.OperationStatusSucceeded || operation.Status == domain.OperationStatusFailed {
			if operation.Status == domain.OperationStatusFailed {
				return operation, operation.Problem
			}
			return operation, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return daemon.OperationResponse{}, errors.New("down operation did not finish")
}

func (runner *recordingUpRunner) errorFor(environment string) error {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	return runner.errors[environment]
}

func assertPostgresIdentityValue(t *testing.T, ctx context.Context, address, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var got string
	var lastErr error
	for time.Now().Before(deadline) {
		got, lastErr = postgresIdentityValue(ctx, address)
		if lastErr == nil && got == want {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("PostgreSQL identity = %q, %v, want %q", got, lastErr, want)
}

func dockerOutput(t *testing.T, ctx context.Context, resource, project string) string {
	t.Helper()
	output, err := exec.CommandContext(ctx, "docker", resource, "ls", "--filter", "label=com.docker.compose.project="+project, "--format", "{{.Name}}").CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s ls for %s: %v: %s", resource, project, err, output)
	}
	return string(output)
}

func (host *injectedHost) Observe(context.Context, reconcile.Subsystem, reconcile.Request) error {
	return nil
}

func (host *injectedHost) ReconcileResolver(_ context.Context, _ reconcile.Request, endpoints []domain.Endpoint) error {
	for _, endpoint := range endpoints {
		if !endpoint.PublicIP.IsLoopback() || endpoint.UpstreamHostIP == nil || !endpoint.UpstreamHostIP.IsLoopback() {
			return errors.New("injected host received a non-loopback endpoint")
		}
	}
	return nil
}

func (host *injectedHost) ReconcileHTTP(ctx context.Context, _ reconcile.Request, endpoints []domain.Endpoint) error {
	host.mu.Lock()
	for _, endpoint := range endpoints {
		host.endpoints[endpoint.ID] = endpoint
	}
	routes := make([]httpgateway.Route, 0)
	for _, endpoint := range host.endpoints {
		if endpoint.Kind == domain.EndpointKindHTTP {
			routes = append(routes, httpgateway.Route{Hostname: endpoint.Hostname, Upstream: netip.AddrPortFrom(*endpoint.UpstreamHostIP, uint16(endpoint.UpstreamHostPort))})
			host.addresses[endpoint.ID] = host.gatewayAddress
		}
	}
	host.mu.Unlock()
	return host.gateway.Reconcile(ctx, routes)
}

func (host *injectedHost) ReconcileTCP(ctx context.Context, _ reconcile.Request, endpoints []domain.Endpoint) error {
	host.mu.Lock()
	defer host.mu.Unlock()
	for _, endpoint := range endpoints {
		host.endpoints[endpoint.ID] = endpoint
		if endpoint.Kind != domain.EndpointKindTCP {
			continue
		}
		upstream := net.JoinHostPort(endpoint.UpstreamHostIP.String(), strconv.Itoa(endpoint.UpstreamHostPort))
		if address := host.addresses[endpoint.ID]; address != "" {
			if err := host.tcp.SetUpstream(string(endpoint.ID), upstream); err != nil {
				return err
			}
			continue
		}
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return err
		}
		if err := host.tcp.Add(ctx, string(endpoint.ID), listener, upstream); err != nil {
			_ = listener.Close()
			return err
		}
		host.addresses[endpoint.ID] = listener.Addr().String()
	}
	return nil
}

func (host *injectedHost) WithdrawEnvironment(ctx context.Context, _ reconcile.Request, endpoints []domain.Endpoint) error {
	host.mu.Lock()
	for _, endpoint := range endpoints {
		if endpoint.Kind == domain.EndpointKindTCP {
			if err := host.tcp.Remove(string(endpoint.ID)); err != nil && !errors.Is(err, tcpproxy.ErrProxyNotFound) {
				host.mu.Unlock()
				return err
			}
		}
		delete(host.endpoints, endpoint.ID)
		delete(host.addresses, endpoint.ID)
	}
	routes := make([]httpgateway.Route, 0)
	for _, endpoint := range host.endpoints {
		if endpoint.Kind == domain.EndpointKindHTTP {
			routes = append(routes, httpgateway.Route{Hostname: endpoint.Hostname, Upstream: netip.AddrPortFrom(*endpoint.UpstreamHostIP, uint16(endpoint.UpstreamHostPort))})
		}
	}
	host.mu.Unlock()
	return host.gateway.Reconcile(ctx, routes)
}

func (host *injectedHost) Reachability(ctx context.Context, _ reconcile.Request, endpoints []domain.Endpoint) map[domain.ID]error {
	host.mu.Lock()
	addresses := make(map[domain.ID]string, len(host.addresses))
	for id, address := range host.addresses {
		addresses[id] = address
	}
	host.mu.Unlock()
	failures := make(map[domain.ID]error)
	for _, endpoint := range endpoints {
		address := addresses[endpoint.ID]
		if endpoint.Kind == domain.EndpointKindHTTP {
			request, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/", nil)
			request.Host = endpoint.Hostname
			response, err := http.DefaultClient.Do(request)
			if err == nil {
				_, _ = io.Copy(io.Discard, response.Body)
				err = response.Body.Close()
			}
			if err != nil || response.StatusCode != http.StatusOK {
				failures[endpoint.ID] = errors.New("HTTP endpoint is unavailable")
			}
			continue
		}
		connection, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp4", address)
		if err == nil {
			err = connection.Close()
		}
		if err != nil {
			failures[endpoint.ID] = err
		}
	}
	return failures
}

func (host *injectedHost) addressForHostname(hostname string) string {
	host.mu.Lock()
	defer host.mu.Unlock()
	for id, endpoint := range host.endpoints {
		if endpoint.Hostname == hostname {
			return host.addresses[id]
		}
	}
	return ""
}

func (host *injectedHost) close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return errors.Join(host.tcp.Close(), host.gateway.Shutdown(ctx))
}

func assertStableEndpointSurface(t *testing.T, result e2eResult) {
	t.Helper()
	project := result.ComposeProjectName
	want := map[string]string{
		"web":   "http://" + project + ".dev.test:80",
		"api":   "http://api." + project + ".dev.test:80",
		"db":    "db." + project + ".dev.test:5432",
		"redis": "redis." + project + ".dev.test:6379",
	}
	for _, endpoint := range result.Endpoints {
		got := endpoint.Host + ":" + strconv.Itoa(endpoint.Port)
		if endpoint.Kind == domain.EndpointKindHTTP {
			got = "http://" + got
		}
		if got != want[endpoint.Name] || endpoint.Status != domain.EndpointStatusAvailable {
			t.Errorf("endpoint %s = %s (%s), want %s available", endpoint.Name, got, endpoint.Status, want[endpoint.Name])
		}
		encoded, _ := json.Marshal(endpoint)
		if strings.Contains(string(encoded), "upstream") || strings.Contains(string(encoded), "327") || strings.Contains(string(encoded), "491") {
			t.Errorf("endpoint exposed internal binding: %s", encoded)
		}
	}
}

func assertStandardDockerInspection(t *testing.T, ctx context.Context, project string, want int) {
	t.Helper()
	output, err := exec.CommandContext(ctx, "docker", "ps", "--filter", "label=com.docker.compose.project="+project, "--format", "{{.ID}}").CombinedOutput()
	if err != nil {
		t.Fatalf("standard docker ps: %v: %s", err, output)
	}
	ids := strings.Fields(string(output))
	if len(ids) != want {
		t.Fatalf("docker ps found %d containers for %s, want %d", len(ids), project, want)
	}
	for _, id := range ids {
		output, err := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{json .Config.Labels}}", id).CombinedOutput()
		if err != nil || !strings.Contains(string(output), `"dev.codock.managed":"true"`) {
			t.Fatalf("standard docker inspect %s: %v: %s", id, err, output)
		}
	}
}

func (harness *injectedHostHarness) AssertIsolatedResponses(t *testing.T, ctx context.Context) {
	t.Helper()
	for project, result := range harness.results {
		for _, endpoint := range result.Endpoints {
			address := harness.host.addressForHostname(endpoint.Host)
			switch endpoint.Name {
			case "web", "api":
				request, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/", nil)
				request.Host = endpoint.Host
				response, err := http.DefaultClient.Do(request)
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(response.Body)
				_ = response.Body.Close()
				want := project + "-" + endpoint.Name + "\n"
				if string(body) != want {
					t.Errorf("%s body = %q, want %q", endpoint.Host, body, want)
				}
			case "db":
				assertPostgresIdentity(t, ctx, address, project)
			case "redis":
				assertRedisIdentity(t, address, project)
			}
		}
	}
}

func assertPostgresIdentity(t *testing.T, ctx context.Context, address, project string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		lastErr = writePostgresIdentity(ctx, address, project)
		if lastErr == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("PostgreSQL identity %q through %s: %v", project, address, lastErr)
}

func writePostgresIdentity(ctx context.Context, address, project string) error {
	connection, err := pgx.Connect(ctx, "postgres://postgres@"+address+"/codock?sslmode=disable")
	if err != nil {
		return err
	}
	defer connection.Close(ctx)
	for _, statement := range []struct {
		query     string
		arguments []any
	}{
		{query: `CREATE TABLE IF NOT EXISTS codock_e2e (value text)`},
		{query: `DELETE FROM codock_e2e`},
		{query: `INSERT INTO codock_e2e VALUES ($1)`, arguments: []any{project}},
	} {
		if _, err := connection.Exec(ctx, statement.query, statement.arguments...); err != nil {
			return err
		}
	}
	var got string
	if err := connection.QueryRow(ctx, `SELECT value FROM codock_e2e`).Scan(&got); err != nil {
		return err
	}
	if got != project {
		return fmt.Errorf("PostgreSQL identity = %q, want %q", got, project)
	}
	return nil
}

func postgresIdentityValue(ctx context.Context, address string) (string, error) {
	connection, err := pgx.Connect(ctx, "postgres://postgres@"+address+"/codock?sslmode=disable")
	if err != nil {
		return "", err
	}
	defer connection.Close(ctx)
	var got string
	err = connection.QueryRow(ctx, `SELECT value FROM codock_e2e`).Scan(&got)
	return got, err
}

func assertRedisIdentity(t *testing.T, address, project string) {
	t.Helper()
	if got, err := redisCommand(address, "SET", "codock:e2e", project); err != nil || got != "OK" {
		t.Fatalf("Redis SET = %q, %v", got, err)
	}
	if got, err := redisCommand(address, "GET", "codock:e2e"); err != nil || got != project {
		t.Fatalf("Redis identity = %q, %v, want %q", got, err, project)
	}
}

func redisCommand(address string, arguments ...string) (string, error) {
	connection, err := net.DialTimeout("tcp4", address, 3*time.Second)
	if err != nil {
		return "", err
	}
	defer connection.Close()
	writer := bufio.NewWriter(connection)
	_, _ = fmt.Fprintf(writer, "*%d\r\n", len(arguments))
	for _, argument := range arguments {
		_, _ = fmt.Fprintf(writer, "$%d\r\n%s\r\n", len(argument), argument)
	}
	if err := writer.Flush(); err != nil {
		return "", err
	}
	reader := bufio.NewReader(connection)
	prefix, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	line, err := reader.ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if prefix == '-' {
		return "", errors.New(line)
	}
	if prefix == '$' {
		length, err := strconv.Atoi(line)
		if err != nil {
			return "", err
		}
		value := make([]byte, length+2)
		if _, err := io.ReadFull(reader, value); err != nil {
			return "", err
		}
		return string(value[:length]), nil
	}
	return line, nil
}

func (harness *injectedHostHarness) AssertEndpointLocalReachable(t *testing.T, ctx context.Context, endpoint daemon.EndpointResponse, address string) {
	t.Helper()
	switch endpoint.Name {
	case "web":
		request, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/", nil)
		request.Host = endpoint.Host
		response, err := http.DefaultClient.Do(request)
		if err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("local HTTP endpoint: %v, %v", response, err)
		}
		_ = response.Body.Close()
	case "db":
		connection, err := pgx.Connect(ctx, "postgres://postgres@"+address+"/codock?sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		defer connection.Close(ctx)
		var value int
		if err := connection.QueryRow(ctx, "SELECT 1").Scan(&value); err != nil || value != 1 {
			t.Fatalf("local PostgreSQL endpoint = %d, %v", value, err)
		}
	case "redis":
		if got, err := redisCommand(address, "PING"); err != nil || got != "PONG" {
			t.Fatalf("local Redis endpoint = %q, %v", got, err)
		}
	}
}

func (harness *injectedHostHarness) AssertExternalPeerRefused(t *testing.T, ctx context.Context, address string) {
	t.Helper()
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	externalAddress := hostExternalAddress(t)
	command := exec.CommandContext(ctx, "docker", "run", "--rm", "alpine:3.21", "sh", "-c", "nc -z -w 2 "+externalAddress+" "+port)
	output, err := command.CombinedOutput()
	if err == nil {
		t.Fatalf("external Docker peer reached loopback-only listener %s: %s", address, output)
	}
}

func hostExternalAddress(t *testing.T) string {
	t.Helper()
	connection, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 9})
	if err != nil {
		t.Fatalf("determine host non-loopback address: %v", err)
	}
	defer connection.Close()
	address, ok := connection.LocalAddr().(*net.UDPAddr)
	if !ok || address.IP == nil || address.IP.IsLoopback() || address.IP.IsUnspecified() {
		t.Fatalf("host has no usable non-loopback address: %v", connection.LocalAddr())
	}
	return address.IP.String()
}
