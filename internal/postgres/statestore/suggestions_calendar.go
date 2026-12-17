package statestore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/signals"
)

func createSuggestionTx(ctx context.Context, tx pgx.Tx, owner string, in workspace.ProactiveSuggestion) (workspace.ProactiveSuggestion, bool, error) {

	in, exp, err := signals.PrepareSuggestion(in)
	if err != nil {
		return workspace.ProactiveSuggestion{}, false, err
	}
	// If dedupe_key already has an active suggestion, return it instead of creating a duplicate.
	if in.DedupeKey != "" {
		var existing workspace.ProactiveSuggestion
		var createdAt time.Time
		var expiresAt *time.Time
		var rawMeta []byte
		err := tx.QueryRow(ctx, `
SELECT id::text, kind, title, reason, coalesce(place_id::text,''), coalesce(project_id::text,''),
  coalesce(task_id::text,''), coalesce(source_id::text,''), dedupe_key, status, meta, created_at, expires_at
FROM proactive_suggestions
WHERE owner_id = $1 AND dedupe_key = $2 AND status = 'active'
LIMIT 1`, owner, in.DedupeKey).Scan(
			&existing.ID, &existing.Kind, &existing.Title, &existing.Reason,
			&existing.PlaceID, &existing.ProjectID, &existing.TaskID, &existing.SourceID,
			&existing.DedupeKey, &existing.Status, &rawMeta, &createdAt, &expiresAt,
		)
		if err == nil {
			existing.CreatedAt = createdAt.UTC().Format(time.RFC3339)
			if expiresAt != nil {
				existing.ExpiresAt = expiresAt.UTC().Format(time.RFC3339)
			}
			_ = json.Unmarshal(rawMeta, &existing.Meta)
			return existing, false, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return workspace.ProactiveSuggestion{}, false, err
		}
	}

	id := string(memory.NewID())
	var createdAt time.Time
	err = tx.QueryRow(ctx, `
INSERT INTO proactive_suggestions(owner_id, id, kind, title, reason, place_id, project_id, task_id, source_id, dedupe_key, status, meta, expires_at)
VALUES($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'active', $11, $12)
ON CONFLICT (owner_id, dedupe_key) WHERE status = 'active' AND dedupe_key <> '' DO NOTHING
RETURNING created_at`,
		owner, id, in.Kind, strings.TrimSpace(in.Title), strings.TrimSpace(in.Reason),
		nullableUUID(in.PlaceID), nullableUUID(in.ProjectID), nullableUUID(in.TaskID), nullableUUID(in.SourceID),
		in.DedupeKey, kernel.JSON(in.Meta), exp,
	).Scan(&createdAt)
	if errors.Is(err, pgx.ErrNoRows) && in.DedupeKey != "" {
		// Lost a concurrent insert race on the partial unique index; return the winner cleanly.
		var existing workspace.ProactiveSuggestion
		var cAt time.Time
		var eAt *time.Time
		var rawMeta []byte
		if qerr := tx.QueryRow(ctx, `
SELECT id::text, kind, title, reason, coalesce(place_id::text,''), coalesce(project_id::text,''),
  coalesce(task_id::text,''), coalesce(source_id::text,''), dedupe_key, status, meta, created_at, expires_at
FROM proactive_suggestions
WHERE owner_id = $1 AND dedupe_key = $2 AND status = 'active'
LIMIT 1`, owner, in.DedupeKey).Scan(
			&existing.ID, &existing.Kind, &existing.Title, &existing.Reason,
			&existing.PlaceID, &existing.ProjectID, &existing.TaskID, &existing.SourceID,
			&existing.DedupeKey, &existing.Status, &rawMeta, &cAt, &eAt,
		); qerr == nil {
			existing.CreatedAt = cAt.UTC().Format(time.RFC3339)
			if eAt != nil {
				existing.ExpiresAt = eAt.UTC().Format(time.RFC3339)
			}
			_ = json.Unmarshal(rawMeta, &existing.Meta)
			return existing, false, nil
		}
	}
	if err != nil {
		return workspace.ProactiveSuggestion{}, false, err
	}
	in.ID = id
	in.Status = "active"
	in.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	return in, true, nil
}

func (s *State) CreateSuggestion(ctx context.Context, scope memory.Scope, in workspace.ProactiveSuggestion) (workspace.ProactiveSuggestion, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return workspace.ProactiveSuggestion{}, err
	}
	var out workspace.ProactiveSuggestion
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := ensureOwnerTx(ctx, tx, string(scope.OwnerID)); err != nil {
			return err
		}
		var err error
		out, _, err = createSuggestionTx(ctx, tx, string(scope.OwnerID), in)
		return err
	})
	return out, err
}

