package state

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

type VolumeDeclaration struct {
	ComposeKey string
	Class      domain.VolumeClass
}

type VolumeDownPlan struct {
	DeleteEligible []domain.VolumeClaim
	Preserved      []domain.VolumeClaim
}

func (store *Store) PrecommitVolumeClaims(ctx context.Context, environmentID domain.ID, declarations []VolumeDeclaration, createdAt time.Time) ([]domain.VolumeClaim, error) {
	if ctx == nil || environmentID == "" || createdAt.IsZero() {
		return nil, errors.New("volume claim context, environment, and timestamp are required")
	}
	if err := store.ensureResourceCreationAllowed(ctx); err != nil {
		return nil, err
	}
	ordered := append([]VolumeDeclaration(nil), declarations...)
	sort.Slice(ordered, func(left, right int) bool { return ordered[left].ComposeKey < ordered[right].ComposeKey })
	seen := make(map[string]struct{}, len(ordered))
	for _, declaration := range ordered {
		if strings.TrimSpace(declaration.ComposeKey) == "" || !validDeclarationClass(declaration.Class) {
			return nil, errors.New("volume declaration compose key or class is invalid")
		}
		if _, exists := seen[declaration.ComposeKey]; exists {
			return nil, fmt.Errorf("duplicate volume declaration %q", declaration.ComposeKey)
		}
		seen[declaration.ComposeKey] = struct{}{}
	}
	claims := make([]domain.VolumeClaim, 0, len(ordered))
	err := store.Transaction(ctx, func(tx *Store) error {
		for _, declaration := range ordered {
			claim, err := tx.volumeClaimByComposeKey(ctx, environmentID, declaration.ComposeKey)
			if err == nil {
				if claim.Class == domain.VolumeClassEnvironmentOwned && declaration.Class != domain.VolumeClassEnvironmentOwned {
					if createdAt.Before(claim.LastObservedAt) {
						return errors.New("volume declaration precedes retained state")
					}
					claim.Class = declaration.Class
					claim.OwnershipToken = ""
					claim.LastObservedAt = createdAt.UTC()
					if err := tx.updateVolumeClaim(ctx, claim); err != nil {
						return err
					}
				}
				claims = append(claims, claim)
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			id, err := randomVolumeValue("volume-", 16)
			if err != nil {
				return err
			}
			claim = domain.VolumeClaim{ID: domain.ID(id), EnvironmentID: environmentID, ComposeKey: declaration.ComposeKey, Class: declaration.Class, CreatedAt: createdAt.UTC(), LastObservedAt: createdAt.UTC()}
			if declaration.Class == domain.VolumeClassEnvironmentOwned {
				claim.OwnershipToken, err = randomVolumeValue("", 32)
				if err != nil {
					return err
				}
			}
			if err := tx.CreateVolumeClaim(ctx, claim); err != nil {
				return err
			}
			claims = append(claims, claim)
		}
		return nil
	})
	return claims, err
}

func (store *Store) ObserveVolumeClaim(ctx context.Context, claimID domain.ID, dockerVolumeID string, ownershipVerified bool, observedAt time.Time) (domain.VolumeClaim, error) {
	if ctx == nil || claimID == "" || observedAt.IsZero() {
		return domain.VolumeClaim{}, errors.New("volume observation context, claim, and timestamp are required")
	}
	var observed domain.VolumeClaim
	err := store.Transaction(ctx, func(tx *Store) error {
		claim, err := tx.VolumeClaim(ctx, claimID)
		if err != nil {
			return err
		}
		if observedAt.Before(claim.LastObservedAt) {
			return errors.New("volume observation precedes retained state")
		}
		claim.DockerVolumeID = dockerVolumeID
		claim.LastObservedAt = observedAt.UTC()
		if claim.Class == domain.VolumeClassEnvironmentOwned && !ownershipVerified {
			claim.Class = domain.VolumeClassAmbiguous
			claim.OwnershipToken = ""
		}
		if err := tx.updateVolumeClaim(ctx, claim); err != nil {
			return err
		}
		observed = claim
		return nil
	})
	return observed, err
}

func (store *Store) VolumeClaims(ctx context.Context, environmentID domain.ID) ([]domain.VolumeClaim, error) {
	if ctx == nil || environmentID == "" {
		return nil, errors.New("volume claim context and environment are required")
	}
	query := `SELECT id FROM volume_claims WHERE environment_id = ? ORDER BY compose_key, id`
	var rows *sql.Rows
	var err error
	if store.tx != nil {
		rows, err = store.tx.QueryContext(ctx, query, environmentID)
	} else {
		rows, err = store.db.QueryContext(ctx, query, environmentID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]domain.ID, 0)
	for rows.Next() {
		var id domain.ID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	claims := make([]domain.VolumeClaim, 0, len(ids))
	for _, id := range ids {
		claim, err := store.VolumeClaim(ctx, id)
		if err != nil {
			return nil, err
		}
		claims = append(claims, claim)
	}
	return claims, nil
}

func (store *Store) PlanVolumeDown(ctx context.Context, environmentID domain.ID, deleteVolumes bool) (VolumeDownPlan, error) {
	claims, err := store.VolumeClaims(ctx, environmentID)
	if err != nil {
		return VolumeDownPlan{}, err
	}
	plan := VolumeDownPlan{DeleteEligible: make([]domain.VolumeClaim, 0), Preserved: make([]domain.VolumeClaim, 0)}
	for _, claim := range claims {
		if deleteVolumes && claim.Class == domain.VolumeClassEnvironmentOwned && claim.OwnershipToken != "" && claim.DockerVolumeID != "" {
			plan.DeleteEligible = append(plan.DeleteEligible, claim)
			continue
		}
		plan.Preserved = append(plan.Preserved, claim)
	}
	return plan, nil
}

func (store *Store) volumeClaimByComposeKey(ctx context.Context, environmentID domain.ID, composeKey string) (domain.VolumeClaim, error) {
	var id domain.ID
	if err := store.queryRow(ctx, `SELECT id FROM volume_claims WHERE environment_id = ? AND compose_key = ?`, environmentID, composeKey).Scan(&id); err != nil {
		return domain.VolumeClaim{}, err
	}
	return store.VolumeClaim(ctx, id)
}

func (store *Store) updateVolumeClaim(ctx context.Context, claim domain.VolumeClaim) error {
	if err := claim.Validate(); err != nil {
		return err
	}
	return store.exec(ctx, `UPDATE volume_claims SET docker_volume_id = ?, class = ?, ownership_token = ?, last_observed_at = ? WHERE id = ?`, nullableString(claim.DockerVolumeID), claim.Class, nullableString(claim.OwnershipToken), encodeTime(claim.LastObservedAt), claim.ID)
}

func validDeclarationClass(class domain.VolumeClass) bool {
	switch class {
	case domain.VolumeClassEnvironmentOwned, domain.VolumeClassAmbiguous, domain.VolumeClassExternal, domain.VolumeClassBindMount:
		return true
	default:
		return false
	}
}

func randomVolumeValue(prefix string, size int) (string, error) {
	value := make([]byte, size)
	if _, err := rand.Read(value); err != nil {
		return "", fmt.Errorf("generate volume ownership value: %w", err)
	}
	return prefix + hex.EncodeToString(value), nil
}
