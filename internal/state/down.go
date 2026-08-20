package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

var (
	ErrEnvironmentNotTracked      = errors.New("environment is not tracked")
	ErrEnvironmentSelectionUnsafe = errors.New("environment selection is ambiguous")
)

type DownSubmission struct {
	OperationID   domain.ID
	RequestID     domain.ID
	ProjectRoot   string
	Project       string
	Environment   string
	DeleteVolumes bool
	Forget        bool
	CreatedAt     time.Time
}

type SubmittedDown struct {
	Operation   domain.Operation
	Environment domain.Environment
	Project     domain.Project
	Tombstone   *domain.EnvironmentTombstone
	Created     bool
}

type ForgetCompletion struct {
	OperationID     domain.ID
	TombstoneID     domain.ID
	OwnershipDigest []byte
	FinishedAt      time.Time
	RetainUntil     time.Time
}

func (store *Store) SubmitDown(ctx context.Context, submission DownSubmission) (SubmittedDown, error) {
	if err := validateDownSubmission(submission); err != nil {
		return SubmittedDown{}, err
	}
	fingerprint, err := downFingerprint(submission)
	if err != nil {
		return SubmittedDown{}, err
	}
	if err := store.Transaction(ctx, func(tx *Store) error {
		return tx.pruneExpiredTombstones(ctx, submission.CreatedAt)
	}); err != nil {
		return SubmittedDown{}, err
	}
	var accepted SubmittedDown
	err = store.Transaction(ctx, func(tx *Store) error {
		var operationID domain.ID
		err := tx.queryRow(ctx, `SELECT id FROM operations WHERE request_id = ?`, submission.RequestID).Scan(&operationID)
		if err == nil {
			operation, loadErr := tx.Operation(ctx, operationID)
			if loadErr != nil {
				return loadErr
			}
			if !equalBytes(operation.RequestFingerprint, fingerprint) {
				return ErrRequestIDConflict
			}
			accepted.Operation = operation
			return tx.loadDownIdentity(ctx, &accepted, operation, submission)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := tx.ensureEnvironmentMutationIntake(ctx); err != nil {
			return err
		}

		environment, project, err := tx.selectDownEnvironment(ctx, submission)
		if errors.Is(err, ErrEnvironmentNotTracked) && submission.Forget {
			tombstone, tombstoneErr := tx.latestTombstone(ctx, submission, submission.CreatedAt)
			if tombstoneErr != nil {
				return err
			}
			operation, operationErr := tx.Operation(ctx, tombstone.ForgetOperationID)
			if operationErr != nil {
				return operationErr
			}
			accepted = SubmittedDown{Operation: operation, Tombstone: &tombstone}
			return nil
		}
		if err != nil {
			return err
		}
		generation := environment.LatestRequestedGeneration + 1
		action := domain.OperationActionDown
		desired := domain.DesiredStateDown
		if submission.DeleteVolumes {
			action = domain.OperationActionDownVolumes
			desired = domain.DesiredStateDeleted
		}
		if submission.Forget {
			action = domain.OperationActionForget
			desired = domain.DesiredStateDown
		}
		operation := domain.Operation{
			ID: submission.OperationID, RequestID: submission.RequestID, EnvironmentID: environment.ID,
			Action: action, RequestFingerprint: fingerprint, TargetGeneration: &generation, RequestedDesiredState: &desired,
			ForgetAfterDown: submission.Forget, Status: domain.OperationStatusQueued, Phase: "queued", CreatedAt: submission.CreatedAt.UTC(),
		}
		if err := tx.CreateOperation(ctx, operation); err != nil {
			return err
		}
		if err := tx.exec(ctx, `UPDATE environments SET latest_requested_generation = ?, updated_at = ? WHERE id = ?`, generation, encodeTime(submission.CreatedAt), environment.ID); err != nil {
			return err
		}
		environment.LatestRequestedGeneration = generation
		accepted = SubmittedDown{Operation: operation, Environment: environment, Project: project, Created: true}
		return nil
	})
	return accepted, err
}

func (store *Store) pruneExpiredTombstones(ctx context.Context, at time.Time) error {
	if err := store.exec(ctx, `DELETE FROM environment_tombstones WHERE retain_until < ?`, encodeTime(at)); err != nil {
		return err
	}
	if err := store.exec(ctx, `DELETE FROM external_checkpoints WHERE operation_id IN (SELECT id FROM operations WHERE action = 'forget' AND environment_id IS NULL AND NOT EXISTS (SELECT 1 FROM environment_tombstones WHERE forget_operation_id = operations.id))`); err != nil {
		return err
	}
	return store.exec(ctx, `DELETE FROM operations WHERE action = 'forget' AND environment_id IS NULL AND NOT EXISTS (SELECT 1 FROM environment_tombstones WHERE forget_operation_id = operations.id)`)
}

func (store *Store) StartOrResumeDownOperation(ctx context.Context, operationID domain.ID, startedAt time.Time) (domain.Operation, domain.Environment, domain.Project, error) {
	var operation domain.Operation
	var environment domain.Environment
	var project domain.Project
	err := store.Transaction(ctx, func(tx *Store) error {
		var err error
		operation, err = tx.Operation(ctx, operationID)
		if err != nil {
			return err
		}
		if operation.Action != domain.OperationActionDown && operation.Action != domain.OperationActionDownVolumes && operation.Action != domain.OperationActionForget {
			return ErrOperationNotNext
		}
		environment, err = tx.Environment(ctx, operation.EnvironmentID)
		if err != nil {
			return err
		}
		if operation.Status == domain.OperationStatusRunning {
			if err := tx.exec(ctx, `UPDATE operations SET phase = 'observing', attempt_count = attempt_count + 1, next_attempt_at = NULL WHERE id = ?`, operation.ID); err != nil {
				return err
			}
			operation.AttemptCount++
			operation.Phase = "observing"
			project, err = tx.Project(ctx, environment.ProjectID)
			return err
		}
		if operation.Status != domain.OperationStatusQueued || operation.TargetGeneration == nil || *operation.TargetGeneration != environment.DesiredGeneration+1 {
			return ErrOperationNotNext
		}
		var blockers int
		if err := tx.queryRow(ctx, `SELECT count(*) FROM operations WHERE environment_id = ? AND status IN ('queued', 'running') AND target_generation < ?`, environment.ID, *operation.TargetGeneration).Scan(&blockers); err != nil {
			return err
		}
		if blockers != 0 {
			return ErrOperationNotNext
		}
		desired := domain.DesiredStateDown
		if operation.Action == domain.OperationActionDownVolumes {
			desired = domain.DesiredStateDeleted
		}
		if err := tx.exec(ctx, `UPDATE operations SET status = 'running', phase = 'observing', attempt_count = attempt_count + 1, started_at = ? WHERE id = ?`, encodeTime(startedAt), operation.ID); err != nil {
			return err
		}
		if err := tx.exec(ctx, `UPDATE environments SET desired_state = ?, desired_generation = ?, status = 'stopping', status_reason_code = NULL, status_message = NULL, updated_at = ? WHERE id = ?`, desired, *operation.TargetGeneration, encodeTime(startedAt), environment.ID); err != nil {
			return err
		}
		operation.Status = domain.OperationStatusRunning
		operation.Phase = "observing"
		operation.AttemptCount++
		startedUTC := startedAt.UTC()
		operation.StartedAt = &startedUTC
		environment.DesiredState = desired
		environment.DesiredGeneration = *operation.TargetGeneration
		environment.Status = domain.EnvironmentStatusStopping
		project, err = tx.Project(ctx, environment.ProjectID)
		return err
	})
	return operation, environment, project, err
}

func (store *Store) FinishDownOperation(ctx context.Context, operationID domain.ID, finishedAt time.Time) error {
	return store.Transaction(ctx, func(tx *Store) error {
		operation, err := tx.Operation(ctx, operationID)
		if err != nil {
			return err
		}
		if operation.Status != domain.OperationStatusRunning || operation.TargetGeneration == nil || operation.Action == domain.OperationActionForget {
			return ErrOperationNotNext
		}
		if err := tx.markEnvironmentStopped(ctx, operation.EnvironmentID, *operation.TargetGeneration, finishedAt); err != nil {
			return err
		}
		return tx.exec(ctx, `UPDATE operations SET status = 'succeeded', phase = 'complete', next_attempt_at = NULL, finished_at = ? WHERE id = ? AND status = 'running'`, encodeTime(finishedAt), operation.ID)
	})
}

func (store *Store) FinishDownOperationFailed(ctx context.Context, operationID domain.ID, code domain.ErrorCode, message string, finishedAt time.Time) error {
	return store.Transaction(ctx, func(tx *Store) error {
		operation, err := tx.Operation(ctx, operationID)
		if err != nil {
			return err
		}
		if operation.Status != domain.OperationStatusRunning {
			return ErrOperationNotNext
		}
		message = credentialSafeStateText(message)
		if err := tx.exec(ctx, `UPDATE environments SET status = 'degraded', status_reason_code = ?, status_message = ?, updated_at = ? WHERE id = ?`, code, message, encodeTime(finishedAt), operation.EnvironmentID); err != nil {
			return err
		}
		return tx.exec(ctx, `UPDATE operations SET status = 'failed', phase = 'failed', last_error_code = ?, last_error_message = ?, next_attempt_at = NULL, finished_at = ? WHERE id = ?`, code, message, encodeTime(finishedAt), operation.ID)
	})
}

func (store *Store) FinishForgetOperation(ctx context.Context, completion ForgetCompletion) (domain.EnvironmentTombstone, error) {
	if completion.OperationID == "" || completion.TombstoneID == "" || len(completion.OwnershipDigest) == 0 || completion.FinishedAt.IsZero() || completion.RetainUntil.Before(completion.FinishedAt) {
		return domain.EnvironmentTombstone{}, errors.New("forget completion is invalid")
	}
	var tombstone domain.EnvironmentTombstone
	err := store.Transaction(ctx, func(tx *Store) error {
		operation, err := tx.Operation(ctx, completion.OperationID)
		if err != nil {
			return err
		}
		if operation.Action != domain.OperationActionForget || operation.Status != domain.OperationStatusRunning || operation.TargetGeneration == nil {
			return ErrOperationNotNext
		}
		environment, err := tx.Environment(ctx, operation.EnvironmentID)
		if err != nil {
			return err
		}
		project, err := tx.Project(ctx, environment.ProjectID)
		if err != nil {
			return err
		}
		if err := tx.markEnvironmentStopped(ctx, environment.ID, *operation.TargetGeneration, completion.FinishedAt); err != nil {
			return err
		}
		if err := tx.exec(ctx, `UPDATE operations SET environment_id = NULL, status = 'succeeded', phase = 'complete', next_attempt_at = NULL, finished_at = ? WHERE id = ?`, encodeTime(completion.FinishedAt), operation.ID); err != nil {
			return err
		}
		tombstone = domain.EnvironmentTombstone{
			ID: completion.TombstoneID, InstallationID: environment.InstallationID, ProjectSlug: environment.ProjectSlug,
			EnvironmentName: environment.Name, RootPath: project.RootPath, ComposeProjectName: environment.ComposeProjectName,
			ForgetOperationID: operation.ID, OwnershipDigest: append([]byte(nil), completion.OwnershipDigest...),
			ForgottenAt: completion.FinishedAt.UTC(), RetainUntil: completion.RetainUntil.UTC(),
		}
		if err := tx.CreateEnvironmentTombstone(ctx, tombstone); err != nil {
			return err
		}
		for _, query := range []string{
			`DELETE FROM managed_resources WHERE environment_id = ?`,
			`DELETE FROM generated_artifacts WHERE environment_id = ?`,
			`DELETE FROM volume_claims WHERE environment_id = ?`,
			`DELETE FROM environment_hostname_claims WHERE environment_id = ?`,
			`DELETE FROM ip_allocations WHERE endpoint_id IN (SELECT id FROM endpoints WHERE environment_id = ?)`,
			`DELETE FROM endpoints WHERE environment_id = ?`,
			`DELETE FROM services WHERE environment_id = ?`,
		} {
			if err := tx.exec(ctx, query, environment.ID); err != nil {
				return err
			}
		}
		if err := tx.exec(ctx, `DELETE FROM external_checkpoints WHERE operation_id IN (SELECT id FROM operations WHERE environment_id = ? AND id <> ?)`, environment.ID, operation.ID); err != nil {
			return err
		}
		if err := tx.exec(ctx, `DELETE FROM operations WHERE environment_id = ? AND id <> ?`, environment.ID, operation.ID); err != nil {
			return err
		}
		if err := tx.exec(ctx, `DELETE FROM environments WHERE id = ?`, environment.ID); err != nil {
			return err
		}
		return tx.exec(ctx, `DELETE FROM projects WHERE id = ? AND NOT EXISTS (SELECT 1 FROM environments WHERE project_id = ?)`, project.ID, project.ID)
	})
	return tombstone, err
}

func (store *Store) markEnvironmentStopped(ctx context.Context, environmentID domain.ID, generation int64, at time.Time) error {
	if err := store.exec(ctx, `UPDATE endpoints SET upstream_host_ip = NULL, upstream_host_port = NULL, status = 'removed', reason_code = NULL, reason_message = NULL, updated_at = ? WHERE environment_id = ?`, encodeTime(at), environmentID); err != nil {
		return err
	}
	if err := store.exec(ctx, `UPDATE services SET container_ids = '[]', status = 'stopped', observed_at = ? WHERE environment_id = ?`, encodeTime(at), environmentID); err != nil {
		return err
	}
	return store.exec(ctx, `UPDATE environments SET observed_generation = ?, status = 'stopped', status_reason_code = NULL, status_message = NULL, last_reconciled_at = ?, updated_at = ? WHERE id = ? AND desired_generation = ?`, generation, encodeTime(at), encodeTime(at), environmentID, generation)
}

func (store *Store) selectDownEnvironment(ctx context.Context, submission DownSubmission) (domain.Environment, domain.Project, error) {
	query := `SELECT e.id, p.id FROM environments e JOIN projects p ON p.id = e.project_id WHERE e.name = ?`
	arguments := []any{submission.Environment}
	if submission.ProjectRoot != "" {
		query += ` AND p.root_path = ?`
		arguments = append(arguments, submission.ProjectRoot)
	}
	if submission.Project != "" {
		query += ` AND p.slug = ?`
		arguments = append(arguments, submission.Project)
	}
	rows, err := store.queryRows(ctx, query+` ORDER BY e.id`, arguments...)
	if err != nil {
		return domain.Environment{}, domain.Project{}, err
	}
	defer rows.Close()
	var environmentIDs, projectIDs []domain.ID
	for rows.Next() {
		var environmentID, projectID domain.ID
		if err := rows.Scan(&environmentID, &projectID); err != nil {
			return domain.Environment{}, domain.Project{}, err
		}
		environmentIDs = append(environmentIDs, environmentID)
		projectIDs = append(projectIDs, projectID)
	}
	if len(environmentIDs) == 0 {
		return domain.Environment{}, domain.Project{}, ErrEnvironmentNotTracked
	}
	if len(environmentIDs) != 1 {
		return domain.Environment{}, domain.Project{}, ErrEnvironmentSelectionUnsafe
	}
	environment, err := store.Environment(ctx, environmentIDs[0])
	if err != nil {
		return domain.Environment{}, domain.Project{}, err
	}
	project, err := store.Project(ctx, projectIDs[0])
	return environment, project, err
}

func (store *Store) latestTombstone(ctx context.Context, submission DownSubmission, at time.Time) (domain.EnvironmentTombstone, error) {
	query := `SELECT id FROM environment_tombstones WHERE environment_name = ? AND retain_until >= ?`
	arguments := []any{submission.Environment, encodeTime(at)}
	if submission.Project != "" {
		query += ` AND project_slug = ?`
		arguments = append(arguments, submission.Project)
	}
	if submission.ProjectRoot != "" {
		query += ` AND root_path = ?`
		arguments = append(arguments, submission.ProjectRoot)
	}
	rows, err := store.queryRows(ctx, query+` ORDER BY forgotten_at DESC LIMIT 2`, arguments...)
	if err != nil {
		return domain.EnvironmentTombstone{}, err
	}
	defer rows.Close()
	var ids []domain.ID
	for rows.Next() {
		var id domain.ID
		if err := rows.Scan(&id); err != nil {
			return domain.EnvironmentTombstone{}, err
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return domain.EnvironmentTombstone{}, ErrEnvironmentNotTracked
	}
	if len(ids) != 1 {
		return domain.EnvironmentTombstone{}, ErrEnvironmentSelectionUnsafe
	}
	return store.EnvironmentTombstone(ctx, ids[0])
}

func (store *Store) loadDownIdentity(ctx context.Context, accepted *SubmittedDown, operation domain.Operation, submission DownSubmission) error {
	if operation.EnvironmentID == "" {
		tombstone, err := store.latestTombstone(ctx, submission, submission.CreatedAt)
		if err != nil {
			return err
		}
		accepted.Tombstone = &tombstone
		return nil
	}
	environment, err := store.Environment(ctx, operation.EnvironmentID)
	if err != nil {
		return err
	}
	project, err := store.Project(ctx, environment.ProjectID)
	if err != nil {
		return err
	}
	accepted.Environment, accepted.Project = environment, project
	return nil
}

func validateDownSubmission(submission DownSubmission) error {
	if submission.OperationID == "" || submission.RequestID == "" || submission.Environment == "" || submission.CreatedAt.IsZero() {
		return errors.New("down submission IDs, environment, and timestamp are required")
	}
	if submission.ProjectRoot == "" && submission.Project == "" {
		return errors.New("down submission requires an exact root or project")
	}
	if submission.ProjectRoot != "" && (!filepath.IsAbs(submission.ProjectRoot) || filepath.Clean(submission.ProjectRoot) != submission.ProjectRoot) {
		return errors.New("down project root must be clean and absolute")
	}
	if _, err := domain.ResolveEnvironmentName(submission.Environment); err != nil {
		return err
	}
	if submission.Project != "" {
		if _, err := domain.ComposeProjectName(submission.Project, domain.DefaultEnvironmentName); err != nil {
			return err
		}
	}
	if submission.DeleteVolumes && submission.Forget {
		return errors.New("volume deletion and forget must be separate operations")
	}
	return nil
}

func downFingerprint(submission DownSubmission) ([]byte, error) {
	semantic := struct {
		ProjectRoot   string `json:"project_root"`
		Project       string `json:"project"`
		Environment   string `json:"environment"`
		DeleteVolumes bool   `json:"delete_volumes"`
		Forget        bool   `json:"forget"`
	}{submission.ProjectRoot, submission.Project, submission.Environment, submission.DeleteVolumes, submission.Forget}
	encoded, err := json.Marshal(semantic)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(encoded)
	return digest[:], nil
}

func (store *Store) queryRows(ctx context.Context, query string, arguments ...any) (*sql.Rows, error) {
	if store.tx != nil {
		return store.tx.QueryContext(ctx, query, arguments...)
	}
	return store.db.QueryContext(ctx, query, arguments...)
}
