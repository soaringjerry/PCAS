package memoryread

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
)

// An unknown or auto-selected destination has no local guarantee; the built-in
// offline "manual" copy/paste agent never calls any remote API.
func CanReadVault(agent string, db ...*kernel.DB) bool {
	if agent == "manual" {
		return true
	}
	if len(db) != 1 || db[0] == nil {
		return false
	}
	info, ok := db[0].Model(agent)
	return ok && info.LocalOrLAN
}

// OutsideVaultSQL accepts trusted column expressions for an owner and record.
func OutsideVaultSQL(owner, id string) string {
	return "NOT EXISTS (SELECT 1 FROM owner_vault_refs vault WHERE vault.owner_id=" + owner + " AND vault.id=" + id + ")"
}

// VaultIDsTx resolves evidence in the same snapshot as the subsequent read.
func VaultIDsTx(ctx context.Context, tx pgx.Tx, db *kernel.DB, owner memory.ID, agent string, ids []string) (map[memory.ID]bool, error) {
	if CanReadVault(agent, db) || (ids != nil && len(ids) == 0) {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT id::text FROM owner_vault_refs WHERE owner_id=$1 AND ($2::uuid[] IS NULL OR id=ANY($2))`, string(owner), ids)
	if err != nil {
		return nil, err
	}
	blocked := map[memory.ID]bool{}
	for rows.Next() {
		var id memory.ID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		blocked[id] = true
	}
	return blocked, rows.Err()
}

// VaultRefsTx batches references from multiple turns or artifacts. An empty
// set must not turn into an unbounded owner scan.
func VaultRefsTx(ctx context.Context, tx pgx.Tx, db *kernel.DB, owner memory.ID, agent string, sets ...[]memory.Ref) (map[memory.ID]bool, error) {
	ids := []string{}
	for _, refs := range sets {
		for _, ref := range refs {
			if ref.ID.Valid() {
				ids = append(ids, string(ref.ID))
			}
		}
	}
	return VaultIDsTx(ctx, tx, db, owner, agent, ids)
}

func FilterVaultRefs(ctx context.Context, refs []memory.Ref, blocked map[memory.ID]bool) []memory.Ref {
	if len(blocked) == 0 {
		return refs
	}
	filtered := make([]memory.Ref, 0, len(refs))
	for _, ref := range refs {
		if !blocked[memory.ID(strings.ToLower(string(ref.ID)))] {
			filtered = append(filtered, ref)
		}
	}
	modelcall.CountFiltered(ctx, len(refs)-len(filtered))
	return filtered
}
