package state

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

type CheckpointState string

const (
	CheckpointStateApplying CheckpointState = "applying"
	CheckpointStateObserved CheckpointState = "observed"
	CheckpointStateApplied  CheckpointState = "applied"
)

var (
	ErrCheckpointObservationRequired = errors.New("external phase must be observed before retry")
	ErrOwnershipVerificationRequired = errors.New("destructive external phase requires fresh ownership verification")
	ErrCheckpointAlreadyApplied      = errors.New("external phase is already applied")
)

type ExternalCheckpoint struct {
	OperationID       domain.ID
	Phase             string
	State             CheckpointState
	AttemptCount      int
	OwnershipVerified bool
	EvidenceDigest    []byte
	AttemptedAt       time.Time
	ObservedAt        *time.Time
	AppliedAt         *time.Time
}

func (store *Store) BeginExternalPhase(ctx context.Context, operationID domain.ID, phase string, ownershipVerified bool, attemptedAt time.Time) error {
	if operationID == "" || strings.TrimSpace(phase) == "" || attemptedAt.IsZero() {
		return errors.New("external checkpoint operation, phase, and timestamp are required")
	}
	if destructivePhase(phase) && !ownershipVerified {
		return ErrOwnershipVerificationRequired
	}
	return store.Transaction(ctx, func(tx *Store) error {
		operation, err := tx.Operation(ctx, operationID)
		if err != nil {
			return err
		}
		if operation.Status != domain.OperationStatusRunning {
			return ErrOperationNotNext
		}
		checkpoint, err := tx.ExternalCheckpoint(ctx, operationID, phase)
		if errors.Is(err, sql.ErrNoRows) {
			return tx.exec(ctx, `INSERT INTO external_checkpoints (operation_id, phase, state, attempt_count, ownership_verified, attempted_at) VALUES (?, ?, 'applying', 1, ?, ?)`, operationID, phase, ownershipVerified, encodeTime(attemptedAt))
		}
		if err != nil {
			return err
		}
		switch checkpoint.State {
		case CheckpointStateApplying:
			return ErrCheckpointObservationRequired
		case CheckpointStateApplied:
			return ErrCheckpointAlreadyApplied
		}
		return tx.exec(ctx, `UPDATE external_checkpoints SET state = 'applying', attempt_count = attempt_count + 1, ownership_verified = ?, evidence_digest = NULL, attempted_at = ?, observed_at = NULL, applied_at = NULL WHERE operation_id = ? AND phase = ?`, ownershipVerified, encodeTime(attemptedAt), operationID, phase)
	})
}

func (store *Store) ObserveExternalPhase(ctx context.Context, operationID domain.ID, phase string, evidenceDigest []byte, observedAt time.Time) error {
	if len(evidenceDigest) == 0 || observedAt.IsZero() {
		return errors.New("external checkpoint observation evidence and timestamp are required")
	}
	return store.exec(ctx, `UPDATE external_checkpoints SET state = 'observed', evidence_digest = ?, observed_at = ? WHERE operation_id = ? AND phase = ? AND state = 'applying'`, evidenceDigest, encodeTime(observedAt), operationID, phase)
}

func (store *Store) ObserveOperationExternalPhases(ctx context.Context, operationID domain.ID, evidenceDigest []byte, observedAt time.Time) error {
	if operationID == "" || len(evidenceDigest) == 0 || observedAt.IsZero() {
		return errors.New("operation checkpoint observation evidence and timestamp are required")
	}
	return store.exec(ctx, `UPDATE external_checkpoints SET state = 'observed', evidence_digest = ?, observed_at = ? WHERE operation_id = ?`, evidenceDigest, encodeTime(observedAt), operationID)
}

func (store *Store) CompleteExternalPhase(ctx context.Context, operationID domain.ID, phase string, evidenceDigest []byte, appliedAt time.Time) error {
	if len(evidenceDigest) == 0 || appliedAt.IsZero() {
		return errors.New("external checkpoint completion evidence and timestamp are required")
	}
	return store.exec(ctx, `UPDATE external_checkpoints SET state = 'applied', evidence_digest = ?, applied_at = ? WHERE operation_id = ? AND phase = ? AND state = 'applying'`, evidenceDigest, encodeTime(appliedAt), operationID, phase)
}

func (store *Store) ExternalCheckpoint(ctx context.Context, operationID domain.ID, phase string) (ExternalCheckpoint, error) {
	var checkpoint ExternalCheckpoint
	var evidence []byte
	var observedAt, appliedAt sql.NullString
	var attemptedAt string
	err := store.queryRow(ctx, `SELECT operation_id, phase, state, attempt_count, ownership_verified, evidence_digest, attempted_at, observed_at, applied_at FROM external_checkpoints WHERE operation_id = ? AND phase = ?`, operationID, phase).Scan(
		&checkpoint.OperationID, &checkpoint.Phase, &checkpoint.State, &checkpoint.AttemptCount, &checkpoint.OwnershipVerified, &evidence, &attemptedAt, &observedAt, &appliedAt,
	)
	if err != nil {
		return checkpoint, err
	}
	checkpoint.EvidenceDigest = append([]byte(nil), evidence...)
	if checkpoint.AttemptedAt, err = decodeTime(attemptedAt); err != nil {
		return checkpoint, err
	}
	if checkpoint.ObservedAt, err = parseNullableTime(observedAt); err != nil {
		return checkpoint, err
	}
	checkpoint.AppliedAt, err = parseNullableTime(appliedAt)
	return checkpoint, err
}

func destructivePhase(phase string) bool {
	phase = strings.ToLower(phase)
	return phase == "compose_down" || phase == "source_less_down" || strings.Contains(phase, "remove") || strings.Contains(phase, "delete") || strings.Contains(phase, "forget")
}
