package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

var (
	ErrRequestIDConflict       = errors.New("request ID has different semantics")
	ErrProjectIdentityConflict = errors.New("project identity conflicts with retained state")
	ErrOperationNotNext        = errors.New("operation is not next in the environment queue")
)

type UpSubmission struct {
	InstallationID domain.ID
	ProjectID      domain.ID
	EnvironmentID  domain.ID
	OperationID    domain.ID
	RequestID      domain.ID
	ProjectRoot    string
	ManifestPath   string
	Project        string
	Environment    string
	ManifestDigest []byte
	CreatedAt      time.Time
}

type SubmittedUp struct {
	Operation   domain.Operation
	Environment domain.Environment
	Project     domain.Project
	Created     bool
}

func (store *Store) SubmitUp(ctx context.Context, submission UpSubmission) (SubmittedUp, error) {
	if err := validateUpSubmission(submission); err != nil {
		return SubmittedUp{}, err
	}
	fingerprint, err := upFingerprint(submission)
	if err != nil {
		return SubmittedUp{}, err
	}
	var accepted SubmittedUp
	err = store.Transaction(ctx, func(tx *Store) error {
		var existingID domain.ID
		err := tx.queryRow(ctx, `SELECT id FROM operations WHERE request_id = ?`, submission.RequestID).Scan(&existingID)
		if err == nil {
			operation, loadErr := tx.Operation(ctx, existingID)
			if loadErr != nil {
				return loadErr
			}
			if !equalBytes(operation.RequestFingerprint, fingerprint) {
				return ErrRequestIDConflict
			}
			environment, loadErr := tx.Environment(ctx, operation.EnvironmentID)
			if loadErr != nil {
				return loadErr
			}
			project, loadErr := tx.Project(ctx, environment.ProjectID)
			if loadErr != nil {
				return loadErr
			}
			accepted = SubmittedUp{Operation: operation, Environment: environment, Project: project}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		project, err := tx.upProject(ctx, submission)
		if err != nil {
			return err
		}
		environment, err := tx.upEnvironment(ctx, submission, project)
		if err != nil {
			return err
		}
		generation := environment.LatestRequestedGeneration + 1
		desired := domain.DesiredStateUp
		operation := domain.Operation{
			ID: submission.OperationID, RequestID: submission.RequestID, EnvironmentID: environment.ID,
			Action: domain.OperationActionUp, RequestFingerprint: fingerprint, TargetGeneration: &generation,
			RequestedDesiredState: &desired, Status: domain.OperationStatusQueued, Phase: "queued", CreatedAt: submission.CreatedAt.UTC(),
		}
		if err := tx.CreateOperation(ctx, operation); err != nil {
			return err
		}
		if err := tx.exec(ctx, `UPDATE environments SET latest_requested_generation = ?, updated_at = ? WHERE id = ?`, generation, encodeTime(submission.CreatedAt), environment.ID); err != nil {
			return err
		}
		environment.LatestRequestedGeneration = generation
		environment.UpdatedAt = submission.CreatedAt.UTC()
		accepted = SubmittedUp{Operation: operation, Environment: environment, Project: project, Created: true}
		return nil
	})
	return accepted, err
}

func (store *Store) StartUpOperation(ctx context.Context, operationID domain.ID, startedAt time.Time) (domain.Operation, domain.Environment, domain.Project, error) {
	var operation domain.Operation
	var environment domain.Environment
	var project domain.Project
	err := store.Transaction(ctx, func(tx *Store) error {
		var err error
		operation, err = tx.Operation(ctx, operationID)
		if err != nil {
			return err
		}
		if operation.Action != domain.OperationActionUp || operation.Status != domain.OperationStatusQueued || operation.TargetGeneration == nil {
			return ErrOperationNotNext
		}
		environment, err = tx.Environment(ctx, operation.EnvironmentID)
		if err != nil {
			return err
		}
		if *operation.TargetGeneration != environment.DesiredGeneration+1 {
			return ErrOperationNotNext
		}
		var blockers int
		if err := tx.queryRow(ctx, `SELECT count(*) FROM operations WHERE environment_id = ? AND status IN ('queued', 'running') AND target_generation < ?`, environment.ID, *operation.TargetGeneration).Scan(&blockers); err != nil {
			return err
		}
		if blockers != 0 {
			return ErrOperationNotNext
		}
		if err := tx.exec(ctx, `UPDATE operations SET status = 'running', phase = 'observing', attempt_count = attempt_count + 1, started_at = ? WHERE id = ? AND status = 'queued'`, encodeTime(startedAt), operation.ID); err != nil {
			return err
		}
		if err := tx.exec(ctx, `UPDATE environments SET desired_state = 'up', desired_generation = ?, status = 'starting', status_reason_code = NULL, status_message = NULL, updated_at = ? WHERE id = ?`, *operation.TargetGeneration, encodeTime(startedAt), environment.ID); err != nil {
			return err
		}
		operation.Status = domain.OperationStatusRunning
		operation.Phase = "observing"
		operation.AttemptCount++
		startedUTC := startedAt.UTC()
		operation.StartedAt = &startedUTC
		environment.DesiredState = domain.DesiredStateUp
		environment.DesiredGeneration = *operation.TargetGeneration
		environment.Status = domain.EnvironmentStatusStarting
		environment.UpdatedAt = startedUTC
		project, err = tx.Project(ctx, environment.ProjectID)
		return err
	})
	return operation, environment, project, err
}

func (store *Store) FinishUpOperation(ctx context.Context, operationID domain.ID, status domain.EnvironmentStatus, code domain.ErrorCode, message string, finishedAt time.Time) error {
	if status != domain.EnvironmentStatusReady && status != domain.EnvironmentStatusDegraded && status != domain.EnvironmentStatusFailed {
		return errors.New("up operation requires a ready, degraded, or failed result")
	}
	return store.Transaction(ctx, func(tx *Store) error {
		operation, err := tx.Operation(ctx, operationID)
		if err != nil {
			return err
		}
		if operation.Status != domain.OperationStatusRunning || operation.TargetGeneration == nil {
			return ErrOperationNotNext
		}
		operationStatus := domain.OperationStatusSucceeded
		phase := "complete"
		if status == domain.EnvironmentStatusFailed {
			operationStatus = domain.OperationStatusFailed
			phase = "failed"
		}
		if err := tx.exec(ctx, `UPDATE environments SET observed_generation = ?, status = ?, status_reason_code = ?, status_message = ?, last_reconciled_at = ?, updated_at = ? WHERE id = ? AND desired_generation = ?`, *operation.TargetGeneration, status, nullableString(string(code)), nullableString(message), encodeTime(finishedAt), encodeTime(finishedAt), operation.EnvironmentID, *operation.TargetGeneration); err != nil {
			return err
		}
		return tx.exec(ctx, `UPDATE operations SET status = ?, phase = ?, last_error_code = ?, last_error_message = ?, next_attempt_at = NULL, finished_at = ? WHERE id = ? AND status = 'running'`, operationStatus, phase, nullableString(string(code)), nullableString(message), encodeTime(finishedAt), operation.ID)
	})
}

func (store *Store) upProject(ctx context.Context, submission UpSubmission) (domain.Project, error) {
	var projectID domain.ID
	err := store.queryRow(ctx, `SELECT id FROM projects WHERE installation_id = ? AND slug = ? ORDER BY created_at LIMIT 1`, submission.InstallationID, submission.Project).Scan(&projectID)
	if err == nil {
		project, loadErr := store.Project(ctx, projectID)
		if loadErr != nil {
			return domain.Project{}, loadErr
		}
		if project.RootPath != submission.ProjectRoot || project.ManifestPath != submission.ManifestPath {
			return domain.Project{}, ErrProjectIdentityConflict
		}
		return project, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return domain.Project{}, err
	}
	project := domain.Project{
		ID: submission.ProjectID, InstallationID: submission.InstallationID, Slug: submission.Project,
		RootPath: submission.ProjectRoot, ManifestPath: submission.ManifestPath, ManifestDigest: append([]byte(nil), submission.ManifestDigest...),
		CreatedAt: submission.CreatedAt.UTC(), UpdatedAt: submission.CreatedAt.UTC(),
	}
	if err := store.CreateProject(ctx, project); err != nil {
		return domain.Project{}, err
	}
	return project, nil
}

func (store *Store) upEnvironment(ctx context.Context, submission UpSubmission, project domain.Project) (domain.Environment, error) {
	var environmentID domain.ID
	err := store.queryRow(ctx, `SELECT id FROM environments WHERE installation_id = ? AND project_slug = ? AND name = ?`, submission.InstallationID, submission.Project, submission.Environment).Scan(&environmentID)
	if err == nil {
		environment, loadErr := store.Environment(ctx, environmentID)
		if loadErr != nil {
			return domain.Environment{}, loadErr
		}
		if environment.ProjectID != project.ID {
			return domain.Environment{}, ErrProjectIdentityConflict
		}
		return environment, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return domain.Environment{}, err
	}
	composeName := submission.Project
	if submission.Environment != "main" {
		composeName += "_" + submission.Environment
	}
	environment := domain.Environment{
		ID: submission.EnvironmentID, ProjectID: project.ID, InstallationID: submission.InstallationID,
		Name: submission.Environment, ProjectSlug: submission.Project, ComposeProjectName: composeName,
		DesiredState: domain.DesiredStateUp, Status: domain.EnvironmentStatusUnknown,
		CreatedAt: submission.CreatedAt.UTC(), UpdatedAt: submission.CreatedAt.UTC(),
	}
	if err := store.CreateEnvironment(ctx, environment); err != nil {
		return domain.Environment{}, err
	}
	return environment, nil
}

func validateUpSubmission(submission UpSubmission) error {
	if submission.InstallationID == "" || submission.ProjectID == "" || submission.EnvironmentID == "" || submission.OperationID == "" || submission.RequestID == "" {
		return errors.New("up submission IDs are required")
	}
	if strings.TrimSpace(submission.Project) == "" || strings.TrimSpace(submission.Environment) == "" || len(submission.ManifestDigest) == 0 || submission.CreatedAt.IsZero() {
		return errors.New("up submission identity, manifest digest, and timestamp are required")
	}
	return nil
}

func upFingerprint(submission UpSubmission) ([]byte, error) {
	semantic := struct {
		ProjectRoot  string `json:"project_root"`
		ManifestPath string `json:"manifest_path"`
		Project      string `json:"project"`
		Environment  string `json:"environment"`
	}{submission.ProjectRoot, submission.ManifestPath, submission.Project, submission.Environment}
	encoded, err := json.Marshal(semantic)
	if err != nil {
		return nil, fmt.Errorf("encode up request fingerprint: %w", err)
	}
	digest := sha256.Sum256(encoded)
	return digest[:], nil
}

func equalBytes(left, right []byte) bool {
	if len(left) != len(right) {
		return false
	}
	var difference byte
	for index := range left {
		difference |= left[index] ^ right[index]
	}
	return difference == 0
}

func (store *Store) CreateOperation(ctx context.Context, operation domain.Operation) error {
	if err := operation.Validate(); err != nil {
		return err
	}
	var targetGeneration any
	if operation.TargetGeneration != nil {
		targetGeneration = *operation.TargetGeneration
	}
	var requestedState any
	if operation.RequestedDesiredState != nil {
		requestedState = *operation.RequestedDesiredState
	}
	return store.exec(ctx, `INSERT INTO operations (id, request_id, environment_id, action, request_fingerprint, target_generation, requested_desired_state, forget_after_down, status, phase, attempt_count, last_error_code, last_error_message, next_attempt_at, created_at, started_at, finished_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		operation.ID, operation.RequestID, nullableID(operation.EnvironmentID), operation.Action, operation.RequestFingerprint, targetGeneration, requestedState, operation.ForgetAfterDown, operation.Status, operation.Phase, operation.AttemptCount, nullableString(string(operation.LastErrorCode)), nullableString(operation.LastErrorMessage), nullableTime(operation.NextAttemptAt), encodeTime(operation.CreatedAt), nullableTime(operation.StartedAt), nullableTime(operation.FinishedAt))
}

func (store *Store) Operation(ctx context.Context, id domain.ID) (domain.Operation, error) {
	var operation domain.Operation
	var environmentID, requestedState, errorCode, errorMessage sql.NullString
	var targetGeneration sql.NullInt64
	var nextAttemptAt, startedAt, finishedAt sql.NullString
	var createdAt string
	err := store.queryRow(ctx, `SELECT id, request_id, environment_id, action, request_fingerprint, target_generation, requested_desired_state, forget_after_down, status, phase, attempt_count, last_error_code, last_error_message, next_attempt_at, created_at, started_at, finished_at FROM operations WHERE id = ?`, id).Scan(
		&operation.ID, &operation.RequestID, &environmentID, &operation.Action, &operation.RequestFingerprint, &targetGeneration, &requestedState, &operation.ForgetAfterDown, &operation.Status, &operation.Phase, &operation.AttemptCount, &errorCode, &errorMessage, &nextAttemptAt, &createdAt, &startedAt, &finishedAt)
	if err != nil {
		return operation, err
	}
	operation.EnvironmentID = domain.ID(environmentID.String)
	if targetGeneration.Valid {
		operation.TargetGeneration = &targetGeneration.Int64
	}
	if requestedState.Valid {
		state := domain.DesiredState(requestedState.String)
		operation.RequestedDesiredState = &state
	}
	operation.LastErrorCode = domain.ErrorCode(errorCode.String)
	operation.LastErrorMessage = errorMessage.String
	if operation.NextAttemptAt, err = parseNullableTime(nextAttemptAt); err != nil {
		return operation, err
	}
	if operation.CreatedAt, err = decodeTime(createdAt); err != nil {
		return operation, err
	}
	if operation.StartedAt, err = parseNullableTime(startedAt); err != nil {
		return operation, err
	}
	operation.FinishedAt, err = parseNullableTime(finishedAt)
	return operation, err
}

func (store *Store) NextQueuedUp(ctx context.Context, environmentID domain.ID) (domain.Operation, error) {
	var operationID domain.ID
	if err := store.queryRow(ctx, `SELECT id FROM operations WHERE environment_id = ? AND action = 'up' AND status = 'queued' ORDER BY target_generation, created_at, id LIMIT 1`, environmentID).Scan(&operationID); err != nil {
		return domain.Operation{}, err
	}
	return store.Operation(ctx, operationID)
}
