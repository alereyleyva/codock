package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

func (store *Store) SaveMaintenanceResult(ctx context.Context, operationID domain.ID, result any) error {
	if operationID == "" || result == nil {
		return errors.New("maintenance operation ID and result are required")
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return err
	}
	changed, err := store.execRowsAffected(ctx, `UPDATE operations SET maintenance_result = ? WHERE id = ? AND action IN ('setup', 'uninstall') AND status = 'running'`, string(encoded), operationID)
	if err != nil {
		return err
	}
	if changed != 1 {
		return sql.ErrNoRows
	}
	return nil
}

func (store *Store) MaintenanceResult(ctx context.Context, operationID domain.ID, result any) error {
	if operationID == "" || result == nil {
		return errors.New("maintenance operation ID and result are required")
	}
	var encoded string
	if err := store.queryRow(ctx, `SELECT maintenance_result FROM operations WHERE id = ? AND action IN ('setup', 'uninstall') AND maintenance_result IS NOT NULL`, operationID).Scan(&encoded); err != nil {
		return err
	}
	return json.Unmarshal([]byte(encoded), result)
}

var (
	ErrEnvironmentMutationIntakeClosed = errors.New("environment mutation intake is closed")
	ErrSetupIntakeClosed               = errors.New("setup intake is closed")
	ErrMaintenanceLocked               = errors.New("installation maintenance lock is held")
	ErrEnvironmentQueuesActive         = errors.New("environment queues are active")
	ErrRemovalStarted                  = errors.New("installation removal has started")
)

type MaintenanceSubmission struct {
	OperationID domain.ID
	RequestID   domain.ID
	CreatedAt   time.Time
}

type SubmittedMaintenance struct {
	Operation domain.Operation
	Created   bool
}

type InstallationMaintenance struct {
	InstallationID        domain.ID
	EnvironmentIntakeOpen bool
	SetupIntakeOpen       bool
	UninstallOperationID  domain.ID
	LockOperationID       domain.ID
}

func (store *Store) SubmitSetup(ctx context.Context, submission MaintenanceSubmission) (SubmittedMaintenance, error) {
	return store.submitMaintenance(ctx, submission, domain.OperationActionSetup)
}

func (store *Store) SubmitUninstall(ctx context.Context, submission MaintenanceSubmission) (SubmittedMaintenance, error) {
	return store.submitMaintenance(ctx, submission, domain.OperationActionUninstall)
}

