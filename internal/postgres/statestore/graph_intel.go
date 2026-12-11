package statestore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

var (
	_ graphintel.WeaveStore     = (*State)(nil)
	_ graphintel.DetectiveStore = (*State)(nil)
)

const (
	graphWeavePriority     = kernel.HandoverPriority + 2
	graphDetectivePriority = kernel.HandoverPriority + 3
	weaveMinInterval       = 3 * time.Minute
	detectiveMinInterval   = 12 * time.Hour
)

// EnqueueGraphWeaveTx schedules one incremental AI graph-weaving job when at
// least two unwoven entities with active claims exist and no weave job ran
// recently.
func EnqueueGraphWeaveTx(ctx context.Context, tx pgx.Tx, owner memory.ID, anchor memory.Ref, now time.Time) (int, error) {
	if !owner.Valid() || !anchor.ID.Valid() {
		return 0, nil
	}
	var installed bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('graph_weaver_state') IS NOT NULL").Scan(&installed); err != nil || !installed {
		return 0, err
	}
	var pendingOrRecent bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(
  SELECT 1 FROM memory_jobs
  WHERE owner_id = $1 AND stage LIKE 'memory.graph_weave:%'
    AND (state IN ('queued','leased') OR (state = 'done' AND updated_at > $2))
)`, string(owner), now.Add(-weaveMinInterval)).Scan(&pendingOrRecent); err != nil || pendingOrRecent {
		return 0, err
	}

	var claimCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM memory_records r
JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND cl.retired = ''`, string(owner)).Scan(&claimCount); err != nil || claimCount < 6 {
		return 0, err
	}

	var unwovenCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM (
  SELECT er.id
  FROM memory_records er
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
  LEFT JOIN graph_weaver_state ws ON (ws.owner_id, ws.entity_id) = (er.owner_id, er.id)
  WHERE er.owner_id = $1 AND er.kind = 'entity' AND er.state = 'active'
    AND ev.entity_type IN ('project','area','organization','person','place','topic')
    AND coalesce(ev.disambiguation->>'hidden_in_graph', 'false') <> 'true'
    AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = er.owner_id AND m.merged_id = er.id AND m.undone_at IS NULL)
    AND (ws.entity_id IS NULL OR ws.rule_version < $2 OR ws.woven_at < now() - interval '7 days')
    AND EXISTS (
      SELECT 1 FROM claim_mentions cm
      JOIN memory_records cr ON (cr.owner_id, cr.id, cr.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
      JOIN claims cl ON (cl.owner_id, cl.id) = (cr.owner_id, cr.id)
      WHERE cm.owner_id = er.owner_id AND cm.entity_id = er.id AND cr.state = 'active' AND cl.retired = ''
    )
  LIMIT 2
) sub`, string(owner), graphintel.WeaveRuleVersion).Scan(&unwovenCount); err != nil || unwovenCount < 2 {
		return 0, err
	}

	id := memory.NewID()
	_, err := tx.Exec(ctx, `INSERT INTO memory_jobs(id,owner_id,record_id,record_version,stage,priority,available_at)
VALUES($1,$2,$3,$4,$5,$6,$7)`,
		string(id), string(owner), string(anchor.ID), anchor.Version,
		fmt.Sprintf("%s:%d:%s", graphintel.WeaveStage, graphintel.WeaveRuleVersion, id),
		graphWeavePriority, now)
	if err != nil {
		return 0, err
	}
	return 1, nil
}

// EnqueueGraphDetectiveTx schedules one periodic criminological/behavioral detective pass
// (at most once every 12 hours when the owner has enough structured memories).
func EnqueueGraphDetectiveTx(ctx context.Context, tx pgx.Tx, owner memory.ID, anchor memory.Ref, now time.Time) (int, error) {
	if !owner.Valid() || !anchor.ID.Valid() {
		return 0, nil
	}
	var installed bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('graph_weaver_state') IS NOT NULL").Scan(&installed); err != nil || !installed {
		return 0, err
	}
	var pendingOrRecent bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(
  SELECT 1 FROM memory_jobs
  WHERE owner_id = $1 AND stage LIKE 'memory.graph_detective:%'
    AND (state IN ('queued','leased') OR (state = 'done' AND updated_at > $2))
)`, string(owner), now.Add(-detectiveMinInterval)).Scan(&pendingOrRecent); err != nil || pendingOrRecent {
		return 0, err
	}

	var claimCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM memory_records r
JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND cl.retired = ''`, string(owner)).Scan(&claimCount); err != nil || claimCount < 10 {
		return 0, err
	}

	id := memory.NewID()
	_, err := tx.Exec(ctx, `INSERT INTO memory_jobs(id,owner_id,record_id,record_version,stage,priority,available_at)
