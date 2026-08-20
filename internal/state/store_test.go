package state

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestRepositoriesPersistEveryFoundationalEntity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	store, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := seedEveryEntity(context.Background(), store); err != nil {
		t.Fatalf("persist entities: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	reopened, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer reopened.Close()

	installation, installationErr := reopened.Installation(context.Background(), "installation-1")
	project, projectErr := reopened.Project(context.Background(), "project-1")
	environment, environmentErr := reopened.Environment(context.Background(), "environment-1")
	service, serviceErr := reopened.Service(context.Background(), "service-1")
	endpoint, endpointErr := reopened.Endpoint(context.Background(), "endpoint-1")
	allocation, allocationErr := reopened.IPAllocation(context.Background(), "endpoint-1")
	operation, operationErr := reopened.Operation(context.Background(), "operation-forget")
	resource, resourceErr := reopened.ManagedResource(context.Background(), "resource-1")
	claim, claimErr := reopened.VolumeClaim(context.Background(), "volume-1")
	artifact, artifactErr := reopened.GeneratedArtifact(context.Background(), "artifact-1")
	receipt, receiptErr := reopened.HostChangeReceipt(context.Background(), "receipt-1")
	tombstone, tombstoneErr := reopened.EnvironmentTombstone(context.Background(), "tombstone-1")
	checks := []persistenceCheck{
		persistenceResult("installation", fixtureInstallation(), installation, installationErr),
		persistenceResult("project", fixtureProject(), project, projectErr),
		persistenceResult("environment", fixtureEnvironment(), environment, environmentErr),
		persistenceResult("service", fixtureService(), service, serviceErr),
		persistenceResult("endpoint", fixtureEndpoint(), endpoint, endpointErr),
		persistenceResult("allocation", fixtureAllocation(), allocation, allocationErr),
		persistenceResult("operation", fixtureForgetOperation(), operation, operationErr),
		persistenceResult("managed resource", fixtureManagedResource(), resource, resourceErr),
		persistenceResult("volume claim", fixtureVolumeClaim(), claim, claimErr),
		persistenceResult("generated artifact", fixtureArtifact(), artifact, artifactErr),
		persistenceResult("host receipt", fixtureReceipt(), receipt, receiptErr),
		persistenceResult("tombstone", fixtureTombstone(), tombstone, tombstoneErr),
	}
	for _, check := range checks {
		if check.err != nil {
			t.Errorf("load %s: %v", check.name, check.err)
			continue
		}
		if !reflect.DeepEqual(check.got, check.want) {
			t.Errorf("%s = %#v, want %#v", check.name, check.got, check.want)
		}
	}
}

func TestOpenReadOnlyQueriesWithoutCreatingOrMutatingState(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	path := filepath.Join(directory, "state.db")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateInstallation(ctx, fixtureInstallation()); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	beforeEntries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}

	readOnly, err := OpenReadOnly(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	installation, err := readOnly.Installation(ctx, fixtureInstallation().ID)
	if err != nil || installation.ID != fixtureInstallation().ID {
		t.Fatalf("installation = %#v, error = %v", installation, err)
	}
	other := fixtureInstallation()
	other.ID = "other-installation"
	if err := readOnly.CreateInstallation(ctx, other); err == nil {
		t.Fatal("read-only store accepted a write")
	}
	if err := readOnly.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, before) {
		t.Fatal("read-only open changed the database")
	}
	afterEntries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(afterEntries, beforeEntries) {
		t.Fatalf("read-only open changed directory entries from %v to %v", beforeEntries, afterEntries)
	}

	missing := filepath.Join(directory, "missing.db")
	if opened, err := OpenReadOnly(ctx, missing); err == nil {
		opened.Close()
		t.Fatal("read-only open created a missing database")
	}
	if _, err := os.Lstat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing database inspection error = %v", err)
	}
}

func TestTransactionRollsBackEveryWrite(t *testing.T) {
	store := openTestStore(t)
	wantErr := errors.New("stop")
	err := store.Transaction(context.Background(), func(tx *Store) error {
		if err := tx.CreateInstallation(context.Background(), fixtureInstallation()); err != nil {
			return err
		}
		if err := tx.CreateProject(context.Background(), fixtureProject()); err != nil {
			return err
		}
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("transaction error = %v, want %v", err, wantErr)
	}
	for _, table := range []string{"installations", "projects"} {
		count, err := countRows(context.Background(), store, table)
		if err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Errorf("%s rows = %d after rollback, want 0", table, count)
		}
	}
}

