package statestore

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

// LoadDetectiveDataset assembles the complete read-only dataset required by all 6 zero-LLM
// criminological and behavioral miners (including pgvector centroids and conflict pairs).
func (s *State) LoadDetectiveDataset(ctx context.Context, owner memory.ID, now time.Time) (graphintel.DetectiveDataset, error) {
	ds := graphintel.DetectiveDataset{
		Now:              now,
		ActivityByEntity: map[string][]graphintel.EntityActivityPoint{},
		DismissedKeys:    map[string]bool{},
		KindFeedback:     map[string]graphintel.FeedbackStats{},
	}
	ownerStr := string(owner)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		snap, err := s.loadFullGraphSnapshotCachedTx(ctx, tx, ownerStr, false, "")
		if err != nil {
			return err
		}
		sensFilter, err := LoadGraphSensitivityFilterTx(ctx, tx, owner)
		if err != nil {
			return err
		}
		blockedEntitySet, err := ComputeBlockedEntitySetTx(ctx, tx, ownerStr, sensFilter)
		if err != nil {
			return err
		}
		blockedConns := sensFilter.BlockedConnectorsSlice()
		blockedCats := sensFilter.BlockedCategoriesSlice()
		blockedEnts := make([]string, 0, len(blockedEntitySet))
		for id := range blockedEntitySet {
			blockedEnts = append(blockedEnts, id)
		}

		if len(blockedEntitySet) == 0 {
			ds.Nodes = snap.topoNodes
			ds.Edges = snap.allEdges
		} else {
			allowedKeys := make(map[string]bool, len(snap.topoNodes))
			for _, n := range snap.topoNodes {
				if blockedEntitySet[n.EntityID] {
					continue
				}
				ds.Nodes = append(ds.Nodes, n)
				allowedKeys[n.Key] = true
			}
			for _, e := range snap.allEdges {
				if allowedKeys[e.Source] && allowedKeys[e.Target] {
					ds.Edges = append(ds.Edges, e)
				}
			}
		}

		history, err := detectiveHistoryTx(ctx, tx, ownerStr, now, false)
		if err != nil {
			return err
		}
		for _, h := range history {
			if h.State != "active" && h.DedupeKey != "" {
				ds.DismissedKeys[h.DedupeKey] = true
			}
			// SQL returns only the key for resolutions older than the history window.
			if h.State == "resolved" && h.Evidence == nil {
				continue
			}
			ds.ExistingInsights = append(ds.ExistingInsights, h)
			fb := ds.KindFeedback[h.Kind]
			switch h.State {
			case "dismissed":
				fb.Dismissed++
			case "confirmed":
				fb.Confirmed++
			}
			ds.KindFeedback[h.Kind] = fb
		}

		// Dated activity points per entity across active current claims.
		aRows, err := tx.Query(ctx, `
WITH current_claims AS MATERIALIZED (
  SELECT r.id AS claim_id, r.version AS claim_version, c.subject_id, c.nature, c.category, c.memory_layer,
    coalesce(c.value #>> '{}', '') AS text, coalesce(rv.expressed_at, r.updated_at) AS ts
  FROM owner_memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
    AND (cardinality($2::text[]) = 0 OR NOT (c.category = ANY($2::text[])))
    AND (cardinality($3::text[]) = 0 OR NOT EXISTS (
      SELECT 1 FROM evidence es
      JOIN sources ss ON (ss.owner_id, ss.id) = (es.owner_id, es.source_id)
      WHERE es.owner_id = r.owner_id AND es.target_id = r.id AND es.target_version = r.version
        AND ss.connector = ANY($3::text[])
    ))
    AND (cardinality($4::uuid[]) = 0 OR (
      (c.subject_id IS NULL OR NOT (c.subject_id = ANY($4::uuid[])))
      AND NOT EXISTS (
        SELECT 1 FROM claim_mentions cmx
        WHERE cmx.owner_id = r.owner_id AND cmx.claim_id = r.id AND cmx.claim_version = r.version
          AND cmx.entity_id = ANY($4::uuid[])
      )
    ))
),
claim_src AS MATERIALIZED (
  SELECT DISTINCT ON (c.claim_id) c.claim_id, e.source_id::text AS source_id,
    coalesce(s.connector, '') AS connector, coalesce(sv.title, '') AS title
  FROM current_claims c
  JOIN evidence e ON (e.owner_id, e.target_id, e.target_version) = ($1, c.claim_id, c.claim_version)
  LEFT JOIN sources s ON (s.owner_id, s.id) = ($1, e.source_id)
  LEFT JOIN source_versions sv ON (sv.owner_id, sv.source_id, sv.version) = ($1, e.source_id, e.source_version)
  ORDER BY c.claim_id, e.id
),
links AS (
  SELECT c.claim_id, c.claim_version, cm.entity_id, c.nature, c.category, c.memory_layer, c.text, c.ts
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version)
  UNION
  SELECT c.claim_id, c.claim_version, c.subject_id AS entity_id, c.nature, c.category, c.memory_layer, c.text, c.ts
  FROM current_claims c
  WHERE c.subject_id IS NOT NULL
)
SELECT l.entity_id::text, l.claim_id::text, l.claim_version, coalesce(cs.source_id, ''), coalesce(cs.connector, ''),
  l.nature, l.category, l.memory_layer, l.text, coalesce(cs.title, ''), l.ts
FROM links l
LEFT JOIN claim_src cs ON cs.claim_id = l.claim_id
WHERE (cardinality($4::uuid[]) = 0 OR NOT (l.entity_id = ANY($4::uuid[])))
ORDER BY l.ts DESC`, ownerStr, blockedCats, blockedConns, blockedEnts)
		if err != nil {
			return err
		}
		for aRows.Next() {
			var eid string
			var pt graphintel.EntityActivityPoint
			if err := aRows.Scan(&eid, &pt.ClaimID, &pt.ClaimVersion, &pt.SourceID, &pt.Connector, &pt.Nature, &pt.Category, &pt.MemoryLayer, &pt.Text, &pt.SourceTitle, &pt.At); err != nil {
				aRows.Close()
				return err
			}
			if len(ds.ActivityByEntity[eid]) < 240 {
				ds.ActivityByEntity[eid] = append(ds.ActivityByEntity[eid], pt)
			}
		}
		if err := aRows.Err(); err != nil {
			aRows.Close()
			return err
		}
		aRows.Close()

		// Work items for Say-Do Gap detection.
		wRows, err := tx.Query(ctx, `
SELECT id::text, title, kind, status, coalesce(project_id::text, ''), updated_at
FROM work_items
WHERE owner_id = $1`, ownerStr)
		if err != nil {
			return err
		}
		for wRows.Next() {
			var wi graphintel.WorkItemActivity
			if err := wRows.Scan(&wi.ItemID, &wi.Title, &wi.Kind, &wi.Status, &wi.ProjectID, &wi.UpdatedAt); err != nil {
				wRows.Close()
				return err
			}
			ds.WorkItems = append(ds.WorkItems, wi)
		}
		wRows.Close()

		// Upcoming / recently expired deadlines linked to entities.
		dlRows, err := tx.Query(ctx, `
SELECT d.claim_id::text, d.title, d.at,
  coalesce((SELECT e.source_id::text FROM evidence e WHERE e.owner_id = d.owner_id AND e.target_id = d.claim_id AND e.target_version = d.claim_version LIMIT 1), ''),
  coalesce((SELECT array_agg(DISTINCT cm.entity_id::text) FROM claim_mentions cm WHERE cm.owner_id = d.owner_id AND cm.claim_id = d.claim_id AND cm.claim_version = d.claim_version), ARRAY[]::text[])
FROM deadlines d
JOIN owner_memory_records r ON (r.owner_id, r.id, r.version) = (d.owner_id, d.claim_id, d.claim_version)
JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (d.owner_id, d.claim_id, d.claim_version)
WHERE d.owner_id = $1 AND r.state = 'active' AND cl.retired = ''
  AND d.at IS NOT NULL AND d.at >= $2 AND d.at <= $3
  AND NOT (coalesce(c.scope->>'deadline_completed', 'false') = 'true' AND c.scope->>'deadline_completed_version' = c.version::text)
  AND (cardinality($4::text[]) = 0 OR NOT (c.category = ANY($4::text[])))
  AND (cardinality($5::text[]) = 0 OR NOT EXISTS (
    SELECT 1 FROM evidence es
    JOIN sources ss ON (ss.owner_id, ss.id) = (es.owner_id, es.source_id)
    WHERE es.owner_id = d.owner_id AND es.target_id = d.claim_id AND es.target_version = d.claim_version
      AND ss.connector = ANY($5::text[])
  ))
  AND (cardinality($6::uuid[]) = 0 OR (
    (c.subject_id IS NULL OR NOT (c.subject_id = ANY($6::uuid[])))
    AND NOT EXISTS (
      SELECT 1 FROM claim_mentions cmx
      WHERE cmx.owner_id = d.owner_id AND cmx.claim_id = d.claim_id AND cmx.claim_version = d.claim_version
        AND cmx.entity_id = ANY($6::uuid[])
    )
  ))`,
			ownerStr, now.AddDate(0, 0, -3), now.AddDate(0, 0, 15), blockedCats, blockedConns, blockedEnts)
		if err != nil {
			return err
		}
		for dlRows.Next() {
			var dl graphintel.DeadlineHint
			if err := dlRows.Scan(&dl.ClaimID, &dl.Title, &dl.At, &dl.SourceID, &dl.EntityIDs); err != nil {
				dlRows.Close()
				return err
			}
			ds.Deadlines = append(ds.Deadlines, dl)
		}
		if err := dlRows.Err(); err != nil {
			dlRows.Close()
			return err
		}
		dlRows.Close()

		// Entity pgvector centroids for cross-community Semantic Dark Bridges.
		centRows, cErr := tx.Query(ctx, `
WITH active_model AS (
  SELECT model, dimensions
  FROM embeddings e JOIN owner_memory_records r ON (r.owner_id,r.id)=(e.owner_id,e.record_id)
  WHERE e.owner_id = $1
  GROUP BY model, dimensions
  ORDER BY count(*) DESC
  LIMIT 1
),
ent_claims AS (
  SELECT cm.entity_id, r.id AS claim_id, r.version AS claim_version
  FROM claim_mentions cm
  JOIN owner_memory_records r ON (r.owner_id, r.id, r.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  WHERE cm.owner_id = $1 AND r.state = 'active' AND cl.retired = ''
    AND (cardinality($2::text[]) = 0 OR NOT (c.category = ANY($2::text[])))
    AND (cardinality($3::text[]) = 0 OR NOT EXISTS (
      SELECT 1 FROM evidence es JOIN sources ss ON (ss.owner_id, ss.id) = (es.owner_id, es.source_id)
      WHERE es.owner_id = r.owner_id AND es.target_id = r.id AND es.target_version = r.version AND ss.connector = ANY($3::text[])
    ))
    AND (cardinality($4::uuid[]) = 0 OR NOT (cm.entity_id = ANY($4::uuid[])))
  UNION
  SELECT c.subject_id AS entity_id, r.id AS claim_id, r.version AS claim_version
  FROM claim_revisions c
  JOIN owner_memory_records r ON (r.owner_id, r.id, r.version) = (c.owner_id, c.claim_id, c.version)
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  WHERE c.owner_id = $1 AND c.subject_id IS NOT NULL AND r.state = 'active' AND cl.retired = ''
    AND (cardinality($2::text[]) = 0 OR NOT (c.category = ANY($2::text[])))
    AND (cardinality($3::text[]) = 0 OR NOT EXISTS (
      SELECT 1 FROM evidence es JOIN sources ss ON (ss.owner_id, ss.id) = (es.owner_id, es.source_id)
      WHERE es.owner_id = r.owner_id AND es.target_id = r.id AND es.target_version = r.version AND ss.connector = ANY($3::text[])
    ))
    AND (cardinality($4::uuid[]) = 0 OR NOT (c.subject_id = ANY($4::uuid[])))
)
SELECT ec.entity_id::text, count(DISTINCT ec.claim_id), avg(e.embedding)::text
FROM ent_claims ec
JOIN active_model am ON true
JOIN embeddings e ON (e.owner_id, e.record_id, e.record_version, e.model) = ($1, ec.claim_id, ec.claim_version, am.model)
GROUP BY ec.entity_id
HAVING count(DISTINCT ec.claim_id) >= 2
ORDER BY count(DISTINCT ec.claim_id) DESC
LIMIT 160`, ownerStr, blockedCats, blockedConns, blockedEnts)
		if cErr != nil {
			return cErr
		}
		for centRows.Next() {
			var eid, vecText string
			var cnt int
			if err := centRows.Scan(&eid, &cnt, &vecText); err != nil {
				centRows.Close()
				return err
			}
			if vec := parsePGVector(vecText); len(vec) > 0 {
				ds.Centroids = append(ds.Centroids, graphintel.EntityCentroid{
					EntityID:   eid,
					ClaimCount: cnt,
					Vector:     vec,
				})
			}
		}
		if err := centRows.Err(); err != nil {
			centRows.Close()
			return err
		}
		centRows.Close()

		// High-similarity active rule/goal/decision claim pairs for conflict detection.
		confRows, cfErr := tx.Query(ctx, `
WITH active_model AS (
  SELECT model
  FROM embeddings e JOIN owner_memory_records r ON (r.owner_id,r.id)=(e.owner_id,e.record_id)
  WHERE e.owner_id = $1
  GROUP BY model
  ORDER BY count(*) DESC
  LIMIT 1
),
rules_goals AS (
  SELECT r.id, r.version, coalesce(c.value #>> '{}', '') AS text,
    coalesce(rv.expressed_at, r.updated_at) AS ts,
    c.subject_id,
    e.embedding,
    coalesce((SELECT ev.source_id::text FROM evidence ev WHERE ev.owner_id = r.owner_id AND ev.target_id = r.id AND ev.target_version = r.version LIMIT 1), '') AS source_id
  FROM owner_memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  JOIN active_model am ON true
  JOIN embeddings e ON (e.owner_id, e.record_id, e.record_version, e.model) = (r.owner_id, r.id, r.version, am.model)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND (c.category IN ('rule', 'goal') OR c.nature = 'decision')
    AND (cardinality($2::text[]) = 0 OR NOT (c.category = ANY($2::text[])))
    AND (cardinality($3::text[]) = 0 OR NOT EXISTS (
      SELECT 1 FROM evidence es JOIN sources ss ON (ss.owner_id, ss.id) = (es.owner_id, es.source_id)
      WHERE es.owner_id = r.owner_id AND es.target_id = r.id AND es.target_version = r.version AND ss.connector = ANY($3::text[])
    ))
    AND (cardinality($4::uuid[]) = 0 OR (
      (c.subject_id IS NULL OR NOT (c.subject_id = ANY($4::uuid[])))
      AND NOT EXISTS (
        SELECT 1 FROM claim_mentions cmx
        WHERE cmx.owner_id = r.owner_id AND cmx.claim_id = r.id AND cmx.claim_version = r.version AND cmx.entity_id = ANY($4::uuid[])
      )
    ))
  ORDER BY ts DESC
  LIMIT 80
)
SELECT a.id::text, a.source_id, a.text, to_char(a.ts AT TIME ZONE 'UTC', 'YYYY-MM-DD'),
  b.id::text, b.source_id, b.text, to_char(b.ts AT TIME ZONE 'UTC', 'YYYY-MM-DD'),
  coalesce(a.subject_id::text, ''),
  1.0 - (a.embedding <=> b.embedding) AS sim
FROM rules_goals a
JOIN rules_goals b ON a.id < b.id
WHERE (a.embedding <=> b.embedding) < 0.24
  AND a.text <> b.text
ORDER BY sim DESC
LIMIT 12`, ownerStr, blockedCats, blockedConns, blockedEnts)
		if cfErr != nil {
			return cfErr
		}
		for confRows.Next() {
			var cp graphintel.ConflictPairInput
			if err := confRows.Scan(&cp.ClaimAID, &cp.SourceAID, &cp.TextA, &cp.DateA, &cp.ClaimBID, &cp.SourceBID, &cp.TextB, &cp.DateB, &cp.EntityID, &cp.Similarity); err != nil {
				confRows.Close()
				return err
			}
			ds.ConflictPairs = append(ds.ConflictPairs, cp)
		}
		if err := confRows.Err(); err != nil {
			confRows.Close()
			return err
		}
		confRows.Close()
		return nil
	})
	return ds, err
}