VALUES($1,$2,$3,$4,$5,$6,$7)`,
		string(id), string(owner), string(anchor.ID), anchor.Version,
		fmt.Sprintf("%s:%s", graphintel.DetectiveStage, id),
		graphDetectivePriority, now)
	if err != nil {
		return 0, err
	}
	return 1, nil
}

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
FROM memory_records er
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
  JOIN memory_records r ON (r.owner_id, r.id) = (s.owner_id, s.id)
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
    JOIN memory_records cr ON (cr.owner_id, cr.id, cr.version) = (e.owner_id, e.target_id, e.target_version)
    JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = (e.owner_id, cr.id, cr.version)
    WHERE e.owner_id = $1 AND cr.state = 'active'
    UNION
    SELECT e.source_id, c.subject_id AS ent_id
    FROM evidence e
    JOIN recent_sources rs ON rs.id = e.source_id
    JOIN memory_records cr ON (cr.owner_id, cr.id, cr.version) = (e.owner_id, e.target_id, e.target_version)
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
  updated_at = now()`, ownerStr, sel.EntityID, sel.SelectorKind, sel.SelectorValue, srcArg, sel.Confidence); err != nil {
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
  label = CASE WHEN entity_relations.origin IN ('manual', 'graph_weaver') AND entity_relations.label <> '' THEN entity_relations.label ELSE EXCLUDED.label END,
  confidence = GREATEST(entity_relations.confidence, EXCLUDED.confidence),
  evidence_source_ids = CASE WHEN jsonb_array_length(entity_relations.evidence_source_ids) = 0 THEN EXCLUDED.evidence_source_ids ELSE entity_relations.evidence_source_ids END,
  properties = entity_relations.properties || EXCLUDED.properties,
  updated_at = now()
WHERE entity_relations.undone_at IS NULL`,
				ownerStr, r.FromEntityID, r.ToEntityID, r.RelationType, r.Label,
				r.Confidence, r.SelectorKind+":"+r.SelectorVal, string(srcJSON), string(propsJSON)); err != nil {
				return err
			}
		}
		return nil
	})
	return written, err
}

// PrepareWeaveCluster picks one coherent cluster of related entities (either centered on
// focusKey or prioritizing unwoven/stale entities across the entire library) and builds
// the bounded deterministic JSON payload for the AI Graph Weaver.
func (s *State) PrepareWeaveCluster(ctx context.Context, owner memory.ID, focusKey string, maxEntities int) (graphintel.WeaveClusterData, bool, error) {
	var out graphintel.WeaveClusterData
	out.EntityHash = map[string]string{}
	if !owner.Valid() {
		return out, false, memory.ErrInvalid
	}
	if maxEntities <= 0 || maxEntities > graphintel.WeaveBatchMaxEntities {
		maxEntities = graphintel.WeaveBatchMaxEntities
	}
	ownerStr := string(owner)

	var found bool
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		// Load all active entities with their claim lists, aliases, selectors, and weaver watermarks.
		type entRow struct {
			id         string
			kind       string
			name       string
			parentName string
			aliases    []string
			selectors  []string
			claimIDs   []string
			wovenVer   int
			wovenHash  string
			wovenAt    *time.Time
		}
		entities := map[string]*entRow{}
		eRows, err := tx.Query(ctx, `
SELECT er.id::text, ev.entity_type, ev.name,
  coalesce((SELECT p.name FROM entity_relations rel JOIN memory_records pr ON (pr.owner_id, pr.id) = (rel.owner_id, rel.to_entity_id) AND pr.state = 'active' JOIN entity_versions p ON (p.owner_id, p.entity_id, p.version) = (pr.owner_id, pr.id, pr.version) WHERE rel.owner_id = er.owner_id AND rel.from_entity_id = er.id AND rel.undone_at IS NULL AND rel.relation_type IN ('belongs_to','part_of') LIMIT 1), ''),
  coalesce((SELECT jsonb_agg(a.alias) FROM aliases a WHERE a.owner_id = er.owner_id AND a.entity_id = er.id AND a.entity_version = er.version), '[]'::jsonb),
  coalesce((SELECT jsonb_agg(es.selector_kind || ':' || es.selector_value) FROM entity_selectors es WHERE es.owner_id = er.owner_id AND es.entity_id = er.id), '[]'::jsonb),
  coalesce(ws.rule_version, 0),
  coalesce(ws.input_hash, ''),
  ws.woven_at
FROM memory_records er
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
LEFT JOIN graph_weaver_state ws ON (ws.owner_id, ws.entity_id) = (er.owner_id, er.id)
WHERE er.owner_id = $1 AND er.kind = 'entity' AND er.state = 'active'
  AND ev.entity_type IN ('project','area','organization','person','place','topic')
  AND coalesce(ev.disambiguation->>'hidden_in_graph', 'false') <> 'true'
  AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = er.owner_id AND m.merged_id = er.id AND m.undone_at IS NULL)`, ownerStr)
		if err != nil {
			return err
		}
		for eRows.Next() {
			var er entRow
			var alRaw, selRaw []byte
			if err := eRows.Scan(&er.id, &er.kind, &er.name, &er.parentName, &alRaw, &selRaw, &er.wovenVer, &er.wovenHash, &er.wovenAt); err != nil {
				eRows.Close()
				return err
			}
			_ = json.Unmarshal(alRaw, &er.aliases)
			_ = json.Unmarshal(selRaw, &er.selectors)
			entities[er.id] = &er
		}
		if err := eRows.Err(); err != nil {
			eRows.Close()
			return err
		}
		eRows.Close()

		// Load claim -> entity memberships + text/date/source metadata.
		type claimRow struct {
			id          string
			version     int
			text        string
			ts          time.Time
			sourceID    string
			sourceTitle string
			connector   string
			entityIDs   []string
		}
		claims := map[string]*claimRow{}
		claimEntSeen := map[string]map[string]bool{}
		cRows, err := tx.Query(ctx, `
