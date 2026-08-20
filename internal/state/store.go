package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"sync"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/logging"
)

type Store struct {
	db      *sql.DB
	tx      *sql.Tx
	lock    *os.File
	closeMu sync.Mutex
	closed  bool
}

func (store *Store) Close() error {
	store.closeMu.Lock()
	defer store.closeMu.Unlock()
	if store.closed {
		return nil
	}
	if store.tx != nil {
		return errors.New("cannot close a transactional store")
	}
	store.closed = true
	return errors.Join(store.db.Close(), releaseDatabaseLock(store.lock))
}

func (store *Store) Transaction(ctx context.Context, run func(*Store) error) error {
	if store.tx != nil {
		return errors.New("nested transactions are not supported")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin state transaction: %w", err)
	}
	transactional := &Store{db: store.db, tx: tx}
	if err := run(transactional); err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return errors.Join(err, fmt.Errorf("rollback state transaction: %w", rollbackErr))
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit state transaction: %w", err)
	}
	return nil
}

func (store *Store) exec(ctx context.Context, query string, args ...any) error {
	var err error
	if store.tx != nil {
		_, err = store.tx.ExecContext(ctx, query, args...)
	} else {
		_, err = store.db.ExecContext(ctx, query, args...)
	}
	return err
}

func (store *Store) execRowsAffected(ctx context.Context, query string, args ...any) (int64, error) {
	var result sql.Result
	var err error
	if store.tx != nil {
		result, err = store.tx.ExecContext(ctx, query, args...)
	} else {
		result, err = store.db.ExecContext(ctx, query, args...)
	}
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (store *Store) queryRow(ctx context.Context, query string, args ...any) *sql.Row {
	if store.tx != nil {
		return store.tx.QueryRowContext(ctx, query, args...)
	}
	return store.db.QueryRowContext(ctx, query, args...)
}

func (store *Store) CreateInstallation(ctx context.Context, installation domain.Installation) error {
	if err := installation.Validate(); err != nil {
		return err
	}
	return store.exec(ctx, `INSERT INTO installations (id, owner_uid, schema_version, domain, loopback_cidr, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		installation.ID, installation.OwnerUID, installation.SchemaVersion, installation.Domain, installation.LoopbackCIDR.String(), encodeTime(installation.CreatedAt), encodeTime(installation.UpdatedAt))
}

func (store *Store) Installation(ctx context.Context, id domain.ID) (domain.Installation, error) {
	var installation domain.Installation
	var cidr, createdAt, updatedAt string
	err := store.queryRow(ctx, `SELECT id, owner_uid, schema_version, domain, loopback_cidr, created_at, updated_at FROM installations WHERE id = ?`, id).Scan(
		&installation.ID, &installation.OwnerUID, &installation.SchemaVersion, &installation.Domain, &cidr, &createdAt, &updatedAt)
	if err != nil {
		return installation, err
	}
	installation.LoopbackCIDR, err = netip.ParsePrefix(cidr)
	if err != nil {
		return installation, err
	}
	if installation.CreatedAt, err = decodeTime(createdAt); err != nil {
		return installation, err
	}
	installation.UpdatedAt, err = decodeTime(updatedAt)
	return installation, err
}

func (store *Store) EnsureInstallation(ctx context.Context, installation domain.Installation) error {
	if err := installation.Validate(); err != nil {
		return err
	}
	return store.Transaction(ctx, func(tx *Store) error {
		var existingID domain.ID
		err := tx.queryRow(ctx, `SELECT id FROM installations LIMIT 1`).Scan(&existingID)
		if errors.Is(err, sql.ErrNoRows) {
			return tx.CreateInstallation(ctx, installation)
		}
		if err != nil {
			return err
		}
		if existingID != installation.ID {
			return errors.New("state database belongs to another installation")
		}
		existing, err := tx.Installation(ctx, existingID)
		if err != nil {
			return err
		}
		if existing.OwnerUID != installation.OwnerUID || existing.Domain != installation.Domain || existing.LoopbackCIDR != installation.LoopbackCIDR {
			return errors.New("retained installation settings do not match the daemon")
		}
		return nil
	})
}

func encodeTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}

func decodeTime(value string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, value)
}

func timeNow() time.Time {
	return time.Now().UTC()
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func credentialSafeStateText(value string) string {
	return logging.Redact(value)
}

func nullableID(value domain.ID) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return encodeTime(*value)
}

func parseNullableTime(value sql.NullString) (*time.Time, error) {
	if !value.Valid {
		return nil, nil
	}
	parsed, err := decodeTime(value.String)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func encodeJSON(value any) (string, error) {
	encoded, err := json.Marshal(value)
	return string(encoded), err
}