// The read snapshot retains older resolved keys without loading their evidence.
// The save snapshot locks matching rows so feedback cannot change the target during the write.
func detectiveHistoryTx(ctx context.Context, tx pgx.Tx, owner string, now time.Time, lock bool) ([]graphintel.ExistingInsightSummary, error) {
	query := `
SELECT id::text, kind, state, coalesce(entity_id::text, ''), coalesce(secondary_entity_id::text, ''),
       dedupe_key, coalesce(metrics_json->>'expiryDate', ''),
       CASE WHEN state IN ('active', 'confirmed', 'dismissed') OR coalesce(resolved_at, updated_at) >= $2
            THEN evidence_refs END
FROM memory_patterns
WHERE owner_id = $1 AND (state IN ('active', 'confirmed', 'dismissed')
  OR (state = 'resolved' AND (dedupe_key <> '' OR coalesce(resolved_at, updated_at) >= $2))
  OR ($3 AND dedupe_key <> ''))
ORDER BY updated_at DESC, id`
	if lock {
		query += " FOR UPDATE"
	}
	rows, err := tx.Query(ctx, query, owner, now.AddDate(0, 0, -14), lock)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var history []graphintel.ExistingInsightSummary
	for rows.Next() {
		var h graphintel.ExistingInsightSummary
		if err := rows.Scan(&h.ID, &h.Kind, &h.State, &h.EntityID, &h.SecondaryEntityID,
			&h.DedupeKey, &h.ExpiryDate, &h.Evidence); err != nil {
			return nil, err
		}
		history = append(history, h)
	}
	return history, rows.Err()
}

