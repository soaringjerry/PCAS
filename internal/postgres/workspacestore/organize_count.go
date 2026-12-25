package workspacestore

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
)

// countOrganizeTx computes Organize.Done and Organize.Total (also MemoryTotal)
// using set-based source currency and direct columns on modern schemas (>= 037),
// falling back to the legacy to_jsonb predicate on older migration fixtures.
func countOrganizeTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, ruleVersion int, done, total *int) error {
	var modern bool
	if err := tx.QueryRow(ctx, `SELECT (
  SELECT count(*) FROM pg_attribute
  WHERE (attrelid='claims'::regclass AND attname IN ('retired','organized') AND NOT attisdropped)
     OR (attrelid='claim_revisions'::regclass AND attname='category' AND NOT attisdropped)
 ) = 3`).Scan(&modern); err != nil {
		return err
	}
	if !modern {
		where, args := memoryread.MemoryWhere(scope, false, memoryread.MemoryReadOptions{})
		return tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE coalesce((to_jsonb(cl)->>'organized')::int,0) >= `+kernel.OrganizeRequiredSQL("coalesce(to_jsonb(c)->>'category','')", "$5")+`),count(*)`+memoryread.MemoryJoins+` JOIN claims cl ON(cl.owner_id,cl.id)=(r.owner_id,r.id)`+where,
			append(args, ruleVersion)...).Scan(done, total)
	}
	if _, err := tx.Exec(ctx, "SET LOCAL jit = off"); err != nil {
		return err
	}
	return tx.QueryRow(ctx, `WITH active_sources AS (
  SELECT s.id AS source_id,
    CASE WHEN rv.state='active' AND rv.recorded_at<=now() THEN s.version
         ELSE (SELECT max(v.version) FROM record_versions v WHERE v.owner_id=s.owner_id AND v.record_id=s.id AND v.state='active' AND v.recorded_at<=now())
    END AS source_version
  FROM owner_memory_records s
  LEFT JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (s.owner_id, s.id, s.version)
  WHERE s.owner_id = $1 AND s.kind = 'source' AND s.state = 'active'
 ),
 ai_keys AS (
  SELECT DISTINCT claim_id FROM claim_source_keys WHERE owner_id = $1
 ),
 valid_ai AS (
  SELECT DISTINCT e.target_id, e.target_version
  FROM evidence e
  JOIN active_sources cs ON (cs.source_id, cs.source_version) = (e.source_id, e.source_version)
  WHERE e.owner_id = $1 AND e.stance = 'supports'
 )
 SELECT count(*) FILTER (WHERE cl.organized >= `+kernel.OrganizeRequiredSQL("c.category", "$4")+`), count(*)
 FROM owner_memory_records r
 JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
 JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
 JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
 LEFT JOIN ai_keys k ON k.claim_id = r.id
 LEFT JOIN valid_ai va ON (va.target_id, va.target_version) = (r.id, r.version)
 WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active'
   AND cl.retired NOT IN ('superseded', 'duplicate', 'noise', 'folded')
   AND ($2 OR EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id = r.owner_id AND g.record_id = r.id AND g.principal_id = $3))
   AND (rv.actor <> 'ai' OR k.claim_id IS NULL OR va.target_id IS NOT NULL)`,
		string(scope.OwnerID), scope.IsOwner, scope.PrincipalID, ruleVersion).Scan(done, total)
}
