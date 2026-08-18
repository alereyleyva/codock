package allocator

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

const AllocationVersion = 1

var (
	ErrAddressConflict    = errors.New("allocated address conflicts with host state")
	ErrAllocationReleased = errors.New("allocation has been released")
	ErrPoolExhausted      = errors.New("loopback allocation pool is exhausted")
)

type Store interface {
	IPAllocation(context.Context, domain.ID) (domain.IPAllocation, error)
	IPAllocationByAddress(context.Context, netip.Addr) (domain.IPAllocation, error)
	CreateIPAllocation(context.Context, domain.IPAllocation) error
	ReleaseIPAllocation(context.Context, domain.ID, time.Time) error
}

type ConflictDetector interface {
	Conflicts(context.Context, netip.Addr) (bool, error)
}

type AddressConflictError struct {
	Address netip.Addr
}

func (err *AddressConflictError) Error() string {
	return fmt.Sprintf("loopback address %s: %v", err.Address, ErrAddressConflict)
}

func (err *AddressConflictError) Unwrap() error {
	return ErrAddressConflict
}

type Option func(*Allocator)

func WithClock(now func() time.Time) Option {
	return func(allocator *Allocator) {
		allocator.now = now
	}
}

type Allocator struct {
	pool             netip.Prefix
	store            Store
	conflictDetector ConflictDetector
	now              func() time.Time
	usableAddresses  uint64
	mu               sync.Mutex
}

func (allocator *Allocator) Select(ctx context.Context, endpointID domain.ID) (domain.IPAllocation, error) {
	if strings.TrimSpace(string(endpointID)) == "" {
		return domain.IPAllocation{}, errors.New("endpoint ID is required")
	}
	allocator.mu.Lock()
	defer allocator.mu.Unlock()

	persisted, err := allocator.store.IPAllocation(ctx, endpointID)
	if err == nil {
		if persisted.ReleasedAt != nil {
			return domain.IPAllocation{}, ErrAllocationReleased
		}
		conflicts, conflictErr := allocator.conflicts(ctx, persisted.Address)
		if conflictErr != nil {
			return domain.IPAllocation{}, conflictErr
		}
		if conflicts {
			return domain.IPAllocation{}, &AddressConflictError{Address: persisted.Address}
		}
		return persisted, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return domain.IPAllocation{}, fmt.Errorf("load endpoint allocation: %w", err)
	}

	candidate := allocator.firstCandidate(endpointID)
	for range allocator.usableAddresses {
		_, err := allocator.store.IPAllocationByAddress(ctx, candidate)
		if err == nil {
			candidate = allocator.nextCandidate(candidate)
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return domain.IPAllocation{}, fmt.Errorf("inspect loopback address %s: %w", candidate, err)
		}
		conflicts, err := allocator.conflicts(ctx, candidate)
		if err != nil {
			return domain.IPAllocation{}, err
		}
		if conflicts {
			candidate = allocator.nextCandidate(candidate)
			continue
		}
		return domain.IPAllocation{EndpointID: endpointID, Address: candidate, AllocationVersion: AllocationVersion, AllocatedAt: allocator.now().UTC()}, nil
	}
	return domain.IPAllocation{}, ErrPoolExhausted
}

func New(pool netip.Prefix, store Store, conflictDetector ConflictDetector, options ...Option) (*Allocator, error) {
	usableAddresses, err := validatePool(pool)
	if err != nil {
		return nil, err
	}
	if store == nil {
		return nil, errors.New("allocation store is required")
	}
	allocator := &Allocator{
		pool:             pool,
		store:            store,
		conflictDetector: conflictDetector,
		now:              time.Now,
		usableAddresses:  usableAddresses,
	}
	for _, option := range options {
		if option != nil {
			option(allocator)
		}
	}
	if allocator.now == nil {
		return nil, errors.New("allocator clock is required")
	}
	return allocator, nil
}

