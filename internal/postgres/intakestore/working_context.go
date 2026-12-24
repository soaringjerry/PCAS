package intakestore

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
)

// Keep ranking details out of text used to build the prompt. A lexical hit
// and a vector match are different observations even if the same claim wins.
func admitHit(ctx context.Context, ref memory.Ref, drawer string, vector bool) bool {
	g := memory.GatewayFrom(ctx)
	if g == nil {
		return true
	}
	e := memory.ProbeFrom(ctx)
	e.Ref, e.Source, e.Drawer, e.Layer = ref, "retrieval", drawer, "L4a"
	if ref.Kind == memory.SourceKind {
		e.Layer = "L4b"
	}
	if vector {
		e.Source = "vector_seed"
	}
	return g.Admit(e)
}

func trimHit(ctx context.Context, ref memory.Ref, reason, note string) {
	e := memory.ProbeFrom(ctx)
	e.Ref, e.Actor, e.Reason, e.Note = ref, "budget_trim", reason, note
	e.Layer = "L4a"
	if ref.Kind == memory.SourceKind {
		e.Layer = "L4b"
	}
	memory.GatewayFrom(ctx).Evict(e)
}

// Read the actual matched entities from the same snapshot, never the first
// entity on screen. Time-only structured matches have no parent.
func structuredParents(ctx context.Context, tx pgx.Tx, scope memory.Scope, refs []memory.Ref, entities []memory.ID) error {
	g := memory.GatewayFrom(ctx)
	if g == nil || len(refs) == 0 || len(entities) == 0 {
		return nil
	}
	ids := make([]memory.ID, len(refs))
	for i, r := range refs {
		ids[i] = r.ID
	}
	rows, err := tx.Query(ctx, `WITH links AS (
 SELECT claim_id,version,subject_id AS parent,'subject' AS via FROM claim_revisions
 WHERE owner_id=$1 AND claim_id=ANY($2::uuid[]) AND subject_id=ANY($3::uuid[])
 UNION ALL SELECT claim_id,claim_version,entity_id,'mention' FROM claim_mentions
 WHERE owner_id=$1 AND claim_id=ANY($2::uuid[]) AND entity_id=ANY($3::uuid[]))
 SELECT DISTINCT l.claim_id::text,l.version,r.id::text,r.version,l.via,r.privacy_drawer
 FROM links l JOIN owner_memory_records r ON r.owner_id=$1 AND r.id=l.parent AND r.state='active'
 WHERE NOT owner_has_vault_records($1) OR NOT EXISTS(SELECT 1 FROM owner_vault_refs v
 WHERE v.owner_id=$1 AND v.id IN(l.claim_id,l.parent)) ORDER BY 1,2,3,5`, scope.OwnerID, ids, entities)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		child, parent := memory.Ref{Kind: memory.ClaimKind}, memory.Ref{Kind: memory.EntityKind}
		var via, drawer string
		if err := rows.Scan(&child.ID, &child.Version, &parent.ID, &parent.Version, &via, &drawer); err != nil {
			return err
		}
		if !slices.Contains(refs, child) {
			continue
		}
		e := memory.ProbeFrom(ctx)
		e.Ref, e.Source, e.Drawer, e.Layer = parent, "retrieval", drawer, "L4a"
		if !g.Admit(e) {
			continue
		}
		e.Ref, e.ParentRef, e.Source, e.Drawer, e.Note = child, parent, "graph_hop", "", via
		g.Admit(e)
	}
	return rows.Err()
}

func admitGraphHit(ctx context.Context, ref, parent memory.Ref, relations []memory.Relation) bool {
	g := memory.GatewayFrom(ctx)
	if g == nil {
		return true
	}
	e := memory.ProbeFrom(ctx)
	e.Ref, e.ParentRef, e.Source, e.Layer = ref, parent, "graph_hop", "L4a"
	for _, r := range relations {
		if r.From == parent && r.To == ref || r.To == parent && r.From == ref {
			e.Note = r.Type
			break
		}
	}
	return g.Admit(e)
}
