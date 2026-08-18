package state

import (
	"context"
	"database/sql"

	"github.com/alereyleyva/codock/internal/domain"
)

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
