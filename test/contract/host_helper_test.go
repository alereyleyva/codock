package contract_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
	"github.com/alereyleyva/codock/internal/resolver"
)

const helperInstallationID = "01JHOSTHELPERTEST"

func TestHostHelperStrictTypedReconciliationAndReceipts(t *testing.T) {
	harness := startHostHelper(t, os.Getuid())
	client := dialHostHelper(t, harness.socketPath)
	defer client.Close()

	records := []hosthelper.HostRecord{
		{Address: "127.80.20.14", Hostname: "db.payments.dev.test", ListenerID: "endpoint:01JDB", PublicPort: 5432, Transport: hosthelper.TransportTCP},
		{Address: "127.0.0.1", Hostname: "payments.dev.test"},
	}
	response, err := client.ReconcileHosts(context.Background(), hosthelper.HostsRequest{
		InstallationID: helperInstallationID,
		Generation:     12,
		Records:        records,
	})
	if err != nil {
		t.Fatalf("ReconcileHosts() error = %v", err)
	}
	if response.ReceiptID == "" || response.Generation != 12 || !response.Changed || !strings.HasPrefix(response.ContentDigest, "sha256:") {
		t.Fatalf("ReconcileHosts() = %+v", response)
	}

	content, err := os.ReadFile(harness.hostsPath)
	if err != nil {
		t.Fatal(err)
	}
	wantOutside := "127.0.0.1 localhost\n# retained exactly\n"
	if !strings.HasPrefix(string(content), wantOutside) {
		t.Fatalf("hosts prefix changed:\n%s", content)
	}
	if !strings.Contains(string(content), "# BEGIN CODOCK "+helperInstallationID+"\n") ||
		!strings.Contains(string(content), "127.0.0.1\tpayments.dev.test\n") ||
		!strings.Contains(string(content), "127.80.20.14\tdb.payments.dev.test\n") {
		t.Fatalf("hosts managed block =\n%s", content)
	}

	second, err := client.ReconcileHosts(context.Background(), hosthelper.HostsRequest{
		InstallationID: helperInstallationID,
		Generation:     12,
		Records:        slices.Clone(records),
	})
	if err != nil {
		t.Fatalf("idempotent ReconcileHosts() error = %v", err)
	}
	if second.ReceiptID != response.ReceiptID || second.Changed {
		t.Fatalf("idempotent ReconcileHosts() = %+v, first = %+v", second, response)
	}

	_, err = client.ReconcileHosts(context.Background(), hosthelper.HostsRequest{
		InstallationID: helperInstallationID,
		Generation:     11,
		Records:        records,
	})
	assertHelperProblem(t, err, hosthelper.ErrorCodeStaleGeneration)

	changedAtSameGeneration := slices.Clone(records)
	changedAtSameGeneration[0].Hostname = "cache.payments.dev.test"
	_, err = client.ReconcileHosts(context.Background(), hosthelper.HostsRequest{
		InstallationID: helperInstallationID,
		Generation:     12,
		Records:        changedAtSameGeneration,
	})
	assertHelperProblem(t, err, hosthelper.ErrorCodeGenerationConflict)

	if _, err := os.Stat(harness.receiptPath); err != nil {
		t.Fatalf("receipt store was not persisted: %v", err)
	}
}