func TestTransactionCommitsAsOneBoundary(t *testing.T) {
	store := openTestStore(t)
	err := store.Transaction(context.Background(), func(tx *Store) error {
		if err := tx.CreateInstallation(context.Background(), fixtureInstallation()); err != nil {
			return err
		}
		return tx.CreateProject(context.Background(), fixtureProject())
	})
	if err != nil {
		t.Fatalf("commit transaction: %v", err)
	}
	for _, table := range []string{"installations", "projects"} {
		count, err := countRows(context.Background(), store, table)
		if err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 1 {
			t.Errorf("%s rows = %d after commit, want 1", table, count)
		}
	}
}

func TestEndpointAndAllocationShareTransactionBoundary(t *testing.T) {
	store := openSeededStore(t)
	endpoint := fixtureOtherEndpoint()
	endpoint.ID = "endpoint-3"
	endpoint.LogicalName = "cache"
	endpoint.Hostname = "cache.other.dev.test"
	endpoint.PublicPort = 6379
	allocation := fixtureAllocation()
	allocation.EndpointID = endpoint.ID

	if err := store.Transaction(context.Background(), func(tx *Store) error {
		if err := tx.CreateEndpoint(context.Background(), endpoint); err != nil {
			return err
		}
		return tx.CreateIPAllocation(context.Background(), allocation)
	}); err == nil {
		t.Fatal("duplicate active allocation succeeded")
	}

	var count int
	if err := store.queryRow(context.Background(), `SELECT count(*) FROM endpoints WHERE id = ?`, endpoint.ID).Scan(&count); err != nil {
		t.Fatalf("count rolled back endpoint: %v", err)
	}
	if count != 0 {
		t.Fatalf("endpoint rows after allocation failure = %d, want 0", count)
	}
}

func TestRepositoryRejectsInvalidDomainEntityBeforeWriting(t *testing.T) {
	store := openTestStore(t)
	installation := fixtureInstallation()
	installation.Domain = "example.test"
	if err := store.CreateInstallation(context.Background(), installation); err == nil {
		t.Fatal("invalid installation was accepted")
	}
	count, err := countRows(context.Background(), store, "installations")
	if err != nil {
		t.Fatalf("count installations: %v", err)
	}
	if count != 0 {
		t.Fatalf("installation rows = %d, want 0", count)
	}
}

func TestOnlyOneStoreCanOwnDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	first, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	defer first.Close()
	if _, err := Open(context.Background(), path); !errors.Is(err, ErrDatabaseOwned) {
		t.Fatalf("second open error = %v, want ErrDatabaseOwned", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close first owner: %v", err)
	}
	second, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open after owner closed: %v", err)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("close second owner: %v", err)
	}
}

func TestCrashReopenDurability(t *testing.T) {
	if os.Getenv("CODOCK_STATE_CRASH_HELPER") == "1" {
		store, err := Open(context.Background(), os.Getenv("CODOCK_STATE_PATH"))
		if err != nil {
			os.Exit(2)
		}
		if err := store.CreateInstallation(context.Background(), fixtureInstallation()); err != nil {
			os.Exit(3)
		}
		os.Exit(0)
	}

	path := filepath.Join(t.TempDir(), "state.db")
	command := exec.Command(os.Args[0], "-test.run=^TestCrashReopenDurability$")
	command.Env = append(os.Environ(), "CODOCK_STATE_CRASH_HELPER=1", "CODOCK_STATE_PATH="+path)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("crash helper: %v: %s", err, output)
	}

	store, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("reopen after crash: %v", err)
	}
	defer store.Close()
	got, err := store.Installation(context.Background(), "installation-1")
	if err != nil {
		t.Fatalf("load durable installation: %v", err)
	}
	if !reflect.DeepEqual(got, fixtureInstallation()) {
		t.Fatalf("installation after crash = %#v, want %#v", got, fixtureInstallation())
	}
}

