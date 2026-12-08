package workspacestore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/projecthandover"
)

func StudioInstalledTx(ctx context.Context, tx pgx.Tx) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=current_schema() AND c.relname='project_handovers')`).Scan(&ok)
	return ok, err
}

func ProjectHandoverTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, id string) (workspace.ProjectHandover, error) {
	out := projecthandover.Empty(id)
	var raw json.RawMessage
	var written *time.Time
	err := tx.QueryRow(ctx, `SELECT h.body,h.written_at,h.input_events<>(SELECT count(*) FROM project_input_events e WHERE e.owner_id=h.owner_id AND e.project_id=h.project_id)
 FROM project_handovers h WHERE h.owner_id=$1 AND h.project_id=$2`, string(scope.OwnerID), id).Scan(&raw, &written, &out.Stale)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM project_input_events WHERE owner_id=$1 AND project_id=$2)`, string(scope.OwnerID), id).Scan(&out.Stale)
		return out, err
	}
	if err != nil {
		return out, err
	}
	stale := out.Stale
	if err = json.Unmarshal(raw, &out); err != nil {
		return out, err
	}
	out.ProjectID = id
	out.Stale = stale
	if written != nil {
		at := written.UTC().Format(time.RFC3339Nano)
		out.WrittenAt = &at
	}
	return out, nil
}

// ProjectHandoversBatchTx loads handovers and staleness for all requested project IDs
// in a single batched query, eliminating N+1 per-project queries in SnapshotTx.
func ProjectHandoversBatchTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, ids []string) (map[string]workspace.ProjectHandover, error) {
	out := make(map[string]workspace.ProjectHandover, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	for _, id := range ids {
		out[id] = projecthandover.Empty(id)
	}
	rows, err := tx.Query(ctx, `
WITH event_counts AS (
  SELECT project_id, count(*) AS cnt
  FROM project_input_events
  WHERE owner_id = $1 AND project_id = ANY($2::uuid[])
  GROUP BY project_id
)
SELECT p.id::text, h.body, h.written_at, h.input_events, coalesce(ec.cnt, 0)
FROM unnest($2::uuid[]) AS p(id)
LEFT JOIN project_handovers h ON h.owner_id = $1 AND h.project_id = p.id
LEFT JOIN event_counts ec ON ec.project_id = p.id`, string(scope.OwnerID), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var raw json.RawMessage
		var written *time.Time
		var hEvents *int64
		var curEvents int64
		if err := rows.Scan(&id, &raw, &written, &hEvents, &curEvents); err != nil {
			return nil, err
		}
		h := projecthandover.Empty(id)
		if len(raw) == 0 || hEvents == nil {
			h.Stale = curEvents > 0
			out[id] = h
			continue
		}
		if err := json.Unmarshal(raw, &h); err != nil {
			return nil, err
		}
		h.ProjectID = id
		h.Stale = *hEvents != curEvents
		if written != nil {
			at := written.UTC().Format(time.RFC3339Nano)
			h.WrittenAt = &at
		}
		out[id] = h
	}
	return out, rows.Err()
}