func (s *State) ListSuggestions(ctx context.Context, scope memory.Scope, status string) ([]workspace.ProactiveSuggestion, error) {
	out := []workspace.ProactiveSuggestion{}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if status == "" {
		status = "active"
	}
	if !signals.ValidStatus(status) && status != "all" {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	rows, err := s.Pool.Query(ctx, `
SELECT s.id::text, s.kind, s.title, s.reason, coalesce(s.place_id::text,''), coalesce(ev.name,''),
  coalesce(s.project_id::text,''), coalesce(s.task_id::text,''), coalesce(s.source_id::text,''),
  s.dedupe_key, s.status, s.meta, s.created_at, s.expires_at
FROM proactive_suggestions s
LEFT JOIN owner_memory_records er ON s.place_id IS NOT NULL AND (er.owner_id, er.id) = (s.owner_id, s.place_id)
LEFT JOIN entity_versions ev ON er.id IS NOT NULL AND (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE s.owner_id = $1
  AND ($2 = 'all' OR s.status = $2)
  AND ($2 <> 'active' OR s.expires_at IS NULL OR s.expires_at > now())
ORDER BY s.created_at DESC
LIMIT 30`, owner, status)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var sug workspace.ProactiveSuggestion
		var createdAt time.Time
		var expiresAt *time.Time
		var rawMeta []byte
		if err := rows.Scan(
			&sug.ID, &sug.Kind, &sug.Title, &sug.Reason, &sug.PlaceID, &sug.PlaceName,
			&sug.ProjectID, &sug.TaskID, &sug.SourceID,
			&sug.DedupeKey, &sug.Status, &rawMeta, &createdAt, &expiresAt,
		); err != nil {
			return out, err
		}
		sug.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		if expiresAt != nil {
			sug.ExpiresAt = expiresAt.UTC().Format(time.RFC3339)
		}
		_ = json.Unmarshal(rawMeta, &sug.Meta)
		out = append(out, sug)
	}
	return out, rows.Err()
}

