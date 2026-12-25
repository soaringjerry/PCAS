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
	weaveMinInterval       = 30 * time.Minute
	weaveDailyCap          = 12
	graphBlockedCooldown   = 6 * time.Hour
	detectiveMinInterval   = 12 * time.Hour
)

// EnqueueGraphWeaveTx schedules one incremental graph-weaving job when a
// stale or unwoven entity has a neighbor and no weave job ran recently.
func EnqueueGraphWeaveTx(ctx context.Context, tx pgx.Tx, owner memory.ID, anchor memory.Ref, now time.Time) (int, error) {
	if !owner.Valid() || !anchor.ID.Valid() {
		return 0, nil
	}
	var installed bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('graph_weaver_state') IS NOT NULL").Scan(&installed); err != nil || !installed {
		return 0, err
	}
	var pending bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(
  SELECT 1 FROM memory_jobs
  WHERE owner_id = $1 AND stage LIKE 'memory.graph_weave:%' AND state IN ('queued','leased')
)`, string(owner)).Scan(&pending); err != nil || pending {
		return 0, err
	}
	var recentOrCapped bool
	if err := tx.QueryRow(ctx, `SELECT
  coalesce(bool_or((state = 'done' AND updated_at > $2) OR (state IN ('blocked','failed') AND updated_at > $3)), false)
  OR count(*) FILTER (WHERE created_at > $4) >= $5
FROM memory_jobs
WHERE owner_id = $1 AND stage LIKE 'memory.graph_weave:%'
  AND (updated_at > $3 OR created_at > $4)`, string(owner), now.Add(-weaveMinInterval), now.Add(-graphBlockedCooldown), now.Add(-24*time.Hour), weaveDailyCap).Scan(&recentOrCapped); err != nil || recentOrCapped {
		return 0, err
	}

	var claimCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM owner_memory_records r
JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND cl.retired = ''`, string(owner)).Scan(&claimCount); err != nil || claimCount < 6 {
		return 0, err
	}

	// Count each entity once per claim, even when it has several mention roles.
	// Materialize active claims once so Postgres does not issue per-mention
	// nested-loop probes into record_versions and memory_records.
	var weavable bool
	if err := tx.QueryRow(ctx, `
WITH active_ents AS MATERIALIZED (
  SELECT er.id
  FROM owner_memory_records er
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
  LEFT JOIN entity_merges m ON m.owner_id = er.owner_id AND m.merged_id = er.id AND m.undone_at IS NULL
  WHERE er.owner_id = $1 AND er.kind = 'entity' AND er.state = 'active'
    AND ev.entity_type IN ('project','area','organization','person','place','topic')
    AND coalesce(ev.disambiguation->>'hidden_in_graph', 'false') <> 'true'
    AND m.merged_id IS NULL
),
active_claims AS MATERIALIZED (
  SELECT cr.id, cr.version, cr.updated_at
  FROM owner_memory_records cr
  JOIN claims cl ON (cl.owner_id, cl.id) = (cr.owner_id, cr.id)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (cr.owner_id, cr.id, cr.version)
  WHERE cr.owner_id = $1 AND cr.kind = 'claim' AND cr.state = 'active' AND rv.state = 'active' AND cl.retired = ''
),
ent_claims AS (
  SELECT cm.entity_id, ac.updated_at, count(*) OVER (PARTITION BY ac.id) AS ent_cnt
  FROM (
    SELECT DISTINCT claim_id, claim_version, entity_id
    FROM claim_mentions WHERE owner_id = $1
  ) cm
  JOIN active_ents ae ON ae.id = cm.entity_id
  JOIN active_claims ac ON (ac.id, ac.version) = (cm.claim_id, cm.claim_version)
),
co_ents AS (
  SELECT entity_id, max(updated_at) AS latest_claim_at
  FROM ent_claims
  WHERE ent_cnt BETWEEN 2 AND 20
  GROUP BY entity_id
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
    AND (state IN ('queued','leased')
      OR (state = 'done' AND updated_at > $2)
      OR (state IN ('blocked','failed') AND updated_at > $3))
) OR EXISTS(
  SELECT 1 FROM (
    SELECT max(updated_at) AS last_done FROM memory_jobs
    WHERE owner_id = $1 AND stage LIKE 'memory.graph_detective:%' AND state = 'done'
  ) d
  WHERE d.last_done IS NOT NULL
    AND NOT EXISTS(SELECT 1 FROM owner_memory_records r WHERE r.owner_id = $1 AND r.kind IN ('source','claim','entity') AND r.updated_at > d.last_done)
    AND NOT EXISTS(SELECT 1 FROM work_items w WHERE w.owner_id = $1 AND w.updated_at > d.last_done)
)`, string(owner), now.Add(-detectiveMinInterval), now.Add(-graphBlockedCooldown)).Scan(&pendingOrRecent); err != nil || pendingOrRecent {
		return 0, err
	}

	var claimCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM owner_memory_records r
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
