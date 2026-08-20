package state

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

func (store *Store) EndpointsByEnvironment(ctx context.Context, environmentID domain.ID) ([]domain.Endpoint, error) {
	query := `SELECT id FROM endpoints WHERE environment_id = ? ORDER BY logical_name`
	var rows *sql.Rows
	var err error
	if store.tx != nil {
		rows, err = store.tx.QueryContext(ctx, query, environmentID)
	} else {
		rows, err = store.db.QueryContext(ctx, query, environmentID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []domain.ID
	for rows.Next() {
		var id domain.ID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	endpoints := make([]domain.Endpoint, 0, len(ids))
	for _, id := range ids {
		endpoint, err := store.Endpoint(ctx, id)
		if err != nil {
			return nil, err
		}
		endpoints = append(endpoints, endpoint)
	}
	return endpoints, nil
}

func (store *Store) DesiredUpEndpoints(ctx context.Context) (map[domain.ID][]domain.Endpoint, error) {
	rows, err := store.queryRows(ctx, `SELECT id FROM environments WHERE desired_state = 'up' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	var environmentIDs []domain.ID
	for rows.Next() {
		var environmentID domain.ID
		if err := rows.Scan(&environmentID); err != nil {
			_ = rows.Close()
			return nil, err
		}
		environmentIDs = append(environmentIDs, environmentID)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	snapshots := make(map[domain.ID][]domain.Endpoint, len(environmentIDs))
	for _, environmentID := range environmentIDs {
		endpoints, err := store.EndpointsByEnvironment(ctx, environmentID)
		if err != nil {
			return nil, err
		}
		desired := make([]domain.Endpoint, 0, len(endpoints))
		for _, endpoint := range endpoints {
			if endpoint.Status != domain.EndpointStatusRemoved {
				desired = append(desired, endpoint)
			}
		}
		snapshots[environmentID] = desired
	}
	return snapshots, nil
}

func (store *Store) CreateEndpoint(ctx context.Context, endpoint domain.Endpoint) error {
	if err := endpoint.Validate(); err != nil {
		return err
	}
	if err := store.ensureResourceCreationAllowed(ctx); err != nil {
		return err
	}
	var upstreamIP any
	var upstreamPort any
	if endpoint.UpstreamHostIP != nil {
		upstreamIP = endpoint.UpstreamHostIP.String()
		upstreamPort = endpoint.UpstreamHostPort
	}
	return store.exec(ctx, `INSERT INTO endpoints (id, environment_id, logical_name, service_name, kind, hostname, public_ip, public_port, target_port, scheme, upstream_host_ip, upstream_host_port, status, reason_code, reason_message, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		endpoint.ID, endpoint.EnvironmentID, endpoint.LogicalName, endpoint.ServiceName, endpoint.Kind, endpoint.Hostname, endpoint.PublicIP.String(), endpoint.PublicPort, endpoint.TargetPort, nullableString(endpoint.Scheme), upstreamIP, upstreamPort, endpoint.Status, nullableString(string(endpoint.ReasonCode)), nullableString(credentialSafeStateText(endpoint.ReasonMessage)), encodeTime(endpoint.CreatedAt), encodeTime(endpoint.UpdatedAt))
}

func (store *Store) Endpoint(ctx context.Context, id domain.ID) (domain.Endpoint, error) {
	var endpoint domain.Endpoint
	var publicIP, createdAt, updatedAt string
	var scheme, upstreamIP, reasonCode, reasonMessage sql.NullString
	var upstreamPort sql.NullInt64
	err := store.queryRow(ctx, `SELECT id, environment_id, logical_name, service_name, kind, hostname, public_ip, public_port, target_port, scheme, upstream_host_ip, upstream_host_port, status, reason_code, reason_message, created_at, updated_at FROM endpoints WHERE id = ?`, id).Scan(
		&endpoint.ID, &endpoint.EnvironmentID, &endpoint.LogicalName, &endpoint.ServiceName, &endpoint.Kind, &endpoint.Hostname, &publicIP, &endpoint.PublicPort, &endpoint.TargetPort, &scheme, &upstreamIP, &upstreamPort, &endpoint.Status, &reasonCode, &reasonMessage, &createdAt, &updatedAt)
	if err != nil {
		return endpoint, err
	}
	endpoint.PublicIP, err = netip.ParseAddr(publicIP)
	if err != nil {
		return endpoint, err
	}
	endpoint.Scheme = scheme.String
	if upstreamIP.Valid {
		parsed, parseErr := netip.ParseAddr(upstreamIP.String)
		if parseErr != nil {
			return endpoint, parseErr
		}
		endpoint.UpstreamHostIP = &parsed
		endpoint.UpstreamHostPort = int(upstreamPort.Int64)
	}
	endpoint.ReasonCode = domain.ErrorCode(reasonCode.String)
	endpoint.ReasonMessage = reasonMessage.String
	if endpoint.CreatedAt, err = decodeTime(createdAt); err != nil {
		return endpoint, err
	}
	endpoint.UpdatedAt, err = decodeTime(updatedAt)
	return endpoint, err
}

func (store *Store) CreateIPAllocation(ctx context.Context, allocation domain.IPAllocation) error {
	if err := allocation.Validate(); err != nil {
		return err
	}
	if err := store.ensureResourceCreationAllowed(ctx); err != nil {
		return err
	}
	return store.exec(ctx, `INSERT INTO ip_allocations (endpoint_id, address, allocation_version, allocated_at, released_at) VALUES (?, ?, ?, ?, ?)`,
		allocation.EndpointID, allocation.Address.String(), allocation.AllocationVersion, encodeTime(allocation.AllocatedAt), nullableTime(allocation.ReleasedAt))
}

func (store *Store) IPAllocation(ctx context.Context, endpointID domain.ID) (domain.IPAllocation, error) {
	var allocation domain.IPAllocation
	var address, allocatedAt string
	var releasedAt sql.NullString
	err := store.queryRow(ctx, `SELECT endpoint_id, address, allocation_version, allocated_at, released_at FROM ip_allocations WHERE endpoint_id = ?`, endpointID).Scan(
		&allocation.EndpointID, &address, &allocation.AllocationVersion, &allocatedAt, &releasedAt)
	if err != nil {
		return allocation, err
	}
	allocation.Address, err = netip.ParseAddr(address)
	if err != nil {
		return allocation, err
	}
	if allocation.AllocatedAt, err = decodeTime(allocatedAt); err != nil {
		return allocation, err
	}
	allocation.ReleasedAt, err = parseNullableTime(releasedAt)
	return allocation, err
}

func (store *Store) IPAllocationByAddress(ctx context.Context, address netip.Addr) (domain.IPAllocation, error) {
	var allocation domain.IPAllocation
	var encodedAddress, allocatedAt string
	var releasedAt sql.NullString
	err := store.queryRow(ctx, `SELECT endpoint_id, address, allocation_version, allocated_at, released_at FROM ip_allocations WHERE address = ? ORDER BY released_at IS NULL DESC, allocated_at DESC LIMIT 1`, address.String()).Scan(
		&allocation.EndpointID, &encodedAddress, &allocation.AllocationVersion, &allocatedAt, &releasedAt)
	if err != nil {
		return allocation, err
	}
	allocation.Address, err = netip.ParseAddr(encodedAddress)
	if err != nil {
		return allocation, err
	}
	if allocation.AllocatedAt, err = decodeTime(allocatedAt); err != nil {
		return allocation, err
	}
	allocation.ReleasedAt, err = parseNullableTime(releasedAt)
	return allocation, err
}

func (store *Store) ReleaseIPAllocation(ctx context.Context, endpointID domain.ID, releasedAt time.Time) error {
	allocation, err := store.IPAllocation(ctx, endpointID)
	if err != nil {
		return err
	}
	if allocation.ReleasedAt != nil {
		return nil
	}
	allocation.ReleasedAt = &releasedAt
	if err := allocation.Validate(); err != nil {
		return err
	}
	if err := store.exec(ctx, `UPDATE ip_allocations SET released_at = ? WHERE endpoint_id = ? AND released_at IS NULL`, encodeTime(releasedAt), endpointID); err != nil {
		return err
	}
	updated, err := store.IPAllocation(ctx, endpointID)
	if err != nil {
		return err
	}
	if updated.ReleasedAt == nil {
		return errors.New("allocation was not released")
	}
	return nil
}
