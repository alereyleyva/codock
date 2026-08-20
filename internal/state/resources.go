package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/alereyleyva/codock/internal/domain"
)

func (store *Store) CreateManagedResource(ctx context.Context, resource domain.ManagedResource) error {
	if err := resource.Validate(); err != nil {
		return err
	}
	if err := store.ensureResourceCreationAllowed(ctx); err != nil {
		return err
	}
	if containsCredentialMetadata(resource.Metadata) {
		return errors.New("managed resource metadata contains credentials")
	}
	metadata, err := encodeJSON(resource.Metadata)
	if err != nil {
		return err
	}
	return store.exec(ctx, `INSERT INTO managed_resources (id, installation_id, environment_id, kind, provider, external_id, ownership_token, desired_generation, metadata, created_at, last_observed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		resource.ID, resource.InstallationID, nullableID(resource.EnvironmentID), resource.Kind, resource.Provider, resource.ExternalID, resource.OwnershipToken, resource.DesiredGeneration, metadata, encodeTime(resource.CreatedAt), encodeTime(resource.LastObservedAt))
}

func (store *Store) ManagedResource(ctx context.Context, id domain.ID) (domain.ManagedResource, error) {
	var resource domain.ManagedResource
	var environmentID sql.NullString
	var metadata, createdAt, observedAt string
	err := store.queryRow(ctx, `SELECT id, installation_id, environment_id, kind, provider, external_id, ownership_token, desired_generation, metadata, created_at, last_observed_at FROM managed_resources WHERE id = ?`, id).Scan(
		&resource.ID, &resource.InstallationID, &environmentID, &resource.Kind, &resource.Provider, &resource.ExternalID, &resource.OwnershipToken, &resource.DesiredGeneration, &metadata, &createdAt, &observedAt)
	if err != nil {
		return resource, err
	}
	resource.EnvironmentID = domain.ID(environmentID.String)
	if err := json.Unmarshal([]byte(metadata), &resource.Metadata); err != nil {
		return resource, err
	}
	if resource.CreatedAt, err = decodeTime(createdAt); err != nil {
		return resource, err
	}
	resource.LastObservedAt, err = decodeTime(observedAt)
	return resource, err
}

func (store *Store) CreateVolumeClaim(ctx context.Context, claim domain.VolumeClaim) error {
	if err := claim.Validate(); err != nil {
		return err
	}
	if err := store.ensureResourceCreationAllowed(ctx); err != nil {
		return err
	}
	return store.exec(ctx, `INSERT INTO volume_claims (id, environment_id, compose_key, docker_volume_id, class, ownership_token, created_at, last_observed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		claim.ID, claim.EnvironmentID, claim.ComposeKey, nullableString(claim.DockerVolumeID), claim.Class, nullableString(claim.OwnershipToken), encodeTime(claim.CreatedAt), encodeTime(claim.LastObservedAt))
}

func (store *Store) VolumeClaim(ctx context.Context, id domain.ID) (domain.VolumeClaim, error) {
	var claim domain.VolumeClaim
	var dockerVolumeID, ownershipToken sql.NullString
	var createdAt, observedAt string
	err := store.queryRow(ctx, `SELECT id, environment_id, compose_key, docker_volume_id, class, ownership_token, created_at, last_observed_at FROM volume_claims WHERE id = ?`, id).Scan(
		&claim.ID, &claim.EnvironmentID, &claim.ComposeKey, &dockerVolumeID, &claim.Class, &ownershipToken, &createdAt, &observedAt)
	if err != nil {
		return claim, err
	}
	claim.DockerVolumeID = dockerVolumeID.String
	claim.OwnershipToken = ownershipToken.String
	if claim.CreatedAt, err = decodeTime(createdAt); err != nil {
		return claim, err
	}
	claim.LastObservedAt, err = decodeTime(observedAt)
	return claim, err
}

func (store *Store) CreateGeneratedArtifact(ctx context.Context, artifact domain.GeneratedArtifact) error {
	if err := artifact.Validate(); err != nil {
		return err
	}
	if err := store.ensureResourceCreationAllowed(ctx); err != nil {
		return err
	}
	return store.exec(ctx, `INSERT INTO generated_artifacts (id, environment_id, kind, path, content_digest, generation, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		artifact.ID, artifact.EnvironmentID, artifact.Kind, artifact.Path, artifact.ContentDigest, artifact.Generation, encodeTime(artifact.CreatedAt))
}

func (store *Store) GeneratedArtifact(ctx context.Context, id domain.ID) (domain.GeneratedArtifact, error) {
	var artifact domain.GeneratedArtifact
	var createdAt string
	err := store.queryRow(ctx, `SELECT id, environment_id, kind, path, content_digest, generation, created_at FROM generated_artifacts WHERE id = ?`, id).Scan(
		&artifact.ID, &artifact.EnvironmentID, &artifact.Kind, &artifact.Path, &artifact.ContentDigest, &artifact.Generation, &createdAt)
	if err != nil {
		return artifact, err
	}
	artifact.CreatedAt, err = decodeTime(createdAt)
	return artifact, err
}

func (store *Store) GeneratedArtifactsByEnvironment(ctx context.Context, environmentID domain.ID) ([]domain.GeneratedArtifact, error) {
	rows, err := store.queryRows(ctx, `SELECT id FROM generated_artifacts WHERE environment_id = ? ORDER BY path, generation`, environmentID)
	if err != nil {
		return nil, err
	}
	var ids []domain.ID
	for rows.Next() {
		var id domain.ID
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	artifacts := make([]domain.GeneratedArtifact, 0, len(ids))
	for _, id := range ids {
		artifact, err := store.GeneratedArtifact(ctx, id)
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, artifact)
	}
	return artifacts, nil
}

func (store *Store) GeneratedArtifacts(ctx context.Context) ([]domain.GeneratedArtifact, error) {
	rows, err := store.queryRows(ctx, `SELECT id FROM generated_artifacts ORDER BY path, generation`)
	if err != nil {
		return nil, err
	}
	var ids []domain.ID
	for rows.Next() {
		var id domain.ID
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	artifacts := make([]domain.GeneratedArtifact, 0, len(ids))
	for _, id := range ids {
		artifact, err := store.GeneratedArtifact(ctx, id)
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, artifact)
	}
	if artifacts == nil {
		artifacts = []domain.GeneratedArtifact{}
	}
	return artifacts, nil
}

func (store *Store) PreservedProjectData(ctx context.Context) ([]string, error) {
	rows, err := store.queryRows(ctx, `SELECT DISTINCT root_path FROM projects ORDER BY root_path`)
	if err != nil {
		return nil, err
	}
	preserved := make([]string, 0)
	for rows.Next() {
		var root string
		if err := rows.Scan(&root); err != nil {
			_ = rows.Close()
			return nil, err
		}
		preserved = append(preserved, "project source "+root)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	rows, err = store.queryRows(ctx, `
		SELECT p.slug, e.name, v.compose_key, v.docker_volume_id
		FROM volume_claims v
		JOIN environments e ON e.id = v.environment_id
		JOIN projects p ON p.id = e.project_id
		ORDER BY p.slug, e.name, v.compose_key, v.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var project, environment, composeKey string
		var dockerVolumeID sql.NullString
		if err := rows.Scan(&project, &environment, &composeKey, &dockerVolumeID); err != nil {
			return nil, err
		}
		if dockerVolumeID.Valid && dockerVolumeID.String != "" {
			preserved = append(preserved, "Docker volume "+dockerVolumeID.String)
			continue
		}
		preserved = append(preserved, fmt.Sprintf("volume %s/%s/%s", project, environment, composeKey))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return preserved, nil
}

func (store *Store) CreateHostChangeReceipt(ctx context.Context, receipt domain.HostChangeReceipt) error {
	if err := receipt.Validate(); err != nil {
		return err
	}
	if err := store.ensureResourceCreationAllowed(ctx); err != nil {
		return err
	}
	return store.exec(ctx, `INSERT INTO host_change_receipts (id, installation_id, kind, receipt_id, generation, observed_digest, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		receipt.ID, receipt.InstallationID, receipt.Kind, receipt.ReceiptID, receipt.Generation, receipt.ObservedDigest, encodeTime(receipt.UpdatedAt))
}

func (store *Store) HostChangeReceipt(ctx context.Context, id domain.ID) (domain.HostChangeReceipt, error) {
	var receipt domain.HostChangeReceipt
	var updatedAt string
	err := store.queryRow(ctx, `SELECT id, installation_id, kind, receipt_id, generation, observed_digest, updated_at FROM host_change_receipts WHERE id = ?`, id).Scan(
		&receipt.ID, &receipt.InstallationID, &receipt.Kind, &receipt.ReceiptID, &receipt.Generation, &receipt.ObservedDigest, &updatedAt)
	if err != nil {
		return receipt, err
	}
	receipt.UpdatedAt, err = decodeTime(updatedAt)
	return receipt, err
}

func (store *Store) CreateEnvironmentTombstone(ctx context.Context, tombstone domain.EnvironmentTombstone) error {
	if err := tombstone.Validate(); err != nil {
		return err
	}
	return store.exec(ctx, `INSERT INTO environment_tombstones (id, installation_id, project_slug, environment_name, root_path, compose_project_name, forget_operation_id, ownership_digest, forgotten_at, retain_until) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		tombstone.ID, tombstone.InstallationID, tombstone.ProjectSlug, tombstone.EnvironmentName, tombstone.RootPath, tombstone.ComposeProjectName, tombstone.ForgetOperationID, tombstone.OwnershipDigest, encodeTime(tombstone.ForgottenAt), encodeTime(tombstone.RetainUntil))
}

func (store *Store) EnvironmentTombstone(ctx context.Context, id domain.ID) (domain.EnvironmentTombstone, error) {
	var tombstone domain.EnvironmentTombstone
	var forgottenAt, retainUntil string
	err := store.queryRow(ctx, `SELECT id, installation_id, project_slug, environment_name, root_path, compose_project_name, forget_operation_id, ownership_digest, forgotten_at, retain_until FROM environment_tombstones WHERE id = ?`, id).Scan(
		&tombstone.ID, &tombstone.InstallationID, &tombstone.ProjectSlug, &tombstone.EnvironmentName, &tombstone.RootPath, &tombstone.ComposeProjectName, &tombstone.ForgetOperationID, &tombstone.OwnershipDigest, &forgottenAt, &retainUntil)
	if err != nil {
		return tombstone, err
	}
	if tombstone.ForgottenAt, err = decodeTime(forgottenAt); err != nil {
		return tombstone, err
	}
	tombstone.RetainUntil, err = decodeTime(retainUntil)
	return tombstone, err
}

func (store *Store) EnvironmentTombstoneByOperation(ctx context.Context, operationID domain.ID) (domain.EnvironmentTombstone, error) {
	var id domain.ID
	if err := store.queryRow(ctx, `SELECT id FROM environment_tombstones WHERE forget_operation_id = ?`, operationID).Scan(&id); err != nil {
		return domain.EnvironmentTombstone{}, err
	}
	return store.EnvironmentTombstone(ctx, id)
}
