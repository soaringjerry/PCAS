package statestore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

// ListInsights returns the owner's criminological/behavioral graph insights with live entity names,
// filtering out silence_cliff alerts that have already been superseded by newer entity activity.
func (s *State) ListInsights(ctx context.Context, scope memory.Scope, stateFilter string) ([]graphintel.Insight, error) {
	return s.listInsights(ctx, scope, stateFilter, "")
}

// Feedback and promotion must return the requested row even when the list hides a duplicate.
func (s *State) listInsights(ctx context.Context, scope memory.Scope, stateFilter, id string) ([]graphintel.Insight, error) {
	out := []graphintel.Insight{}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	ownerStr := string(scope.OwnerID)
	sf := strings.TrimSpace(stateFilter)
	rows, err := s.Pool.Query(ctx, `
SELECT p.id::text, p.kind, p.title, p.trigger_json, p.action_text,
  coalesce(p.entity_id::text, ''), coalesce(ev1.name, ''), coalesce(ev1.entity_type, ''),
  coalesce(p.secondary_entity_id::text, ''), coalesce(ev2.name, ''), coalesce(ev2.entity_type, ''),
  p.sample_count, p.counterexample_count, p.window_days, p.confidence, p.state,
  p.resolved_at, coalesce(p.resolved_reason, ''), coalesce(p.action_item_id::text, ''),
  p.dedupe_key, p.metrics_json, p.evidence_refs, p.created_at, p.updated_at
FROM memory_patterns p
LEFT JOIN owner_memory_records r1 ON p.entity_id IS NOT NULL AND (r1.owner_id, r1.id) = (p.owner_id, p.entity_id) AND r1.state = 'active'
LEFT JOIN entity_versions ev1 ON r1.id IS NOT NULL AND (ev1.owner_id, ev1.entity_id, ev1.version) = (r1.owner_id, r1.id, r1.version)
LEFT JOIN owner_memory_records r2 ON p.secondary_entity_id IS NOT NULL AND (r2.owner_id, r2.id) = (p.owner_id, p.secondary_entity_id) AND r2.state = 'active'
LEFT JOIN entity_versions ev2 ON r2.id IS NOT NULL AND (ev2.owner_id, ev2.entity_id, ev2.version) = (r2.owner_id, r2.id, r2.version)
WHERE p.owner_id = $1
  AND ($3 = '' OR p.id = nullif($3, '')::uuid)
  AND (
    ($2 = '' AND p.state NOT IN ('dismissed', 'resolved', 'expired'))
    OR ($2 <> '' AND p.state = $2)
    OR ($3 = '' AND $2 IN ('', 'active') AND p.state IN ('confirmed', 'dismissed'))
  )
  AND NOT (
    $2 = '' AND p.kind = 'silence_cliff' AND p.state = 'active' AND p.entity_id IS NOT NULL
    AND (
      EXISTS (
        SELECT 1 FROM claim_mentions cm
        JOIN owner_memory_records r ON (r.owner_id, r.id, r.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
        JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
        WHERE cm.owner_id = p.owner_id AND cm.entity_id = p.entity_id
          AND r.state = 'active' AND rv.state = 'active'
          AND coalesce(rv.expressed_at, r.updated_at) > p.created_at
      )
      OR EXISTS (
        SELECT 1 FROM claim_revisions c
        JOIN owner_memory_records r ON (r.owner_id, r.id, r.version) = (c.owner_id, c.claim_id, c.version)
        JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
        WHERE c.owner_id = p.owner_id AND c.subject_id = p.entity_id
          AND r.state = 'active' AND rv.state = 'active'
          AND coalesce(rv.expressed_at, r.updated_at) > p.created_at
      )
    )
  )
ORDER BY (p.state = 'active') DESC, p.confidence DESC, p.updated_at DESC, p.id
LIMIT CASE WHEN $2 IN ('', 'active', 'confirmed') THEN NULL ELSE 60 END`, ownerStr, sf, id)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var ins graphintel.Insight
		var trigRaw, metRaw, evRaw []byte
		var createdAt, updatedAt time.Time
		var resolvedAt *time.Time
		if err := rows.Scan(
			&ins.ID, &ins.Kind, &ins.Title, &trigRaw, &ins.ActionHint,
			&ins.EntityID, &ins.EntityName, &ins.EntityKind,
			&ins.SecondaryEntityID, &ins.SecondaryEntityName, &ins.SecondaryEntityKind,
			&ins.SampleCount, &ins.CounterexampleCount, &ins.WindowDays, &ins.Confidence, &ins.State,
			&resolvedAt, &ins.ResolvedReason, &ins.ActionItemID,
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
		if resolvedAt != nil {
			ins.ResolvedAt = resolvedAt.UTC().Format(time.RFC3339)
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
		ins.UpdatedAt = updatedAt.UTC().Format(time.RFC3339Nano)
		out = append(out, ins)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if id == "" && (sf == "" || sf == "active" || sf == "confirmed") {
		out = graphintel.DistinctInsights(out, sf)
		out = out[:min(60, len(out))]
	}
	return out, nil
}

// SubmitInsightFeedback records the owner's epistemic verdict on a detective insight:
//   - "confirm": promotes to confirmed self-knowledge & turns active linked hypothesis edge solid (never resurrecting deleted edges).
//   - "dismiss": suppresses this dedupe_key permanently and retires any linked detective hypothesis edge.
//   - "resolve": marks resolved when handled.
//   - "reopen": reopens an active insight and restores its detective hypothesis edge if retired solely by dismissal.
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
	case "resolve", "resolved":
		targetState = "resolved"
	case "active", "reopen":
		targetState = "active"
	default:
		return out, memory.ErrInvalid
	}
	ownerStr := string(scope.OwnerID)

	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var prevState, dedupeKey, e1, e2, title string
		if err := tx.QueryRow(ctx, `
SELECT state, dedupe_key, coalesce(entity_id::text, ''), coalesce(secondary_entity_id::text, ''), title
FROM memory_patterns
WHERE owner_id = $1 AND id = $2::uuid`, ownerStr, insightID).Scan(&prevState, &dedupeKey, &e1, &e2, &title); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return memory.ErrNotFound
			}
			return err
		}

		if targetState == "resolved" {
			_, err := tx.Exec(ctx, `
UPDATE memory_patterns
SET state = 'resolved', feedback_note = $3, resolved_at = now(), resolved_reason = 'user_resolved', updated_at = now()
WHERE owner_id = $1 AND id = $2::uuid`, ownerStr, insightID, strings.TrimSpace(note))
			if err != nil {
				return err
			}
		} else {
			_, err := tx.Exec(ctx, `
UPDATE memory_patterns
SET state = $3, feedback_note = $4, resolved_at = NULL, resolved_reason = '', updated_at = now()
WHERE owner_id = $1 AND id = $2::uuid`, ownerStr, insightID, targetState, strings.TrimSpace(note))
			if err != nil {
				return err
			}
		}

		if e1 != "" && e2 != "" {
			var err error
			if targetState == "dismissed" || targetState == "resolved" {
				_, err = tx.Exec(ctx, `
UPDATE entity_relations
SET undone_at = now(), updated_at = now()
WHERE owner_id = $1
  AND (origin = 'detective' OR relation_type = 'hypothesized_link')
  AND ((from_entity_id = $2::uuid AND to_entity_id = $3::uuid) OR (from_entity_id = $3::uuid AND to_entity_id = $2::uuid))
  AND undone_at IS NULL`, ownerStr, e1, e2)
			} else if targetState == "confirmed" {
				// Never resurrect an already-deleted edge (undone_at IS NULL required).
				_, err = tx.Exec(ctx, `
UPDATE entity_relations
SET epistemic_tier = 'fact', origin = 'manual', updated_at = now()
WHERE owner_id = $1
  AND (origin = 'detective' OR relation_type = 'hypothesized_link')
  AND ((from_entity_id = $2::uuid AND to_entity_id = $3::uuid) OR (from_entity_id = $3::uuid AND to_entity_id = $2::uuid))
  AND undone_at IS NULL`, ownerStr, e1, e2)
			} else if targetState == "active" && prevState == "dismissed" {
				_, err = tx.Exec(ctx, `
UPDATE entity_relations
SET undone_at = NULL, updated_at = now()
WHERE owner_id = $1
  AND origin = 'detective' AND relation_type = 'hypothesized_link'
  AND ((from_entity_id = $2::uuid AND to_entity_id = $3::uuid) OR (from_entity_id = $3::uuid AND to_entity_id = $2::uuid))
  AND undone_at IS NOT NULL`, ownerStr, e1, e2)
			}
			if err != nil {
				return err
			}
		}

		if err := ensureOwnerTx(ctx, tx, ownerStr); err != nil {
			return err
		}
		changesJSON, _ := json.Marshal([]map[string]any{{
			"kind":      "insight_feedback",
			"insightId": insightID,
			"fromState": prevState,
			"toState":   targetState,
			"dedupeKey": dedupeKey,
		}})
		if _, err := tx.Exec(ctx, `INSERT INTO action_log (owner_id, id, source, summary, changes, expired_at) VALUES ($1, $2, 'command', $3, $4, now())`,
			ownerStr, string(memory.NewID()), graphintel.FormatInsightFeedbackAction(title, targetState), changesJSON); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	list, err := s.listInsights(ctx, scope, targetState, insightID)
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

