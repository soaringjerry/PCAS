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
)

var _ workspace.Phase5Store = (*State)(nil)

var validSignalKinds = map[string]bool{
	"location":      true,
	"calendar":      true,
	"screen":        true,
	"spend":         true,
	"mood":          true,
	"audio_session": true,
	"activity":      true,
}

func nullableUUID(s string) any {
	s = strings.TrimSpace(s)
	if s == "" || !memory.ID(s).Valid() {
		return nil
	}
	return s
}

func ensureOwnerTx(ctx context.Context, tx pgx.Tx, owner string) error {
	_, err := tx.Exec(ctx, `INSERT INTO workspace_owners(owner_id, settings) VALUES($1, $2) ON CONFLICT DO NOTHING`, owner, kernel.JSON(workspace.Settings{DailyBudget: 20, FollowUps: true, WakeIdeas: true, DailyReviewAt: "21:00", Timezone: "UTC"}))
	return err
}

func (s *State) RecordSignal(ctx context.Context, scope memory.Scope, in workspace.SignalInput) (workspace.SignalRecordResult, error) {
	out := workspace.SignalRecordResult{
		MatchedPlaces:  []workspace.GeofenceEntry{},
		NewSuggestions: []workspace.ProactiveSuggestion{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !validSignalKinds[in.Kind] {
		return out, memory.ErrInvalid
	}
	if in.Payload == nil {
		in.Payload = map[string]any{}
	}
	now := time.Now().UTC()
	occurred := now
	if in.OccurredAt != nil && !in.OccurredAt.IsZero() {
		occurred = in.OccurredAt.UTC()
	}
	if in.EndedAt != nil && in.EndedAt.Before(occurred) {
		return out, memory.ErrInvalid
	}

	owner := string(scope.OwnerID)
	sigID := string(memory.NewID())

	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := ensureOwnerTx(ctx, tx, string(scope.OwnerID)); err != nil {
			return err
		}

		// If location signal carries lat/lng, match configured geofences.
		placeID := in.PlaceID
		if in.Kind == "location" {
			lat, okLat := floatFromAny(in.Payload["lat"])
			lng, okLng := floatFromAny(in.Payload["lng"])
			if okLat && okLng {
				fences, err := listGeofencesTx(ctx, tx, owner)
				if err != nil {
					return err
				}
				matched := workspace.MatchGeofences(lat, lng, fences)
				out.MatchedPlaces = matched
				if len(matched) > 0 && placeID == "" {
					placeID = matched[0].EntityID
				}
			}
		}

		var createdAt time.Time
		err := tx.QueryRow(ctx, `
INSERT INTO memory_signals (owner_id, id, kind, occurred_at, ended_at, entity_id, place_id, project_id, payload)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING created_at`,
			owner, sigID, in.Kind, occurred, in.EndedAt,
			nullableUUID(in.EntityID), nullableUUID(placeID), nullableUUID(in.ProjectID),
			kernel.JSON(in.Payload),
		).Scan(&createdAt)
		if err != nil {
			return err
		}

		out.Signal = workspace.SignalRecord{
			ID:         sigID,
			Kind:       in.Kind,
			OccurredAt: occurred.Format(time.RFC3339),
			EntityID:   in.EntityID,
			PlaceID:    placeID,
			ProjectID:  in.ProjectID,
			Payload:    in.Payload,
			CreatedAt:  createdAt.UTC().Format(time.RFC3339),
		}
		if in.EndedAt != nil {
			out.Signal.EndedAt = in.EndedAt.UTC().Format(time.RFC3339)
		}
		if len(out.MatchedPlaces) > 0 {
			out.Signal.PlaceName = out.MatchedPlaces[0].Name
		}

		// Trigger proactive arrival suggestion for closest matched geofence (deduplicated per day).
		if len(out.MatchedPlaces) > 0 {
			openTasks, err := kernel.QueryDocuments[workspace.Item](ctx, tx, `SELECT document FROM work_items WHERE owner_id=$1 AND kind='task' AND status NOT IN ('done','cancelled') ORDER BY (coalesce((document->>'urgent')::boolean, false)) DESC, nullif(document->>'due','') ASC NULLS LAST, updated_at DESC LIMIT 60`, owner)
			if err != nil {
				return err
			}
			projects, err := kernel.QueryDocuments[workspace.Item](ctx, tx, `SELECT document FROM work_items WHERE owner_id=$1 AND kind='project' AND status NOT IN ('done','cancelled') ORDER BY updated_at DESC LIMIT 20`, owner)
			if err != nil {
				return err
			}
			sug := workspace.BuildArrivalSuggestion(out.MatchedPlaces[0], openTasks, projects, occurred)
			saved, created, err := createSuggestionTx(ctx, tx, owner, sug)
			if err != nil {
				return err
			}
			if created || saved.ID != "" {
				out.NewSuggestions = append(out.NewSuggestions, saved)
			}
		}
		return nil
	})
	return out, err
}

