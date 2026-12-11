package statestore

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

type graphNodeAcc struct {
	node     workspace.KnowledgeGraphNode
	latest   time.Time
	claimSet map[string]bool
	convSet  map[string]bool
}

type rawGraphSnapshotData struct {
	ownerHints []string
	storedRels []graphintel.StoredRelation
	nowUTC     time.Time
	rawNodes   map[string]*graphNodeAcc
	claimNodes map[string][]string
	claimConn  map[string]string
	claimTS    map[string]time.Time
	convNodes  map[string]map[string]bool
	convConn   map[string]string
	hiddenKeys map[string]bool
	monthSet   map[string]bool
}

func loadFullGraphSnapshotTx(ctx context.Context, tx pgx.Tx, owner string, includeSelf bool, untilMonth string) (*fullGraphSnapshot, error) {
	snap := &fullGraphSnapshot{
		allNodes:       map[string]*workspace.KnowledgeGraphNode{},
		keyByEntityID:  map[string]string{},
		alertEntityIDs: map[string]bool{},
		wovenEntityIDs: map[string]bool{},
	}

	// Optional YYYY-MM time scrubber upper bound (exclusive first day of next month).
	var untilTime *time.Time
	if len(untilMonth) == 7 {
		if t, err := time.Parse("2006-01", untilMonth); err == nil {
			nextMonth := t.UTC().AddDate(0, 1, 0)
			untilTime = &nextMonth
		}
	}

	// 1. Core counts & owner hints.
	if err := tx.QueryRow(ctx, `
WITH active_claims AS (
  SELECT r.id, c.memory_layer
  FROM memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
    AND ($2::timestamptz IS NULL OR coalesce(rv.expressed_at, r.updated_at) < $2::timestamptz)
)
SELECT
  (SELECT count(*) FROM active_claims),
  (SELECT count(*) FROM active_claims WHERE memory_layer = 'semantic'),
  (SELECT count(*) FROM active_claims WHERE memory_layer = 'episodic'),
  (SELECT count(*) FROM active_claims WHERE memory_layer = 'reference'),
  (SELECT count(*) FROM sources s JOIN memory_records r ON (r.owner_id, r.id) = (s.owner_id, s.id) WHERE s.owner_id = $1 AND r.state = 'active')`, owner, untilTime).Scan(
		&snap.stats.TotalMemories,
		&snap.stats.SemanticCount,
		&snap.stats.EpisodicCount,
		&snap.stats.ReferenceCount,
		&snap.stats.SourceCount,
	); err != nil {
		return nil, err
	}

	_ = tx.QueryRow(ctx, `SELECT count(*) FROM entity_curation_proposals WHERE owner_id = $1 AND state = 'pending'`, owner).Scan(&snap.pendingProposals)
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM memory_patterns WHERE owner_id = $1 AND state = 'active'`, owner).Scan(&snap.activeInsights)

	// Load woven entity set for coverage metrics.
	wRows, wErr := tx.Query(ctx, `SELECT entity_id::text FROM graph_weaver_state WHERE owner_id = $1 AND rule_version >= $2`, owner, graphintel.WeaveRuleVersion)
	if wErr == nil {
		for wRows.Next() {
			var eid string
			if wRows.Scan(&eid) == nil {
				snap.wovenEntityIDs[eid] = true
			}
		}
		wRows.Close()
	}

	// Load active alert entity IDs (active insights or deadlines/relations expiring soon).
	alRows, alErr := tx.Query(ctx, `
SELECT entity_id::text, coalesce(secondary_entity_id::text, '')
FROM memory_patterns
WHERE owner_id = $1 AND state = 'active' AND entity_id IS NOT NULL`, owner)
	if alErr == nil {
		for alRows.Next() {
			var e1, e2 string
			if alRows.Scan(&e1, &e2) == nil {
				if e1 != "" {
					snap.alertEntityIDs[e1] = true
				}
				if e2 != "" {
					snap.alertEntityIDs[e2] = true
				}
			}
		}
		alRows.Close()
	}

	// Owner self hints (from self entity aliases & owner_situation) for ego-debiasing.
	var ownerHints []string
	ohRows, ohErr := tx.Query(ctx, `
SELECT a.alias FROM aliases a
JOIN memory_records r ON (r.owner_id, r.id, r.version) = (a.owner_id, a.entity_id, a.entity_version)
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (r.owner_id, r.id, r.version)
WHERE a.owner_id = $1 AND r.state = 'active' AND ev.entity_type = 'self'`, owner)
	if ohErr == nil {
		for ohRows.Next() {
			var al string
			if ohRows.Scan(&al) == nil {
				ownerHints = append(ownerHints, al)
			}
		}
		ohRows.Close()
	}
	var sitIdentity string
	if tx.QueryRow(ctx, `SELECT identity_summary FROM owner_situation WHERE owner_id = $1`, owner).Scan(&sitIdentity) == nil && sitIdentity != "" {
		ownerHints = append(ownerHints, sitIdentity)
	}

	// 2. Project work_items metadata.
	type projInfo struct {
		id        string
		openTasks int
	}
	projByID := map[string]int{}
	projByName := map[string]projInfo{}
	pRows, err := tx.Query(ctx, `
SELECT w.id::text, lower(trim(w.title)),
  (SELECT count(*) FROM work_items t WHERE t.owner_id = w.owner_id AND t.kind = 'task' AND t.project_id = w.id AND t.status IN ('todo','doing','waiting'))
FROM work_items w
WHERE w.owner_id = $1 AND w.kind = 'project'`, owner)
	if err != nil {
		return nil, err
	}
	for pRows.Next() {
		var id, lowName string
		var openTasks int
		if err := pRows.Scan(&id, &lowName, &openTasks); err != nil {
			pRows.Close()
			return nil, err
		}
		projByID[id] = openTasks
		if lowName != "" {
			projByName[lowName] = projInfo{id: id, openTasks: openTasks}
		}
	}
	if err := pRows.Err(); err != nil {
		pRows.Close()
		return nil, err
	}
	pRows.Close()

	// 3. Active property-graph relations from entity_relations.
	var storedRels []graphintel.StoredRelation
	rRows, err := tx.Query(ctx, `
SELECT from_entity_id::text, to_entity_id::text, relation_type, epistemic_tier,
  label, confidence, origin, evidence_note, valid_from, valid_to,
  evidence_claim_ids, evidence_source_ids, properties, updated_at
FROM entity_relations
WHERE owner_id = $1 AND undone_at IS NULL`, owner)
	if err != nil {
		return nil, err
	}
	nowUTC := time.Now().UTC()
	for rRows.Next() {
		var sr graphintel.StoredRelation
		var claimRaw, srcRaw, propRaw []byte
		if err := rRows.Scan(
			&sr.FromEntityID, &sr.ToEntityID, &sr.RelationType, &sr.EpistemicTier,
			&sr.Label, &sr.Confidence, &sr.Origin, &sr.EvidenceNote, &sr.ValidFrom, &sr.ValidTo,
			&claimRaw, &srcRaw, &propRaw, &sr.UpdatedAt,
		); err != nil {
			rRows.Close()
			return nil, err
		}
		_ = json.Unmarshal(claimRaw, &sr.EvidenceClaimIDs)
		_ = json.Unmarshal(srcRaw, &sr.EvidenceSourceIDs)
		_ = json.Unmarshal(propRaw, &sr.Properties)
		if sr.ValidTo != nil {
			daysLeft := sr.ValidTo.Sub(nowUTC).Hours() / 24.0
			if daysLeft >= -3 && daysLeft <= 14 {
				snap.alertEntityIDs[sr.FromEntityID] = true
				snap.alertEntityIDs[sr.ToEntityID] = true
			}
		}
		storedRels = append(storedRels, sr)
	}
	if err := rRows.Err(); err != nil {
		rRows.Close()
		return nil, err
	}
	rRows.Close()

	// 4. Single materialized scan over active claims -> all 6 entity kinds + connector + conversation_key.
	rows, err := tx.Query(ctx, `
WITH current_claims AS MATERIALIZED (
  SELECT r.id AS claim_id, r.version AS claim_version, c.subject_id, coalesce(rv.expressed_at, r.updated_at) AS ts
  FROM memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
    AND ($2::timestamptz IS NULL OR coalesce(rv.expressed_at, r.updated_at) < $2::timestamptz)
),
claim_src AS MATERIALIZED (
  SELECT DISTINCT ON (c.claim_id) c.claim_id,
    coalesce(sc.conversation_key, '') AS conv_key,
    coalesce(s.connector, '') AS connector
  FROM current_claims c
  JOIN evidence e ON (e.owner_id, e.target_id, e.target_version) = ($1, c.claim_id, c.claim_version)
  LEFT JOIN sources s ON (s.owner_id, s.id) = ($1, e.source_id)
  LEFT JOIN source_contexts sc ON (sc.owner_id, sc.source_id, sc.source_version) = ($1, e.source_id, e.source_version)
  ORDER BY c.claim_id, (coalesce(sc.conversation_key, '') = ''), e.id
),
links AS (
  SELECT c.claim_id, 'entity:' || er.id::text AS key, ev.entity_type AS kind, er.id::text AS entity_id,
    ev.name, coalesce(ev.disambiguation->>'work_item_id', '') AS work_item_id,
    coalesce(ev.disambiguation->>'hidden_in_graph', 'false') = 'true' AS hidden, c.ts
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version)
  JOIN memory_records er ON (er.owner_id, er.id) = ($1, cm.entity_id) AND er.state = 'active'
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
  WHERE ev.entity_type IN ('project', 'area', 'organization', 'person', 'topic')
  UNION
  SELECT c.claim_id, 'entity:' || er.id::text AS key, ev.entity_type AS kind, er.id::text AS entity_id,
    ev.name, coalesce(ev.disambiguation->>'work_item_id', '') AS work_item_id,
    coalesce(ev.disambiguation->>'hidden_in_graph', 'false') = 'true' AS hidden, c.ts
  FROM current_claims c
  JOIN memory_records er ON (er.owner_id, er.id) = ($1, c.subject_id) AND er.state = 'active'
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
  WHERE c.subject_id IS NOT NULL AND ev.entity_type IN ('project', 'area', 'organization', 'person', 'topic')
  UNION
  SELECT c.claim_id, 'place:' || er.id::text AS key, 'place' AS kind, er.id::text AS entity_id,
    ev.name, '' AS work_item_id,
    coalesce(ev.disambiguation->>'hidden_in_graph', 'false') = 'true' AS hidden, c.ts
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version) AND cm.role = 'place'
  JOIN memory_records er ON (er.owner_id, er.id) = ($1, cm.entity_id) AND er.state = 'active'
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
)
SELECT l.claim_id::text, l.key, l.kind, l.entity_id, l.name, l.work_item_id, l.hidden, l.ts,
  coalesce(cs.conv_key, ''), coalesce(cs.connector, '')
