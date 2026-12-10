package memoryread

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
)

// ReadMemoryPolicyTx loads the owner's rule-based memory policy.
// configured is false when the table is absent (pre-071 fixtures) or the owner
// has not persisted a custom policy yet.
func ReadMemoryPolicyTx(ctx context.Context, tx pgx.Tx, ownerID memory.ID) (memorypolicy.Policy, bool, error) {
	def := memorypolicy.DefaultPolicy()
	if !ownerID.Valid() {
		return def, false, nil
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('owner_memory_policy') IS NOT NULL`).Scan(&exists); err != nil {
		return def, false, err
	}
	if !exists {
		return def, false, nil
	}
	var decayRaw, trustRaw, sensRaw []byte
	var updatedAt time.Time
	err := tx.QueryRow(ctx, `SELECT decay_json, trust_json, sensitivity_json, updated_at
 FROM owner_memory_policy WHERE owner_id=$1`, string(ownerID)).Scan(&decayRaw, &trustRaw, &sensRaw, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return def, false, nil
	}
	if err != nil {
		return def, false, err
	}
	out := memorypolicy.DefaultPolicy()
	if len(decayRaw) > 0 {
		_ = json.Unmarshal(decayRaw, &out.Decay)
	}
	if len(trustRaw) > 0 {
		_ = json.Unmarshal(trustRaw, &out.Trust)
	}
	if len(sensRaw) > 0 {
		_ = json.Unmarshal(sensRaw, &out.Sensitivity)
	}
	out = memorypolicy.Normalize(out)
	out.UpdatedAt = &updatedAt
	return out, true, nil
}