func TestHostHelperInstallationInspection(t *testing.T) {
	harness := startHostHelper(t, os.Getuid())
	client := dialHostHelper(t, harness.socketPath)
	defer client.Close()
	if _, err := client.ReconcileHosts(context.Background(), hosthelper.HostsRequest{InstallationID: helperInstallationID, Generation: 12, Records: []hosthelper.HostRecord{}}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ReconcileLoopback(context.Background(), hosthelper.LoopbackRequest{InstallationID: helperInstallationID, Generation: 9, Addresses: []string{}}); err != nil {
		t.Fatal(err)
	}
	inspection, err := client.InspectInstallation(context.Background())
	if err != nil {
		t.Fatalf("InspectInstallation() error = %v", err)
	}
	if inspection.HelperVersion != "contract-test" || inspection.ProtocolVersion != hosthelper.ProtocolVersion || inspection.InstallMode != hosthelper.InstallModeSourceDevelopment || inspection.AuthorizedUID != os.Getuid() || inspection.LoopbackCIDR != "127.80.0.0/16" || inspection.CurrentGenerations.Hosts != 12 || inspection.CurrentGenerations.Loopback != 9 {
		t.Fatalf("inspection = %+v", inspection)
	}
}

func TestHostHelperRejectsUnknownFieldsAndInvalidTypedValues(t *testing.T) {
	harness := startHostHelper(t, os.Getuid())
	tests := []struct {
		name string
		path string
		body string
	}{
		{name: "hosts unknown field", path: "/v1/hosts/reconcile", body: `{"installation_id":"01JHOSTHELPERTEST","generation":1,"records":[],"content":"raw"}`},
		{name: "aliases unknown field", path: "/v1/loopback/reconcile", body: `{"installation_id":"01JHOSTHELPERTEST","generation":1,"addresses":[],"interface":"en0"}`},
		{name: "listener unknown field", path: "/v1/listeners/acquire", body: `{"installation_id":"01JHOSTHELPERTEST","generation":1,"listener_id":"http-gateway","purpose":"http_gateway","address":"127.0.0.1","port":80,"transport":"tcp","command":"bind"}`},
		{name: "non dev test hostname", path: "/v1/hosts/reconcile", body: `{"installation_id":"01JHOSTHELPERTEST","generation":1,"records":[{"address":"127.0.0.1","hostname":"payments.example.com"}]}`},
		{name: "wildcard address", path: "/v1/loopback/reconcile", body: `{"installation_id":"01JHOSTHELPERTEST","generation":1,"addresses":["0.0.0.0"]}`},
		{name: "untyped TCP record", path: "/v1/hosts/reconcile", body: `{"installation_id":"01JHOSTHELPERTEST","generation":1,"records":[{"address":"127.80.20.14","hostname":"db.payments.dev.test","listener_id":"endpoint:db","public_port":5432}]}`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := rawHelperRequest(t, harness.socketPath, test.path, test.body)
			defer response.Body.Close()
			if response.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d: %s", response.StatusCode, http.StatusBadRequest, readBody(t, response.Body))
			}
			var envelope hosthelper.ErrorEnvelope
			decodeResponse(t, response.Body, &envelope)
			if envelope.Error.Code != domain.ErrorCodeInvalidArgument {
				t.Fatalf("error = %+v", envelope.Error)
			}
		})
	}
}

func TestHostHelperRejectsExternalHostsConflictAndMalformedMarkers(t *testing.T) {
	t.Run("external conflict", func(t *testing.T) {
		harness := startHostHelperWithHosts(t, os.Getuid(), "127.0.0.1 localhost\n127.0.0.2 payments.dev.test\n")
		client := dialHostHelper(t, harness.socketPath)
		defer client.Close()

		_, err := client.ReconcileHosts(context.Background(), hosthelper.HostsRequest{
			InstallationID: helperInstallationID,
			Generation:     1,
			Records:        []hosthelper.HostRecord{{Address: "127.0.0.1", Hostname: "payments.dev.test"}},
		})
		assertHelperProblem(t, err, hosthelper.ErrorCodeHostsExternalConflict)
	})

	t.Run("malformed marker", func(t *testing.T) {
		harness := startHostHelperWithHosts(t, os.Getuid(), "127.0.0.1 localhost\n# BEGIN CODOCK "+helperInstallationID+"\n")
		client := dialHostHelper(t, harness.socketPath)
		defer client.Close()

		_, err := client.ReconcileHosts(context.Background(), hosthelper.HostsRequest{
			InstallationID: helperInstallationID,
			Generation:     1,
			Records:        []hosthelper.HostRecord{{Address: "127.0.0.1", Hostname: "payments.dev.test"}},
		})
		assertHelperProblem(t, err, hosthelper.ErrorCodeHostsMalformed)
	})

	t.Run("unreceipted block", func(t *testing.T) {
		content := "127.0.0.1 localhost\n# BEGIN CODOCK " + helperInstallationID + "\n127.0.0.1\tpayments.dev.test\n# END CODOCK " + helperInstallationID + "\n"
		harness := startHostHelperWithHosts(t, os.Getuid(), content)
		client := dialHostHelper(t, harness.socketPath)
		defer client.Close()

		_, err := client.ReconcileHosts(context.Background(), hosthelper.HostsRequest{
			InstallationID: helperInstallationID,
			Generation:     1,
			Records:        []hosthelper.HostRecord{{Address: "127.0.0.1", Hostname: "payments.dev.test"}},
		})
		assertHelperProblem(t, err, domain.ErrorCodeOwnershipConflict)
	})
}