WITH current_claims AS MATERIALIZED (
  SELECT r.id AS claim_id, r.version AS claim_version, c.subject_id,
    coalesce(c.value #>> '{}', '') AS text, coalesce(rv.expressed_at, r.updated_at) AS ts
  FROM memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
),
claim_src AS MATERIALIZED (
  SELECT DISTINCT ON (c.claim_id) c.claim_id,
    e.source_id::text AS source_id,
    coalesce(sv.title, '') AS title,
    coalesce(s.connector, '') AS connector
  FROM current_claims c
  JOIN evidence e ON (e.owner_id, e.target_id, e.target_version) = ($1, c.claim_id, c.claim_version)
  LEFT JOIN source_versions sv ON (sv.owner_id, sv.source_id, sv.version) = ($1, e.source_id, e.source_version)
  LEFT JOIN sources s ON (s.owner_id, s.id) = ($1, e.source_id)
  ORDER BY c.claim_id, e.id
),
links AS (
  SELECT c.claim_id, c.claim_version, c.text, c.ts, cm.entity_id
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version)
  UNION
  SELECT c.claim_id, c.claim_version, c.text, c.ts, c.subject_id AS entity_id
  FROM current_claims c
  WHERE c.subject_id IS NOT NULL
)
SELECT l.claim_id::text, l.claim_version, l.text, l.ts, l.entity_id::text,
  coalesce(cs.source_id, ''), coalesce(cs.title, ''), coalesce(cs.connector, '')