FROM links l
LEFT JOIN claim_src cs ON cs.claim_id = l.claim_id`, owner, untilTime)
	if err != nil {
		return nil, err
	}

	rawNodes := map[string]*graphNodeAcc{}
	claimNodes := map[string][]string{}
	claimSeen := map[string]map[string]bool{}
	claimConn := map[string]string{}
	claimTS := map[string]time.Time{}
	convNodes := map[string]map[string]bool{}
	convConn := map[string]string{}
	hiddenKeys := map[string]bool{}
	monthSet := map[string]bool{}

	for rows.Next() {
		var cid, key, kind, eid, name, workItemID, convKey, connector string
		var hidden bool
		var ts time.Time
		if err := rows.Scan(&cid, &key, &kind, &eid, &name, &workItemID, &hidden, &ts, &convKey, &connector); err != nil {
			rows.Close()
			return nil, err
		}
		if hidden {
			hiddenKeys[key] = true
			continue
		}
		monthSet[ts.UTC().Format("2006-01")] = true
		claimConn[cid] = connector
		if ts.After(claimTS[cid]) {
			claimTS[cid] = ts
		}
		acc := rawNodes[key]
		if acc == nil {
			n := workspace.KnowledgeGraphNode{
				Key:      key,
				Kind:     kind,
				Name:     name,
				EntityID: eid,
				HasAlert: snap.alertEntityIDs[eid],
				Woven:    snap.wovenEntityIDs[eid],
			}
			if kind == "project" {
				if workItemID != "" {
					n.ProjectID = workItemID
					n.OpenTasks = projByID[workItemID]
				} else if pi, ok := projByName[strings.ToLower(strings.TrimSpace(name))]; ok {
					n.ProjectID = pi.id
					n.OpenTasks = pi.openTasks
				}
			}
			acc = &graphNodeAcc{node: n, latest: ts, claimSet: map[string]bool{}, convSet: map[string]bool{}}
			rawNodes[key] = acc
		}
		if ts.After(acc.latest) {
			acc.latest = ts
		}
		if !acc.claimSet[cid] {
			acc.claimSet[cid] = true
			acc.node.Count++
		}
		if claimSeen[cid] == nil {
			claimSeen[cid] = map[string]bool{}
		}
		if !claimSeen[cid][key] {
			claimSeen[cid][key] = true
			claimNodes[cid] = append(claimNodes[cid], key)
		}
		if convKey != "" {
			acc.convSet[convKey] = true
			if convNodes[convKey] == nil {
				convNodes[convKey] = map[string]bool{}
			}
			convNodes[convKey][key] = true
			if connector != "" {
				convConn[convKey] = connector
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	assembleFullGraphSnapshot(snap, rawGraphSnapshotData{
		ownerHints: ownerHints,
		storedRels: storedRels,
		nowUTC:     nowUTC,
		rawNodes:   rawNodes,
		claimNodes: claimNodes,
		claimConn:  claimConn,
		claimTS:    claimTS,
		convNodes:  convNodes,
		convConn:   convConn,
		hiddenKeys: hiddenKeys,
		monthSet:   monthSet,
	}, includeSelf)
	return snap, nil
}