// PromoteInsightToTask turns an active detective insight's ActionHint into a real workspace task
// and links action_item_id back onto memory_patterns so the insight closes the loop with the secretary.
func (s *State) PromoteInsightToTask(ctx context.Context, scope memory.Scope, insightID string) (graphintel.Insight, workspace.Item, error) {
	var ins graphintel.Insight
	var created workspace.Item
	if err := kernel.RequireOwner(scope); err != nil {
		return ins, created, err
	}
	if !memory.ID(insightID).Valid() {
		return ins, created, memory.ErrInvalid
	}
	ownerStr := string(scope.OwnerID)
	now := time.Now().UTC()

	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var title, actionText, trigRaw, existingItem string
		if err := tx.QueryRow(ctx, `
SELECT title, action_text, trigger_json::text, coalesce(action_item_id::text, '')
FROM memory_patterns
WHERE owner_id = $1 AND id = $2::uuid
FOR UPDATE`, ownerStr, insightID).Scan(&title, &actionText, &trigRaw, &existingItem); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return memory.ErrNotFound
			}
			return err
		}
		if existingItem != "" {
			if it, err := itemstore.GetItem(ctx, tx, scope, existingItem); err == nil {
				created = it
				return nil
			}
		}
		taskTitle := strings.TrimSpace(actionText)
		if taskTitle == "" {
			taskTitle = strings.TrimSpace(title)
		}
		var trig map[string]any
		var summary string
		if json.Unmarshal([]byte(trigRaw), &trig) == nil {
			if s, ok := trig["summary"].(string); ok {
				summary = s
			}
		}
		itemID := string(memory.NewID())
		created = workspace.Item{
			ID:        itemID,
			Kind:      "task",
			Version:   1,
			Status:    "todo",
			Title:     taskTitle,
			Body:      summary,
			CreatedAt: now.Format(time.RFC3339),
			UpdatedAt: now.Format(time.RFC3339),
		}
		if err := ensureOwnerTx(ctx, tx, ownerStr); err != nil {
			return err
		}
		if err := itemstore.SaveItem(ctx, tx, scope, created); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