FROM links l
LEFT JOIN claim_src cs ON cs.claim_id = l.claim_id`, ownerStr)
		if err != nil {
			return err
		}
		for cRows.Next() {
			var cid, text, eid, sid, stitle, conn string
			var cver int
			var ts time.Time
			if err := cRows.Scan(&cid, &cver, &text, &ts, &eid, &sid, &stitle, &conn); err != nil {
				cRows.Close()
				return err
			}
			ent := entities[eid]
			if ent == nil {
				continue
			}
			cr := claims[cid]
			if cr == nil {
				cr = &claimRow{id: cid, version: cver, text: text, ts: ts, sourceID: sid, sourceTitle: stitle, connector: conn}
				claims[cid] = cr
				claimEntSeen[cid] = map[string]bool{}
			}
			if !claimEntSeen[cid][eid] {
				claimEntSeen[cid][eid] = true
				cr.entityIDs = append(cr.entityIDs, eid)
				ent.claimIDs = append(ent.claimIDs, cid)
			}
		}
		if err := cRows.Err(); err != nil {
			cRows.Close()
			return err
		}
		cRows.Close()

		// Build co-occurrence adjacency across all active entities.
		coAdj := map[string]map[string]int{}
		for _, cr := range claims {
			if len(cr.entityIDs) < 2 || len(cr.entityIDs) > 20 {
				continue
			}
			for i := 0; i < len(cr.entityIDs); i++ {
				for j := i + 1; j < len(cr.entityIDs); j++ {
					a, b := cr.entityIDs[i], cr.entityIDs[j]
					if coAdj[a] == nil {
						coAdj[a] = map[string]int{}
					}
					if coAdj[b] == nil {
						coAdj[b] = map[string]int{}
					}
					coAdj[a][b]++
					coAdj[b][a]++
				}
			}
		}

		// Compute fresh input hashes and select seed entity.
		curHash := map[string]string{}
		var seedID string
		if focusKey != "" {
			rawID := strings.TrimPrefix(strings.TrimPrefix(focusKey, "entity:"), "place:")
			if e := entities[rawID]; e != nil && len(e.claimIDs) > 0 {
				seedID = e.id
			}
		}
		for eid, e := range entities {
			if len(e.claimIDs) == 0 {
				continue
			}
			curHash[eid] = graphintel.ClusterInputHash(eid, e.claimIDs, e.selectors)
		}
		if seedID == "" {
			// Pick highest-value stale/unwoven entity (prioritizing organizations, people, projects that have neighbors).
			var cands []*entRow
			for eid, e := range entities {
				if len(e.claimIDs) == 0 || len(coAdj[eid]) == 0 {
					continue
				}
				stale := e.wovenVer < graphintel.WeaveRuleVersion || e.wovenHash != curHash[eid]
				if stale {
					cands = append(cands, e)
				}
			}
			if len(cands) == 0 {
				return nil
			}
			sort.Slice(cands, func(i, j int) bool {
				// Prioritize never-woven entities first, then organizations/people/projects with rich neighborhoods.
				unwovenI := cands[i].wovenVer == 0
				unwovenJ := cands[j].wovenVer == 0
				if unwovenI != unwovenJ {
					return unwovenI
				}
				pri := func(e *entRow) int {
					b := len(e.claimIDs) + len(coAdj[e.id])*3
					switch e.kind {
					case "organization":
						b += 30
					case "person":
						b += 24
					case "project":
						b += 20
					}
					return b
				}
				pi, pj := pri(cands[i]), pri(cands[j])
				if pi != pj {
					return pi > pj
				}
				return cands[i].id < cands[j].id
			})
			seedID = cands[0].id
		}
		if seedID == "" {
			return nil
		}

		// Expand seed into a coherent neighborhood cluster up to maxEntities (preferring direct neighbors & unwoven entities).
		clusterIDs := []string{seedID}
		inCluster := map[string]bool{seedID: true}
		type nbScore struct {
			id    string
			score float64
		}
		for len(clusterIDs) < maxEntities {
			scoreMap := map[string]float64{}
			for _, cid := range clusterIDs {
				for nb, w := range coAdj[cid] {
					if inCluster[nb] || entities[nb] == nil || len(entities[nb].claimIDs) == 0 {
						continue
					}
					sc := float64(w)
					if entities[nb].wovenVer < graphintel.WeaveRuleVersion || entities[nb].wovenHash != curHash[nb] {
						sc *= 1.6
					}
					if entities[nb].kind == "organization" || entities[nb].kind == "project" || entities[nb].kind == "person" {
						sc *= 1.3
					}
					scoreMap[nb] += sc
				}
			}
			if len(scoreMap) == 0 {
				break
			}
			bestList := make([]nbScore, 0, len(scoreMap))
			for id, sc := range scoreMap {
				bestList = append(bestList, nbScore{id: id, score: sc})
			}
			sort.Slice(bestList, func(i, j int) bool {
				if bestList[i].score != bestList[j].score {
					return bestList[i].score > bestList[j].score
				}
				return bestList[i].id < bestList[j].id
			})
			picked := bestList[0].id
			inCluster[picked] = true
			clusterIDs = append(clusterIDs, picked)
		}
		if len(clusterIDs) < 2 {
			return nil
		}

		// Assign E1..En aliases and gather claims connecting >= 2 cluster entities (plus top claims of seed).
		aliasByEnt := make(map[string]string, len(clusterIDs))
		out.EntityIDs = clusterIDs
		out.FocusEntity = seedID
		out.ClusterKey = seedID
		for i, eid := range clusterIDs {
			e := entities[eid]
			al := fmt.Sprintf("E%d", i+1)
			aliasByEnt[eid] = al
			out.EntityHash[eid] = curHash[eid]
			sel := e.selectors
			if len(sel) > 4 {
				sel = sel[:4]
			}
			als := e.aliases
			if len(als) > 4 {
				als = als[:4]
			}
			out.Payload.Entities = append(out.Payload.Entities, graphintel.WeaveEntityInput{
				Alias:     al,
				EntityID:  eid,
				Kind:      e.kind,
				Name:      e.name,
				Count:     len(e.claimIDs),
				Aliases:   als,
				Selectors: sel,
				Parent:    e.parentName,
			})
		}

		// Rank claims by how many cluster entities they connect + recency.
		type scoredClaim struct {
			cr        *claimRow
			entAlias  []string
			hits      int
			touchesSd bool
		}
		var scList []scoredClaim
		seenC := map[string]bool{}
		for _, eid := range clusterIDs {
			for _, cid := range entities[eid].claimIDs {
				if seenC[cid] {
					continue
				}
				seenC[cid] = true
				cr := claims[cid]
				if cr == nil || strings.TrimSpace(cr.text) == "" {
					continue
				}
				var ea []string
				touchesSeed := false
				for _, ce := range cr.entityIDs {
					if al, ok := aliasByEnt[ce]; ok {
						ea = append(ea, al)
						if ce == seedID {
							touchesSeed = true
						}
					}
				}
				if len(ea) == 0 {
					continue
				}
				scList = append(scList, scoredClaim{cr: cr, entAlias: ea, hits: len(ea), touchesSd: touchesSeed})
			}
		}
		sort.Slice(scList, func(i, j int) bool {
			if scList[i].touchesSd != scList[j].touchesSd {
				return scList[i].touchesSd
			}
			if scList[i].hits != scList[j].hits {
				return scList[i].hits > scList[j].hits
			}
			if !scList[i].cr.ts.Equal(scList[j].cr.ts) {
				return scList[i].cr.ts.After(scList[j].cr.ts)
			}
			return scList[i].cr.id < scList[j].cr.id
		})
		if len(scList) > graphintel.WeaveBatchMaxClaims {
			scList = scList[:graphintel.WeaveBatchMaxClaims]
		}
		for i, sc := range scList {
			cAlias := fmt.Sprintf("C%d", i+1)
			txt := strings.TrimSpace(sc.cr.text)
			if r := []rune(txt); len(r) > 280 {
				txt = string(r[:280])
			}
			stitle := strings.TrimSpace(sc.cr.sourceTitle)
			if r := []rune(stitle); len(r) > 70 {
				stitle = string(r[:70])
			}
			out.Payload.Claims = append(out.Payload.Claims, graphintel.WeaveClaimInput{
				Alias:       cAlias,
				ClaimID:     sc.cr.id,
				SourceID:    sc.cr.sourceID,
				Entities:    sc.entAlias,
				Date:        sc.cr.ts.UTC().Format("2006-01-02"),
				SourceTitle: stitle,
				Connector:   sc.cr.connector,
				Text:        txt,
			})
			if memory.ID(sc.cr.id).Valid() {
				out.Refs = append(out.Refs, memory.Ref{ID: memory.ID(sc.cr.id), Version: sc.cr.version, Kind: memory.ClaimKind})
			}
		}

		// Load existing edges inside this cluster so the AI avoids duplicating already-good edges.
		exRows, exErr := tx.Query(ctx, `