func floatFromAny(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func (s *State) ListSignals(ctx context.Context, scope memory.Scope, kind string, limit int) (workspace.SignalTimeline, error) {
	out := workspace.SignalTimeline{
		Counts: map[string]int{},
		Items:  []workspace.SignalRecord{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if kind != "" && !validSignalKinds[kind] {
		return out, memory.ErrInvalid
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	owner := string(scope.OwnerID)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		cRows, err := tx.Query(ctx, `SELECT kind, count(*) FROM memory_signals WHERE owner_id=$1 GROUP BY kind`, owner)
		if err != nil {
			return err
		}
		for cRows.Next() {
			var k string
			var cnt int
			if err := cRows.Scan(&k, &cnt); err != nil {
				cRows.Close()
				return err
			}
			out.Counts[k] = cnt
			out.Total += cnt
		}
		if err := cRows.Err(); err != nil {
			cRows.Close()
			return err
		}
		cRows.Close()

		rows, err := tx.Query(ctx, `
SELECT s.id::text, s.kind, s.occurred_at, s.ended_at,
  coalesce(s.entity_id::text,''), coalesce(s.place_id::text,''), coalesce(ev.name,''),
  coalesce(s.project_id::text,''), s.payload, s.created_at
FROM memory_signals s
LEFT JOIN memory_records er ON s.place_id IS NOT NULL AND (er.owner_id, er.id) = (s.owner_id, s.place_id)
LEFT JOIN entity_versions ev ON er.id IS NOT NULL AND (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE s.owner_id = $1 AND ($2 = '' OR s.kind = $2)
ORDER BY s.occurred_at DESC, s.created_at DESC
LIMIT $3`, owner, kind, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var rec workspace.SignalRecord
			var occ, crt time.Time
			var ended *time.Time
			var raw []byte
			if err := rows.Scan(&rec.ID, &rec.Kind, &occ, &ended, &rec.EntityID, &rec.PlaceID, &rec.PlaceName, &rec.ProjectID, &raw, &crt); err != nil {
				return err
			}
			rec.OccurredAt = occ.UTC().Format(time.RFC3339)
			if ended != nil {
				rec.EndedAt = ended.UTC().Format(time.RFC3339)
			}
			rec.CreatedAt = crt.UTC().Format(time.RFC3339)
			_ = json.Unmarshal(raw, &rec.Payload)
			if rec.Payload == nil {
				rec.Payload = map[string]any{}
			}
			out.Items = append(out.Items, rec)
		}
		return rows.Err()
	})
	return out, err
}

func listGeofencesTx(ctx context.Context, tx pgx.Tx, owner string) ([]workspace.GeofenceEntry, error) {
	rows, err := tx.Query(ctx, `
SELECT ep.entity_id::text, ev.name, ep.geo_lat, ep.geo_lng, coalesce(ep.geo_radius_m, 150), coalesce(ep.address, '')
FROM entity_places ep
JOIN memory_records er ON (er.owner_id, er.id) = (ep.owner_id, ep.entity_id) AND er.state = 'active'
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE ep.owner_id = $1 AND ep.geo_lat IS NOT NULL AND ep.geo_lng IS NOT NULL
ORDER BY ev.name`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []workspace.GeofenceEntry{}
	for rows.Next() {
		var g workspace.GeofenceEntry
		if err := rows.Scan(&g.EntityID, &g.Name, &g.Lat, &g.Lng, &g.RadiusM, &g.Address); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *State) ListGeofences(ctx context.Context, scope memory.Scope) ([]workspace.GeofenceEntry, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return []workspace.GeofenceEntry{}, err
	}
	var out []workspace.GeofenceEntry
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		out, err = listGeofencesTx(ctx, tx, string(scope.OwnerID))
		return err
	})
	return out, err
}

func (s *State) UpsertGeofence(ctx context.Context, scope memory.Scope, in workspace.GeofenceInput) (workspace.GeofenceEntry, error) {
	out := workspace.GeofenceEntry{}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	name := strings.TrimSpace(in.Name)
	if (in.EntityID == "" && name == "") || in.Lat < -90 || in.Lat > 90 || in.Lng < -180 || in.Lng > 180 {
		return out, memory.ErrInvalid
	}
	rad := in.RadiusM
	if rad <= 0 {
		rad = 150
	}
	if rad > 100000 {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)

	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := ensureOwnerTx(ctx, tx, string(scope.OwnerID)); err != nil {
			return err
		}
		eid := strings.TrimSpace(in.EntityID)
		if eid != "" {
			if !memory.ID(eid).Valid() {
				return memory.ErrInvalid
			}
			var existingName string
			var existingVer int
			err := tx.QueryRow(ctx, `
SELECT ev.name, er.version FROM memory_records er
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE er.owner_id = $1 AND er.id = $2::uuid AND er.state = 'active'`, owner, eid).Scan(&existingName, &existingVer)
			if errors.Is(err, pgx.ErrNoRows) {
				return memory.ErrNotFound
			}
			if err != nil {
				return err
			}
			if name == "" {
				name = existingName
			} else if name != existingName {
				nextVer := existingVer + 1
				for _, stmt := range []struct {
					sql  string
					args []any
				}{
					{`INSERT INTO record_versions(owner_id, record_id, version, actor) VALUES($1, $2::uuid, $3, 'user')`, []any{owner, eid, nextVer}},
					{`INSERT INTO entity_versions(owner_id, entity_id, version, entity_type, name) VALUES($1, $2::uuid, $3, 'place', $4)`, []any{owner, eid, nextVer, name}},
					{`INSERT INTO aliases(owner_id, entity_id, entity_version, alias) VALUES($1, $2::uuid, $3, $4) ON CONFLICT DO NOTHING`, []any{owner, eid, nextVer, name}},
					{`UPDATE memory_records SET version=$3, updated_at=now() WHERE owner_id=$1 AND id=$2::uuid`, []any{owner, eid, nextVer}},
				} {
					if _, err := tx.Exec(ctx, stmt.sql, stmt.args...); err != nil {
						return err
					}
				}
			}
		} else {
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", owner+":entities"); err != nil {
				return err
			}
			// Reuse an existing active unmerged place entity with the exact same name if present.
			err := tx.QueryRow(ctx, `
SELECT er.id::text FROM memory_records er
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE er.owner_id = $1 AND er.state = 'active' AND ev.entity_type = 'place'
  AND lower(trim(ev.name)) = lower(trim($2))
  AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = er.owner_id AND m.merged_id = er.id AND m.undone_at IS NULL)
ORDER BY er.updated_at DESC
LIMIT 1`, owner, name).Scan(&eid)
			if errors.Is(err, pgx.ErrNoRows) {
				eid = string(memory.NewID())
				for _, stmt := range []struct {
					sql  string
					args []any
				}{
					{`INSERT INTO memory_records(owner_id, id, kind, version) VALUES($1, $2, 'entity', 1)`, []any{owner, eid}},
					{`INSERT INTO record_versions(owner_id, record_id, version, actor) VALUES($1, $2, 1, 'user')`, []any{owner, eid}},
					{`INSERT INTO entities(owner_id, id) VALUES($1, $2)`, []any{owner, eid}},
					{`INSERT INTO entity_versions(owner_id, entity_id, version, entity_type, name) VALUES($1, $2, 1, 'place', $3)`, []any{owner, eid, name}},
					{`INSERT INTO aliases(owner_id, entity_id, entity_version, alias) VALUES($1, $2, 1, $3) ON CONFLICT DO NOTHING`, []any{owner, eid, name}},
				} {
					if _, err := tx.Exec(ctx, stmt.sql, stmt.args...); err != nil {
						return err
					}
				}
			} else if err != nil {
				return err
			}
		}

		_, err := tx.Exec(ctx, `
INSERT INTO entity_places(owner_id, entity_id, geo_lat, geo_lng, geo_radius_m, address, updated_at)
VALUES($1, $2, $3, $4, $5, $6, now())
ON CONFLICT(owner_id, entity_id) DO UPDATE
SET geo_lat = excluded.geo_lat, geo_lng = excluded.geo_lng, geo_radius_m = excluded.geo_radius_m, address = excluded.address, updated_at = now()`,
			owner, eid, in.Lat, in.Lng, rad, strings.TrimSpace(in.Address))
		if err != nil {
			return err
		}
		out = workspace.GeofenceEntry{
			EntityID: eid,
			Name:     name,
			Lat:      in.Lat,
			Lng:      in.Lng,
			RadiusM:  rad,
			Address:  strings.TrimSpace(in.Address),
		}
		return nil
	})
	return out, err
}

