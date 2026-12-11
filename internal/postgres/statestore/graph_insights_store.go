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
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

// ListInsights returns the owner's criminological/behavioral graph insights with live entity names.
func (s *State) ListInsights(ctx context.Context, scope memory.Scope, stateFilter string) ([]graphintel.Insight, error) {
	out := []graphintel.Insight{}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	ownerStr := string(scope.OwnerID)
	rows, err := s.Pool.Query(ctx, `
SELECT p.id::text, p.kind, p.title, p.trigger_json, p.action_text,
  coalesce(p.entity_id::text, ''), coalesce(ev1.name, ''), coalesce(ev1.entity_type, ''),
  coalesce(p.secondary_entity_id::text, ''), coalesce(ev2.name, ''), coalesce(ev2.entity_type, ''),
  p.sample_count, p.counterexample_count, p.window_days, p.confidence, p.state,
  p.dedupe_key, p.metrics_json, p.evidence_refs, p.created_at, p.updated_at
FROM memory_patterns p
LEFT JOIN memory_records r1 ON p.entity_id IS NOT NULL AND (r1.owner_id, r1.id) = (p.owner_id, p.entity_id) AND r1.state = 'active'
LEFT JOIN entity_versions ev1 ON r1.id IS NOT NULL AND (ev1.owner_id, ev1.entity_id, ev1.version) = (r1.owner_id, r1.id, r1.version)
LEFT JOIN memory_records r2 ON p.secondary_entity_id IS NOT NULL AND (r2.owner_id, r2.id) = (p.owner_id, p.secondary_entity_id) AND r2.state = 'active'
LEFT JOIN entity_versions ev2 ON r2.id IS NOT NULL AND (ev2.owner_id, ev2.entity_id, ev2.version) = (r2.owner_id, r2.id, r2.version)
WHERE p.owner_id = $1
  AND ($2 = '' AND p.state <> 'dismissed' OR $2 <> '' AND p.state = $2)
ORDER BY (p.state = 'active') DESC, p.confidence DESC, p.updated_at DESC
LIMIT 60`, ownerStr, strings.TrimSpace(stateFilter))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var ins graphintel.Insight
		var trigRaw, metRaw, evRaw []byte
		var createdAt, updatedAt time.Time
		if err := rows.Scan(
			&ins.ID, &ins.Kind, &ins.Title, &trigRaw, &ins.ActionHint,
			&ins.EntityID, &ins.EntityName, &ins.EntityKind,
			&ins.SecondaryEntityID, &ins.SecondaryEntityName, &ins.SecondaryEntityKind,
			&ins.SampleCount, &ins.CounterexampleCount, &ins.WindowDays, &ins.Confidence, &ins.State,
			&ins.DedupeKey, &metRaw, &evRaw, &createdAt, &updatedAt,
		); err != nil {
			return out, err
		}
		ins.KindLabel = graphintel.InsightKindLabel(ins.Kind)
		if ins.EntityID != "" {
			if ins.EntityKind == "place" {
				ins.EntityKey = "place:" + ins.EntityID
			} else {
				ins.EntityKey = "entity:" + ins.EntityID
			}
		}
		if ins.SecondaryEntityID != "" {
			if ins.SecondaryEntityKind == "place" {
				ins.SecondaryEntityKey = "place:" + ins.SecondaryEntityID
			} else {
				ins.SecondaryEntityKey = "entity:" + ins.SecondaryEntityID
			}
		}
		var trig map[string]any
		if json.Unmarshal(trigRaw, &trig) == nil {
			if s, ok := trig["summary"].(string); ok {
				ins.Summary = s
			}
		}
		_ = json.Unmarshal(metRaw, &ins.Metrics)
		if json.Unmarshal(evRaw, &ins.Evidence) != nil || ins.Evidence == nil {
			ins.Evidence = []graphintel.InsightSource{}
		}
		ins.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		ins.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
		out = append(out, ins)
	}
	return out, rows.Err()
}

// SubmitInsightFeedback records the owner's epistemic verdict on a detective insight:
//   - "confirm": promotes to confirmed self-knowledge & turns any linked hypothesis edge solid.
//   - "dismiss": suppresses this dedupe_key permanently and retires any linked hypothesis edge.
func (s *State) SubmitInsightFeedback(ctx context.Context, scope memory.Scope, insightID, action, note string) (graphintel.Insight, error) {
	var out graphintel.Insight
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(insightID).Valid() {
		return out, memory.ErrInvalid
	}
	var targetState string
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "confirm", "confirmed":
		targetState = "confirmed"
	case "dismiss", "dismissed":
		targetState = "dismissed"
	case "active", "reopen":
		targetState = "active"
	default:
		return out, memory.ErrInvalid
	}
	ownerStr := string(scope.OwnerID)

	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var dedupeKey, e1, e2 string
		err := tx.QueryRow(ctx, `
UPDATE memory_patterns
SET state = $3, feedback_note = $4, updated_at = now()
WHERE owner_id = $1 AND id = $2::uuid
RETURNING dedupe_key, coalesce(entity_id::text, ''), coalesce(secondary_entity_id::text, '')`,
			ownerStr, insightID, targetState, strings.TrimSpace(note)).Scan(&dedupeKey, &e1, &e2)
		if errors.Is(err, pgx.ErrNoRows) {
			return memory.ErrNotFound
		}
		if err != nil {
			return err
		}
		if e1 != "" && e2 != "" {
			if targetState == "dismissed" {
				_, err = tx.Exec(ctx, `
UPDATE entity_relations
SET undone_at = now(), updated_at = now()
WHERE owner_id = $1 AND origin = 'detective' AND epistemic_tier = 'hypothesis'
  AND ((from_entity_id = $2::uuid AND to_entity_id = $3::uuid) OR (from_entity_id = $3::uuid AND to_entity_id = $2::uuid))
  AND undone_at IS NULL`, ownerStr, e1, e2)
			} else if targetState == "confirmed" {
				_, err = tx.Exec(ctx, `
UPDATE entity_relations
SET epistemic_tier = 'fact', origin = 'manual', undone_at = NULL, updated_at = now()
WHERE owner_id = $1 AND origin = 'detective'
  AND ((from_entity_id = $2::uuid AND to_entity_id = $3::uuid) OR (from_entity_id = $3::uuid AND to_entity_id = $2::uuid))`,
					ownerStr, e1, e2)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	list, err := s.ListInsights(ctx, scope, targetState)
	if err != nil {
		return out, err
	}
	for _, ins := range list {
		if ins.ID == insightID {
			return ins, nil
		}
	}
	return out, nil
}