SELECT from_entity_id::text, to_entity_id::text, relation_type, label, valid_to
FROM entity_relations
WHERE owner_id = $1 AND undone_at IS NULL
  AND from_entity_id = ANY($2::uuid[]) AND to_entity_id = ANY($2::uuid[])`, ownerStr, clusterIDs)
		if exErr == nil {
			for exRows.Next() {
				var fid, tid, rt, lbl string
				var vt *time.Time
				if exRows.Scan(&fid, &tid, &rt, &lbl, &vt) != nil {
					continue
				}
				ee := graphintel.WeaveExistingEdge{
					From:     aliasByEnt[fid],
					To:       aliasByEnt[tid],
					Relation: rt,
					Label:    lbl,
				}
				if vt != nil {
					ee.ValidTo = vt.UTC().Format("2006-01-02")
				}
				if ee.From != "" && ee.To != "" {
					out.Payload.ExistingEdges = append(out.Payload.ExistingEdges, ee)
				}
			}
			exRows.Close()
		}

		found = len(out.Payload.Entities) >= 2 && len(out.Payload.Claims) > 0
		return nil
	})
	return out, found, err
}

func applyWeaveTx(ctx context.Context, tx pgx.Tx, ownerStr string, cluster graphintel.WeaveClusterData, rels []graphintel.WovenRelation, curations []graphintel.WovenCuration, ruleVersion int) (relsSaved int, curSaved int, err error) {
	for _, r := range rels {
		cJSON, _ := json.Marshal(r.EvidenceClaimIDs)
		sJSON, _ := json.Marshal(r.EvidenceSourceIDs)
		if _, err = tx.Exec(ctx, `
INSERT INTO entity_relations (
  owner_id, from_entity_id, to_entity_id, relation_type, epistemic_tier, label,
  confidence, origin, evidence_note, valid_from, valid_to,
  evidence_claim_ids, evidence_source_ids, undone_at, updated_at
)
VALUES ($1, $2::uuid, $3::uuid, $4, 'fact', $5, $6, 'graph_weaver', 'graph_weaver_ai', $7, $8, $9::jsonb, $10::jsonb, NULL, now())
ON CONFLICT (owner_id, from_entity_id, to_entity_id, relation_type)
DO UPDATE SET
  epistemic_tier = CASE WHEN entity_relations.origin = 'manual' THEN entity_relations.epistemic_tier ELSE 'fact' END,
  label = CASE WHEN entity_relations.origin = 'manual' AND entity_relations.label <> '' THEN entity_relations.label ELSE EXCLUDED.label END,
  confidence = GREATEST(entity_relations.confidence, EXCLUDED.confidence),
  valid_from = coalesce(EXCLUDED.valid_from, entity_relations.valid_from),
  valid_to = coalesce(EXCLUDED.valid_to, entity_relations.valid_to),
  evidence_claim_ids = EXCLUDED.evidence_claim_ids,
  evidence_source_ids = EXCLUDED.evidence_source_ids,
  origin = CASE WHEN entity_relations.origin = 'manual' THEN 'manual' ELSE 'graph_weaver' END,
  updated_at = now()