// DeleteGeofence removes geofence coordinates for an owner's place entity.
func (s *State) DeleteGeofence(ctx context.Context, scope memory.Scope, entityID string) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	entityID = strings.TrimSpace(entityID)
	if !memory.ID(entityID).Valid() {
		return memory.ErrInvalid
	}
	tag, err := s.Pool.Exec(ctx, `DELETE FROM entity_places WHERE owner_id=$1 AND entity_id=$2::uuid`, string(scope.OwnerID), entityID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return memory.ErrNotFound
	}
	return nil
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

func createSuggestionTx(ctx context.Context, tx pgx.Tx, owner string, in workspace.ProactiveSuggestion) (workspace.ProactiveSuggestion, bool, error) {
	if in.Kind == "" || strings.TrimSpace(in.Title) == "" {
		return workspace.ProactiveSuggestion{}, false, memory.ErrInvalid
	}
	if in.Meta == nil {
		in.Meta = map[string]any{}
	}
	var exp *time.Time
	if in.ExpiresAt != "" {
		if t, err := time.Parse(time.RFC3339, in.ExpiresAt); err == nil {
			exp = &t
		}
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
	err := tx.QueryRow(ctx, `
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
	if status != "active" && status != "accepted" && status != "dismissed" && status != "all" {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	rows, err := s.Pool.Query(ctx, `
SELECT s.id::text, s.kind, s.title, s.reason, coalesce(s.place_id::text,''), coalesce(ev.name,''),
  coalesce(s.project_id::text,''), coalesce(s.task_id::text,''), coalesce(s.source_id::text,''),
  s.dedupe_key, s.status, s.meta, s.created_at, s.expires_at
FROM proactive_suggestions s
LEFT JOIN memory_records er ON s.place_id IS NOT NULL AND (er.owner_id, er.id) = (s.owner_id, s.place_id)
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
	if !memory.ID(id).Valid() || (status != "accepted" && status != "dismissed" && status != "active") {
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
		timed := make([]workspace.ScheduleEntry, 0, len(tasks))
		for _, t := range tasks {
			at := t.Scheduled
			if at == "" {
				at = t.Due
			}
			if at == "" || (t.DueDateOnly != nil && *t.DueDateOnly && t.Scheduled == "") {
				continue
			}
			atCopy := at
			timed = append(timed, workspace.ScheduleEntry{
				ID:     t.ID,
				Title:  t.Title,
				Kind:   "task",
				At:     &atCopy,
				Source: workspace.ScheduleSource{Kind: "task", ItemID: t.ID},
			})
		}
		out.Conflicts = workspace.DetectCalendarConflicts(out.Events, timed)
		return nil
	})
	return out, err
}
