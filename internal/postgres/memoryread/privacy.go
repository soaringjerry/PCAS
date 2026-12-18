package memoryread

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
)

// VaultIDsTx resolves evidence in the same snapshot as the subsequent read.
// An unknown or auto-selected destination has no local guarantee; the built-in
// offline "manual" copy/paste agent never calls any remote API.
func VaultIDsTx(ctx context.Context, tx pgx.Tx, db *kernel.DB, owner memory.ID, agent string, ids []string) (map[memory.ID]bool, error) {
	if agent == "manual" {
		return nil, nil
	}
	if info, ok := db.Model(agent); ok && info.LocalOrLAN {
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

func FilterVaultRefs(ctx context.Context, refs []memory.Ref, blocked map[memory.ID]bool) []memory.Ref {
	filtered := refs[:0]
	for _, ref := range refs {
		if !blocked[ref.ID] {
			filtered = append(filtered, ref)
		}
	}
	modelcall.CountFiltered(ctx, len(refs)-len(filtered))
	return filtered
}