func TestHostHelperLoopbackAdapterUsesInjectedRunner(t *testing.T) {
	harness := startHostHelper(t, os.Getuid())
	client := dialHostHelper(t, harness.socketPath)
	defer client.Close()

	response, err := client.ReconcileLoopback(context.Background(), hosthelper.LoopbackRequest{
		InstallationID: helperInstallationID,
		Generation:     4,
		Addresses:      []string{"127.80.20.14"},
	})
	if err != nil {
		t.Fatalf("ReconcileLoopback() error = %v", err)
	}
	if response.ReceiptID == "" || response.Generation != 4 || !response.Changed {
		t.Fatalf("ReconcileLoopback() = %+v", response)
	}

	calls := harness.runner.Calls()
	switch runtime.GOOS {
	case "darwin":
		if !slices.Contains(calls, "/sbin/ifconfig lo0 inet 127.80.20.14 netmask 255.255.255.255 alias") {
			t.Fatalf("runner calls = %v", calls)
		}
	case "linux":
		if !slices.Contains(calls, "/sbin/ip -4 route show table local type local") {
			t.Fatalf("runner calls = %v", calls)
		}
	default:
		t.Fatalf("unsupported contract platform %s", runtime.GOOS)
	}
}

func TestHostHelperAuthorizesPeerFromKernelCredentials(t *testing.T) {
	harness := startHostHelper(t, os.Getuid()+1)
	response := rawHelperRequest(t, harness.socketPath, "/v1/hosts/reconcile", `{"installation_id":"01JHOSTHELPERTEST","generation":1,"records":[]}`)
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d: %s", response.StatusCode, http.StatusUnauthorized, readBody(t, response.Body))
	}
	var envelope hosthelper.ErrorEnvelope
	decodeResponse(t, response.Body, &envelope)
	if envelope.Error.Code != domain.ErrorCodeUnauthorized {
		t.Fatalf("error = %+v", envelope.Error)
	}
}

func TestHostHelperTransfersOnlyReceiptAuthorizedListenerDescriptor(t *testing.T) {
	harness := startHostHelper(t, os.Getuid())
	client := dialHostHelper(t, harness.socketPath)
	defer client.Close()
	port := availableContractPort(t)

	_, err := client.ReconcileLoopback(context.Background(), hosthelper.LoopbackRequest{
		InstallationID: helperInstallationID,
		Generation:     7,
		Addresses:      []string{"127.0.0.1"},
	})
	if err != nil {
		t.Fatalf("ReconcileLoopback() error = %v", err)
	}
	_, err = client.ReconcileHosts(context.Background(), hosthelper.HostsRequest{
		InstallationID: helperInstallationID,
		Generation:     7,
		Records: []hosthelper.HostRecord{{
			Address: "127.0.0.1", Hostname: "db.payments.dev.test", ListenerID: "endpoint:01JDB",
			PublicPort: port, Transport: hosthelper.TransportTCP,
		}},
	})
	if err != nil {
		t.Fatalf("ReconcileHosts() error = %v", err)
	}

	listener, metadata, err := client.AcquireListener(context.Background(), hosthelper.ListenerRequest{
		InstallationID: helperInstallationID,
		Generation:     7,
		ListenerID:     "endpoint:01JDB",
		Purpose:        hosthelper.ListenerPurposeTCPEndpoint,
		Address:        "127.0.0.1",
		Port:           port,
		Transport:      hosthelper.TransportTCP,
		Hostname:       "db.payments.dev.test",
	})
	if err != nil {
		t.Fatalf("AcquireListener() error = %v", err)
	}
	defer listener.Close()
	if metadata.ListenerID != "endpoint:01JDB" || metadata.Address != "127.0.0.1" || metadata.Port != port || metadata.ReceiptID == "" {
		t.Fatalf("listener metadata = %+v", metadata)
	}

	accepted := make(chan error, 1)
	go func() {
		connection, err := listener.Accept()
		if err == nil {
			_ = connection.Close()
		}
		accepted <- err
	}()
	connection, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", fmt.Sprint(port)), time.Second)
	if err != nil {
		t.Fatalf("dial transferred listener: %v", err)
	}
	_ = connection.Close()
	if err := <-accepted; err != nil {
		t.Fatalf("accept transferred listener: %v", err)
	}

	_, _, err = client.AcquireListener(context.Background(), hosthelper.ListenerRequest{
		InstallationID: helperInstallationID,
		Generation:     7,
		ListenerID:     "endpoint:unapproved",
		Purpose:        hosthelper.ListenerPurposeTCPEndpoint,
		Address:        "127.0.0.1",
		Port:           port + 1,
		Transport:      hosthelper.TransportTCP,
		Hostname:       "other.payments.dev.test",
	})
	assertHelperProblem(t, err, hosthelper.ErrorCodeListenerNotAuthorized)
}

