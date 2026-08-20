package performance_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/cli"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/diagnostics"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/internal/state"
)

const (
	fixtureEnvironmentCount = 10
	fixtureEndpointCount    = 100
	diagnosticCheckCount    = 17
	diagnosticCheckLatency  = 125 * time.Millisecond
	sc007TrialCount         = 100
	sc007Threshold          = 2 * time.Second
)

type commandFixture struct {
	client      *daemon.Client
	projectRoot string
	socketPath  string
}

type benchmarkTB interface {
	Cleanup(func())
	Fatalf(string, ...any)
	Helper()
	TempDir() string
}

func TestCommandFixtureHasTenActiveEnvironmentsAndOneHundredEndpoints(t *testing.T) {
	fixture := newCommandFixture(t)
	listed, err := fixture.client.ListEnvironments(context.Background(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	endpointCount := 0
	for _, environment := range listed.Environments {
		if environment.Status != domain.EnvironmentStatusReady {
			t.Fatalf("environment %s status = %q, want ready", environment.Environment, environment.Status)
		}
		for _, service := range environment.Services {
			endpointCount += len(service.Endpoints)
		}
	}
	if len(listed.Environments) != fixtureEnvironmentCount {
		t.Fatalf("environments = %d, want %d", len(listed.Environments), fixtureEnvironmentCount)
	}
	if endpointCount != fixtureEndpointCount {
		t.Fatalf("endpoints = %d, want %d", endpointCount, fixtureEndpointCount)
	}
}

func TestCommandLatencyDistributions(t *testing.T) {
	if raceEnabled {
		t.Skip("latency distributions are not valid under race instrumentation")
	}
	fixture := newCommandFixture(t)
	for _, command := range []struct {
		name string
		args string
	}{
		{name: "ps", args: "ps"},
		{name: "endpoint", args: "endpoint"},
		{name: "doctor", args: "doctor"},
	} {
		t.Run(command.name, func(t *testing.T) {
			durations := make([]time.Duration, sc007TrialCount)
			for trial := range sc007TrialCount {
				startedAt := time.Now()
				if err := fixture.runSubprocess(command.args); err != nil {
					t.Fatalf("trial %d: %v", trial+1, err)
				}
				durations[trial] = time.Since(startedAt)
			}
			summary := summarizeDurations(durations)
			t.Logf("trials=%d under_2s=%d min=%s p50=%s p95=%s p99=%s max=%s", len(durations), summary.underThreshold, summary.minimum, summary.p50, summary.p95, summary.p99, summary.maximum)
			if summary.underThreshold < 95 {
				t.Fatalf("trials under %s = %d, want at least 95", sc007Threshold, summary.underThreshold)
			}
		})
	}
}

func BenchmarkCommands(b *testing.B) {
	fixture := newCommandFixture(b)
	for _, command := range []struct {
		name string
		args string
	}{
		{name: "ps", args: "ps"},
		{name: "endpoint", args: "endpoint"},
		{name: "doctor", args: "doctor"},
	} {
		b.Run(command.name, func(b *testing.B) {
			for b.Loop() {
				if err := fixture.runSubprocess(command.args); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

type durationSummary struct {
	underThreshold int
	minimum        time.Duration
	p50            time.Duration
	p95            time.Duration
	p99            time.Duration
	maximum        time.Duration
}

func summarizeDurations(durations []time.Duration) durationSummary {
	sorted := append([]time.Duration(nil), durations...)
	sort.Slice(sorted, func(left, right int) bool { return sorted[left] < sorted[right] })
	summary := durationSummary{
		minimum: sorted[0],
		p50:     sorted[49],
		p95:     sorted[94],
		p99:     sorted[98],
		maximum: sorted[len(sorted)-1],
	}
	for _, duration := range sorted {
		if duration < sc007Threshold {
			summary.underThreshold++
		}
	}
	return summary
}

func newCommandFixture(tb benchmarkTB) *commandFixture {
	tb.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	tb.Cleanup(cancel)
	root := tb.TempDir()
	projectRoot := filepath.Join(root, "project")
	if err := os.Mkdir(projectRoot, 0o700); err != nil {
		tb.Fatalf("create project root: %v", err)
	}
	manifest := []byte("version: 1\nproject: performance\nendpoints:\n  endpoint-00:\n    service: service-00\n    kind: tcp\n    target_port: 5432\n    scheme: postgresql\n")
	if err := os.WriteFile(filepath.Join(projectRoot, "codock.yaml"), manifest, 0o600); err != nil {
		tb.Fatalf("write project manifest: %v", err)
	}
	previousDirectory, err := os.Getwd()
	if err != nil {
		tb.Fatalf("get working directory: %v", err)
	}
	if err := os.Chdir(projectRoot); err != nil {
		tb.Fatalf("change working directory: %v", err)
	}
	tb.Cleanup(func() { _ = os.Chdir(previousDirectory) })

	store, err := state.Open(ctx, filepath.Join(root, "state.db"))
	if err != nil {
		tb.Fatalf("open state: %v", err)
	}
	tb.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	installation := domain.Installation{ID: "performance-installation", OwnerUID: os.Getuid(), SchemaVersion: 1, Domain: "dev.test", LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now}
	if err := store.CreateInstallation(ctx, installation); err != nil {
		tb.Fatalf("create installation: %v", err)
	}
	service, err := daemon.NewOperationService(daemon.OperationServiceOptions{Context: ctx, InstallationID: installation.ID, Store: store, Reconciler: performanceReconciler{}})
	if err != nil {
		tb.Fatalf("create operation service: %v", err)
	}
	if err := seedCommandFixture(ctx, store, projectRoot, now); err != nil {
		tb.Fatalf("seed command fixture: %v", err)
	}

	checks := make([]diagnostics.Check, diagnosticCheckCount)
	for index := range checks {
		name := fmt.Sprintf("performance-check-%02d", index)
		checks[index] = diagnostics.CheckFunc(name, func(ctx context.Context) diagnostics.Result {
			select {
			case <-time.After(diagnosticCheckLatency):
				return diagnostics.OK(name, "performance fixture", "available")
			case <-ctx.Done():
				return diagnostics.Failed(name, "performance fixture", "diagnostic interrupted", ctx.Err().Error(), "retry")
			}
		})
	}
	handler := daemon.NewEnvironmentHandler(service, diagnostics.NewRunner(checks...))
	runtimeRoot, err := os.MkdirTemp("/tmp", "codock-perf-")
	if err != nil {
		tb.Fatalf("create runtime root: %v", err)
	}
	if err := os.Chmod(runtimeRoot, 0o700); err != nil {
		tb.Fatalf("set runtime root permissions: %v", err)
	}
	tb.Cleanup(func() { _ = os.RemoveAll(runtimeRoot) })
	socketPath := filepath.Join(runtimeRoot, "daemon.sock")
	server, err := daemon.NewServer(daemon.ServerOptions{
		SocketPath: socketPath, AuthorizedUID: os.Getuid(), BuildInfo: daemon.BuildInfo{Version: "performance", ProtocolMin: 1, ProtocolMax: 1},
		InstallationID: string(installation.ID), Handler: handler,
	})
	if err != nil {
		tb.Fatalf("create daemon server: %v", err)
	}
	serveErrors := make(chan error, 1)
	go func() { serveErrors <- server.Serve() }()
	tb.Cleanup(func() {
		_ = server.Close()
		<-serveErrors
	})
	client, err := daemon.Dial(ctx, daemon.ClientOptions{SocketPath: socketPath, UID: os.Getuid(), BuildInfo: daemon.BuildInfo{Version: "performance", ProtocolMin: 1, ProtocolMax: 1}})
	if err != nil {
		tb.Fatalf("dial daemon: %v", err)
	}
	tb.Cleanup(client.Close)
	return &commandFixture{client: client, projectRoot: projectRoot, socketPath: socketPath}
}

func (fixture *commandFixture) runSubprocess(commandName string) error {
	command := exec.Command(os.Args[0], "-test.run=^TestPerformanceCommandHelper$", "-test.count=1")
	command.Dir = fixture.projectRoot
	command.Env = append(os.Environ(),
		"CODOCK_PERFORMANCE_HELPER=1",
		"CODOCK_PERFORMANCE_COMMAND="+commandName,
		"CODOCK_PERFORMANCE_SOCKET="+fixture.socketPath,
	)
	command.Stdout = io.Discard
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("run %s: %w: %s", commandName, err, stderr.String())
	}
	return nil
}

func TestPerformanceCommandHelper(t *testing.T) {
	if os.Getenv("CODOCK_PERFORMANCE_HELPER") != "1" {
		return
	}
	commands := map[string][]string{
		"ps":       {"ps", "--json"},
		"endpoint": {"endpoint", "endpoint-00", "--format", "json"},
		"doctor":   {"doctor", "--json"},
	}
	args, ok := commands[os.Getenv("CODOCK_PERFORMANCE_COMMAND")]
	if !ok {
		t.Fatal("unknown performance command")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := daemon.Dial(ctx, daemon.ClientOptions{
		SocketPath: os.Getenv("CODOCK_PERFORMANCE_SOCKET"), UID: os.Getuid(),
		BuildInfo: daemon.BuildInfo{Version: "performance", ProtocolMin: 1, ProtocolMax: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if exitCode := cli.RunWithClient(ctx, args, os.Stdout, os.Stderr, client); exitCode != 0 {
		t.Fatalf("exit code = %d", exitCode)
	}
}

func seedCommandFixture(ctx context.Context, store *state.Store, projectRoot string, now time.Time) error {
	return store.Transaction(ctx, func(tx *state.Store) error {
		project := domain.Project{
			ID: "performance-project", InstallationID: "performance-installation", Slug: "performance", RootPath: projectRoot,
			ManifestPath: filepath.Join(projectRoot, "codock.yaml"), ManifestDigest: []byte("performance-manifest"), CreatedAt: now, UpdatedAt: now,
		}
		if err := tx.CreateProject(ctx, project); err != nil {
			return err
		}
		for environmentIndex := range fixtureEnvironmentCount {
			environmentName := domain.DefaultEnvironmentName
			if environmentIndex > 0 {
				environmentName = fmt.Sprintf("env-%02d", environmentIndex)
			}
			environmentID := domain.ID(fmt.Sprintf("performance-environment-%02d", environmentIndex))
			composeName, err := domain.ComposeProjectName(project.Slug, environmentName)
			if err != nil {
				return err
			}
			environment := domain.Environment{
				ID: environmentID, ProjectID: project.ID, InstallationID: project.InstallationID, Name: environmentName, ProjectSlug: project.Slug,
				ComposeProjectName: composeName, DesiredState: domain.DesiredStateUp, DesiredGeneration: 1, LatestRequestedGeneration: 1,
				ObservedGeneration: 1, Status: domain.EnvironmentStatusReady, CreatedAt: now, UpdatedAt: now,
			}
			if err := tx.CreateEnvironment(ctx, environment); err != nil {
				return err
			}
			for endpointIndex := range fixtureEndpointCount / fixtureEnvironmentCount {
				serviceName := fmt.Sprintf("service-%02d", endpointIndex)
				serviceID := domain.ID(fmt.Sprintf("performance-service-%02d-%02d", environmentIndex, endpointIndex))
				service := domain.Service{ID: serviceID, EnvironmentID: environmentID, Name: serviceName, ConfigDigest: []byte("performance-config"), Requested: true, ContainerIDs: []string{}, Status: domain.ServiceStatusRunning, ObservedAt: now}
				if err := tx.CreateService(ctx, service); err != nil {
					return err
				}
				endpointName := fmt.Sprintf("endpoint-%02d", endpointIndex)
				hostname := endpointName + ".performance.dev.test"
				if environmentName != domain.DefaultEnvironmentName {
					hostname = endpointName + "." + environmentName + ".performance.dev.test"
				}
				endpoint := domain.Endpoint{
					ID: domain.ID(fmt.Sprintf("performance-endpoint-%02d-%02d", environmentIndex, endpointIndex)), EnvironmentID: environmentID,
					LogicalName: endpointName, ServiceName: serviceName, Kind: domain.EndpointKindTCP, Hostname: hostname,
					PublicIP: netip.MustParseAddr(fmt.Sprintf("127.80.%d.%d", environmentIndex, endpointIndex+1)), PublicPort: 5432,
					TargetPort: 5432, Scheme: "postgresql", Status: domain.EndpointStatusAvailable, CreatedAt: now, UpdatedAt: now,
				}
				if err := tx.CreateEndpoint(ctx, endpoint); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

type performanceReconciler struct{}

func (performanceReconciler) Up(context.Context, reconcile.Request) (reconcile.Result, error) {
	return reconcile.Result{}, nil
}

func TestDurationSummaryUsesNearestRankPercentiles(t *testing.T) {
	durations := make([]time.Duration, sc007TrialCount)
	for index := range durations {
		durations[index] = time.Duration(index+1) * time.Millisecond
	}
	summary := summarizeDurations(durations)
	if summary.minimum != time.Millisecond || summary.p50 != 50*time.Millisecond || summary.p95 != 95*time.Millisecond || summary.p99 != 99*time.Millisecond || summary.maximum != 100*time.Millisecond {
		t.Fatalf("summary = %#v", summary)
	}
	if summary.underThreshold != sc007TrialCount {
		t.Fatalf("under threshold = %d, want %d", summary.underThreshold, sc007TrialCount)
	}
}

func TestCommandPrimaryOutputIsComplete(t *testing.T) {
	fixture := newCommandFixture(t)
	for _, args := range [][]string{{"ps", "--json"}, {"endpoint", "endpoint-00", "--format", "json"}, {"doctor", "--json"}} {
		var output bytes.Buffer
		if exitCode := cli.RunWithClient(context.Background(), args, &output, io.Discard, fixture.client); exitCode != 0 {
			t.Fatalf("%v exit code = %d", args, exitCode)
		}
		if output.Len() == 0 || output.Bytes()[output.Len()-1] != '\n' {
			t.Fatalf("%v output is incomplete: %q", args, output.String())
		}
	}
}
