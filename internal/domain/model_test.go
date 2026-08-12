package domain

import (
	"net/netip"
	"path/filepath"
	"testing"
	"time"
)

func TestEnvironmentStatusTransitions(t *testing.T) {
	statuses := []EnvironmentStatus{
		EnvironmentStatusUnknown,
		EnvironmentStatusStarting,
		EnvironmentStatusReady,
		EnvironmentStatusDegraded,
		EnvironmentStatusFailed,
		EnvironmentStatusStopping,
		EnvironmentStatusStopped,
	}
	allowed := map[EnvironmentStatus]map[EnvironmentStatus]bool{
		EnvironmentStatusUnknown: {
			EnvironmentStatusStarting: true,
		},
		EnvironmentStatusStarting: {
			EnvironmentStatusReady:    true,
			EnvironmentStatusDegraded: true,
			EnvironmentStatusFailed:   true,
			EnvironmentStatusStopping: true,
		},
		EnvironmentStatusReady: {
			EnvironmentStatusStarting: true,
			EnvironmentStatusDegraded: true,
			EnvironmentStatusFailed:   true,
			EnvironmentStatusStopping: true,
		},
		EnvironmentStatusDegraded: {
			EnvironmentStatusStarting: true,
			EnvironmentStatusReady:    true,
			EnvironmentStatusFailed:   true,
			EnvironmentStatusStopping: true,
		},
		EnvironmentStatusFailed: {
			EnvironmentStatusStarting: true,
			EnvironmentStatusReady:    true,
			EnvironmentStatusDegraded: true,
			EnvironmentStatusStopping: true,
		},
		EnvironmentStatusStopping: {
			EnvironmentStatusStopped:  true,
			EnvironmentStatusDegraded: true,
			EnvironmentStatusFailed:   true,
		},
		EnvironmentStatusStopped: {
			EnvironmentStatusStarting: true,
			EnvironmentStatusStopping: true,
		},
	}

	for _, from := range statuses {
		for _, to := range statuses {
			t.Run(string(from)+"_to_"+string(to), func(t *testing.T) {
				if got, want := from.CanTransitionTo(to), allowed[from][to]; got != want {
					t.Fatalf("CanTransitionTo(%q) = %t, want %t", to, got, want)
				}
			})
		}
	}
}

func TestEndpointStatusTransitions(t *testing.T) {
	statuses := []EndpointStatus{
		EndpointStatusPending,
		EndpointStatusAvailable,
		EndpointStatusUnavailable,
		EndpointStatusRemoving,
		EndpointStatusRemoved,
	}
	allowed := map[EndpointStatus]map[EndpointStatus]bool{
		EndpointStatusPending: {
			EndpointStatusAvailable:   true,
			EndpointStatusUnavailable: true,
			EndpointStatusRemoving:    true,
		},
		EndpointStatusAvailable: {
			EndpointStatusUnavailable: true,
			EndpointStatusRemoving:    true,
		},
		EndpointStatusUnavailable: {
			EndpointStatusAvailable: true,
			EndpointStatusRemoving:  true,
		},
		EndpointStatusRemoving: {
			EndpointStatusRemoved:     true,
			EndpointStatusUnavailable: true,
		},
		EndpointStatusRemoved: {
			EndpointStatusPending: true,
		},
	}

	for _, from := range statuses {
		for _, to := range statuses {
			t.Run(string(from)+"_to_"+string(to), func(t *testing.T) {
				if got, want := from.CanTransitionTo(to), allowed[from][to]; got != want {
					t.Fatalf("CanTransitionTo(%q) = %t, want %t", to, got, want)
				}
			})
		}
	}
}

func TestOperationStatusTransitions(t *testing.T) {
	statuses := []OperationStatus{
		OperationStatusQueued,
		OperationStatusRunning,
		OperationStatusSucceeded,
		OperationStatusFailed,
	}
	allowed := map[OperationStatus]map[OperationStatus]bool{
		OperationStatusQueued: {
			OperationStatusRunning: true,
		},
		OperationStatusRunning: {
			OperationStatusSucceeded: true,
			OperationStatusFailed:    true,
		},
	}

	for _, from := range statuses {
		for _, to := range statuses {
			t.Run(string(from)+"_to_"+string(to), func(t *testing.T) {
				if got, want := from.CanTransitionTo(to), allowed[from][to]; got != want {
					t.Fatalf("CanTransitionTo(%q) = %t, want %t", to, got, want)
				}
			})
		}
	}
}