func TestResolverReconcilesCompleteDesiredSet(t *testing.T) {
	helper := &recordingResolverHelper{}
	reconciler, err := resolver.New(helperInstallationID, helper)
	if err != nil {
		t.Fatal(err)
	}
	desired := []hosthelper.HostRecord{
		{Address: "127.80.20.14", Hostname: "db.payments.dev.test", ListenerID: "endpoint:db", PublicPort: 5432, Transport: hosthelper.TransportTCP},
		{Address: "127.0.0.1", Hostname: "payments.dev.test"},
		{Address: "127.80.20.14", Hostname: "cache.payments.dev.test", ListenerID: "endpoint:cache", PublicPort: 6379, Transport: hosthelper.TransportTCP},
	}

	result, err := reconciler.Reconcile(context.Background(), 9, desired)
	if err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	if result.Hosts.Generation != 9 || result.Loopback.Generation != 9 {
		t.Fatalf("result = %+v", result)
	}
	if !slices.Equal(helper.addresses, []string{"127.80.20.14"}) {
		t.Fatalf("loopback desired set = %v", helper.addresses)
	}
	if len(helper.records) != len(desired) {
		t.Fatalf("hosts desired set = %+v", helper.records)
	}
	if !slices.Equal(helper.calls, []string{"loopback", "hosts"}) {
		t.Fatalf("reconcile order = %v", helper.calls)
	}
	if _, err := reconciler.Reconcile(context.Background(), 10, nil); err != nil {
		t.Fatalf("empty desired-set Reconcile() error = %v", err)
	}
	if helper.addresses == nil || helper.records == nil || len(helper.addresses) != 0 || len(helper.records) != 0 {
		t.Fatalf("empty desired sets = addresses:%v records:%v", helper.addresses, helper.records)
	}

	_, err = reconciler.Reconcile(context.Background(), 9, desired)
	assertHelperProblem(t, err, hosthelper.ErrorCodeStaleGeneration)
}

type hostHelperHarness struct {
	socketPath  string
	hostsPath   string
	receiptPath string
	runner      *recordingCommandRunner
}

func startHostHelper(t *testing.T, authorizedUID int) hostHelperHarness {
	t.Helper()
	return startHostHelperWithHosts(t, authorizedUID, "127.0.0.1 localhost\n# retained exactly\n")
}

