package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

var ErrHostnameIdentityConflict = errors.New("endpoint hostname conflicts with retained state")

var composeProjectNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

type IdentityReservation struct {
	InstallationID     domain.ID
	ProjectID          domain.ID
	EnvironmentID      domain.ID
	ProjectSlug        string
	EnvironmentName    string
	ProjectRoot        string
	ManifestPath       string
	ManifestDigest     []byte
	ComposeProjectName string
	Hostnames          []string
	CreatedAt          time.Time
}

type IdentityConflict struct {
	Kind          string
	Value         string
	ExistingRoot  string
	RequestedRoot string
}

func (conflict *IdentityConflict) Error() string {
	return fmt.Sprintf("%s %q at %s conflicts with retained state at %s", conflict.Kind, conflict.Value, conflict.RequestedRoot, conflict.ExistingRoot)
}

func (conflict *IdentityConflict) Unwrap() error {
	if conflict.Kind == "hostname" {
		return ErrHostnameIdentityConflict
	}
	return ErrProjectIdentityConflict
}

func (store *Store) ReserveIdentity(ctx context.Context, reservation IdentityReservation) (domain.Project, domain.Environment, error) {
	if err := validateIdentityReservation(reservation); err != nil {
		return domain.Project{}, domain.Environment{}, err
	}
	var project domain.Project
	var environment domain.Environment
	err := store.Transaction(ctx, func(tx *Store) error {
		var err error
		project, environment, err = tx.reserveIdentity(ctx, reservation)
		return err
	})
	return project, environment, err
}

func (store *Store) reserveIdentity(ctx context.Context, reservation IdentityReservation) (domain.Project, domain.Environment, error) {
	var existingEnvironmentID domain.ID
	var existingRoot string
	err := store.queryRow(ctx, `SELECT e.id, p.root_path FROM environments e JOIN projects p ON p.id = e.project_id WHERE e.installation_id = ? AND e.project_slug = ? AND e.name = ?`, reservation.InstallationID, reservation.ProjectSlug, reservation.EnvironmentName).Scan(&existingEnvironmentID, &existingRoot)
	if err == nil && existingRoot != reservation.ProjectRoot {
		return domain.Project{}, domain.Environment{}, newIdentityConflict("logical identity", reservation.ProjectSlug+"/"+reservation.EnvironmentName, existingRoot, reservation.ProjectRoot)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return domain.Project{}, domain.Environment{}, err
	}

	var composeEnvironmentID domain.ID
	var composeRoot string
	err = store.queryRow(ctx, `SELECT e.id, p.root_path FROM environments e JOIN projects p ON p.id = e.project_id WHERE e.compose_project_name = ?`, reservation.ComposeProjectName).Scan(&composeEnvironmentID, &composeRoot)
	if err == nil && composeEnvironmentID != existingEnvironmentID {
		return domain.Project{}, domain.Environment{}, newIdentityConflict("Compose project name", reservation.ComposeProjectName, composeRoot, reservation.ProjectRoot)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return domain.Project{}, domain.Environment{}, err
	}

	for _, hostname := range reservation.Hostnames {
		var claimedEnvironmentID domain.ID
		var claimedRoot string
		err := store.queryRow(ctx, `SELECT c.environment_id, p.root_path FROM environment_hostname_claims c JOIN environments e ON e.id = c.environment_id JOIN projects p ON p.id = e.project_id WHERE c.hostname = ?`, hostname).Scan(&claimedEnvironmentID, &claimedRoot)
		if err == nil && claimedEnvironmentID != existingEnvironmentID {
			return domain.Project{}, domain.Environment{}, newIdentityConflict("hostname", hostname, claimedRoot, reservation.ProjectRoot)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return domain.Project{}, domain.Environment{}, err
		}
	}

	project, err := store.projectAtRoot(ctx, reservation)
	if err != nil {
		return domain.Project{}, domain.Environment{}, err
	}
	var environment domain.Environment
	if existingEnvironmentID != "" {
		environment, err = store.Environment(ctx, existingEnvironmentID)
		if err != nil {
			return domain.Project{}, domain.Environment{}, err
		}
	} else {
		environment = domain.Environment{
			ID: reservation.EnvironmentID, ProjectID: project.ID, InstallationID: reservation.InstallationID,
			Name: reservation.EnvironmentName, ProjectSlug: reservation.ProjectSlug, ComposeProjectName: reservation.ComposeProjectName,
			DesiredState: domain.DesiredStateUp, Status: domain.EnvironmentStatusUnknown,
			CreatedAt: reservation.CreatedAt.UTC(), UpdatedAt: reservation.CreatedAt.UTC(),
		}
		if err := store.CreateEnvironment(ctx, environment); err != nil {
			return domain.Project{}, domain.Environment{}, err
		}
	}
	for _, hostname := range reservation.Hostnames {
		if err := store.exec(ctx, `INSERT INTO environment_hostname_claims (hostname, environment_id, created_at) VALUES (?, ?, ?) ON CONFLICT(hostname) DO NOTHING`, hostname, environment.ID, encodeTime(reservation.CreatedAt)); err != nil {
			return domain.Project{}, domain.Environment{}, err
		}
	}
	return project, environment, nil
}

