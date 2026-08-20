//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/cli"
	"github.com/alereyleyva/codock/internal/compose"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/diagnostics"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/logging"
	"github.com/alereyleyva/codock/internal/state"
)

const credentialCanary = "t134-credential-canary"

func TestCredentialCanaryIsAbsentFromComposeCaptureErrors(t *testing.T) {
	root := t.TempDir()
	writeIntegrationFile(t, root, "compose.yaml", []byte("services: {}\n"))
	graph, err := compose.CaptureControlGraph(root, compose.CaptureOptions{ComposeFiles: []string{"compose.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	defer graph.Close()

	executor := integrationExecutor(func(context.Context, compose.Command) (compose.CommandResult, error) {
		return compose.CommandResult{Stderr: []byte("compose failed with password=" + credentialCanary)}, errors.New("exit status 1")
	})
	_, err = compose.CaptureCanonicalModel(context.Background(), compose.ConfigRequest{Graph: graph, ProjectName: "payments", Executor: executor})
	var failure *compose.ConfigError
	if !errors.As(err, &failure) {
		t.Fatalf("error = %v, want ConfigError", err)
	}
	defer failure.Close()
	assertCanaryAbsent(t, err.Error(), string(failure.Stderr))
}

func TestCredentialCanaryIsAbsentFromStateAndGeneratedArtifacts(t *testing.T) {
	model := &compose.Model{Data: map[string]any{
		"services": map[string]any{
			"api": map[string]any{
				"image":       "busybox",
				"environment": map[string]any{"DATABASE_PASSWORD": credentialCanary},
			},
		},
	}}
	generated, err := compose.GenerateOverride(model, compose.OverrideOptions{
		InstallationID: "installation", EnvironmentID: "environment", Generation: 1,
		ManagedPorts: []compose.ManagedPort{{Service: "api", Target: 8080, Protocol: "tcp"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertCanaryAbsent(t, string(generated.Content))

	root := t.TempDir()
	databasePath := filepath.Join(root, "state.db")
	store, err := state.Open(context.Background(), databasePath)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	projectRoot := filepath.Join(root, "project")
	models := []func(context.Context) error{
		func(ctx context.Context) error {
			return store.CreateInstallation(ctx, domain.Installation{ID: "installation", OwnerUID: os.Getuid(), SchemaVersion: 1, Domain: "dev.test", LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now})
		},
		func(ctx context.Context) error {
			return store.CreateProject(ctx, domain.Project{ID: "project", InstallationID: "installation", Slug: "payments", RootPath: projectRoot, ManifestPath: filepath.Join(projectRoot, manifestName), ManifestDigest: sha256Bytes([]byte("manifest password=" + credentialCanary)), CreatedAt: now, UpdatedAt: now})
		},
		func(ctx context.Context) error {
			return store.CreateEnvironment(ctx, domain.Environment{ID: "environment", ProjectID: "project", InstallationID: "installation", Name: "main", ProjectSlug: "payments", ComposeProjectName: "payments", DesiredState: domain.DesiredStateUp, DesiredGeneration: 1, LatestRequestedGeneration: 1, Status: domain.EnvironmentStatusFailed, StatusReasonCode: domain.ErrorCodeInternal, StatusMessage: "database password=" + credentialCanary, CreatedAt: now, UpdatedAt: now})
		},
		func(ctx context.Context) error {
			return store.CreateService(ctx, domain.Service{ID: "service", EnvironmentID: "environment", Name: "api", ConfigDigest: sha256Bytes([]byte("DATABASE_PASSWORD=" + credentialCanary)), Requested: true, ContainerIDs: []string{}, Status: domain.ServiceStatusStarting, ObservedAt: now})
		},
		func(ctx context.Context) error {
			return store.CreateEndpoint(ctx, domain.Endpoint{ID: "endpoint", EnvironmentID: "environment", LogicalName: "api", ServiceName: "api", Kind: domain.EndpointKindHTTP, Hostname: "payments.dev.test", PublicIP: netip.MustParseAddr("127.0.0.1"), PublicPort: 80, TargetPort: 8080, Scheme: "http", Status: domain.EndpointStatusUnavailable, ReasonCode: domain.ErrorCodeInternal, ReasonMessage: "api_token=" + credentialCanary, CreatedAt: now, UpdatedAt: now})
		},
	}
	for _, persist := range models {
		if err := persist(context.Background()); err != nil {
			store.Close()
			t.Fatal(err)
		}
	}
	if err := store.CreateManagedResource(context.Background(), domain.ManagedResource{
		ID: "resource", InstallationID: "installation", EnvironmentID: "environment", Kind: domain.ManagedResourceKindContainer,
		Provider: domain.ResourceProviderDocker, ExternalID: "container", OwnershipToken: "ownership", DesiredGeneration: 1,
		Metadata: map[string]any{"password": credentialCanary}, CreatedAt: now, LastObservedAt: now,
	}); err == nil {
		store.Close()
		t.Fatal("credential-bearing resource metadata was accepted")
	}

	artifactPath := filepath.Join(root, "generated", "override.yaml")
	recorder := artifactRecorder{store: store}
	if _, err := compose.WriteOverride(context.Background(), generated, compose.ArtifactOptions{
		ID: "artifact", EnvironmentID: "environment", Path: artifactPath, Generation: 1, CreatedAt: now,
	}, recorder); err != nil {
		store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	artifactContents, err := os.ReadFile(artifactPath)
	if err != nil {
		t.Fatal(err)
	}
	databaseContents, err := os.ReadFile(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	assertCanaryAbsent(t, string(artifactContents), string(databaseContents))
}

func TestCredentialCanaryIsAbsentFromOutputDiagnosticsAndLogs(t *testing.T) {
	t.Run("endpoint output", func(t *testing.T) {
		client := credentialClient{endpoint: daemon.EndpointResponse{
			Name: "db", Service: "postgres", Kind: domain.EndpointKindTCP, Status: domain.EndpointStatusAvailable,
			Host: "db.payments.dev.test", Port: 5432, Scheme: "postgresql://alice:" + credentialCanary + "@",
		}}
		var stdout, stderr bytes.Buffer
		code := cli.RunWithClient(context.Background(), []string{"endpoint", "db", "--format", "url"}, &stdout, &stderr, client)
		if code == 0 {
			t.Fatal("credential-bearing endpoint was rendered")
		}
		assertCanaryAbsent(t, stdout.String(), stderr.String())
	})

	t.Run("diagnostics", func(t *testing.T) {
		runner := diagnostics.NewRunner(diagnostics.CheckFunc("credential_probe", func(context.Context) diagnostics.Result {
			return diagnostics.Failed(
				"credential_probe",
				"postgres://alice:"+credentialCanary+"@localhost/db",
				"database password="+credentialCanary,
				"Authorization: Bearer "+credentialCanary,
				"Remove api_key="+credentialCanary,
			)
		}))
		request := httptest.NewRequest(http.MethodPost, "/v1/doctor", strings.NewReader("{}"))
		response := httptest.NewRecorder()
		daemon.NewDoctorHandler(runner).ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
		}
		assertCanaryAbsent(t, response.Body.String())
	})

	t.Run("logs", func(t *testing.T) {
		var output bytes.Buffer
		logger := logging.New(&output, &slog.HandlerOptions{Level: slog.LevelDebug})
		logger.Error(
			"compose failed with password="+credentialCanary,
			"error", errors.New("postgres://alice:"+credentialCanary+"@localhost/db"),
			"api_token", credentialCanary,
		)
		assertCanaryAbsent(t, output.String())
	})
}

const manifestName = "codock.yaml"

type artifactRecorder struct {
	store *state.Store
}

func (recorder artifactRecorder) CreateGeneratedArtifact(ctx context.Context, artifact domain.GeneratedArtifact) error {
	return recorder.store.CreateGeneratedArtifact(ctx, artifact)
}

type credentialClient struct {
	endpoint daemon.EndpointResponse
}

func (client credentialClient) SubmitUp(context.Context, daemon.UpRequest) (daemon.OperationAcceptedResponse, error) {
	return daemon.OperationAcceptedResponse{}, errors.New("unexpected up")
}

func (client credentialClient) SubmitDown(context.Context, daemon.DownRequest) (daemon.OperationAcceptedResponse, error) {
	return daemon.OperationAcceptedResponse{}, errors.New("unexpected down")
}

func (client credentialClient) Operation(context.Context, string) (daemon.OperationResponse, error) {
	return daemon.OperationResponse{}, errors.New("unexpected operation")
}

func (client credentialClient) ListEnvironments(context.Context, string, string) (daemon.EnvironmentListResponse, error) {
	return daemon.EnvironmentListResponse{Environments: []daemon.EnvironmentResponse{{ID: "environment", Project: "payments", Environment: "main"}}}, nil
}

func (client credentialClient) Endpoint(context.Context, string, string) (daemon.EndpointResponse, error) {
	return client.endpoint, nil
}

func sha256Bytes(contents []byte) []byte {
	digest := sha256.Sum256(contents)
	return digest[:]
}

func assertCanaryAbsent(t *testing.T, values ...string) {
	t.Helper()
	for _, value := range values {
		if strings.Contains(value, credentialCanary) {
			t.Fatalf("credential canary leaked: %q", value)
		}
	}
}
