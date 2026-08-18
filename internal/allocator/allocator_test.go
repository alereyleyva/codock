package allocator

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"net/netip"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/state"
)

func TestAllocateUsesDeterministicHashAndPersistsSelection(t *testing.T) {
	ctx := context.Background()
	pool := netip.MustParsePrefix("127.80.0.0/24")
	store := newMemoryStore()
	allocatedAt := time.Date(2026, 8, 18, 12, 0, 0, 0, time.UTC)
	allocator, err := New(pool, store, nil, WithClock(func() time.Time { return allocatedAt }))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	got, err := allocator.Allocate(ctx, "endpoint-stable")
	if err != nil {
		t.Fatalf("Allocate() error = %v", err)
	}
	want := hashedCandidate(pool, "endpoint-stable")
	if got != want {
		t.Fatalf("Allocate() = %v, want hash candidate %v", got, want)
	}

	persisted, err := store.IPAllocation(ctx, "endpoint-stable")
	if err != nil {
		t.Fatalf("load persisted allocation: %v", err)
	}
	if persisted.Address != want || persisted.AllocationVersion != 1 || !persisted.AllocatedAt.Equal(allocatedAt) || persisted.ReleasedAt != nil {
		t.Fatalf("persisted allocation = %#v", persisted)
	}

	restarted, err := New(pool, store, nil)
	if err != nil {
		t.Fatalf("restart New() error = %v", err)
	}
	got, err = restarted.Allocate(ctx, "endpoint-stable")
	if err != nil {
		t.Fatalf("restarted Allocate() error = %v", err)
	}
	if got != want {
		t.Fatalf("restarted Allocate() = %v, want persisted %v", got, want)
	}
	if store.createCount != 1 {
		t.Fatalf("allocation creates = %d, want 1", store.createCount)
	}
}

func TestSelectChoosesStableAllocationWithoutPersisting(t *testing.T) {
	store := newMemoryStore()
	allocatedAt := time.Date(2026, 8, 18, 12, 0, 0, 0, time.UTC)
	allocator, err := New(netip.MustParsePrefix("127.80.0.0/24"), store, nil, WithClock(func() time.Time { return allocatedAt }))
	if err != nil {
		t.Fatal(err)
	}
	allocation, err := allocator.Select(context.Background(), "endpoint-pending")
	if err != nil {
		t.Fatal(err)
	}
	if allocation.EndpointID != "endpoint-pending" || !allocation.Address.IsValid() || !allocation.AllocatedAt.Equal(allocatedAt) {
		t.Fatalf("selection = %#v", allocation)
	}
	if store.createCount != 0 {
		t.Fatalf("selection persisted %d allocations", store.createCount)
	}
}