WHERE entity_relations.undone_at IS NULL`,
			ownerStr, r.FromEntityID, r.ToEntityID, r.RelationType, r.Label,
			r.Confidence, r.ValidFrom, r.ValidTo, string(cJSON), string(sJSON)); err != nil {
			return relsSaved, curSaved, err
		}
		relsSaved++
	}

	for _, c := range curations {
		var dk string
		var targetArg any
		payloadMap := map[string]any{}
		switch c.Action {
		case "retype":
			dk = "llm:retype:" + c.SourceEntityID + "->" + c.NewType
			payloadMap["newType"] = c.NewType
		case "merge":
			dk = "llm:merge:" + c.SourceEntityID + "->" + c.TargetEntityID
			targetArg = c.TargetEntityID
		default:
			continue
		}
		pJSON, _ := json.Marshal(payloadMap)
		tag, execErr := tx.Exec(ctx, `
INSERT INTO entity_curation_proposals (
  owner_id, id, dedupe_key, action, source_entity_id, target_entity_id,
  payload, reason, confidence, origin, state
)
VALUES ($1, gen_random_uuid(), $2, $3, $4::uuid, $5::uuid, $6::jsonb, $7, $8, 'llm_curator', 'pending')
ON CONFLICT (owner_id, dedupe_key) DO NOTHING`,
			ownerStr, dk, c.Action, c.SourceEntityID, targetArg, string(pJSON), c.Reason, c.Confidence)
		if execErr != nil {
			return relsSaved, curSaved, execErr
		}
		if tag.RowsAffected() > 0 {
			curSaved++
		}
	}

	for _, eid := range cluster.EntityIDs {
		if _, err = tx.Exec(ctx, `
INSERT INTO graph_weaver_state (owner_id, entity_id, rule_version, input_hash, woven_at)
VALUES ($1, $2::uuid, $3, $4, now())
ON CONFLICT (owner_id, entity_id)
DO UPDATE SET rule_version = EXCLUDED.rule_version, input_hash = EXCLUDED.input_hash, woven_at = now()`,
			ownerStr, eid, ruleVersion, cluster.EntityHash[eid]); err != nil {
			return relsSaved, curSaved, err
		}
	}
	return relsSaved, curSaved, nil
}

// ApplyWeaveResult commits an interactive AI graph-weaving batch.
func (s *State) ApplyWeaveResult(ctx context.Context, owner memory.ID, cluster graphintel.WeaveClusterData, rels []graphintel.WovenRelation, curations []graphintel.WovenCuration, ruleVersion int) (graphintel.WeaveApplySummary, error) {
	var out graphintel.WeaveApplySummary
	out.EntitiesWoven = len(cluster.EntityIDs)
	err := kernel.BackgroundResultTx(ctx, s.Pool, owner, func(ctx context.Context, tx pgx.Tx) error {
		rs, cs, e := applyWeaveTx(ctx, tx, string(owner), cluster, rels, curations, ruleVersion)
		if e != nil {
			return e
		}
		out.RelationsSaved = rs
		out.CurationsSaved = cs
		return nil
	})
	if err != nil {
		return out, err
	}
	out.CoverageWoven, out.CoverageTotal, _ = s.WeaveCoverage(ctx, owner, ruleVersion)
	return out, nil
}

// ApplyWeaveJobResult commits a leased background memory.graph_weave job atomically.
func (s *State) ApplyWeaveJobResult(ctx context.Context, job worker.Job, cluster graphintel.WeaveClusterData, rels []graphintel.WovenRelation, curations []graphintel.WovenCuration, ruleVersion int) error {
	return kernel.BackgroundResultTx(ctx, s.Pool, job.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, job); err != nil {
			return err
		}
		if _, _, err := applyWeaveTx(ctx, tx, string(job.OwnerID), cluster, rels, curations, ruleVersion); err != nil {
			return err
		}
		return kernel.Acknowledge(ctx, tx, job)
	})
}

func (s *State) FinishEmptyWeaveJob(ctx context.Context, job worker.Job) error {
	return kernel.BackgroundResultTx(ctx, s.Pool, job.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, job); err != nil {
			return err
		}
		return kernel.Acknowledge(ctx, tx, job)
	})
}

func (s *State) DiscardWeaveJobResult(ctx context.Context, job worker.Job) error {
	return kernel.BackgroundResultTx(ctx, s.Pool, job.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, job); err != nil {
			return err
		}
		return kernel.DiscardPaidResult(ctx, tx, job)
	})
}

// WeaveCoverage returns how many active graph entities have been woven at >= ruleVersion.
func (s *State) WeaveCoverage(ctx context.Context, owner memory.ID, ruleVersion int) (woven int, total int, err error) {
	err = s.Pool.QueryRow(ctx, `
