package statestore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/signals"
)

var _ workspace.Phase5Store = (*State)(nil)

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

	in, occurred, err := signals.Prepare(in, time.Now())
	if err != nil {
		return out, err
	}

	owner := string(scope.OwnerID)
	sigID := string(memory.NewID())

	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := ensureOwnerTx(ctx, tx, string(scope.OwnerID)); err != nil {
			return err
		}

		lat, lng, locatable := signals.Coordinates(in)
		var fences []workspace.GeofenceEntry
		if locatable {
			var err error
			fences, err = listGeofencesTx(ctx, tx, owner)
			if err != nil {
				return err
			}
		}
		arrival := signals.MatchArrival(in.PlaceID, lat, lng, fences)
		out.MatchedPlaces = arrival.Matches

		var createdAt time.Time
		err := tx.QueryRow(ctx, `
INSERT INTO memory_signals (owner_id, id, kind, occurred_at, ended_at, entity_id, place_id, project_id, payload)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING created_at`,
			owner, sigID, in.Kind, occurred, in.EndedAt,
			nullableUUID(in.EntityID), nullableUUID(arrival.PlaceID), nullableUUID(in.ProjectID),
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
			PlaceID:    arrival.PlaceID,
			ProjectID:  in.ProjectID,
			Payload:    in.Payload,
			CreatedAt:  createdAt.UTC().Format(time.RFC3339),
		}
		if in.EndedAt != nil {
			out.Signal.EndedAt = in.EndedAt.UTC().Format(time.RFC3339)
		}

		if arrival.Closest != nil {
			out.Signal.PlaceName = arrival.Closest.Name
			openTasks, err := kernel.QueryDocuments[workspace.Item](ctx, tx, `SELECT document FROM work_items WHERE owner_id=$1 AND kind='task' AND status NOT IN ('done','cancelled') ORDER BY (coalesce((document->>'urgent')::boolean, false)) DESC, nullif(document->>'due','') ASC NULLS LAST, updated_at DESC LIMIT 60`, owner)
			if err != nil {
				return err
			}
			projects, err := kernel.QueryDocuments[workspace.Item](ctx, tx, `SELECT document FROM work_items WHERE owner_id=$1 AND kind='project' AND status NOT IN ('done','cancelled') ORDER BY updated_at DESC LIMIT 20`, owner)
			if err != nil {
				return err
			}
			sug := workspace.BuildArrivalSuggestion(*arrival.Closest, openTasks, projects, occurred)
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

func (s *State) ListSignals(ctx context.Context, scope memory.Scope, kind string, limit int) (workspace.SignalTimeline, error) {
	out := workspace.SignalTimeline{
		Counts: map[string]int{},
		Items:  []workspace.SignalRecord{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if kind != "" && !signals.ValidKind(kind) {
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
LEFT JOIN owner_memory_records er ON s.place_id IS NOT NULL AND (er.owner_id, er.id) = (s.owner_id, s.place_id)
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
JOIN owner_memory_records er ON (er.owner_id, er.id) = (ep.owner_id, ep.entity_id) AND er.state = 'active'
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

	in, err := signals.NormalizeGeofence(in)
	if err != nil {
		return out, err
	}
	name := in.Name
	owner := string(scope.OwnerID)

	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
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
SELECT ev.name, er.version FROM owner_memory_records er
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
SELECT er.id::text FROM owner_memory_records er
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
					{`INSERT INTO memory_records(memory_origin,owner_id, id, kind, version) VALUES('owner',$1, $2, 'entity', 1)`, []any{owner, eid}},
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
			owner, eid, in.Lat, in.Lng, in.RadiusM, in.Address)
		if err != nil {
			return err
		}
		out = workspace.GeofenceEntry{
			EntityID: eid,
			Name:     name,
			Lat:      in.Lat,
			Lng:      in.Lng,
			RadiusM:  in.RadiusM,
			Address:  in.Address,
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