func (allocator *Allocator) Allocate(ctx context.Context, endpointID domain.ID) (netip.Addr, error) {
	if strings.TrimSpace(string(endpointID)) == "" {
		return netip.Addr{}, errors.New("endpoint ID is required")
	}
	allocator.mu.Lock()
	defer allocator.mu.Unlock()

	persisted, err := allocator.store.IPAllocation(ctx, endpointID)
	if err == nil {
		if persisted.ReleasedAt != nil {
			return netip.Addr{}, ErrAllocationReleased
		}
		conflicts, conflictErr := allocator.conflicts(ctx, persisted.Address)
		if conflictErr != nil {
			return persisted.Address, conflictErr
		}
		if conflicts {
			return persisted.Address, &AddressConflictError{Address: persisted.Address}
		}
		return persisted.Address, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return netip.Addr{}, fmt.Errorf("load endpoint allocation: %w", err)
	}

	first := allocator.firstCandidate(endpointID)
	candidate := first
	for range allocator.usableAddresses {
		_, err := allocator.store.IPAllocationByAddress(ctx, candidate)
		if err == nil {
			candidate = allocator.nextCandidate(candidate)
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return netip.Addr{}, fmt.Errorf("inspect loopback address %s: %w", candidate, err)
		}
		conflicts, err := allocator.conflicts(ctx, candidate)
		if err != nil {
			return netip.Addr{}, err
		}
		if conflicts {
			candidate = allocator.nextCandidate(candidate)
			continue
		}
		allocation := domain.IPAllocation{
			EndpointID:        endpointID,
			Address:           candidate,
			AllocationVersion: AllocationVersion,
			AllocatedAt:       allocator.now().UTC(),
		}
		if err := allocator.store.CreateIPAllocation(ctx, allocation); err == nil {
			return candidate, nil
		} else if recovered, occupied, recoveredErr := allocator.recoverConcurrentAllocation(ctx, endpointID, candidate); recoveredErr != nil {
			return netip.Addr{}, errors.Join(fmt.Errorf("persist loopback allocation: %w", err), recoveredErr)
		} else if recovered.IsValid() {
			return recovered, nil
		} else if !occupied {
			return netip.Addr{}, fmt.Errorf("persist loopback allocation: %w", err)
		}
		candidate = allocator.nextCandidate(candidate)
	}
	return netip.Addr{}, ErrPoolExhausted
}

func (allocator *Allocator) Release(ctx context.Context, endpointID domain.ID) error {
	if strings.TrimSpace(string(endpointID)) == "" {
		return errors.New("endpoint ID is required")
	}
	allocator.mu.Lock()
	defer allocator.mu.Unlock()

	allocation, err := allocator.store.IPAllocation(ctx, endpointID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load endpoint allocation: %w", err)
	}
	if allocation.ReleasedAt != nil {
		return nil
	}
	if err := allocator.store.ReleaseIPAllocation(ctx, endpointID, allocator.now().UTC()); err != nil {
		return fmt.Errorf("release endpoint allocation: %w", err)
	}
	return nil
}

func validatePool(pool netip.Prefix) (uint64, error) {
	loopback := netip.MustParsePrefix("127.0.0.0/8")
	if !pool.IsValid() || !pool.Addr().Is4() || pool != pool.Masked() || !loopback.Contains(pool.Addr()) {
		return 0, errors.New("allocation pool must be a canonical IPv4 CIDR inside 127.0.0.0/8")
	}
	addressCount := uint64(1) << (32 - pool.Bits())
	if addressCount <= 2 {
		return 0, errors.New("allocation pool must contain addresses beyond its reserved boundaries")
	}
	return addressCount - 2, nil
}

func (allocator *Allocator) firstCandidate(endpointID domain.ID) netip.Addr {
	hash := sha256.Sum256([]byte(endpointID))
	offset := binary.BigEndian.Uint64(hash[:8])%allocator.usableAddresses + 1
	return addressAtOffset(allocator.pool.Addr(), offset)
}

func (allocator *Allocator) nextCandidate(address netip.Addr) netip.Addr {
	next := address.Next()
	if next == addressAtOffset(allocator.pool.Addr(), allocator.usableAddresses+1) {
		return allocator.pool.Addr().Next()
	}
	return next
}

func (allocator *Allocator) conflicts(ctx context.Context, address netip.Addr) (bool, error) {
	if allocator.conflictDetector == nil {
		return false, nil
	}
	conflicts, err := allocator.conflictDetector.Conflicts(ctx, address)
	if err != nil {
		return false, fmt.Errorf("probe loopback address %s: %w", address, err)
	}
	return conflicts, nil
}

func (allocator *Allocator) recoverConcurrentAllocation(ctx context.Context, endpointID domain.ID, candidate netip.Addr) (netip.Addr, bool, error) {
	allocation, err := allocator.store.IPAllocation(ctx, endpointID)
	if err == nil {
		if allocation.ReleasedAt != nil {
			return netip.Addr{}, false, ErrAllocationReleased
		}
		return allocation.Address, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return netip.Addr{}, false, fmt.Errorf("reload endpoint allocation: %w", err)
	}
	_, err = allocator.store.IPAllocationByAddress(ctx, candidate)
	if err == nil {
		return netip.Addr{}, true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return netip.Addr{}, false, nil
	}
	return netip.Addr{}, false, fmt.Errorf("reinspect loopback address %s: %w", candidate, err)
}

func addressAtOffset(base netip.Addr, offset uint64) netip.Addr {
	bytes := base.As4()
	value := binary.BigEndian.Uint32(bytes[:])
	var address [4]byte
	binary.BigEndian.PutUint32(address[:], value+uint32(offset))
	return netip.AddrFrom4(address)
}