func (store *Store) projectAtRoot(ctx context.Context, reservation IdentityReservation) (domain.Project, error) {
	var projectID domain.ID
	err := store.queryRow(ctx, `SELECT id FROM projects WHERE installation_id = ? AND slug = ? AND root_path = ?`, reservation.InstallationID, reservation.ProjectSlug, reservation.ProjectRoot).Scan(&projectID)
	if err == nil {
		return store.Project(ctx, projectID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return domain.Project{}, err
	}
	project := domain.Project{
		ID: reservation.ProjectID, InstallationID: reservation.InstallationID, Slug: reservation.ProjectSlug,
		RootPath: reservation.ProjectRoot, ManifestPath: reservation.ManifestPath, ManifestDigest: append([]byte(nil), reservation.ManifestDigest...),
		CreatedAt: reservation.CreatedAt.UTC(), UpdatedAt: reservation.CreatedAt.UTC(),
	}
	if err := store.CreateProject(ctx, project); err != nil {
		return domain.Project{}, err
	}
	return project, nil
}

func validateIdentityReservation(reservation IdentityReservation) error {
	if reservation.InstallationID == "" || reservation.ProjectID == "" || reservation.EnvironmentID == "" || len(reservation.ManifestDigest) == 0 || reservation.CreatedAt.IsZero() {
		return errors.New("identity reservation ownership, IDs, digest, and timestamp are required")
	}
	if filepath.Clean(reservation.ProjectRoot) != reservation.ProjectRoot || reservation.ManifestPath != filepath.Join(reservation.ProjectRoot, "codock.yaml") {
		return errors.New("identity reservation paths are invalid")
	}
	composeName, err := domain.ComposeProjectName(reservation.ProjectSlug, reservation.EnvironmentName)
	if err != nil {
		return err
	}
	if strings.TrimSpace(reservation.ComposeProjectName) == "" {
		return errors.New("Compose project name is required")
	}
	if len(reservation.ComposeProjectName) > 63 || (reservation.ComposeProjectName != composeName && !composeProjectNamePattern.MatchString(reservation.ComposeProjectName)) {
		return errors.New("Compose project name is invalid")
	}
	for _, hostname := range reservation.Hostnames {
		if !strings.HasSuffix(hostname, ".dev.test") || strings.TrimSpace(hostname) != hostname {
			return errors.New("reserved hostname is invalid")
		}
	}
	return nil
}

func newIdentityConflict(kind, value, existingRoot, requestedRoot string) *IdentityConflict {
	return &IdentityConflict{Kind: kind, Value: value, ExistingRoot: existingRoot, RequestedRoot: requestedRoot}
}