UPDATE memory_patterns
SET action_item_id = $3::uuid, state = 'confirmed', updated_at = now()
WHERE owner_id = $1 AND id = $2::uuid`, ownerStr, insightID, itemID); err != nil {
			return err
		}
		changesJSON, _ := json.Marshal([]map[string]any{{
			"kind":      "insight_promote_task",
			"insightId": insightID,
			"itemId":    itemID,
		}})
		_, err := tx.Exec(ctx, `INSERT INTO action_log (owner_id, id, source, summary, changes, expired_at) VALUES ($1, $2, 'command', $3, $4, now())`,
			ownerStr, string(memory.NewID()), graphintel.FormatInsightTaskAction(taskTitle), changesJSON)
		return err
	})
	if err != nil {
		return ins, created, err
	}
	list, _ := s.listInsights(ctx, scope, "confirmed", insightID)
	for _, it := range list {
		if it.ID == insightID {
			ins = it
			break
		}
	}
	return ins, created, nil
}

// CorrectGraphRelation lets the owner directly delete (soft-undo), confirm, reverse, or update
// a property-graph relation edge by its stable id, feeding negative tombstones back to the AI weaver.
func (s *State) CorrectGraphRelation(ctx context.Context, scope memory.Scope, edgeID, action, relationType, label, validTo string) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	if !memory.ID(edgeID).Valid() {
		return memory.ErrInvalid
	}
	ownerStr := string(scope.OwnerID)
	act := strings.ToLower(strings.TrimSpace(action))

	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var fromID, toID, curRel, curLabel, fromKind, toKind string
		var undoneAt *time.Time
		if err := tx.QueryRow(ctx, `
SELECT er.from_entity_id::text, er.to_entity_id::text, er.relation_type, er.label, er.undone_at,
  coalesce(ev1.entity_type, ''), coalesce(ev2.entity_type, '')
FROM entity_relations er
LEFT JOIN owner_memory_records r1 ON (r1.owner_id, r1.id) = (er.owner_id, er.from_entity_id) AND r1.state = 'active'
LEFT JOIN entity_versions ev1 ON r1.id IS NOT NULL AND (ev1.owner_id, ev1.entity_id, ev1.version) = (r1.owner_id, r1.id, r1.version)
LEFT JOIN owner_memory_records r2 ON (r2.owner_id, r2.id) = (er.owner_id, er.to_entity_id) AND r2.state = 'active'
LEFT JOIN entity_versions ev2 ON r2.id IS NOT NULL AND (ev2.owner_id, ev2.entity_id, ev2.version) = (r2.owner_id, r2.id, r2.version)
WHERE er.owner_id = $1 AND er.id = $2::uuid`, ownerStr, edgeID).Scan(&fromID, &toID, &curRel, &curLabel, &undoneAt, &fromKind, &toKind); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return memory.ErrNotFound
			}
			return err
		}
		if undoneAt != nil && act != "delete" && act != "undo" && act != "reject" {
			return memory.ErrNotFound
		}
		switch act {
		case "delete", "undo", "reject":
			if _, err := tx.Exec(ctx, `