func saveDetectiveTx(ctx context.Context, tx pgx.Tx, ownerStr string, items []graphintel.VerifiedInsight) (saved int, linked int, err error) {
	// Manual and queued scans can both finish with different keys for the same event.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "detective:"+ownerStr); err != nil {
		return 0, 0, err
	}
	// Auto-resolve stale silence_cliff insights whose primary entity received newer active claims
	// (either via claim_mentions or claim_revisions.subject_id). Never swallow errors inside a PG tx.
	if _, err = tx.Exec(ctx, `
UPDATE memory_patterns p
SET state = 'resolved', resolved_at = now(), resolved_reason = 'new_entity_activity', updated_at = now()
WHERE p.owner_id = $1 AND p.kind = 'silence_cliff' AND p.state = 'active' AND p.entity_id IS NOT NULL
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
  )`, ownerStr); err != nil {
		return 0, 0, err
	}

	if len(items) == 0 {
		return 0, 0, nil
	}
	history, err := detectiveHistoryTx(ctx, tx, ownerStr, time.Now().UTC(), true)
	if err != nil {
		return 0, 0, err
	}
	for _, item := range items {
		c := item.Candidate
		target, skip := c.SaveTarget(history)
		if skip {
			continue
		}
		if target == nil {
			history = append(history, graphintel.ExistingInsightSummary{ID: string(memory.NewID())})
			target = &history[len(history)-1]
		}
		var e1, e2 any
		if memory.ID(c.EntityID).Valid() {
			e1 = c.EntityID
		}
		if memory.ID(c.SecondaryEntityID).Valid() {
			e2 = c.SecondaryEntityID
		}
		triggerJSON, _ := json.Marshal(map[string]any{
			"summary":   item.Summary,
			"headline":  c.Headline,
			"edgeLabel": item.EdgeLabel,
		})
		metricsJSON, _ := json.Marshal(c.Metrics)
		evJSON, _ := json.Marshal(c.Evidence)
		winDays := max(1, c.WindowDays)

		tag, execErr := tx.Exec(ctx, `
INSERT INTO memory_patterns (
  owner_id, id, kind, title, trigger_json, action_text,
  entity_id, secondary_entity_id, sample_count, window_days,
  confidence, state, evidence_refs, dedupe_key, metrics_json, counterexample_count,
  created_at, updated_at
)
VALUES (
  $1, $15::uuid, $2, $3, $4::jsonb, $5,
  $6::uuid, $7::uuid, $8, $9,
  $10, 'active', $11::jsonb, $12, $13::jsonb, $14,
  now(), now()
)
ON CONFLICT (owner_id, id) DO UPDATE SET
  dedupe_key = EXCLUDED.dedupe_key,
  entity_id = EXCLUDED.entity_id,
  secondary_entity_id = EXCLUDED.secondary_entity_id,
  window_days = EXCLUDED.window_days,
  title = EXCLUDED.title,
  trigger_json = EXCLUDED.trigger_json,
  action_text = EXCLUDED.action_text,
  sample_count = EXCLUDED.sample_count,
  confidence = EXCLUDED.confidence,
  evidence_refs = EXCLUDED.evidence_refs,
  metrics_json = EXCLUDED.metrics_json,
  counterexample_count = EXCLUDED.counterexample_count,
  updated_at = now()
WHERE memory_patterns.state = 'active' AND memory_patterns.kind = EXCLUDED.kind`,
			ownerStr, c.Kind, item.Title, string(triggerJSON), item.ActionHint,
			e1, e2, max(0, c.SampleCount), winDays,
			item.Confidence, string(evJSON), c.DedupeKey, string(metricsJSON), max(0, c.CounterexampleCount), target.ID)
		if execErr != nil {
			return saved, linked, execErr
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		saved++
		expiry, _ := c.Metrics["expiryDate"].(string)
		*target = graphintel.ExistingInsightSummary{
			ID: target.ID, Kind: c.Kind, State: "active", EntityID: c.EntityID, SecondaryEntityID: c.SecondaryEntityID,
			DedupeKey: c.DedupeKey, ExpiryDate: expiry, Evidence: c.Evidence,
		}

		if item.LinkEntities && memory.ID(c.EntityID).Valid() && memory.ID(c.SecondaryEntityID).Valid() {
			cJSON, _ := json.Marshal(item.EvidenceClaimIDs)
			sJSON, _ := json.Marshal(item.EvidenceSourceIDs)
			propMap := map[string]any{
				"insightKind":         c.Kind,
				"dedupeKey":           c.DedupeKey,
				"sampleCount":         c.SampleCount,
				"counterexampleCount": c.CounterexampleCount,
			}
			for k, v := range c.Metrics {
				propMap[k] = v
			}
			pJSON, _ := json.Marshal(propMap)
			_, rErr := tx.Exec(ctx, `
INSERT INTO entity_relations (
  owner_id, from_entity_id, to_entity_id, relation_type, epistemic_tier, label,
  confidence, origin, evidence_note, evidence_claim_ids, evidence_source_ids,
  properties, undone_at, updated_at
)
VALUES ($1, $2::uuid, $3::uuid, 'hypothesized_link', 'hypothesis', $4, $5, 'detective', $6, $7::jsonb, $8::jsonb, $9::jsonb, NULL, now())
ON CONFLICT (owner_id, from_entity_id, to_entity_id, relation_type)
DO UPDATE SET
  label = CASE WHEN entity_relations.origin = 'detective' THEN EXCLUDED.label ELSE entity_relations.label END,
  confidence = GREATEST(entity_relations.confidence, EXCLUDED.confidence),
  evidence_claim_ids = COALESCE(
    (SELECT jsonb_agg(DISTINCT v) FROM (
      SELECT jsonb_array_elements_text(entity_relations.evidence_claim_ids) AS v
      UNION
      SELECT jsonb_array_elements_text(EXCLUDED.evidence_claim_ids) AS v
    ) s),
    '[]'::jsonb
  ),
  evidence_source_ids = COALESCE(
    (SELECT jsonb_agg(DISTINCT v) FROM (
      SELECT jsonb_array_elements_text(entity_relations.evidence_source_ids) AS v
      UNION
      SELECT jsonb_array_elements_text(EXCLUDED.evidence_source_ids) AS v
    ) s),
    '[]'::jsonb
  ),
  properties = entity_relations.properties || EXCLUDED.properties,
  updated_at = now()
WHERE entity_relations.undone_at IS NULL`,
				ownerStr, c.EntityID, c.SecondaryEntityID, item.EdgeLabel, item.Confidence,
				item.Title, string(cJSON), string(sJSON), string(pJSON))
			if rErr != nil {
				return saved, linked, rErr
			}
			linked++
		}
	}
	return saved, linked, nil
}