func (s *State) SetSuggestionStatus(ctx context.Context, scope memory.Scope, id string, status string) (workspace.ProactiveSuggestion, error) {
	out := workspace.ProactiveSuggestion{}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(id).Valid() || !signals.ValidStatus(status) {
		return out, memory.ErrInvalid
	}
	var createdAt time.Time
	var expiresAt *time.Time
	var rawMeta []byte
	err := s.Pool.QueryRow(ctx, `
UPDATE proactive_suggestions
SET status = $3, updated_at = now()
WHERE owner_id = $1 AND id = $2::uuid
RETURNING id::text, kind, title, reason, coalesce(place_id::text,''), coalesce(project_id::text,''),
  coalesce(task_id::text,''), coalesce(source_id::text,''), dedupe_key, status, meta, created_at, expires_at`,
		string(scope.OwnerID), id, status,
	).Scan(
		&out.ID, &out.Kind, &out.Title, &out.Reason, &out.PlaceID, &out.ProjectID,
		&out.TaskID, &out.SourceID, &out.DedupeKey, &out.Status, &rawMeta, &createdAt, &expiresAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, memory.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	out.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	if expiresAt != nil {
		out.ExpiresAt = expiresAt.UTC().Format(time.RFC3339)
	}
	_ = json.Unmarshal(rawMeta, &out.Meta)
	return out, nil
}

// ListConnectorCalendarEvents lists active synced calendar events belonging to a specific connector.
func (s *State) ListConnectorCalendarEvents(ctx context.Context, scope memory.Scope, connectorID string, limit int) ([]workspace.CalendarEventView, error) {
	out := []workspace.CalendarEventView{}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(connectorID).Valid() {
		return out, memory.ErrInvalid
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.Pool.Query(ctx, `
SELECT id::text, coalesce(connector_id::text,''), external_uid, title, location, description, starts_at, ends_at, all_day, status
FROM calendar_events
WHERE owner_id = $1 AND connector_id = $2::uuid AND status <> 'cancelled'
ORDER BY starts_at DESC, title
LIMIT $3`, string(scope.OwnerID), connectorID, limit)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var ev workspace.CalendarEventView
		var st, en time.Time
		if err := rows.Scan(&ev.ID, &ev.ConnectorID, &ev.UID, &ev.Title, &ev.Location, &ev.Description, &st, &en, &ev.AllDay, &ev.Status); err != nil {
			return out, err
		}
		ev.StartsAt = st.UTC().Format(time.RFC3339)
		ev.EndsAt = en.UTC().Format(time.RFC3339)
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *State) UpsertCalendarEvents(ctx context.Context, scope memory.Scope, connectorID string, events []connectors.CalendarEvent) (int, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return 0, err
	}
	if len(events) == 0 {
		return 0, nil
	}
	owner := string(scope.OwnerID)
	connArg := nullableUUID(connectorID)
	upserted := 0

	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := ensureOwnerTx(ctx, tx, string(scope.OwnerID)); err != nil {
			return err
		}
		for _, ev := range events {
			if strings.TrimSpace(ev.UID) == "" || strings.TrimSpace(ev.Title) == "" || ev.EndsAt.Before(ev.StartsAt) {
				continue
			}
			id := string(memory.NewID())
			_, err := tx.Exec(ctx, `
INSERT INTO calendar_events(owner_id, id, connector_id, external_uid, title, location, description, starts_at, ends_at, all_day, status, updated_at)
VALUES($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, now())
ON CONFLICT (owner_id, coalesce(connector_id, '00000000-0000-0000-0000-000000000000'::uuid), external_uid)
DO UPDATE SET title = excluded.title, location = excluded.location, description = excluded.description,
  starts_at = excluded.starts_at, ends_at = excluded.ends_at, all_day = excluded.all_day, status = excluded.status, updated_at = now()`,
				owner, id, connArg, ev.UID, ev.Title, ev.Location, ev.Description, ev.StartsAt.UTC(), ev.EndsAt.UTC(), ev.AllDay, ev.Status,
			)
			if err != nil {
				return err
			}
			upserted++
		}
		// Record one summary signal in memory_signals at 0 LLM cost.
		if upserted > 0 {
			sigID := string(memory.NewID())
			payload := map[string]any{"eventCount": upserted, "connectorId": connectorID}
			if _, err := tx.Exec(ctx, `INSERT INTO memory_signals(owner_id, id, kind, occurred_at, payload) VALUES($1, $2, 'calendar', now(), $3)`, owner, sigID, kernel.JSON(payload)); err != nil {
				return err
			}
		}
		return nil
	})
	return upserted, err
}

func (s *State) ListCalendarView(ctx context.Context, scope memory.Scope, from, to time.Time) (workspace.CalendarView, error) {
	out := workspace.CalendarView{
		From:      from.UTC().Format(time.RFC3339),
		To:        to.UTC().Format(time.RFC3339),
		Events:    []workspace.CalendarEventView{},
		Conflicts: []workspace.CalendarConflict{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	owner := string(scope.OwnerID)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
SELECT id::text, coalesce(connector_id::text,''), external_uid, title, location, description, starts_at, ends_at, all_day, status
FROM calendar_events
WHERE owner_id = $1 AND status <> 'cancelled' AND ends_at >= $2 AND starts_at <= $3
ORDER BY starts_at, title
LIMIT 200`, owner, from.UTC(), to.UTC())
		if err != nil {
			return err
		}
		for rows.Next() {
			var ev workspace.CalendarEventView
			var st, en time.Time
			if err := rows.Scan(&ev.ID, &ev.ConnectorID, &ev.UID, &ev.Title, &ev.Location, &ev.Description, &st, &en, &ev.AllDay, &ev.Status); err != nil {
				rows.Close()
				return err
			}
			ev.StartsAt = st.UTC().Format(time.RFC3339)
			ev.EndsAt = en.UTC().Format(time.RFC3339)
			out.Events = append(out.Events, ev)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		// Load timed tasks in window to detect conflicts against external calendar events.
		tasks, err := kernel.QueryDocuments[workspace.Item](ctx, tx, `
SELECT document FROM work_items
WHERE owner_id = $1 AND kind = 'task' AND status NOT IN ('done','cancelled')
  AND ((scheduled_at IS NOT NULL AND scheduled_at >= $2 AND scheduled_at <= $3)
    OR (due_at IS NOT NULL AND due_at >= $2 AND due_at <= $3))`, owner, from.UTC(), to.UTC())
		if err != nil {
			return err
		}
		out.Conflicts = signals.CalendarConflicts(out.Events, tasks)
		return nil
	})
	return out, err
}