WITH active_ents AS (
  SELECT er.id
  FROM memory_records er
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
  WHERE er.owner_id = $1 AND er.kind = 'entity' AND er.state = 'active'
    AND ev.entity_type IN ('project','area','organization','person','place','topic')
    AND coalesce(ev.disambiguation->>'hidden_in_graph', 'false') <> 'true'
    AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = er.owner_id AND m.merged_id = er.id AND m.undone_at IS NULL)
    AND EXISTS (
      SELECT 1 FROM claim_mentions cm
      JOIN memory_records cr ON (cr.owner_id, cr.id, cr.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
      JOIN claims cl ON (cl.owner_id, cl.id) = (cr.owner_id, cr.id)
      WHERE cm.owner_id = er.owner_id AND cm.entity_id = er.id AND cr.state = 'active' AND cl.retired = ''
    )
)
SELECT
  (SELECT count(*) FROM active_ents ae JOIN graph_weaver_state ws ON ws.owner_id = $1 AND ws.entity_id = ae.id AND ws.rule_version >= $2),
  (SELECT count(*) FROM active_ents)`, string(owner), ruleVersion).Scan(&woven, &total)
	return woven, total, err
}

// LoadDetectiveDataset assembles the complete read-only dataset required by all 6 zero-LLM
// criminological and behavioral miners (including pgvector centroids and conflict pairs).
func (s *State) LoadDetectiveDataset(ctx context.Context, owner memory.ID, now time.Time) (graphintel.DetectiveDataset, error) {
	ds := graphintel.DetectiveDataset{
		Now:              now,
		ActivityByEntity: map[string][]graphintel.EntityActivityPoint{},
		DismissedKeys:    map[string]bool{},
	}
	ownerStr := string(owner)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		snap, err := loadFullGraphSnapshotTx(ctx, tx, ownerStr, false, "")
		if err != nil {
			return err
		}
		ds.Nodes = snap.topoNodes
		ds.Edges = snap.allEdges

		// Dismissed dedupe keys (permanent negative feedback memory).
		dRows, err := tx.Query(ctx, `SELECT dedupe_key FROM memory_patterns WHERE owner_id = $1 AND state = 'dismissed' AND dedupe_key <> ''`, ownerStr)
		if err != nil {
			return err
		}
		for dRows.Next() {
			var dk string
			if dRows.Scan(&dk) == nil {
				ds.DismissedKeys[dk] = true
			}
		}
		dRows.Close()

		// Dated activity points per entity across active current claims.
		aRows, err := tx.Query(ctx, `
WITH current_claims AS MATERIALIZED (
  SELECT r.id AS claim_id, r.version AS claim_version, c.subject_id, c.nature, c.category, c.memory_layer,
    coalesce(c.value #>> '{}', '') AS text, coalesce(rv.expressed_at, r.updated_at) AS ts
  FROM memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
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
  SELECT c.claim_id, cm.entity_id, c.nature, c.category, c.memory_layer, c.text, c.ts
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version)
  UNION
  SELECT c.claim_id, c.subject_id AS entity_id, c.nature, c.category, c.memory_layer, c.text, c.ts
  FROM current_claims c
  WHERE c.subject_id IS NOT NULL
)
SELECT l.entity_id::text, l.claim_id::text, coalesce(cs.source_id, ''), coalesce(cs.connector, ''),
  l.nature, l.category, l.memory_layer, l.text, coalesce(cs.title, ''), l.ts
