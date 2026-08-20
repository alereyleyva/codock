package state

import (
	"context"

	"github.com/alereyleyva/codock/internal/domain"
)

func (store *Store) CreateProject(ctx context.Context, project domain.Project) error {
	if err := project.Validate(); err != nil {
		return err
	}
	if err := store.ensureResourceCreationAllowed(ctx); err != nil {
		return err
	}
	return store.exec(ctx, `INSERT INTO projects (id, installation_id, slug, root_path, manifest_path, manifest_digest, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		project.ID, project.InstallationID, project.Slug, project.RootPath, project.ManifestPath, project.ManifestDigest, encodeTime(project.CreatedAt), encodeTime(project.UpdatedAt))
}

func (store *Store) Project(ctx context.Context, id domain.ID) (domain.Project, error) {
	var project domain.Project
	var createdAt, updatedAt string
	err := store.queryRow(ctx, `SELECT id, installation_id, slug, root_path, manifest_path, manifest_digest, created_at, updated_at FROM projects WHERE id = ?`, id).Scan(
		&project.ID, &project.InstallationID, &project.Slug, &project.RootPath, &project.ManifestPath, &project.ManifestDigest, &createdAt, &updatedAt)
	if err != nil {
		return project, err
	}
	if project.CreatedAt, err = decodeTime(createdAt); err != nil {
		return project, err
	}
	project.UpdatedAt, err = decodeTime(updatedAt)
	return project, err
}