func seedEveryEntity(ctx context.Context, store *Store) error {
	return store.Transaction(ctx, func(tx *Store) error {
		creates := []func() error{
			func() error { return tx.CreateInstallation(ctx, fixtureInstallation()) },
			func() error { return tx.CreateProject(ctx, fixtureProject()) },
			func() error { return tx.CreateProject(ctx, fixtureOtherProject()) },
			func() error { return tx.CreateEnvironment(ctx, fixtureEnvironment()) },
			func() error { return tx.CreateEnvironment(ctx, fixtureOtherEnvironment()) },
			func() error { return tx.CreateService(ctx, fixtureService()) },
			func() error { return tx.CreateService(ctx, fixtureOtherService()) },
			func() error { return tx.CreateEndpoint(ctx, fixtureEndpoint()) },
			func() error { return tx.CreateEndpoint(ctx, fixtureHTTPEndpoint()) },
			func() error { return tx.CreateEndpoint(ctx, fixtureOtherEndpoint()) },
			func() error { return tx.CreateIPAllocation(ctx, fixtureAllocation()) },
			func() error { return tx.CreateOperation(ctx, fixtureForgetOperation()) },
			func() error { return tx.CreateOperation(ctx, fixtureRunningOperation()) },
			func() error { return tx.CreateOperation(ctx, fixtureQueuedOperation()) },
			func() error { return tx.CreateManagedResource(ctx, fixtureManagedResource()) },
			func() error { return tx.CreateVolumeClaim(ctx, fixtureVolumeClaim()) },
			func() error { return tx.CreateGeneratedArtifact(ctx, fixtureArtifact()) },
			func() error { return tx.CreateHostChangeReceipt(ctx, fixtureReceipt()) },
			func() error { return tx.CreateEnvironmentTombstone(ctx, fixtureTombstone()) },
		}
		for _, create := range creates {
			if err := create(); err != nil {
				return err
			}
		}
		return nil
	})
}

type persistenceCheck struct {
	name string
	got  any
	want any
	err  error
}

func persistenceResult[T any](name string, want T, got T, err error) persistenceCheck {
	return persistenceCheck{name: name, got: got, want: want, err: err}
}

func fixtureTime() time.Time {
	return time.Date(2026, 8, 12, 12, 0, 0, 0, time.UTC)
}

func fixtureInstallation() domain.Installation {
	now := fixtureTime()
	return domain.Installation{ID: "installation-1", OwnerUID: 501, SchemaVersion: 1, Domain: "dev.test", LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now}
}

func fixtureProject() domain.Project {
	now := fixtureTime()
	return domain.Project{ID: "project-1", InstallationID: "installation-1", Slug: "project", RootPath: "/workspace/project", ManifestPath: "/workspace/project/codock.yaml", ManifestDigest: []byte("manifest"), CreatedAt: now, UpdatedAt: now}
}

func fixtureOtherProject() domain.Project {
	project := fixtureProject()
	project.ID = "project-other"
	project.Slug = "other"
	return project
}

func fixtureEnvironment() domain.Environment {
	now := fixtureTime()
	return domain.Environment{ID: "environment-1", ProjectID: "project-1", InstallationID: "installation-1", Name: "main", ProjectSlug: "project", ComposeProjectName: "project", DesiredState: domain.DesiredStateUp, DesiredGeneration: 1, LatestRequestedGeneration: 1, ObservedGeneration: 1, Status: domain.EnvironmentStatusReady, CreatedAt: now, UpdatedAt: now}
}

func fixtureOtherEnvironment() domain.Environment {
	environment := fixtureEnvironment()
	environment.ID = "environment-2"
	environment.ProjectID = "project-other"
	environment.ProjectSlug = "other"
	environment.ComposeProjectName = "other"
	return environment
}

func fixtureService() domain.Service {
	return domain.Service{ID: "service-1", EnvironmentID: "environment-1", Name: "db", ConfigDigest: []byte("config"), Requested: true, ContainerIDs: []string{"container-1"}, Status: domain.ServiceStatusRunning, ObservedAt: fixtureTime()}
}

func fixtureOtherService() domain.Service {
	service := fixtureService()
	service.ID = "service-other"
	service.EnvironmentID = "environment-2"
	return service
}

func fixtureEndpoint() domain.Endpoint {
	now := fixtureTime()
	return domain.Endpoint{ID: "endpoint-1", EnvironmentID: "environment-1", LogicalName: "db", ServiceName: "db", Kind: domain.EndpointKindTCP, Hostname: "db.project.dev.test", PublicIP: netip.MustParseAddr("127.80.0.2"), PublicPort: 5432, TargetPort: 5432, Scheme: "postgresql", Status: domain.EndpointStatusAvailable, CreatedAt: now, UpdatedAt: now}
}