func TestDomainModelInvariants(t *testing.T) {
	now := time.Date(2026, time.August, 12, 10, 0, 0, 0, time.UTC)
	later := now.Add(time.Minute)
	root := filepath.Join(string(filepath.Separator), "work", "payments")
	targetGeneration := int64(2)
	requestedUp := DesiredStateUp
	startedAt := now.Add(time.Second)
	finishedAt := now.Add(2 * time.Second)
	upstreamIP := netip.MustParseAddr("127.0.0.1")

	tests := []struct {
		name  string
		model validatable
	}{
		{
			name: "installation",
			model: &Installation{
				ID:            "installation-1",
				OwnerUID:      501,
				SchemaVersion: 1,
				Domain:        "dev.test",
				LoopbackCIDR:  netip.MustParsePrefix("127.80.0.0/16"),
				CreatedAt:     now,
				UpdatedAt:     later,
			},
		},
		{
			name: "project",
			model: &Project{
				ID:             "project-1",
				InstallationID: "installation-1",
				Slug:           "payments-api",
				RootPath:       root,
				ManifestPath:   filepath.Join(root, "codock.yaml"),
				ManifestDigest: []byte("digest"),
				CreatedAt:      now,
				UpdatedAt:      later,
			},
		},
		{
			name: "environment",
			model: &Environment{
				ID:                        "environment-1",
				ProjectID:                 "project-1",
				InstallationID:            "installation-1",
				Name:                      "main",
				ProjectSlug:               "payments-api",
				ComposeProjectName:        "payments-api",
				DesiredState:              DesiredStateUp,
				DesiredGeneration:         2,
				LatestRequestedGeneration: 3,
				ObservedGeneration:        1,
				Status:                    EnvironmentStatusStarting,
				CreatedAt:                 now,
				UpdatedAt:                 later,
			},
		},
		{
			name: "service",
			model: &Service{
				ID:            "service-1",
				EnvironmentID: "environment-1",
				Name:          "api",
				ConfigDigest:  []byte("digest"),
				ContainerIDs:  []string{},
				Status:        ServiceStatusRunning,
				ObservedAt:    now,
			},
		},
		{
			name: "http endpoint",
			model: &Endpoint{
				ID:               "endpoint-1",
				EnvironmentID:    "environment-1",
				LogicalName:      "web",
				ServiceName:      "api",
				Kind:             EndpointKindHTTP,
				Hostname:         "payments-api.dev.test",
				PublicIP:         netip.MustParseAddr("127.0.0.1"),
				PublicPort:       80,
				TargetPort:       8080,
				Scheme:           "http",
				UpstreamHostIP:   &upstreamIP,
				UpstreamHostPort: 49152,
				Status:           EndpointStatusAvailable,
				CreatedAt:        now,
				UpdatedAt:        later,
			},
		},
		{
			name: "tcp endpoint",
			model: &Endpoint{
				ID:            "endpoint-2",
				EnvironmentID: "environment-1",
				LogicalName:   "db",
				ServiceName:   "postgres",
				Kind:          EndpointKindTCP,
				Hostname:      "db.payments-api.dev.test",
				PublicIP:      netip.MustParseAddr("127.80.0.2"),
				PublicPort:    5432,
				TargetPort:    5432,
				Scheme:        "postgresql",
				Status:        EndpointStatusPending,
				CreatedAt:     now,
				UpdatedAt:     later,
			},
		},
		{
			name: "allocation",
			model: &IPAllocation{
				EndpointID:        "endpoint-2",
				Address:           netip.MustParseAddr("127.80.0.2"),
				AllocationVersion: 1,
				AllocatedAt:       now,
			},
		},
		{
			name: "operation",
			model: &Operation{
				ID:                    "operation-1",
				RequestID:             "request-1",
				EnvironmentID:         "environment-1",
				Action:                OperationActionUp,
				RequestFingerprint:    []byte("digest"),
				TargetGeneration:      &targetGeneration,
				RequestedDesiredState: &requestedUp,
				Status:                OperationStatusSucceeded,
				Phase:                 "complete",
				AttemptCount:          1,
				CreatedAt:             now,
				StartedAt:             &startedAt,
				FinishedAt:            &finishedAt,
			},
		},
		{
			name: "managed resource",
			model: &ManagedResource{
				ID:                "resource-1",
				InstallationID:    "installation-1",
				EnvironmentID:     "environment-1",
				Kind:              ManagedResourceKindContainer,
				Provider:          ResourceProviderDocker,
				ExternalID:        "container-id",
				OwnershipToken:    "ownership-token",
				DesiredGeneration: 2,
				Metadata:          map[string]any{},
				CreatedAt:         now,
				LastObservedAt:    later,
			},
		},
		{
			name: "volume claim",
			model: &VolumeClaim{
				ID:             "volume-1",
				EnvironmentID:  "environment-1",
				ComposeKey:     "database",
				DockerVolumeID: "payments_database",
				Class:          VolumeClassEnvironmentOwned,
				OwnershipToken: "ownership-token",
				CreatedAt:      now,
				LastObservedAt: later,
			},
		},
		{
			name: "generated artifact",
			model: &GeneratedArtifact{
				ID:            "artifact-1",
				EnvironmentID: "environment-1",
				Kind:          GeneratedArtifactKindComposeOverride,
				Path:          filepath.Join(string(filepath.Separator), "state", "environment-1", "override.yaml"),
				ContentDigest: []byte("digest"),
				Generation:    2,
				CreatedAt:     now,
			},
		},
		{
			name: "host change receipt",
			model: &HostChangeReceipt{
				ID:             "host-change-1",
				InstallationID: "installation-1",
				Kind:           HostChangeKindHostsBlock,
				ReceiptID:      "receipt-1",
				Generation:     2,
				ObservedDigest: []byte("digest"),
				UpdatedAt:      later,
			},
		},
		{
			name: "environment tombstone",
			model: &EnvironmentTombstone{
				ID:                 "tombstone-1",
				InstallationID:     "installation-1",
				ProjectSlug:        "payments-api",
				EnvironmentName:    "preview",
				RootPath:           root,
				ComposeProjectName: "payments-api-preview",
				ForgetOperationID:  "operation-2",
				OwnershipDigest:    []byte("digest"),
				ForgottenAt:        now,
				RetainUntil:        later,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.model.Validate(); err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}

func TestDomainModelRejectsInvalidRecords(t *testing.T) {
	now := time.Date(2026, time.August, 12, 10, 0, 0, 0, time.UTC)
	root := filepath.Join(string(filepath.Separator), "work", "payments")
	requestedUp := DesiredStateUp
	targetGeneration := int64(1)

	tests := []struct {
		name  string
		model validatable
	}{
		{
			name:  "installation CIDR outside loopback",
			model: &Installation{ID: "i", OwnerUID: 501, SchemaVersion: 1, Domain: "dev.test", LoopbackCIDR: netip.MustParsePrefix("10.0.0.0/8"), CreatedAt: now, UpdatedAt: now},
		},
		{
			name:  "project slug has an edge hyphen",
			model: &Project{ID: "p", InstallationID: "i", Slug: "-payments", RootPath: root, ManifestPath: filepath.Join(root, "codock.yaml"), ManifestDigest: []byte("digest"), CreatedAt: now, UpdatedAt: now},
		},
		{
			name:  "project root is relative",
			model: &Project{ID: "p", InstallationID: "i", Slug: "payments", RootPath: "payments", ManifestPath: filepath.Join("payments", "codock.yaml"), ManifestDigest: []byte("digest"), CreatedAt: now, UpdatedAt: now},
		},
		{
			name:  "project manifest is not rooted at codock yaml",
			model: &Project{ID: "p", InstallationID: "i", Slug: "payments", RootPath: root, ManifestPath: filepath.Join(root, "other.yaml"), ManifestDigest: []byte("digest"), CreatedAt: now, UpdatedAt: now},
		},
		{
			name:  "environment has invalid desired state",
			model: &Environment{ID: "e", ProjectID: "p", InstallationID: "i", Name: "main", ProjectSlug: "payments", ComposeProjectName: "payments", DesiredState: DesiredState("sideways"), DesiredGeneration: 1, LatestRequestedGeneration: 1, ObservedGeneration: 1, Status: EnvironmentStatusReady, CreatedAt: now, UpdatedAt: now},
		},
		{
			name:  "environment observed generation exceeds desired generation",
			model: &Environment{ID: "e", ProjectID: "p", InstallationID: "i", Name: "main", ProjectSlug: "payments", ComposeProjectName: "payments", DesiredState: DesiredStateUp, DesiredGeneration: 1, LatestRequestedGeneration: 1, ObservedGeneration: 2, Status: EnvironmentStatusReady, CreatedAt: now, UpdatedAt: now},
		},
		{
			name:  "environment desired generation exceeds latest requested generation",
			model: &Environment{ID: "e", ProjectID: "p", InstallationID: "i", Name: "main", ProjectSlug: "payments", ComposeProjectName: "payments", DesiredState: DesiredStateUp, DesiredGeneration: 2, LatestRequestedGeneration: 1, ObservedGeneration: 1, Status: EnvironmentStatusStarting, CreatedAt: now, UpdatedAt: now},
		},
		{
			name:  "service has invalid status",
			model: &Service{ID: "s", EnvironmentID: "e", Name: "api", ConfigDigest: []byte("digest"), ContainerIDs: []string{}, Status: ServiceStatus("invalid"), ObservedAt: now},
		},
		{
			name:  "http endpoint does not use shared address",
			model: &Endpoint{ID: "ep", EnvironmentID: "e", LogicalName: "web", ServiceName: "api", Kind: EndpointKindHTTP, Hostname: "payments.dev.test", PublicIP: netip.MustParseAddr("127.80.0.2"), PublicPort: 80, TargetPort: 8080, Scheme: "http", Status: EndpointStatusPending, CreatedAt: now, UpdatedAt: now},
		},
		{
			name:  "tcp endpoint uses non-loopback address",
			model: &Endpoint{ID: "ep", EnvironmentID: "e", LogicalName: "db", ServiceName: "db", Kind: EndpointKindTCP, Hostname: "db.payments.dev.test", PublicIP: netip.MustParseAddr("192.0.2.1"), PublicPort: 5432, TargetPort: 5432, Status: EndpointStatusPending, CreatedAt: now, UpdatedAt: now},
		},
		{
			name:  "tcp endpoint scheme contains credentials",
			model: &Endpoint{ID: "ep", EnvironmentID: "e", LogicalName: "db", ServiceName: "db", Kind: EndpointKindTCP, Hostname: "db.payments.dev.test", PublicIP: netip.MustParseAddr("127.80.0.2"), PublicPort: 5432, TargetPort: 5432, Scheme: "postgresql://user:secret@", Status: EndpointStatusPending, CreatedAt: now, UpdatedAt: now},
		},
		{
			name:  "endpoint has upstream port without address",
			model: &Endpoint{ID: "ep", EnvironmentID: "e", LogicalName: "db", ServiceName: "db", Kind: EndpointKindTCP, Hostname: "db.payments.dev.test", PublicIP: netip.MustParseAddr("127.80.0.2"), PublicPort: 5432, TargetPort: 5432, UpstreamHostPort: 49152, Status: EndpointStatusPending, CreatedAt: now, UpdatedAt: now},
		},
		{
			name:  "allocation uses non-loopback address",
			model: &IPAllocation{EndpointID: "ep", Address: netip.MustParseAddr("192.0.2.1"), AllocationVersion: 1, AllocatedAt: now},
		},
		{
			name:  "operation mutation omits environment",
			model: &Operation{ID: "o", RequestID: "r", Action: OperationActionUp, RequestFingerprint: []byte("digest"), TargetGeneration: &targetGeneration, RequestedDesiredState: &requestedUp, Status: OperationStatusQueued, Phase: "queued", CreatedAt: now},
		},
		{
			name:  "up operation requests down state",
			model: &Operation{ID: "o", RequestID: "r", EnvironmentID: "e", Action: OperationActionUp, RequestFingerprint: []byte("digest"), TargetGeneration: &targetGeneration, RequestedDesiredState: desiredStatePointer(DesiredStateDown), Status: OperationStatusQueued, Phase: "queued", CreatedAt: now},
		},
		{
			name:  "terminal operation omits timestamps",
			model: &Operation{ID: "o", RequestID: "r", EnvironmentID: "e", Action: OperationActionUp, RequestFingerprint: []byte("digest"), TargetGeneration: &targetGeneration, RequestedDesiredState: &requestedUp, Status: OperationStatusSucceeded, Phase: "complete", AttemptCount: 1, CreatedAt: now},
		},
		{
			name:  "managed resource omits ownership token",
			model: &ManagedResource{ID: "r", InstallationID: "i", Kind: ManagedResourceKindContainer, Provider: ResourceProviderDocker, ExternalID: "container", DesiredGeneration: 1, Metadata: map[string]any{}, CreatedAt: now, LastObservedAt: now},
		},
		{
			name:  "environment-owned volume omits ownership token",
			model: &VolumeClaim{ID: "v", EnvironmentID: "e", ComposeKey: "data", Class: VolumeClassEnvironmentOwned, CreatedAt: now, LastObservedAt: now},
		},
		{
			name:  "generated artifact path is relative",
			model: &GeneratedArtifact{ID: "a", EnvironmentID: "e", Kind: GeneratedArtifactKindComposeOverride, Path: "override.yaml", ContentDigest: []byte("digest"), Generation: 1, CreatedAt: now},
		},
		{
			name:  "host receipt omits observed digest",
			model: &HostChangeReceipt{ID: "h", InstallationID: "i", Kind: HostChangeKindHostsBlock, ReceiptID: "receipt", Generation: 1, UpdatedAt: now},
		},
		{
			name:  "tombstone retention ends before forgetting",
			model: &EnvironmentTombstone{ID: "t", InstallationID: "i", ProjectSlug: "payments", EnvironmentName: "main", RootPath: root, ComposeProjectName: "payments", ForgetOperationID: "o", OwnershipDigest: []byte("digest"), ForgottenAt: now, RetainUntil: now.Add(-time.Second)},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.model.Validate(); err == nil {
				t.Fatal("Validate() error = nil, want invariant violation")
			}
		})
	}
}

type validatable interface {
	Validate() error
}

func desiredStatePointer(state DesiredState) *DesiredState {
	return &state
}