UPDATE entity_relations
SET undone_at = now(), updated_at = now()
WHERE owner_id = $1 AND id = $2::uuid`, ownerStr, edgeID); err != nil {
				return err
			}
		case "confirm":
			if _, err := tx.Exec(ctx, `
UPDATE entity_relations
SET epistemic_tier = 'fact', origin = 'manual', updated_at = now()
WHERE owner_id = $1 AND id = $2::uuid AND undone_at IS NULL`, ownerStr, edgeID); err != nil {
				return err
			}
		case "update":
			nextRel := curRel
			if strings.TrimSpace(relationType) != "" {
				p, ok := graphintel.NormalizePredicate(relationType)
				if !ok {
					return memory.ErrInvalid
				}
				nextRel = p
			}
			if fromKind != "" && toKind != "" && !graphintel.ValidPredicateSignature(fromKind, toKind, nextRel) {
				return memory.ErrInvalid
			}
			nextLabel := strings.TrimSpace(label)
			if nextLabel == "" {
				nextLabel = curLabel
			}
			var vtArg any
			if strings.TrimSpace(validTo) != "" {
				t, err := time.Parse("2006-01-02", strings.TrimSpace(validTo))
				if err != nil {
					return memory.ErrInvalid
				}
				vtArg = t
			}
			if nextRel != curRel {
				if _, err := tx.Exec(ctx, `UPDATE entity_relations SET undone_at = now(), updated_at = now() WHERE owner_id = $1 AND id = $2::uuid`, ownerStr, edgeID); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `
INSERT INTO entity_relations (
  owner_id, from_entity_id, to_entity_id, relation_type, epistemic_tier, label,
  confidence, origin, valid_to, undone_at, updated_at
) VALUES ($1, $2::uuid, $3::uuid, $4, 'fact', $5, 1.0, 'manual', $6, NULL, now())
ON CONFLICT (owner_id, from_entity_id, to_entity_id, relation_type) DO UPDATE SET
  epistemic_tier = 'fact', origin = 'manual', label = EXCLUDED.label, valid_to = EXCLUDED.valid_to, undone_at = NULL, updated_at = now()`,
					ownerStr, fromID, toID, nextRel, nextLabel, vtArg); err != nil {
					return err
				}
			} else {
				if _, err := tx.Exec(ctx, `
UPDATE entity_relations
SET epistemic_tier = 'fact', origin = 'manual', label = $3, valid_to = $4, updated_at = now()
WHERE owner_id = $1 AND id = $2::uuid AND undone_at IS NULL`, ownerStr, edgeID, nextLabel, vtArg); err != nil {
					return err
				}
			}
		case "reverse":
			if fromKind != "" && toKind != "" && !graphintel.ValidPredicateSignature(toKind, fromKind, curRel) {
				return memory.ErrInvalid
			}
			if _, err := tx.Exec(ctx, `UPDATE entity_relations SET undone_at = now(), updated_at = now() WHERE owner_id = $1 AND id = $2::uuid`, ownerStr, edgeID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
INSERT INTO entity_relations (
  owner_id, from_entity_id, to_entity_id, relation_type, epistemic_tier, label,
  confidence, origin, undone_at, updated_at
) VALUES ($1, $2::uuid, $3::uuid, $4, 'fact', $5, 1.0, 'manual', NULL, now())
ON CONFLICT (owner_id, from_entity_id, to_entity_id, relation_type) DO UPDATE SET
  epistemic_tier = 'fact', origin = 'manual', label = EXCLUDED.label, undone_at = NULL, updated_at = now()`,
				ownerStr, toID, fromID, curRel, curLabel); err != nil {
				return err
			}
		default:
			return memory.ErrInvalid
		}
		if err := ensureOwnerTx(ctx, tx, ownerStr); err != nil {
			return err
		}
		changesJSON, _ := json.Marshal([]map[string]any{{
			"kind":   "graph_relation_" + act,
			"edgeId": edgeID,
		}})
		_, err := tx.Exec(ctx, `INSERT INTO action_log (owner_id, id, source, summary, changes, expired_at) VALUES ($1, $2, 'command', $3, $4, now())`,
			ownerStr, string(memory.NewID()), graphintel.FormatRelationCorrectionAction(act), changesJSON)
		return err
	})
}
