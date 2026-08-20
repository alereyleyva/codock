package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

type RecoverySubmission struct {
	OperationID   domain.ID
	RequestID     domain.ID
	EnvironmentID domain.ID
	CreatedAt     time.Time
}

func (store *Store) RestorableEnvironmentIDs(ctx context.Context) ([]domain.ID, error) {
	rows, err := store.query(ctx, `SELECT id FROM environments WHERE desired_state = 'up' AND desired_generation > 0 AND EXISTS (SELECT 1 FROM installation_maintenance WHERE environment_intake_open = 1 AND lock_operation_id IS NULL) ORDER BY updated_at, id`)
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
	return ids, rows.Err()
}

func (store *Store) QueueRecovery(ctx context.Context, submission RecoverySubmission) (bool, error) {
	if submission.OperationID == "" || submission.RequestID == "" || submission.EnvironmentID == "" || submission.CreatedAt.IsZero() {
		return false, errors.New("recovery submission IDs and timestamp are required")
	}
	created := false
	err := store.Transaction(ctx, func(tx *Store) error {
		if err := tx.ensureEnvironmentMutationIntake(ctx); err != nil {
			return err
		}
		environment, err := tx.Environment(ctx, submission.EnvironmentID)
		if err != nil {
			return err
		}
		if environment.DesiredState != domain.DesiredStateUp || environment.DesiredGeneration <= 0 {
			return nil
		}
		var active int
		if err := tx.queryRow(ctx, `SELECT count(*) FROM operations WHERE environment_id = ? AND status IN ('queued', 'running')`, submission.EnvironmentID).Scan(&active); err != nil {
			return err
		}
		if active != 0 {
			return nil
		}
		fingerprint := sha256.Sum256([]byte(string(submission.EnvironmentID) + ":" + submission.CreatedAt.UTC().Format(time.RFC3339Nano)))
		operation := domain.Operation{
			ID: submission.OperationID, RequestID: submission.RequestID, EnvironmentID: submission.EnvironmentID,
			Action: domain.OperationActionReconcile, RequestFingerprint: fingerprint[:], Status: domain.OperationStatusQueued,
			Phase: "queued", CreatedAt: submission.CreatedAt.UTC(),
		}
		if err := tx.CreateOperation(ctx, operation); err != nil {
			return err
		}
		created = true
		return nil
	})
	return created, err
}

func (store *Store) StartOrResumeRecoveryOperation(ctx context.Context, operationID domain.ID, startedAt time.Time) (domain.Operation, domain.Environment, domain.Project, error) {
	var operation domain.Operation
	var environment domain.Environment
	var project domain.Project
	err := store.Transaction(ctx, func(tx *Store) error {
		if err := tx.ensureResourceCreationAllowed(ctx); err != nil {
			return err
		}
		var err error
		operation, err = tx.Operation(ctx, operationID)
		if err != nil {
			return err
		}
		if operation.Action != domain.OperationActionReconcile {
			return ErrOperationNotNext
		}
		environment, err = tx.Environment(ctx, operation.EnvironmentID)
		if err != nil {
			return err
		}
		if operation.Status == domain.OperationStatusQueued {
			if err := tx.exec(ctx, `UPDATE operations SET status = 'running', phase = 'observing', attempt_count = 1, started_at = ? WHERE id = ? AND status = 'queued'`, encodeTime(startedAt), operation.ID); err != nil {
				return err
			}
			operation.Status = domain.OperationStatusRunning
			operation.AttemptCount = 1
			startedUTC := startedAt.UTC()
			operation.StartedAt = &startedUTC
		} else if operation.Status == domain.OperationStatusRunning {
			if operation.NextAttemptAt != nil && startedAt.Before(*operation.NextAttemptAt) {
				return ErrOperationNotNext
			}
			if err := tx.exec(ctx, `UPDATE operations SET phase = 'observing', attempt_count = attempt_count + 1, next_attempt_at = NULL WHERE id = ?`, operation.ID); err != nil {
				return err
			}
			operation.AttemptCount++
			operation.NextAttemptAt = nil
		} else {
			return ErrOperationNotNext
		}
		operation.Phase = "observing"
		project, err = tx.Project(ctx, environment.ProjectID)
		return err
	})
	return operation, environment, project, err
}