func startHostHelperWithHosts(t *testing.T, authorizedUID int, initialHosts string) hostHelperHarness {
	t.Helper()
	directory := t.TempDir()
	socketDirectory, err := os.MkdirTemp("/tmp", "cd-helper-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(socketDirectory) })
	hostsPath := filepath.Join(directory, "hosts")
	if err := os.WriteFile(hostsPath, []byte(initialHosts), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := &recordingCommandRunner{output: []byte("local 127.0.0.0/8 dev lo proto kernel scope host src 127.0.0.1\n")}
	harness := hostHelperHarness{
		socketPath:  filepath.Join(socketDirectory, "helper.sock"),
		hostsPath:   hostsPath,
		receiptPath: filepath.Join(directory, "receipts.json"),
		runner:      runner,
	}
	server, err := hosthelper.NewServer(hosthelper.ServerOptions{
		SocketPath:     harness.socketPath,
		HostsPath:      harness.hostsPath,
		ReceiptPath:    harness.receiptPath,
		InstallationID: helperInstallationID,
		AuthorizedUID:  authorizedUID,
		LoopbackCIDR:   netip.MustParsePrefix("127.80.0.0/16"),
		CommandRunner:  runner,
		HelperVersion:  "contract-test",
		InstallMode:    hosthelper.InstallModeSourceDevelopment,
	})
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}
	errChannel := make(chan error, 1)
	go func() { errChannel <- server.Serve() }()
	t.Cleanup(func() {
		_ = server.Close()
		select {
		case err := <-errChannel:
			if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
				t.Errorf("Serve() error = %v", err)
			}
		case <-time.After(time.Second):
			t.Error("host helper did not stop")
		}
	})
	return harness
}

func dialHostHelper(t *testing.T, socketPath string) *hosthelper.Client {
	t.Helper()
	client, err := hosthelper.Dial(context.Background(), hosthelper.ClientOptions{
		SocketPath:     socketPath,
		InstallationID: helperInstallationID,
		Timeout:        2 * time.Second,
		OwnerUID: func(path string, _ os.FileInfo) (int, error) {
			if path == socketPath {
				return os.Getuid(), nil
			}
			return 0, nil
		},
		PeerUID: func(net.Conn) (int, error) { return 0, nil },
	})
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	return client
}

func rawHelperRequest(t *testing.T, socketPath, path, body string) *http.Response {
	t.Helper()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
	}}
	t.Cleanup(transport.CloseIdleConnections)
	request, err := http.NewRequest(http.MethodPost, "http://codock"+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := (&http.Client{Transport: transport}).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func assertHelperProblem(t *testing.T, err error, code domain.ErrorCode) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want %s", code)
	}
	var problem *domain.Problem
	if !errors.As(err, &problem) || problem.Code != code {
		t.Fatalf("error = %v, want problem code %s", err, code)
	}
}

func availableContractPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

type recordingCommandRunner struct {
	mu     sync.Mutex
	calls  []string
	output []byte
	err    error
}

func (runner *recordingCommandRunner) Run(_ context.Context, name string, arguments ...string) ([]byte, error) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	runner.calls = append(runner.calls, strings.Join(append([]string{name}, arguments...), " "))
	return slices.Clone(runner.output), runner.err
}

func (runner *recordingCommandRunner) Calls() []string {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	return slices.Clone(runner.calls)
}

type recordingResolverHelper struct {
	generation int64
	addresses  []string
	records    []hosthelper.HostRecord
	calls      []string
}

func (helper *recordingResolverHelper) ReconcileLoopback(_ context.Context, request hosthelper.LoopbackRequest) (hosthelper.ReconcileResponse, error) {
	if request.Generation < helper.generation {
		return hosthelper.ReconcileResponse{}, domain.NewProblem(hosthelper.ErrorCodeStaleGeneration, "stale", "generation", "retry", nil)
	}
	helper.generation = request.Generation
	helper.addresses = slices.Clone(request.Addresses)
	helper.calls = append(helper.calls, "loopback")
	return hosthelper.ReconcileResponse{ReceiptID: "aliases", Generation: request.Generation}, nil
}

func (helper *recordingResolverHelper) ReconcileHosts(_ context.Context, request hosthelper.HostsRequest) (hosthelper.ReconcileResponse, error) {
	if request.Generation < helper.generation {
		return hosthelper.ReconcileResponse{}, domain.NewProblem(hosthelper.ErrorCodeStaleGeneration, "stale", "generation", "retry", nil)
	}
	helper.generation = request.Generation
	helper.records = slices.Clone(request.Records)
	helper.calls = append(helper.calls, "hosts")
	return hosthelper.ReconcileResponse{ReceiptID: "hosts", Generation: request.Generation}, nil
}

var _ hosthelper.CommandRunner = (*recordingCommandRunner)(nil)
var _ resolver.Helper = (*recordingResolverHelper)(nil)