func (store *Store) submitMaintenance(ctx context.Context, submission MaintenanceSubmission, action domain.OperationAction) (SubmittedMaintenance, error) {
	if submission.OperationID == "" || submission.RequestID == "" || submission.CreatedAt.IsZero() {
		return SubmittedMaintenance{}, errors.New("maintenance submission IDs and timestamp are required")
	}
	fingerprint := maintenanceFingerprint(action)
	var accepted SubmittedMaintenance
	err := store.Transaction(ctx, func(tx *Store) error {
		var existingID domain.ID
		err := tx.queryRow(ctx, `SELECT id FROM operations WHERE request_id = ?`, submission.RequestID).Scan(&existingID)
		if err == nil {
			existing, loadErr := tx.Operation(ctx, existingID)
			if loadErr != nil {
				return loadErr
			}
			if existing.Action != action || !equalBytes(existing.RequestFingerprint, fingerprint) {
				return ErrRequestIDConflict
			}
			accepted.Operation = existing
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if action == domain.OperationActionUninstall {
			err = tx.queryRow(ctx, `SELECT operation_id FROM uninstall_request_attachments WHERE request_id = ?`, submission.RequestID).Scan(&existingID)
			if err == nil {
				existing, loadErr := tx.Operation(ctx, existingID)
				if loadErr != nil {
					return loadErr
				}
				if existing.Action != action || !equalBytes(existing.RequestFingerprint, fingerprint) {
					return ErrRequestIDConflict
				}
				accepted.Operation = existing
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}

		maintenance, err := tx.MaintenanceState(ctx)
		if err != nil {
			return err
		}
		if action == domain.OperationActionUninstall && maintenance.UninstallOperationID != "" {
			operation, loadErr := tx.Operation(ctx, maintenance.UninstallOperationID)
			if loadErr != nil {
				return loadErr
			}
			if err := tx.exec(ctx, `INSERT INTO uninstall_request_attachments (request_id, operation_id, created_at) VALUES (?, ?, ?)`, submission.RequestID, operation.ID, encodeTime(submission.CreatedAt)); err != nil {
				return err
			}
			retry, retryErr := tx.shouldRetryUninstall(ctx, operation)
			if retryErr != nil {
				return retryErr
			}
			if retry {
				if err := tx.exec(ctx, `UPDATE operations SET status = 'queued', phase = 'queued', last_error_code = NULL, last_error_message = NULL, next_attempt_at = NULL, started_at = NULL, finished_at = NULL, maintenance_result = NULL WHERE id = ? AND action = 'uninstall' AND status IN ('succeeded', 'failed')`, operation.ID); err != nil {
					return err
				}
				operation, loadErr = tx.Operation(ctx, operation.ID)
				if loadErr != nil {
					return loadErr
				}
			}
			accepted.Operation = operation
			return nil
		}
		if action == domain.OperationActionSetup && !maintenance.SetupIntakeOpen {
			return ErrSetupIntakeClosed
		}

		operation := domain.Operation{
			ID: submission.OperationID, RequestID: submission.RequestID, Action: action,
			RequestFingerprint: fingerprint, Status: domain.OperationStatusQueued, Phase: "queued", CreatedAt: submission.CreatedAt.UTC(),
		}
		if err := tx.CreateOperation(ctx, operation); err != nil {
			return err
		}
		if err := tx.exec(ctx, `INSERT INTO maintenance_queue (installation_id, operation_id) VALUES (?, ?)`, maintenance.InstallationID, operation.ID); err != nil {
			return err
		}
		if action == domain.OperationActionUninstall {
			if err := tx.exec(ctx, `UPDATE installation_maintenance SET environment_intake_open = 0, setup_intake_open = 0, uninstall_operation_id = ? WHERE installation_id = ? AND uninstall_operation_id IS NULL`, operation.ID, maintenance.InstallationID); err != nil {
				return err
			}
			if err := tx.exec(ctx, `INSERT INTO uninstall_request_attachments (request_id, operation_id, created_at) VALUES (?, ?, ?)`, submission.RequestID, operation.ID, encodeTime(submission.CreatedAt)); err != nil {
				return err
			}
		}
		accepted = SubmittedMaintenance{Operation: operation, Created: true}
		return nil
	})
	return accepted, err
}

func (store *Store) shouldRetryUninstall(ctx context.Context, operation domain.Operation) (bool, error) {
	if operation.Status == domain.OperationStatusFailed {
		return true, nil
	}
	if operation.Status != domain.OperationStatusSucceeded {
		return false, nil
	}
	var encoded string
	if err := store.queryRow(ctx, `SELECT maintenance_result FROM operations WHERE id = ? AND maintenance_result IS NOT NULL`, operation.ID).Scan(&encoded); errors.Is(err, sql.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	var result struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(encoded), &result); err != nil {
		return false, err
	}
	return result.Status == "residual", nil
}

func (store *Store) MaintenanceState(ctx context.Context) (InstallationMaintenance, error) {
	var maintenance InstallationMaintenance
	var environmentOpen, setupOpen bool
	var uninstallID, lockID sql.NullString
	err := store.queryRow(ctx, `SELECT installation_id, environment_intake_open, setup_intake_open, uninstall_operation_id, lock_operation_id FROM installation_maintenance LIMIT 1`).Scan(
		&maintenance.InstallationID, &environmentOpen, &setupOpen, &uninstallID, &lockID)
	maintenance.EnvironmentIntakeOpen = environmentOpen
	maintenance.SetupIntakeOpen = setupOpen
	maintenance.UninstallOperationID = domain.ID(uninstallID.String)
	maintenance.LockOperationID = domain.ID(lockID.String)
	return maintenance, err
}

func (store *Store) NextMaintenanceOperation(ctx context.Context) (domain.Operation, error) {
	var operationID domain.ID
	err := store.queryRow(ctx, `SELECT q.operation_id FROM maintenance_queue q JOIN operations o ON o.id = q.operation_id WHERE o.status IN ('running', 'queued') ORDER BY CASE o.status WHEN 'running' THEN 0 ELSE 1 END, q.sequence LIMIT 1`).Scan(&operationID)
	if err != nil {
		return domain.Operation{}, err
	}
	return store.Operation(ctx, operationID)
}

func (store *Store) StartOrResumeMaintenanceOperation(ctx context.Context, operationID domain.ID, startedAt time.Time) (domain.Operation, error) {
	if operationID == "" || startedAt.IsZero() {
		return domain.Operation{}, errors.New("maintenance operation ID and start timestamp are required")
	}
	var operation domain.Operation
	err := store.Transaction(ctx, func(tx *Store) error {
		var err error
		operation, err = tx.Operation(ctx, operationID)
		if err != nil {
			return err
		}
		if operation.Action != domain.OperationActionSetup && operation.Action != domain.OperationActionUninstall {
			return ErrOperationNotNext
		}
		maintenance, err := tx.MaintenanceState(ctx)
		if err != nil {
			return err
		}
		if operation.Status == domain.OperationStatusRunning {
			if maintenance.LockOperationID != operation.ID {
				return ErrMaintenanceLocked
			}
			if err := tx.exec(ctx, `UPDATE operations SET phase = 'applying', attempt_count = attempt_count + 1, next_attempt_at = NULL WHERE id = ?`, operation.ID); err != nil {
				return err
			}
			operation.Phase = "applying"
			operation.AttemptCount++
			return nil
		}
		if operation.Status != domain.OperationStatusQueued {
			return ErrOperationNotNext
		}
		var nextID domain.ID
		if err := tx.queryRow(ctx, `SELECT q.operation_id FROM maintenance_queue q JOIN operations o ON o.id = q.operation_id WHERE o.status IN ('running', 'queued') ORDER BY q.sequence LIMIT 1`).Scan(&nextID); err != nil {
			return err
		}
		if nextID != operation.ID {
			return ErrOperationNotNext
		}
		var activeEnvironmentOperations int
		if err := tx.queryRow(ctx, `SELECT count(*) FROM operations WHERE environment_id IS NOT NULL AND status IN ('queued', 'running')`).Scan(&activeEnvironmentOperations); err != nil {
			return err
		}
		if activeEnvironmentOperations != 0 {
			return ErrEnvironmentQueuesActive
		}
		if maintenance.LockOperationID != "" {
			return ErrMaintenanceLocked
		}
		if err := tx.exec(ctx, `UPDATE operations SET status = 'running', phase = 'applying', attempt_count = attempt_count + 1, started_at = ? WHERE id = ? AND status = 'queued'`, encodeTime(startedAt), operation.ID); err != nil {
			return err
		}
		if err := tx.exec(ctx, `UPDATE installation_maintenance SET lock_operation_id = ? WHERE installation_id = ? AND lock_operation_id IS NULL`, operation.ID, maintenance.InstallationID); err != nil {
			return err
		}
		operation.Status = domain.OperationStatusRunning
		operation.Phase = "applying"
		operation.AttemptCount++
		startedUTC := startedAt.UTC()
		operation.StartedAt = &startedUTC
		return nil
	})
	return operation, err
}

func (store *Store) FinishMaintenanceOperation(ctx context.Context, operationID domain.ID, failure error, finishedAt time.Time) error {
	if operationID == "" || finishedAt.IsZero() {
		return errors.New("maintenance operation ID and finish timestamp are required")
	}
	return store.Transaction(ctx, func(tx *Store) error {
		operation, err := tx.Operation(ctx, operationID)
		if err != nil {
			return err
		}
		maintenance, err := tx.MaintenanceState(ctx)
		if err != nil {
			return err
		}
		if operation.Status != domain.OperationStatusRunning || maintenance.LockOperationID != operation.ID {
			return ErrOperationNotNext
		}
		status := domain.OperationStatusSucceeded
		phase := "complete"
		var code, message any
		if failure != nil {
			status = domain.OperationStatusFailed
			phase = "failed"
			code = domain.ErrorCodeInternal
			message = credentialSafeStateText(failure.Error())
		}
		if err := tx.exec(ctx, `UPDATE operations SET status = ?, phase = ?, last_error_code = ?, last_error_message = ?, next_attempt_at = NULL, finished_at = ? WHERE id = ? AND status = 'running'`, status, phase, code, message, encodeTime(finishedAt), operation.ID); err != nil {
			return err
		}
		return tx.exec(ctx, `UPDATE installation_maintenance SET lock_operation_id = NULL WHERE installation_id = ? AND lock_operation_id = ?`, maintenance.InstallationID, operation.ID)
	})
}

func (store *Store) ensureEnvironmentMutationIntake(ctx context.Context) error {
	maintenance, err := store.MaintenanceState(ctx)
	if err != nil {
		return err
	}
	if !maintenance.EnvironmentIntakeOpen {
		return ErrEnvironmentMutationIntakeClosed
	}
	if maintenance.LockOperationID != "" {
		return ErrMaintenanceLocked
	}
	return nil
}

func (store *Store) ensureResourceCreationAllowed(ctx context.Context) error {
	var status sql.NullString
	err := store.queryRow(ctx, `SELECT o.status FROM installation_maintenance m LEFT JOIN operations o ON o.id = m.uninstall_operation_id LIMIT 1`).Scan(&status)
	if err != nil {
		return err
	}
	if status.Valid && status.String != string(domain.OperationStatusQueued) {
		return ErrRemovalStarted
	}
	return nil
}

func maintenanceFingerprint(action domain.OperationAction) []byte {
	digest := sha256.Sum256([]byte("maintenance:" + string(action)))
	return digest[:]
}
