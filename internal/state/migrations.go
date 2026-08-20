package state

import (
	"context"
	"embed"
	"fmt"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

type migration struct {
	version int
	sql     string
}

func migrations() ([]migration, error) {
	initial, err := migrationFiles.ReadFile("migrations/0001_initial.sql")
	if err != nil {
		return nil, fmt.Errorf("read initial migration: %w", err)
	}
	identityClaims, err := migrationFiles.ReadFile("migrations/0002_identity_claims.sql")
	if err != nil {
		return nil, fmt.Errorf("read identity claims migration: %w", err)
	}
	recoveryCheckpoints, err := migrationFiles.ReadFile("migrations/0003_recovery_checkpoints.sql")
	if err != nil {
		return nil, fmt.Errorf("read recovery checkpoints migration: %w", err)
	}
	volumeClaims, err := migrationFiles.ReadFile("migrations/0004_volume_claim_identity.sql")
	if err != nil {
		return nil, fmt.Errorf("read volume claim identity migration: %w", err)
	}
	terminalForget, err := migrationFiles.ReadFile("migrations/0005_terminal_forget.sql")
	if err != nil {
		return nil, fmt.Errorf("read terminal forget migration: %w", err)
	}
	installationMaintenance, err := migrationFiles.ReadFile("migrations/0006_installation_maintenance.sql")
	if err != nil {
		return nil, fmt.Errorf("read installation maintenance migration: %w", err)
	}
	maintenanceResults, err := migrationFiles.ReadFile("migrations/0007_maintenance_results.sql")
	if err != nil {
		return nil, fmt.Errorf("read maintenance results migration: %w", err)
	}
	managedHostState, err := migrationFiles.ReadFile("migrations/0008_managed_host_state.sql")
	if err != nil {
		return nil, fmt.Errorf("read managed host state migration: %w", err)
	}
	uninstallRetries, err := migrationFiles.ReadFile("migrations/0009_uninstall_retries.sql")
	if err != nil {
		return nil, fmt.Errorf("read uninstall retries migration: %w", err)
	}
	return []migration{{version: 1, sql: string(initial)}, {version: 2, sql: string(identityClaims)}, {version: 3, sql: string(recoveryCheckpoints)}, {version: 4, sql: string(volumeClaims)}, {version: 5, sql: string(terminalForget)}, {version: 6, sql: string(installationMaintenance)}, {version: 7, sql: string(maintenanceResults)}, {version: 8, sql: string(managedHostState)}, {version: 9, sql: string(uninstallRetries)}}, nil
}

func (store *Store) migrate(ctx context.Context) error {
	if _, err := store.db.ExecContext(ctx, `
        CREATE TABLE IF NOT EXISTS schema_migrations (
            version INTEGER PRIMARY KEY,
            applied_at TEXT NOT NULL
        ) STRICT
    `); err != nil {
		return fmt.Errorf("create migration ledger: %w", err)
	}
	available, err := migrations()
	if err != nil {
		return err
	}
	for _, next := range available {
		if err := store.applyMigration(ctx, next); err != nil {
			return err
		}
	}
	return nil
}

func (store *Store) applyMigration(ctx context.Context, next migration) error {
	var applied int
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations WHERE version = ?`, next.version).Scan(&applied); err != nil {
		return fmt.Errorf("inspect migration %d: %w", next.version, err)
	}
	if applied != 0 {
		return nil
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration %d: %w", next.version, err)
	}
	if _, err := tx.ExecContext(ctx, next.sql); err != nil {
		tx.Rollback()
		return fmt.Errorf("apply migration %d: %w", next.version, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, next.version, encodeTime(timeNow())); err != nil {
		tx.Rollback()
		return fmt.Errorf("record migration %d: %w", next.version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %d: %w", next.version, err)
	}
	return nil
}
