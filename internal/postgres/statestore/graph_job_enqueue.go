package statestore

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

var (
	_ graphintel.WeaveStore     = (*State)(nil)
	_ graphintel.DetectiveStore = (*State)(nil)
)

const (
	graphWeavePriority     = kernel.HandoverPriority + 2
	graphDetectivePriority = kernel.HandoverPriority + 3
	weaveMinInterval       = 3 * time.Minute
	detectiveMinInterval   = 12 * time.Hour
)

// EnqueueGraphWeaveTx schedules one incremental AI graph-weaving job when at
// least two unwoven entities with active claims exist and no weave job ran
// recently.
func EnqueueGraphWeaveTx(ctx context.Context, tx pgx.Tx, owner memory.ID, anchor memory.Ref, now time.Time) (int, error) {
	if !owner.Valid() || !anchor.ID.Valid() {
		return 0, nil
	}
	var installed bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('graph_weaver_state') IS NOT NULL").Scan(&installed); err != nil || !installed {
		return 0, err
	}
	var pendingOrRecent bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(
  SELECT 1 FROM memory_jobs
  WHERE owner_id = $1 AND stage LIKE 'memory.graph_weave:%'
    AND (state IN ('queued','leased') OR (state = 'done' AND updated_at > $2))
)`, string(owner), now.Add(-weaveMinInterval)).Scan(&pendingOrRecent); err != nil || pendingOrRecent {
		return 0, err
	}

	var claimCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM memory_records r
JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND cl.retired = ''`, string(owner)).Scan(&claimCount); err != nil || claimCount < 6 {
		return 0, err
	}

	// Match seed-selection criteria strictly: require at least one active graph entity that
	// (a) shares an active claim (with 2..20 graph entities) with at least one other active graph entity, and
	// (b) has never been woven at this rule_version OR has newer claim activity since its last weave.
	var weavable bool
	if err := tx.QueryRow(ctx, `
WITH active_ents AS (
  SELECT er.id
  FROM memory_records er
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
  WHERE er.owner_id = $1 AND er.kind = 'entity' AND er.state = 'active'
    AND ev.entity_type IN ('project','area','organization','person','place','topic')
    AND coalesce(ev.disambiguation->>'hidden_in_graph', 'false') <> 'true'
    AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = er.owner_id AND m.merged_id = er.id AND m.undone_at IS NULL)
),
ent_claims AS (
  SELECT DISTINCT cm.entity_id, cr.id AS claim_id, cr.updated_at
  FROM claim_mentions cm
  JOIN active_ents ae ON ae.id = cm.entity_id
  JOIN memory_records cr ON (cr.owner_id, cr.id, cr.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (cr.owner_id, cr.id, cr.version)
  JOIN claims cl ON (cl.owner_id, cl.id) = (cr.owner_id, cr.id)
  WHERE cm.owner_id = $1 AND cr.state = 'active' AND rv.state = 'active' AND cl.retired = ''
),
eligible_claims AS (
  SELECT claim_id
  FROM ent_claims
  GROUP BY claim_id
  HAVING count(*) BETWEEN 2 AND 20
),
co_ents AS (
  SELECT ec.entity_id, max(ec.updated_at) AS latest_claim_at
  FROM ent_claims ec
  JOIN eligible_claims el ON el.claim_id = ec.claim_id
  GROUP BY ec.entity_id
)
SELECT EXISTS(
  SELECT 1
  FROM co_ents ce
  LEFT JOIN graph_weaver_state ws ON (ws.owner_id, ws.entity_id) = ($1, ce.entity_id)
  WHERE ws.entity_id IS NULL
     OR ws.rule_version < $2
     OR ce.latest_claim_at > ws.woven_at
)`, string(owner), graphintel.WeaveRuleVersion).Scan(&weavable); err != nil || !weavable {
		return 0, err
	}

	id := memory.NewID()
	_, err := tx.Exec(ctx, `INSERT INTO memory_jobs(id,owner_id,record_id,record_version,stage,priority,available_at)
VALUES($1,$2,$3,$4,$5,$6,$7)`,
		string(id), string(owner), string(anchor.ID), anchor.Version,
		fmt.Sprintf("%s:%d:%s", graphintel.WeaveStage, graphintel.WeaveRuleVersion, id),
		graphWeavePriority, now)
	if err != nil {
		return 0, err
	}
	return 1, nil
}

// EnqueueGraphDetectiveTx schedules one periodic criminological/behavioral detective pass
// (at most once every 12 hours when the owner has enough structured memories).
func EnqueueGraphDetectiveTx(ctx context.Context, tx pgx.Tx, owner memory.ID, anchor memory.Ref, now time.Time) (int, error) {
	if !owner.Valid() || !anchor.ID.Valid() {
		return 0, nil
	}
	var installed bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('graph_weaver_state') IS NOT NULL").Scan(&installed); err != nil || !installed {
		return 0, err
	}
	var pendingOrRecent bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(
  SELECT 1 FROM memory_jobs
  WHERE owner_id = $1 AND stage LIKE 'memory.graph_detective:%'
    AND (state IN ('queued','leased') OR (state = 'done' AND updated_at > $2))
)`, string(owner), now.Add(-detectiveMinInterval)).Scan(&pendingOrRecent); err != nil || pendingOrRecent {
		return 0, err
	}

	var claimCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM memory_records r
JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND cl.retired = ''`, string(owner)).Scan(&claimCount); err != nil || claimCount < 10 {
		return 0, err
	}

	id := memory.NewID()
	_, err := tx.Exec(ctx, `INSERT INTO memory_jobs(id,owner_id,record_id,record_version,stage,priority,available_at)
VALUES($1,$2,$3,$4,$5,$6,$7)`,
		string(id), string(owner), string(anchor.ID), anchor.Version,
		fmt.Sprintf("%s:%s", graphintel.DetectiveStage, id),
		graphDetectivePriority, now)
	if err != nil {
		return 0, err
	}
	return 1, nil
}
