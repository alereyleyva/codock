package state

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/alereyleyva/codock/internal/domain"
)

func (store *Store) CreateEnvironment(ctx context.Context, environment domain.Environment) error {
	if err := environment.Validate(); err != nil {
		return err
	}
	if err := store.ensureResourceCreationAllowed(ctx); err != nil {
		return err
	}
	return store.exec(ctx, `INSERT INTO environments (id, project_id, name, installation_id, project_slug, compose_project_name, desired_state, desired_generation, latest_requested_generation, observed_generation, status, status_reason_code, status_message, last_reconciled_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		environment.ID, environment.ProjectID, environment.Name, environment.InstallationID, environment.ProjectSlug, environment.ComposeProjectName, environment.DesiredState, environment.DesiredGeneration, environment.LatestRequestedGeneration, environment.ObservedGeneration, environment.Status, nullableString(string(environment.StatusReasonCode)), nullableString(credentialSafeStateText(environment.StatusMessage)), nullableTime(environment.LastReconciledAt), encodeTime(environment.CreatedAt), encodeTime(environment.UpdatedAt))
}

func (store *Store) Environment(ctx context.Context, id domain.ID) (domain.Environment, error) {
	var environment domain.Environment
	var reason, message, reconciled, createdAt, updatedAt sql.NullString
	err := store.queryRow(ctx, `SELECT id, project_id, name, installation_id, project_slug, compose_project_name, desired_state, desired_generation, latest_requested_generation, observed_generation, status, status_reason_code, status_message, last_reconciled_at, created_at, updated_at FROM environments WHERE id = ?`, id).Scan(
		&environment.ID, &environment.ProjectID, &environment.Name, &environment.InstallationID, &environment.ProjectSlug, &environment.ComposeProjectName, &environment.DesiredState, &environment.DesiredGeneration, &environment.LatestRequestedGeneration, &environment.ObservedGeneration, &environment.Status, &reason, &message, &reconciled, &createdAt, &updatedAt)
	if err != nil {
		return environment, err
	}
	environment.StatusReasonCode = domain.ErrorCode(reason.String)
	environment.StatusMessage = message.String
	if environment.LastReconciledAt, err = parseNullableTime(reconciled); err != nil {
		return environment, err
	}
	if environment.CreatedAt, err = decodeTime(createdAt.String); err != nil {
		return environment, err
	}
	environment.UpdatedAt, err = decodeTime(updatedAt.String)
	return environment, err
}

func (store *Store) CreateService(ctx context.Context, service domain.Service) error {
	if err := service.Validate(); err != nil {
		return err
	}
	if err := store.ensureResourceCreationAllowed(ctx); err != nil {
		return err
	}
	containerIDs, err := encodeJSON(service.ContainerIDs)
	if err != nil {
		return err
	}
	return store.exec(ctx, `INSERT INTO services (id, environment_id, name, config_digest, requested, container_ids, status, observed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		service.ID, service.EnvironmentID, service.Name, service.ConfigDigest, service.Requested, containerIDs, service.Status, encodeTime(service.ObservedAt))
}

func (store *Store) Service(ctx context.Context, id domain.ID) (domain.Service, error) {
	var service domain.Service
	var requested bool
	var containerIDs, observedAt string
	err := store.queryRow(ctx, `SELECT id, environment_id, name, config_digest, requested, container_ids, status, observed_at FROM services WHERE id = ?`, id).Scan(
		&service.ID, &service.EnvironmentID, &service.Name, &service.ConfigDigest, &requested, &containerIDs, &service.Status, &observedAt)
	if err != nil {
		return service, err
	}
	service.Requested = requested
	if err := json.Unmarshal([]byte(containerIDs), &service.ContainerIDs); err != nil {
		return service, err
	}
	service.ObservedAt, err = decodeTime(observedAt)
	return service, err
}