func TestAllocateSurvivesStateStoreRestart(t *testing.T) {
	ctx := context.Background()
	pool := netip.MustParsePrefix("127.80.0.0/24")
	endpointID := domain.ID("endpoint-durable")
	address := hashedCandidate(pool, endpointID)
	path := filepath.Join(t.TempDir(), "state.db")
	store, err := state.Open(ctx, path)
	if err != nil {
		t.Fatalf("open state store: %v", err)
	}
	now := time.Date(2026, 8, 18, 12, 0, 0, 0, time.UTC)
	if err := store.Transaction(ctx, func(tx *state.Store) error {
		if err := tx.CreateInstallation(ctx, domain.Installation{ID: "installation", OwnerUID: 501, SchemaVersion: 1, Domain: "dev.test", LoopbackCIDR: pool, CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.CreateProject(ctx, domain.Project{ID: "project", InstallationID: "installation", Slug: "project", RootPath: "/workspace/project", ManifestPath: "/workspace/project/codock.yaml", ManifestDigest: []byte("manifest"), CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.CreateEnvironment(ctx, domain.Environment{ID: "environment", ProjectID: "project", InstallationID: "installation", Name: "main", ProjectSlug: "project", ComposeProjectName: "project", DesiredState: domain.DesiredStateUp, DesiredGeneration: 1, LatestRequestedGeneration: 1, Status: domain.EnvironmentStatusUnknown, CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.CreateService(ctx, domain.Service{ID: "service", EnvironmentID: "environment", Name: "db", ConfigDigest: []byte("config"), Requested: true, ContainerIDs: []string{}, Status: domain.ServiceStatusUnknown, ObservedAt: now}); err != nil {
			return err
		}
		return tx.CreateEndpoint(ctx, domain.Endpoint{ID: endpointID, EnvironmentID: "environment", LogicalName: "db", ServiceName: "db", Kind: domain.EndpointKindTCP, Hostname: "db.project.dev.test", PublicIP: address, PublicPort: 5432, TargetPort: 5432, Scheme: "postgresql", Status: domain.EndpointStatusPending, CreatedAt: now, UpdatedAt: now})
	}); err != nil {
		store.Close()
		t.Fatalf("seed state store: %v", err)
	}
	allocator, err := New(pool, store, nil, WithClock(func() time.Time { return now }))
	if err != nil {
		store.Close()
		t.Fatalf("New() error = %v", err)
	}
	if got, err := allocator.Allocate(ctx, endpointID); err != nil || got != address {
		store.Close()
		t.Fatalf("Allocate() = (%v, %v), want (%v, nil)", got, err, address)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close state store: %v", err)
	}

	reopened, err := state.Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen state store: %v", err)
	}
	defer reopened.Close()
	releasedAt := now.Add(time.Hour)
	restarted, err := New(pool, reopened, nil, WithClock(func() time.Time { return releasedAt }))
	if err != nil {
		t.Fatalf("restart New() error = %v", err)
	}
	if got, err := restarted.Allocate(ctx, endpointID); err != nil || got != address {
		t.Fatalf("restarted Allocate() = (%v, %v), want persisted (%v, nil)", got, err, address)
	}
	if err := restarted.Release(ctx, endpointID); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	released, err := reopened.IPAllocation(ctx, endpointID)
	if err != nil {
		t.Fatalf("load released allocation: %v", err)
	}
	if released.ReleasedAt == nil || !released.ReleasedAt.Equal(releasedAt) {
		t.Fatalf("released_at = %v, want %v", released.ReleasedAt, releasedAt)
	}
}

func TestAllocatorValidatesCIDRAndReservesBoundaries(t *testing.T) {
	tests := []struct {
		name string
		pool netip.Prefix
	}{
		{name: "IPv6", pool: netip.MustParsePrefix("::1/128")},
		{name: "outside loopback", pool: netip.MustParsePrefix("10.0.0.0/24")},
		{name: "noncanonical", pool: netip.MustParsePrefix("127.80.0.1/24")},
		{name: "no usable addresses", pool: netip.MustParsePrefix("127.80.0.0/31")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := New(tt.pool, newMemoryStore(), nil); err == nil {
				t.Fatal("New() error = nil, want invalid CIDR error")
			}
		})
	}

	ctx := context.Background()
	pool := netip.MustParsePrefix("127.80.0.0/30")
	store := newMemoryStore()
	allocator, err := New(pool, store, nil)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	for _, endpointID := range []domain.ID{"endpoint-1", "endpoint-2"} {
		address, err := allocator.Allocate(ctx, endpointID)
		if err != nil {
			t.Fatalf("Allocate(%q) error = %v", endpointID, err)
		}
		if address == netip.MustParseAddr("127.80.0.0") || address == netip.MustParseAddr("127.80.0.3") {
			t.Fatalf("Allocate(%q) selected reserved boundary %v", endpointID, address)
		}
	}
	if _, err := allocator.Allocate(ctx, "endpoint-3"); !errors.Is(err, ErrPoolExhausted) {
		t.Fatalf("third Allocate() error = %v, want ErrPoolExhausted", err)
	}
}

func TestAllocateProbesPastPersistedCollisions(t *testing.T) {
	ctx := context.Background()
	pool := netip.MustParsePrefix("127.80.0.0/29")
	store := newMemoryStore()
	first := hashedCandidate(pool, "endpoint-collision")
	store.allocations["other-endpoint"] = domain.IPAllocation{
		EndpointID:        "other-endpoint",
		Address:           first,
		AllocationVersion: 1,
		AllocatedAt:       time.Now(),
	}
	allocator, err := New(pool, store, nil)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	got, err := allocator.Allocate(ctx, "endpoint-collision")
	if err != nil {
		t.Fatalf("Allocate() error = %v", err)
	}
	want := nextCandidate(pool, first)
	if got != want {
		t.Fatalf("Allocate() = %v, want next probe %v", got, want)
	}
}

func TestAllocateProbesPastExternalConflicts(t *testing.T) {
	ctx := context.Background()
	pool := netip.MustParsePrefix("127.80.0.0/29")
	first := hashedCandidate(pool, "endpoint-probe")
	second := nextCandidate(pool, first)
	detector := &recordingDetector{conflicts: map[netip.Addr]bool{first: true, second: true}}
	allocator, err := New(pool, newMemoryStore(), detector)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	got, err := allocator.Allocate(ctx, "endpoint-probe")
	if err != nil {
		t.Fatalf("Allocate() error = %v", err)
	}
	want := nextCandidate(pool, second)
	if got != want {
		t.Fatalf("Allocate() = %v, want third probe %v", got, want)
	}
	wantProbes := []netip.Addr{first, second, want}
	if len(detector.probes) != len(wantProbes) {
		t.Fatalf("probes = %v, want %v", detector.probes, wantProbes)
	}
	for index := range wantProbes {
		if detector.probes[index] != wantProbes[index] {
			t.Fatalf("probes = %v, want %v", detector.probes, wantProbes)
		}
	}
}

func TestAllocateRetainsPersistedAddressWhenItConflicts(t *testing.T) {
	ctx := context.Background()
	address := netip.MustParseAddr("127.80.0.42")
	store := newMemoryStore()
	store.allocations["endpoint-retained"] = domain.IPAllocation{
		EndpointID:        "endpoint-retained",
		Address:           address,
		AllocationVersion: 1,
		AllocatedAt:       time.Now(),
	}
	detector := &recordingDetector{conflicts: map[netip.Addr]bool{address: true}}
	allocator, err := New(netip.MustParsePrefix("127.80.0.0/24"), store, detector)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	got, err := allocator.Allocate(ctx, "endpoint-retained")
	if got != address {
		t.Fatalf("Allocate() address = %v, want retained %v", got, address)
	}
	if !errors.Is(err, ErrAddressConflict) {
		t.Fatalf("Allocate() error = %v, want ErrAddressConflict", err)
	}
	if store.createCount != 0 {
		t.Fatalf("allocation creates = %d, want 0", store.createCount)
	}
}

func TestAllocateReturnsPersistenceFailures(t *testing.T) {
	store := newMemoryStore()
	wantErr := errors.New("write failed")
	store.createError = wantErr
	allocator, err := New(netip.MustParsePrefix("127.80.0.0/29"), store, nil)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	_, err = allocator.Allocate(context.Background(), "endpoint-write-failure")
	if !errors.Is(err, wantErr) {
		t.Fatalf("Allocate() error = %v, want persistence error %v", err, wantErr)
	}
	if store.createAttempts != 1 {
		t.Fatalf("create attempts = %d, want 1", store.createAttempts)
	}
}

func TestReleasePersistsOnceAndPreventsImmediateReuse(t *testing.T) {
	ctx := context.Background()
	pool := netip.MustParsePrefix("127.80.0.0/30")
	store := newMemoryStore()
	releasedAt := time.Date(2026, 8, 18, 13, 0, 0, 0, time.UTC)
	allocator, err := New(pool, store, nil, WithClock(func() time.Time { return releasedAt }))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	address, err := allocator.Allocate(ctx, "endpoint-release")
	if err != nil {
		t.Fatalf("Allocate() error = %v", err)
	}
	if err := allocator.Release(ctx, "endpoint-release"); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	if err := allocator.Release(ctx, "endpoint-release"); err != nil {
		t.Fatalf("second Release() error = %v", err)
	}
	allocation, err := store.IPAllocation(ctx, "endpoint-release")
	if err != nil {
		t.Fatalf("load released allocation: %v", err)
	}
	if allocation.ReleasedAt == nil || !allocation.ReleasedAt.Equal(releasedAt) {
		t.Fatalf("released_at = %v, want %v", allocation.ReleasedAt, releasedAt)
	}
	if store.releaseCount != 1 {
		t.Fatalf("release writes = %d, want 1", store.releaseCount)
	}

	matchingEndpoint := endpointHashingTo(pool, address, "replacement")
	replacement, err := allocator.Allocate(ctx, matchingEndpoint)
	if err != nil {
		t.Fatalf("replacement Allocate() error = %v", err)
	}
	if replacement == address {
		t.Fatalf("replacement immediately reused released address %v", address)
	}
	if err := allocator.Release(ctx, "missing-endpoint"); err != nil {
		t.Fatalf("missing Release() error = %v", err)
	}
}

func TestReleasedAllocationCannotBeSilentlyReactivated(t *testing.T) {
	ctx := context.Background()
	releasedAt := time.Now()
	store := newMemoryStore()
	store.allocations["endpoint-released"] = domain.IPAllocation{
		EndpointID:        "endpoint-released",
		Address:           netip.MustParseAddr("127.80.0.9"),
		AllocationVersion: 1,
		AllocatedAt:       releasedAt.Add(-time.Minute),
		ReleasedAt:        &releasedAt,
	}
	allocator, err := New(netip.MustParsePrefix("127.80.0.0/24"), store, nil)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	got, err := allocator.Allocate(ctx, "endpoint-released")
	if got != (netip.Addr{}) || !errors.Is(err, ErrAllocationReleased) {
		t.Fatalf("Allocate() = (%v, %v), want zero address and ErrAllocationReleased", got, err)
	}
}

type memoryStore struct {
	mu             sync.Mutex
	allocations    map[domain.ID]domain.IPAllocation
	createError    error
	createAttempts int
	createCount    int
	releaseCount   int
}

func newMemoryStore() *memoryStore {
	return &memoryStore{allocations: make(map[domain.ID]domain.IPAllocation)}
}

func (store *memoryStore) IPAllocation(_ context.Context, endpointID domain.ID) (domain.IPAllocation, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	allocation, ok := store.allocations[endpointID]
	if !ok {
		return domain.IPAllocation{}, sql.ErrNoRows
	}
	return allocation, nil
}

func (store *memoryStore) IPAllocationByAddress(_ context.Context, address netip.Addr) (domain.IPAllocation, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	for _, allocation := range store.allocations {
		if allocation.Address == address {
			return allocation, nil
		}
	}
	return domain.IPAllocation{}, sql.ErrNoRows
}

func (store *memoryStore) CreateIPAllocation(_ context.Context, allocation domain.IPAllocation) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.createAttempts++
	if store.createError != nil {
		return store.createError
	}
	if _, exists := store.allocations[allocation.EndpointID]; exists {
		return errors.New("duplicate endpoint allocation")
	}
	for _, existing := range store.allocations {
		if existing.ReleasedAt == nil && existing.Address == allocation.Address {
			return errors.New("duplicate active address")
		}
	}
	store.allocations[allocation.EndpointID] = allocation
	store.createCount++
	return nil
}

func (store *memoryStore) ReleaseIPAllocation(_ context.Context, endpointID domain.ID, releasedAt time.Time) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	allocation, ok := store.allocations[endpointID]
	if !ok {
		return sql.ErrNoRows
	}
	if allocation.ReleasedAt == nil {
		allocation.ReleasedAt = &releasedAt
		store.allocations[endpointID] = allocation
		store.releaseCount++
	}
	return nil
}

type recordingDetector struct {
	conflicts map[netip.Addr]bool
	probes    []netip.Addr
}

func (detector *recordingDetector) Conflicts(_ context.Context, address netip.Addr) (bool, error) {
	detector.probes = append(detector.probes, address)
	return detector.conflicts[address], nil
}

func hashedCandidate(pool netip.Prefix, endpointID domain.ID) netip.Addr {
	hash := sha256.Sum256([]byte(endpointID))
	usable := uint64(1)<<(32-pool.Bits()) - 2
	offset := binary.BigEndian.Uint64(hash[:8])%usable + 1
	bytes := pool.Addr().As4()
	base := binary.BigEndian.Uint32(bytes[:])
	var candidate [4]byte
	binary.BigEndian.PutUint32(candidate[:], base+uint32(offset))
	return netip.AddrFrom4(candidate)
}

func nextCandidate(pool netip.Prefix, address netip.Addr) netip.Addr {
	if address.Next() == lastAddress(pool) {
		return pool.Addr().Next()
	}
	return address.Next()
}

func lastAddress(pool netip.Prefix) netip.Addr {
	bytes := pool.Addr().As4()
	base := binary.BigEndian.Uint32(bytes[:])
	var last [4]byte
	binary.BigEndian.PutUint32(last[:], base+uint32(uint64(1)<<(32-pool.Bits()))-1)
	return netip.AddrFrom4(last)
}

func endpointHashingTo(pool netip.Prefix, address netip.Addr, prefix string) domain.ID {
	for index := 0; ; index++ {
		endpointID := domain.ID(prefix + "-" + strconv.Itoa(index))
		if hashedCandidate(pool, endpointID) == address {
			return endpointID
		}
	}
}
