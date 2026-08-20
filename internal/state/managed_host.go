package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
)

type ManagedHostReceipt struct {
	ReceiptID     string
	Generation    int64
	ContentDigest string
}

type ManagedHostState struct {
	Generation int64
	Hosts      *ManagedHostReceipt
	Loopback   *ManagedHostReceipt
}

func ManagedHostReceiptFromResponse(response hosthelper.ReconcileResponse) *ManagedHostReceipt {
	if response.ReceiptID == "" {
		return nil
	}
	return &ManagedHostReceipt{ReceiptID: response.ReceiptID, Generation: response.Generation, ContentDigest: response.ContentDigest}
}

func (store *Store) ManagedHostState(ctx context.Context, installationID domain.ID) (ManagedHostState, error) {
	var current ManagedHostState
	var hostsReceiptID, hostsContentDigest, loopbackReceiptID, loopbackContentDigest sql.NullString
	var hostsGeneration, loopbackGeneration sql.NullInt64
	err := store.queryRow(ctx, `
		SELECT generation, hosts_receipt_id, hosts_generation, hosts_content_digest,
		       loopback_receipt_id, loopback_generation, loopback_content_digest
		FROM managed_host_state WHERE installation_id = ?`, installationID).Scan(
		&current.Generation, &hostsReceiptID, &hostsGeneration, &hostsContentDigest,
		&loopbackReceiptID, &loopbackGeneration, &loopbackContentDigest,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return ManagedHostState{}, nil
	}
	if err != nil {
		return ManagedHostState{}, fmt.Errorf("load managed host state: %w", err)
	}
	if hostsReceiptID.Valid {
		current.Hosts = &ManagedHostReceipt{ReceiptID: hostsReceiptID.String, Generation: hostsGeneration.Int64, ContentDigest: hostsContentDigest.String}
	}
	if loopbackReceiptID.Valid {
		current.Loopback = &ManagedHostReceipt{ReceiptID: loopbackReceiptID.String, Generation: loopbackGeneration.Int64, ContentDigest: loopbackContentDigest.String}
	}
	return current, nil
}

func (store *Store) SaveManagedHostState(ctx context.Context, installationID domain.ID, desired ManagedHostState) error {
	if installationID == "" || desired.Generation < 0 {
		return errors.New("managed host installation and non-negative generation are required")
	}
	if err := validateManagedHostReceipt(desired.Generation, desired.Hosts); err != nil {
		return fmt.Errorf("invalid hosts receipt: %w", err)
	}
	if err := validateManagedHostReceipt(desired.Generation, desired.Loopback); err != nil {
		return fmt.Errorf("invalid loopback receipt: %w", err)
	}
	hostsReceiptID, hostsGeneration, hostsContentDigest := managedHostReceiptColumns(desired.Hosts)
	loopbackReceiptID, loopbackGeneration, loopbackContentDigest := managedHostReceiptColumns(desired.Loopback)
	rows, err := store.execRowsAffected(ctx, `
		INSERT INTO managed_host_state (
			installation_id, generation, hosts_receipt_id, hosts_generation, hosts_content_digest,
			loopback_receipt_id, loopback_generation, loopback_content_digest, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(installation_id) DO UPDATE SET
			generation = excluded.generation,
			hosts_receipt_id = excluded.hosts_receipt_id,
			hosts_generation = excluded.hosts_generation,
			hosts_content_digest = excluded.hosts_content_digest,
			loopback_receipt_id = excluded.loopback_receipt_id,
			loopback_generation = excluded.loopback_generation,
			loopback_content_digest = excluded.loopback_content_digest,
			updated_at = excluded.updated_at
		WHERE managed_host_state.generation <= excluded.generation`,
		installationID, desired.Generation, hostsReceiptID, hostsGeneration, hostsContentDigest,
		loopbackReceiptID, loopbackGeneration, loopbackContentDigest, encodeTime(timeNow()),
	)
	if err != nil {
		return fmt.Errorf("save managed host state: %w", err)
	}
	if rows == 0 {
		return errors.New("managed host generation cannot regress")
	}
	return nil
}

func validateManagedHostReceipt(generation int64, receipt *ManagedHostReceipt) error {
	if receipt == nil {
		return nil
	}
	if strings.TrimSpace(receipt.ReceiptID) == "" || strings.TrimSpace(receipt.ContentDigest) == "" || receipt.Generation < 0 || receipt.Generation > generation {
		return errors.New("receipt identity, digest, and generation are invalid")
	}
	return nil
}

func managedHostReceiptColumns(receipt *ManagedHostReceipt) (any, any, any) {
	if receipt == nil {
		return nil, nil, nil
	}
	return receipt.ReceiptID, receipt.Generation, receipt.ContentDigest
}
