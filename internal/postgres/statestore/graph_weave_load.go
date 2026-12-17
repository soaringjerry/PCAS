package statestore

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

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
		sensFilter, err := LoadGraphSensitivityFilterTx(ctx, tx, owner)
		if err != nil {
			return err
		}
		blockedConns := sensFilter.BlockedConnectorsSlice()
		blockedCats := sensFilter.BlockedCategoriesSlice()
		blockedEnts := sensFilter.BlockedEntityIDsSlice()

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
  coalesce((SELECT p.name FROM entity_relations rel JOIN owner_memory_records pr ON (pr.owner_id, pr.id) = (rel.owner_id, rel.to_entity_id) AND pr.state = 'active' JOIN entity_versions p ON (p.owner_id, p.entity_id, p.version) = (pr.owner_id, pr.id, pr.version) WHERE rel.owner_id = er.owner_id AND rel.from_entity_id = er.id AND rel.undone_at IS NULL AND rel.relation_type IN ('belongs_to','part_of') LIMIT 1), ''),
  coalesce((SELECT jsonb_agg(a.alias) FROM aliases a WHERE a.owner_id = er.owner_id AND a.entity_id = er.id AND a.entity_version = er.version), '[]'::jsonb),
  coalesce((
    SELECT jsonb_agg(es.selector_kind || ':' || es.selector_value)
    FROM entity_selectors es
    LEFT JOIN sources ss ON es.source_id IS NOT NULL AND (ss.owner_id, ss.id) = (es.owner_id, es.source_id)
    WHERE es.owner_id = er.owner_id AND es.entity_id = er.id
      AND (cardinality($2::text[]) = 0 OR ss.id IS NULL OR NOT (ss.connector = ANY($2::text[])))
  ), '[]'::jsonb),
  coalesce(ws.rule_version, 0),
  coalesce(ws.input_hash, ''),
  ws.woven_at
FROM owner_memory_records er
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
LEFT JOIN graph_weaver_state ws ON (ws.owner_id, ws.entity_id) = (er.owner_id, er.id)
WHERE er.owner_id = $1 AND er.kind = 'entity' AND er.state = 'active'
  AND ev.entity_type IN ('project','area','organization','person','place','topic')
  AND coalesce(ev.disambiguation->>'hidden_in_graph', 'false') <> 'true'
  AND (cardinality($3::uuid[]) = 0 OR NOT (er.id = ANY($3::uuid[])))
  AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = er.owner_id AND m.merged_id = er.id AND m.undone_at IS NULL)`,
			ownerStr, blockedConns, blockedEnts)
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
LEFT JOIN claim_src cs ON cs.claim_id = l.claim_id`, ownerStr, blockedCats, blockedConns, blockedEnts)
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
		// Prioritize claims connecting >= 2 cluster entities FIRST so token budget goes to relational evidence,
		// then claims touching seed, then recency. Deduplicate source metadata into compact Sources dictionary (S1..Sk).
		sort.Slice(scList, func(i, j int) bool {
			multiI, multiJ := scList[i].hits >= 2, scList[j].hits >= 2
			if multiI != multiJ {
				return multiI
			}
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
		sourceAliasByKey := map[string]string{}
		includedClaims := map[string]bool{}
		approxBytes := len(out.Payload.Entities) * 140
		for _, sc := range scList {
			txt := strings.TrimSpace(sc.cr.text)
			if r := []rune(txt); len(r) > 180 {
				txt = string(r[:180])
			}
			est := len(txt) + len(sc.entAlias)*8 + 64
			if len(out.Payload.Claims) >= 8 && approxBytes+est > graphintel.WeaveBatchMaxBytes {
				break
			}
			approxBytes += est
			cAlias := fmt.Sprintf("C%d", len(out.Payload.Claims)+1)
			var sAlias string
			stitle := strings.TrimSpace(sc.cr.sourceTitle)
			if r := []rune(stitle); len(r) > 60 {
				stitle = string(r[:60])
			}
			if stitle != "" || sc.cr.connector != "" {
				sKey := sc.cr.connector + "|" + stitle
				var ok bool
				sAlias, ok = sourceAliasByKey[sKey]
				if !ok {
					sAlias = fmt.Sprintf("S%d", len(out.Payload.Sources)+1)
					sourceAliasByKey[sKey] = sAlias
					out.Payload.Sources = append(out.Payload.Sources, graphintel.WeaveSourceMeta{
						Alias:     sAlias,
						Title:     stitle,
						Connector: sc.cr.connector,
					})
				}
			}
			out.Payload.Claims = append(out.Payload.Claims, graphintel.WeaveClaimInput{
				Alias:       cAlias,
				ClaimID:     sc.cr.id,
				SourceID:    sc.cr.sourceID,
				Entities:    sc.entAlias,
				Date:        sc.cr.ts.UTC().Format("2006-01-02"),
				SourceAlias: sAlias,
				Text:        txt,
			})
			includedClaims[sc.cr.id] = true
			if memory.ID(sc.cr.id).Valid() {
				out.Refs = append(out.Refs, memory.Ref{ID: memory.ID(sc.cr.id), Version: sc.cr.version, Kind: memory.ClaimKind})
			}
		}

		// Compute honest watermark set: always mark seedID (its top relational evidence was inspected),
		// and ONLY mark neighbor entities whose 100% of active claims were included in this batch.
		completeIDs := []string{seedID}
		for _, eid := range clusterIDs {
			if eid == seedID {
				continue
			}
			e := entities[eid]
			if e == nil || len(e.claimIDs) == 0 {
				continue
			}
			allSeen := true
			for _, cid := range e.claimIDs {
				if !includedClaims[cid] {
					allSeen = false
					break
				}
			}
			if allSeen {
				completeIDs = append(completeIDs, eid)
			}
		}
		out.CompleteEntityIDs = completeIDs

		// Load existing active AND user-rejected edges inside this cluster so the AI avoids
		// duplicating good edges and never regenerates edges the user explicitly deleted.
		exRows, exErr := tx.Query(ctx, `
SELECT from_entity_id::text, to_entity_id::text, relation_type, label, valid_to, undone_at IS NOT NULL AS is_rejected
FROM entity_relations
WHERE owner_id = $1
  AND from_entity_id = ANY($2::uuid[]) AND to_entity_id = ANY($2::uuid[])`, ownerStr, clusterIDs)
		if exErr != nil {
			return exErr
		}
		for exRows.Next() {
			var fid, tid, rt, lbl string
			var vt *time.Time
			var isRejected bool
			if err := exRows.Scan(&fid, &tid, &rt, &lbl, &vt, &isRejected); err != nil {
				exRows.Close()
				return err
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
			if ee.From == "" || ee.To == "" {
				continue
			}
			if isRejected {
				out.Payload.RejectedEdges = append(out.Payload.RejectedEdges, ee)
			} else {
				out.Payload.ExistingEdges = append(out.Payload.ExistingEdges, ee)
			}
		}
		if err := exRows.Err(); err != nil {
			exRows.Close()
			return err
		}
		exRows.Close()

		found = len(out.Payload.Entities) >= 2 && len(out.Payload.Claims) > 0
		return nil
	})
	return out, found, err
}