FROM links l
LEFT JOIN claim_src cs ON cs.claim_id = l.claim_id
ORDER BY l.ts DESC`, ownerStr)
		if err != nil {
			return err
		}
		for aRows.Next() {
			var eid string
			var pt graphintel.EntityActivityPoint
			if err := aRows.Scan(&eid, &pt.ClaimID, &pt.SourceID, &pt.Connector, &pt.Nature, &pt.Category, &pt.MemoryLayer, &pt.Text, &pt.SourceTitle, &pt.At); err != nil {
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
JOIN memory_records r ON (r.owner_id, r.id, r.version) = (d.owner_id, d.claim_id, d.claim_version)
JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (d.owner_id, d.claim_id, d.claim_version)
WHERE d.owner_id = $1 AND r.state = 'active' AND cl.retired = ''
  AND d.at IS NOT NULL AND d.at >= $2 AND d.at <= $3
  AND NOT (coalesce(c.scope->>'deadline_completed', 'false') = 'true' AND c.scope->>'deadline_completed_version' = c.version::text)`,
			ownerStr, now.AddDate(0, 0, -3), now.AddDate(0, 0, 15))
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
  FROM embeddings
  WHERE owner_id = $1
  GROUP BY model, dimensions
  ORDER BY count(*) DESC
  LIMIT 1
),
ent_claims AS (
  SELECT cm.entity_id, r.id AS claim_id, r.version AS claim_version
  FROM claim_mentions cm
  JOIN memory_records r ON (r.owner_id, r.id, r.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  WHERE cm.owner_id = $1 AND r.state = 'active' AND cl.retired = ''
  UNION
  SELECT c.subject_id AS entity_id, r.id AS claim_id, r.version AS claim_version
  FROM claim_revisions c
  JOIN memory_records r ON (r.owner_id, r.id, r.version) = (c.owner_id, c.claim_id, c.version)
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  WHERE c.owner_id = $1 AND c.subject_id IS NOT NULL AND r.state = 'active' AND cl.retired = ''
)
SELECT ec.entity_id::text, count(DISTINCT ec.claim_id), avg(e.embedding)::text
FROM ent_claims ec
JOIN active_model am ON true
JOIN embeddings e ON (e.owner_id, e.record_id, e.record_version, e.model) = ($1, ec.claim_id, ec.claim_version, am.model)
GROUP BY ec.entity_id
HAVING count(DISTINCT ec.claim_id) >= 2
ORDER BY count(DISTINCT ec.claim_id) DESC
LIMIT 160`, ownerStr)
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
  FROM embeddings
  WHERE owner_id = $1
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
  FROM memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  JOIN active_model am ON true
  JOIN embeddings e ON (e.owner_id, e.record_id, e.record_version, e.model) = (r.owner_id, r.id, r.version, am.model)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND (c.category IN ('rule', 'goal') OR c.nature = 'decision')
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
LIMIT 12`, ownerStr)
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

func saveDetectiveTx(ctx context.Context, tx pgx.Tx, ownerStr string, items []graphintel.VerifiedInsight) (saved int, linked int, err error) {
	for _, item := range items {
		c := item.Candidate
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
  $1, gen_random_uuid(), $2, $3, $4::jsonb, $5,
  $6::uuid, $7::uuid, $8, $9,
  $10, 'active', $11::jsonb, $12, $13::jsonb, $14,
  now(), now()
)
ON CONFLICT (owner_id, dedupe_key) WHERE dedupe_key <> ''
DO UPDATE SET
  title = EXCLUDED.title,
  trigger_json = EXCLUDED.trigger_json,
  action_text = EXCLUDED.action_text,
  sample_count = EXCLUDED.sample_count,
  confidence = EXCLUDED.confidence,
  evidence_refs = EXCLUDED.evidence_refs,
  metrics_json = EXCLUDED.metrics_json,
  counterexample_count = EXCLUDED.counterexample_count,
  updated_at = now()
WHERE memory_patterns.state <> 'dismissed'`,
			ownerStr, c.Kind, item.Title, string(triggerJSON), item.ActionHint,
			e1, e2, max(0, c.SampleCount), winDays,
			item.Confidence, string(evJSON), c.DedupeKey, string(metricsJSON), max(0, c.CounterexampleCount))
		if execErr != nil {
			return saved, linked, execErr
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		saved++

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
VALUES ($1, $2::uuid, $3::uuid, 'related_to', 'hypothesis', $4, $5, 'detective', $6, $7::jsonb, $8::jsonb, $9::jsonb, NULL, now())
ON CONFLICT (owner_id, from_entity_id, to_entity_id, relation_type)
DO UPDATE SET
  label = CASE WHEN entity_relations.epistemic_tier = 'hypothesis' THEN EXCLUDED.label ELSE entity_relations.label END,
  confidence = GREATEST(entity_relations.confidence, EXCLUDED.confidence),
  evidence_claim_ids = CASE WHEN entity_relations.epistemic_tier = 'hypothesis' THEN EXCLUDED.evidence_claim_ids ELSE entity_relations.evidence_claim_ids END,
  evidence_source_ids = CASE WHEN entity_relations.epistemic_tier = 'hypothesis' THEN EXCLUDED.evidence_source_ids ELSE entity_relations.evidence_source_ids END,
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
