package state

import (
	"context"
	"database/sql"

	"github.com/alereyleyva/codock/internal/domain"
)

func (store *Store) NextEnvironmentOperation(ctx context.Context, environmentID domain.ID) (domain.Operation, error) {
	var operationID domain.ID
	if err := store.queryRow(ctx, `SELECT id FROM operations WHERE environment_id = ? AND action IN ('up', 'down', 'down_volumes', 'forget', 'reconcile') AND status IN ('running', 'queued') ORDER BY CASE status WHEN 'running' THEN 0 ELSE 1 END, target_generation, created_at, id LIMIT 1`, environmentID).Scan(&operationID); err != nil {
		return domain.Operation{}, err
	}
	return store.Operation(ctx, operationID)
}

func (store *Store) RecoverableEnvironmentIDs(ctx context.Context) ([]domain.ID, error) {
	query := `SELECT environment_id FROM operations WHERE environment_id IS NOT NULL AND status IN ('running', 'queued') GROUP BY environment_id ORDER BY min(created_at), environment_id`
	var rows *sql.Rows
	var err error
	if store.tx != nil {
		rows, err = store.tx.QueryContext(ctx, query)
	} else {
		rows, err = store.db.QueryContext(ctx, query)
	}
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