func (store *Store) ScheduleOperationRetry(ctx context.Context, operationID domain.ID, code, message string, nextAttemptAt time.Time) error {
	if nextAttemptAt.IsZero() {
		return errors.New("retry timestamp is required")
	}
	return store.exec(ctx, `UPDATE operations SET phase = 'retry_wait', last_error_code = ?, last_error_message = ?, next_attempt_at = ? WHERE id = ? AND status = 'running'`, nullableString(code), nullableString(credentialSafeStateText(message)), encodeTime(nextAttemptAt), operationID)
}

func (store *Store) FinishRecoveryOperation(ctx context.Context, operationID domain.ID, status domain.EnvironmentStatus, finishedAt time.Time) error {
	if status != domain.EnvironmentStatusReady && status != domain.EnvironmentStatusDegraded && status != domain.EnvironmentStatusFailed {
		return errors.New("recovery requires a terminal environment status")
	}
	return store.Transaction(ctx, func(tx *Store) error {
		operation, err := tx.Operation(ctx, operationID)
		if err != nil {
			return err
		}
		if operation.Status != domain.OperationStatusRunning {
			return ErrOperationNotNext
		}
		operationStatus := domain.OperationStatusSucceeded
		phase := "complete"
		if status == domain.EnvironmentStatusFailed {
			operationStatus = domain.OperationStatusFailed
			phase = "failed"
		}
		if err := tx.exec(ctx, `UPDATE environments SET status = ?, observed_generation = desired_generation, last_reconciled_at = ?, updated_at = ? WHERE id = ?`, status, encodeTime(finishedAt), encodeTime(finishedAt), operation.EnvironmentID); err != nil {
			return err
		}
		return tx.exec(ctx, `UPDATE operations SET status = ?, phase = ?, next_attempt_at = NULL, finished_at = ? WHERE id = ? AND status = 'running'`, operationStatus, phase, encodeTime(finishedAt), operationID)
	})
}

func (store *Store) BlockRecoveryOperation(ctx context.Context, operationID domain.ID, code domain.ErrorCode, message string, finishedAt time.Time) error {
	return store.finishFailedRecoveryOperation(ctx, operationID, code, message, "blocked", finishedAt)
}

func (store *Store) FailRecoveryOperation(ctx context.Context, operationID domain.ID, code domain.ErrorCode, message string, finishedAt time.Time) error {
	return store.finishFailedRecoveryOperation(ctx, operationID, code, message, "failed", finishedAt)
}

func (store *Store) finishFailedRecoveryOperation(ctx context.Context, operationID domain.ID, code domain.ErrorCode, message, phase string, finishedAt time.Time) error {
	return store.Transaction(ctx, func(tx *Store) error {
		operation, err := tx.Operation(ctx, operationID)
		if err != nil {
			return err
		}
		if operation.Status != domain.OperationStatusRunning {
			return ErrOperationNotNext
		}
		message = credentialSafeStateText(message)
		if err := tx.exec(ctx, `UPDATE endpoints SET status = 'unavailable', reason_code = ?, reason_message = ?, updated_at = ? WHERE environment_id = ? AND status <> 'removed'`, code, message, encodeTime(finishedAt), operation.EnvironmentID); err != nil {
			return err
		}
		if err := tx.exec(ctx, `UPDATE environments SET status = 'failed', status_reason_code = ?, status_message = ?, last_reconciled_at = ?, updated_at = ? WHERE id = ?`, code, message, encodeTime(finishedAt), encodeTime(finishedAt), operation.EnvironmentID); err != nil {
			return err
		}
		return tx.exec(ctx, `UPDATE operations SET status = 'failed', phase = ?, last_error_code = ?, last_error_message = ?, next_attempt_at = NULL, finished_at = ? WHERE id = ? AND status = 'running'`, phase, code, message, encodeTime(finishedAt), operationID)
	})
}

func (store *Store) query(ctx context.Context, query string, arguments ...any) (*sql.Rows, error) {
	if store.tx != nil {
		return store.tx.QueryContext(ctx, query, arguments...)
	}
	return store.db.QueryContext(ctx, query, arguments...)
}
