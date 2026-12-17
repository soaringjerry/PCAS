package activitystore

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
)

const tidyDecisionsSQL = `WITH counts AS (
 SELECT
   count(*) AS total,
   count(*) FILTER (WHERE d.decision = 'drop') AS drop_count,
   count(*) FILTER (WHERE d.decision = 'keep') AS keep_count,
   count(*) FILTER (WHERE d.decision = 'task') AS task_count,
   count(*) FILTER (WHERE d.decision = 'idea') AS idea_count,
   count(*) FILTER (WHERE a.undone_at IS NOT NULL) AS undone_count
 FROM date_tidy_checks d
 LEFT JOIN action_log a ON (a.owner_id, a.id) = (d.owner_id, d.action_id)
 WHERE d.owner_id = $1
), filtered AS (
 SELECT
   d.claim_id::text || ':' || d.claim_version || ':' || d.class AS id,
   d.created_at AS at,
   d.claim_id::text AS claim_id,
   d.claim_version,
   d.class,
   d.decision,
   d.entry_title,
   d.title,
   d.reason,
   d.item_id::text AS item_id,
   d.action_id::text AS action_id,
   (a.undone_at IS NOT NULL) AS undone,
   (a.id IS NOT NULL AND a.undone_at IS NULL AND (a.expired_at IS NULL OR a.expired_at > now())) AS undoable,
   coalesce(left(c.value #>> '{}', 180), '') AS claim_text
 FROM date_tidy_checks d
 LEFT JOIN action_log a ON (a.owner_id, a.id) = (d.owner_id, d.action_id)
 LEFT JOIN owner_claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (d.owner_id, d.claim_id, d.claim_version)
 WHERE d.owner_id = $1
   AND ($2 = '' OR d.decision = $2)
 ORDER BY d.created_at DESC, d.claim_id DESC, d.claim_version DESC, d.class DESC
), page AS (
 SELECT * FROM filtered LIMIT $3 OFFSET $4
)
SELECT jsonb_build_object(
 'counts', (SELECT jsonb_build_object(
   'total', total,
   'drop', drop_count,
   'keep', keep_count,
   'task', task_count,
   'idea', idea_count,
   'undone', undone_count
 ) FROM counts),
 'total', (SELECT count(*) FROM filtered),
 'items', coalesce((SELECT jsonb_agg(jsonb_build_object(
   'id', id,
   'at', at,
   'claimId', claim_id,
   'claimVersion', claim_version,
   'class', class,
   'decision', decision,
   'entryTitle', entry_title,
   'title', title,
   'reason', reason,
   'itemId', item_id,
   'actionId', action_id,
   'undone', undone,
   'undoable', undoable,
   'claimText', claim_text
 )) FROM page), '[]'::jsonb)
)`

// TidyDecisions returns paginated background date-review decisions across days
// for the owner, with whole-history counts and live undo eligibility.
func (s *Activity) TidyDecisions(ctx context.Context, scope memory.Scope, decision string, limit, offset int) (json.RawMessage, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return nil, err
	}
	switch decision {
	case "", "drop", "keep", "task", "idea":
	default:
		return nil, memory.ErrInvalid
	}
	if limit <= 0 {
		limit = 40
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		return nil, memory.ErrInvalid
	}
	var out json.RawMessage
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var body []byte
		if err := tx.QueryRow(ctx, tidyDecisionsSQL, string(scope.OwnerID), decision, limit, offset).Scan(&body); err != nil {
			return err
		}
		var result map[string]json.RawMessage
		if err := json.Unmarshal(body, &result); err != nil {
			return err
		}
		var total int
		var items []json.RawMessage
		if err := json.Unmarshal(result["total"], &total); err != nil {
			return err
		}
		if err := json.Unmarshal(result["items"], &items); err != nil {
			return err
		}
		result["hasMore"] = kernel.JSON(offset+len(items) < total)
		out = kernel.JSON(result)
		return nil
	})
	return out, err
}