func (s *State) SaveDetectiveInsights(ctx context.Context, owner memory.ID, items []graphintel.VerifiedInsight) (int, int, error) {
	var saved, linked int
	err := kernel.BackgroundResultTx(ctx, s.Pool, owner, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		saved, linked, e = saveDetectiveTx(ctx, tx, string(owner), items)
		return e
	})
	return saved, linked, err
}

func (s *State) SaveDetectiveJobInsights(ctx context.Context, job worker.Job, items []graphintel.VerifiedInsight) error {
	return kernel.BackgroundResultTx(ctx, s.Pool, job.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, job); err != nil {
			return err
		}
		if _, _, err := saveDetectiveTx(ctx, tx, string(job.OwnerID), items); err != nil {
			return err
		}
		if err := kernel.DiscardPaidResult(ctx, tx, job); err != nil {
			return err
		}
		return kernel.Acknowledge(ctx, tx, job)
	})
}

func (s *State) FinishEmptyDetectiveJob(ctx context.Context, job worker.Job) error {
	return kernel.BackgroundResultTx(ctx, s.Pool, job.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, job); err != nil {
			return err
		}
		return kernel.Acknowledge(ctx, tx, job)
	})
}

func (s *State) DiscardDetectiveJobResult(ctx context.Context, job worker.Job) error {
	return kernel.BackgroundResultTx(ctx, s.Pool, job.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, job); err != nil {
			return err
		}
		return kernel.DiscardPaidResult(ctx, tx, job)
	})
}

func parsePGVector(raw string) []float64 {
	s := strings.TrimSpace(raw)
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return nil
	}
	parts := strings.Split(s[1:len(s)-1], ",")
	out := make([]float64, 0, len(parts))
	for _, p := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return nil
		}
		out = append(out, v)
	}
	return out
}
