package state

import (
	"context"
	"database/sql"
	"net/netip"

	"github.com/alereyleyva/codock/internal/domain"
)

func (store *Store) CreateEndpoint(ctx context.Context, endpoint domain.Endpoint) error {
	if err := endpoint.Validate(); err != nil {
		return err
	}
	var upstreamIP any
	var upstreamPort any
	if endpoint.UpstreamHostIP != nil {
		upstreamIP = endpoint.UpstreamHostIP.String()
		upstreamPort = endpoint.UpstreamHostPort
	}
	return store.exec(ctx, `INSERT INTO endpoints (id, environment_id, logical_name, service_name, kind, hostname, public_ip, public_port, target_port, scheme, upstream_host_ip, upstream_host_port, status, reason_code, reason_message, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		endpoint.ID, endpoint.EnvironmentID, endpoint.LogicalName, endpoint.ServiceName, endpoint.Kind, endpoint.Hostname, endpoint.PublicIP.String(), endpoint.PublicPort, endpoint.TargetPort, nullableString(endpoint.Scheme), upstreamIP, upstreamPort, endpoint.Status, nullableString(string(endpoint.ReasonCode)), nullableString(endpoint.ReasonMessage), encodeTime(endpoint.CreatedAt), encodeTime(endpoint.UpdatedAt))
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
