package statestore

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

// SyncSelectorsForOwner deterministically extracts hard selectors (email addresses/domains,
// Gmail threads, course codes, URL hosts) and persists selector-backed edges with zero LLM cost.
func (s *State) SyncSelectorsForOwner(ctx context.Context, owner memory.ID) (int, error) {
	if !owner.Valid() {
		return 0, memory.ErrInvalid
	}
	ownerStr := string(owner)
	var entities []graphintel.EntityRef
	var sources []graphintel.SourceHeaderCandidate

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		eRows, err := tx.Query(ctx, `
SELECT er.id::text, ev.entity_type, ev.name,
  coalesce((SELECT jsonb_agg(a.alias) FROM aliases a WHERE a.owner_id = er.owner_id AND a.entity_id = er.id AND a.entity_version = er.version), '[]'::jsonb)
FROM owner_memory_records er
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE er.owner_id = $1 AND er.kind = 'entity' AND er.state = 'active'
  AND ev.entity_type IN ('area','project','organization','person','place','topic')
  AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = er.owner_id AND m.merged_id = er.id AND m.undone_at IS NULL)`, ownerStr)
		if err != nil {
			return err
		}
		for eRows.Next() {
			var e graphintel.EntityRef
			var alRaw []byte
			if err := eRows.Scan(&e.ID, &e.Kind, &e.Name, &alRaw); err != nil {
				eRows.Close()
				return err
			}
			_ = json.Unmarshal(alRaw, &e.Aliases)
			entities = append(entities, e)
		}
		if err := eRows.Err(); err != nil {
			eRows.Close()
			return err
		}
		eRows.Close()

		sRows, err := tx.Query(ctx, `
WITH recent_sources AS (
  SELECT s.id, s.connector, sv.version, coalesce(sv.title, '') AS title, left(sv.body, 4000) AS body,
    coalesce(sc.conversation_key, '') AS conv_key
  FROM sources s
  JOIN owner_memory_records r ON (r.owner_id, r.id) = (s.owner_id, s.id)
  JOIN source_versions sv ON (sv.owner_id, sv.source_id, sv.version) = (r.owner_id, r.id, r.version)
  LEFT JOIN source_contexts sc ON (sc.owner_id, sc.source_id, sc.source_version) = (r.owner_id, r.id, r.version)
  WHERE s.owner_id = $1 AND r.state = 'active'
  ORDER BY (s.connector IN ('gmail', 'email-import', 'email_imap')) DESC, r.updated_at DESC
  LIMIT 600
),
src_entities AS (
  SELECT e.source_id, array_agg(DISTINCT ent_id::text) AS entity_ids
  FROM (
    SELECT e.source_id, cm.entity_id AS ent_id
    FROM evidence e
    JOIN recent_sources rs ON rs.id = e.source_id
    JOIN owner_memory_records cr ON (cr.owner_id, cr.id, cr.version) = (e.owner_id, e.target_id, e.target_version)
    JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = (e.owner_id, cr.id, cr.version)
    WHERE e.owner_id = $1 AND cr.state = 'active'
    UNION
    SELECT e.source_id, c.subject_id AS ent_id
    FROM evidence e
    JOIN recent_sources rs ON rs.id = e.source_id
    JOIN owner_memory_records cr ON (cr.owner_id, cr.id, cr.version) = (e.owner_id, e.target_id, e.target_version)
    JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (e.owner_id, cr.id, cr.version)
    WHERE e.owner_id = $1 AND cr.state = 'active' AND c.subject_id IS NOT NULL
  ) e
  GROUP BY e.source_id
)
SELECT rs.id::text, rs.connector, rs.title, rs.body, rs.conv_key, coalesce(se.entity_ids, ARRAY[]::text[])
FROM recent_sources rs
LEFT JOIN src_entities se ON se.source_id = rs.id`, ownerStr)
		if err != nil {
			return err
		}
		for sRows.Next() {
			var sc graphintel.SourceHeaderCandidate
			if err := sRows.Scan(&sc.SourceID, &sc.Connector, &sc.Title, &sc.Body, &sc.ConversationKey, &sc.EntityIDs); err != nil {
				sRows.Close()
				return err
			}
			sources = append(sources, sc)
		}
		if err := sRows.Err(); err != nil {
			sRows.Close()
			return err
		}
		sRows.Close()
		return nil
	})
	if err != nil {
		return 0, err
	}

	selectors, rels := graphintel.ExtractSelectorsAndLinks(entities, sources)
	if len(selectors) == 0 && len(rels) == 0 {
		return 0, nil
	}

	written := 0
	err = kernel.BackgroundResultTx(ctx, s.Pool, owner, func(ctx context.Context, tx pgx.Tx) error {
		for _, sel := range selectors {
			var srcArg any
			if memory.ID(sel.SourceID).Valid() {
				srcArg = sel.SourceID
			}
			if _, err := tx.Exec(ctx, `
INSERT INTO entity_selectors (owner_id, entity_id, selector_kind, selector_value, source_id, confidence, updated_at)
VALUES ($1, $2::uuid, $3, $4, $5::uuid, $6, now())
ON CONFLICT (owner_id, entity_id, selector_kind, selector_value)
DO UPDATE SET confidence = GREATEST(entity_selectors.confidence, EXCLUDED.confidence),
  source_id = coalesce(entity_selectors.source_id, EXCLUDED.source_id),
  updated_at = now()
WHERE EXCLUDED.confidence > entity_selectors.confidence
   OR (entity_selectors.source_id IS NULL AND EXCLUDED.source_id IS NOT NULL)`, ownerStr, sel.EntityID, sel.SelectorKind, sel.SelectorValue, srcArg, sel.Confidence); err != nil {
				return err
			}
			written++
		}
		for _, r := range rels {
			srcJSON, _ := json.Marshal(r.SourceIDs)
			propsJSON, _ := json.Marshal(map[string]any{
				"selectorKind":  r.SelectorKind,
				"selectorValue": r.SelectorVal,
			})
			if _, err := tx.Exec(ctx, `
INSERT INTO entity_relations (
  owner_id, from_entity_id, to_entity_id, relation_type, epistemic_tier, label,
  confidence, origin, evidence_note, evidence_source_ids, properties, undone_at, updated_at
)
VALUES ($1, $2::uuid, $3::uuid, $4, 'selector', $5, $6, 'selector', $7, $8::jsonb, $9::jsonb, NULL, now())
ON CONFLICT (owner_id, from_entity_id, to_entity_id, relation_type)
DO UPDATE SET
  label = CASE WHEN entity_relations.origin IN ('manual', 'graph_weaver', 'extraction') AND entity_relations.label <> '' THEN entity_relations.label ELSE EXCLUDED.label END,
  confidence = GREATEST(entity_relations.confidence, EXCLUDED.confidence),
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
WHERE entity_relations.undone_at IS NULL
  AND (
    EXCLUDED.confidence > entity_relations.confidence
    OR NOT (entity_relations.evidence_source_ids @> EXCLUDED.evidence_source_ids)
    OR (entity_relations.origin = 'selector' AND entity_relations.label IS DISTINCT FROM EXCLUDED.label)
  )`,
				ownerStr, r.FromEntityID, r.ToEntityID, r.RelationType, r.Label,
				r.Confidence, r.SelectorKind+":"+r.SelectorVal, string(srcJSON), string(propsJSON)); err != nil {
				return err
			}
		}
		return nil
	})
	return written, err
}
