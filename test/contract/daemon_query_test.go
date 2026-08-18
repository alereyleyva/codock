package contract_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/internal/state"
)

func TestDaemonListEnvironmentsUsesExactFiltersAndStableReadModel(t *testing.T) {
	handler := seededQueryHandler(t)
	tests := []struct {
		path string
		want []string
	}{
		{path: "/v1/environments?project=payments", want: []string{"payments/main", "payments/maint"}},
		{path: "/v1/environments?project=payment", want: []string{"payment/main"}},
		{path: "/v1/environments?project=payments&environment=main", want: []string{"payments/main"}},
		{path: "/v1/environments?project=payments&environment=maint", want: []string{"payments/maint"}},
	}
	for _, test := range tests {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, test.path, nil))
		if response.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d: %s", test.path, response.Code, response.Body.String())
		}
		var listed daemon.EnvironmentListResponse
		if err := json.NewDecoder(response.Body).Decode(&listed); err != nil {
			t.Fatal(err)
		}
		got := make([]string, 0, len(listed.Environments))
		for _, environment := range listed.Environments {
			got = append(got, environment.Project+"/"+environment.Environment)
		}
		if strings.Join(got, ",") != strings.Join(test.want, ",") {
			t.Fatalf("GET %s environments = %v, want %v", test.path, got, test.want)
		}
		assertStableQueryPayload(t, response.Body.String())
	}

	for _, path := range []string{
		"/v1/environments?project=Payments",
		"/v1/environments?environment=feature/auth",
		"/v1/environments?project=payments&project=payment",
		"/v1/environments?prefix=pay",
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("GET %s status = %d, want 400: %s", path, response.Code, response.Body.String())
		}
	}
}

func TestDaemonGetEndpointReturnsOnlyStableExternalFields(t *testing.T) {
	handler := seededQueryHandler(t)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/environments/environment-payments-main/endpoints/db", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}
	want := `{"name":"db","service":"postgres","kind":"tcp","status":"available","host":"db.payments.dev.test","port":5432,"scheme":"postgresql","problem":null}` + "\n"
	if response.Body.String() != want {
		t.Fatalf("endpoint = %q, want %q", response.Body.String(), want)
	}
	assertStableQueryPayload(t, response.Body.String())

	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/environments/environment-payments-main/endpoints/missing", nil))
	if response.Code != http.StatusNotFound {
		t.Fatalf("missing endpoint status = %d, want 404", response.Code)
	}
}

func seededQueryHandler(t *testing.T) http.Handler {
	t.Helper()
	ctx := context.Background()
	store, err := state.Open(ctx, filepath.Join(t.TempDir(), "queries.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 18, 12, 0, 0, 0, time.UTC)
	if err := store.CreateInstallation(ctx, domain.Installation{ID: "installation", OwnerUID: 501, SchemaVersion: 1, Domain: "dev.test", LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	seedQueryEnvironment(t, store, "payments", "main", "127.80.0.2", now)
	seedQueryEnvironment(t, store, "payments", "maint", "127.80.0.3", now)
	seedQueryEnvironment(t, store, "payment", "main", "127.80.0.4", now)
	service, err := daemon.NewOperationService(daemon.OperationServiceOptions{Context: ctx, InstallationID: "installation", Store: store, Reconciler: queryRunnerStub{}})
	if err != nil {
		t.Fatal(err)
	}
	return daemon.NewEnvironmentHandler(service)
}

func seedQueryEnvironment(t *testing.T, store *state.Store, project, environment, publicIP string, now time.Time) {
	t.Helper()
	ctx := context.Background()
	projectID := domain.ID("project-" + project + "-" + environment)
	environmentID := domain.ID("environment-" + project + "-" + environment)
	composeName, err := domain.ComposeProjectName(project, environment)
	if err != nil {
		t.Fatal(err)
	}
	root := "/workspace/" + project + "-" + environment
	if err := store.CreateProject(ctx, domain.Project{ID: projectID, InstallationID: "installation", Slug: project, RootPath: root, ManifestPath: root + "/codock.yaml", ManifestDigest: []byte("manifest"), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateEnvironment(ctx, domain.Environment{ID: environmentID, ProjectID: projectID, InstallationID: "installation", Name: environment, ProjectSlug: project, ComposeProjectName: composeName, DesiredState: domain.DesiredStateUp, DesiredGeneration: 1, LatestRequestedGeneration: 1, ObservedGeneration: 1, Status: domain.EnvironmentStatusReady, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateService(ctx, domain.Service{ID: domain.ID("service-" + project + "-" + environment), EnvironmentID: environmentID, Name: "postgres", ConfigDigest: []byte("config"), Requested: true, ContainerIDs: []string{"credential-canary-container"}, Status: domain.ServiceStatusRunning, ObservedAt: now}); err != nil {
		t.Fatal(err)
	}
	host := "db." + project + ".dev.test"
	if environment != domain.DefaultEnvironmentName {
		host = "db." + environment + "." + project + ".dev.test"
	}
	upstream := netip.MustParseAddr("127.0.0.1")
	status := domain.EndpointStatusAvailable
	var reasonCode domain.ErrorCode
	reasonMessage := ""
	if environment == "maint" {
		status = domain.EndpointStatusUnavailable
		reasonCode = domain.ErrorCodeCapabilityUnavailable
		reasonMessage = "database password=credential-canary"
	}
	if err := store.CreateEndpoint(ctx, domain.Endpoint{ID: domain.ID("endpoint-" + project + "-" + environment), EnvironmentID: environmentID, LogicalName: "db", ServiceName: "postgres", Kind: domain.EndpointKindTCP, Hostname: host, PublicIP: netip.MustParseAddr(publicIP), PublicPort: 5432, TargetPort: 5432, Scheme: "postgresql", UpstreamHostIP: &upstream, UpstreamHostPort: 49152, Status: status, ReasonCode: reasonCode, ReasonMessage: reasonMessage, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
}

func assertStableQueryPayload(t *testing.T, payload string) {
	t.Helper()
	for _, forbidden := range []string{"public_ip", "target_port", "upstream", "49152", "credential-canary", "container_ids", "config_digest"} {
		if strings.Contains(payload, forbidden) {
			t.Fatalf("query payload exposed %q: %s", forbidden, payload)
		}
	}
}

type queryRunnerStub struct{}

func (queryRunnerStub) Up(context.Context, reconcile.Request) (reconcile.Result, error) {
	return reconcile.Result{}, nil
}