func fixtureHTTPEndpoint() domain.Endpoint {
	endpoint := fixtureEndpoint()
	endpoint.ID = "endpoint-http"
	endpoint.LogicalName = "web"
	endpoint.Kind = domain.EndpointKindHTTP
	endpoint.Hostname = "project.dev.test"
	endpoint.PublicIP = netip.MustParseAddr("127.0.0.1")
	endpoint.PublicPort = 80
	endpoint.TargetPort = 8080
	endpoint.Scheme = "http"
	return endpoint
}

func fixtureOtherEndpoint() domain.Endpoint {
	endpoint := fixtureEndpoint()
	endpoint.ID = "endpoint-2"
	endpoint.EnvironmentID = "environment-2"
	endpoint.Hostname = "db.other.dev.test"
	endpoint.PublicIP = netip.MustParseAddr("127.80.0.3")
	return endpoint
}

func fixtureAllocation() domain.IPAllocation {
	return domain.IPAllocation{EndpointID: "endpoint-1", Address: netip.MustParseAddr("127.80.0.2"), AllocationVersion: 1, AllocatedAt: fixtureTime()}
}

func fixtureForgetOperation() domain.Operation {
	now := fixtureTime()
	generation := int64(1)
	desired := domain.DesiredStateDown
	return domain.Operation{ID: "operation-forget", RequestID: "request-forget", EnvironmentID: "environment-1", Action: domain.OperationActionForget, RequestFingerprint: []byte("forget"), TargetGeneration: &generation, RequestedDesiredState: &desired, ForgetAfterDown: true, Status: domain.OperationStatusSucceeded, Phase: "complete", AttemptCount: 1, CreatedAt: now, StartedAt: &now, FinishedAt: &now}
}

func fixtureRunningOperation() domain.Operation {
	now := fixtureTime()
	return domain.Operation{ID: "operation-running", RequestID: "request-running", EnvironmentID: "environment-1", Action: domain.OperationActionReconcile, RequestFingerprint: []byte("running"), Status: domain.OperationStatusRunning, Phase: "observe", AttemptCount: 1, CreatedAt: now, StartedAt: &now}
}

func fixtureQueuedOperation() domain.Operation {
	now := fixtureTime().Add(time.Minute)
	generation := int64(2)
	desired := domain.DesiredStateDown
	return domain.Operation{ID: "operation-queued", RequestID: "request-queued", EnvironmentID: "environment-1", Action: domain.OperationActionDown, RequestFingerprint: []byte("queued"), TargetGeneration: &generation, RequestedDesiredState: &desired, Status: domain.OperationStatusQueued, Phase: "queued", CreatedAt: now}
}

func fixtureManagedResource() domain.ManagedResource {
	now := fixtureTime()
	return domain.ManagedResource{ID: "resource-1", InstallationID: "installation-1", EnvironmentID: "environment-1", Kind: domain.ManagedResourceKindContainer, Provider: domain.ResourceProviderDocker, ExternalID: "container-1", OwnershipToken: "token", DesiredGeneration: 1, Metadata: map[string]any{"name": "db"}, CreatedAt: now, LastObservedAt: now}
}

func fixtureVolumeClaim() domain.VolumeClaim {
	now := fixtureTime()
	return domain.VolumeClaim{ID: "volume-1", EnvironmentID: "environment-1", ComposeKey: "data", DockerVolumeID: "project_data", Class: domain.VolumeClassEnvironmentOwned, OwnershipToken: "volume-token", CreatedAt: now, LastObservedAt: now}
}

func fixtureArtifact() domain.GeneratedArtifact {
	return domain.GeneratedArtifact{ID: "artifact-1", EnvironmentID: "environment-1", Kind: domain.GeneratedArtifactKindComposeOverride, Path: "/state/environment-1/override.yaml", ContentDigest: []byte("override"), Generation: 1, CreatedAt: fixtureTime()}
}

func fixtureReceipt() domain.HostChangeReceipt {
	return domain.HostChangeReceipt{ID: "receipt-1", InstallationID: "installation-1", Kind: domain.HostChangeKindHostsBlock, ReceiptID: "host-receipt-1", Generation: 1, ObservedDigest: []byte("hosts"), UpdatedAt: fixtureTime()}
}

func fixtureTombstone() domain.EnvironmentTombstone {
	now := fixtureTime()
	return domain.EnvironmentTombstone{ID: "tombstone-1", InstallationID: "installation-1", ProjectSlug: "project", EnvironmentName: "main", RootPath: "/workspace/project", ComposeProjectName: "project", ForgetOperationID: "operation-forget", OwnershipDigest: []byte("ownership"), ForgottenAt: now, RetainUntil: now.Add(24 * time.Hour)}
}
