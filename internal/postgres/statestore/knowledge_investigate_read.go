package statestore

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

func escapeLike(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(q)
}

func (s *State) ReadKnowledgeSubgraph(ctx context.Context, scope memory.Scope, centerKey string, hops, maxNodes int) (workspace.KnowledgeSubgraph, error) {
	out := workspace.KnowledgeSubgraph{
		CenterKey:   centerKey,
		Hops:        hops,
		Nodes:       []workspace.KnowledgeGraphNode{},
		Edges:       []workspace.KnowledgeGraphEdge{},
		Communities: []workspace.KnowledgeCommunity{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !validKnowledgeKey(centerKey) {
		return out, memory.ErrInvalid
	}
	if hops < 1 {
		hops = 1
	}
	if hops > 2 {
		hops = 2
	}
	if maxNodes <= 0 {
		maxNodes = 48
	}
	if maxNodes < 10 {
		maxNodes = 10
	}
	if maxNodes > 120 {
		maxNodes = 120
	}
	owner := string(scope.OwnerID)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		// Allow self node ONLY if centerKey is actually the hidden self entity (avoid 2x double-run on 404).
		snap, err := s.loadFullGraphSnapshotCachedTx(ctx, tx, owner, false, "")
		if err != nil {
			return err
		}
		if snap.allNodes[centerKey] == nil && snap.excludedSelfKeys[centerKey] {
			snap, err = s.loadFullGraphSnapshotCachedTx(ctx, tx, owner, true, "")
			if err != nil {
				return err
			}
		}
		center := snap.allNodes[centerKey]
		if center == nil {
			return memory.ErrNotFound
		}
		out.CenterName = center.Name
		out.Hops = hops

		topoByKey := make(map[string]graphintel.TopologyNode, len(snap.topoNodes))
		for _, tn := range snap.topoNodes {
			topoByKey[tn.Key] = tn
		}
		pickedKeys, pickedEdges := graphintel.ExtractSubgraph(topoByKey, snap.allEdges, centerKey, hops, maxNodes)

		deg := map[string]int{}
		for _, e := range pickedEdges {
			deg[e.Source]++
			deg[e.Target]++
			out.Edges = append(out.Edges, toWorkspaceEdge(e))
		}
		commCounts := map[int]int{}
		for k := range pickedKeys {
			n := snap.allNodes[k]
			if n == nil {
				continue
			}
			cp := *n
			cp.Degree = deg[cp.Key]
			commCounts[cp.CommunityID]++
			out.Nodes = append(out.Nodes, cp)
		}
		sort.Slice(out.Nodes, func(i, j int) bool {
			if out.Nodes[i].Key == centerKey {
				return true
			}
			if out.Nodes[j].Key == centerKey {
				return false
			}
			if out.Nodes[i].Count != out.Nodes[j].Count {
				return out.Nodes[i].Count > out.Nodes[j].Count
			}
			return out.Nodes[i].Name < out.Nodes[j].Name
		})
		for cid, cnt := range commCounts {
			out.Communities = append(out.Communities, workspace.KnowledgeCommunity{
				ID:    cid,
				Name:  snap.commNameByID[cid],
				Count: cnt,
			})
		}
		sort.Slice(out.Communities, func(i, j int) bool { return out.Communities[i].Count > out.Communities[j].Count })
		return nil
	})
	return out, err
}

// ReadKnowledgePath finds the shortest multi-hop link between two arbitrary nodes across the
// full database AND evaluates their pgvector semantic centroid similarity (dark bridge check).
func (s *State) ReadKnowledgePath(ctx context.Context, scope memory.Scope, fromKey, toKey string) (workspace.KnowledgePathResult, error) {
	out := workspace.KnowledgePathResult{
		FromKey: fromKey,
		ToKey:   toKey,
		Nodes:   []workspace.KnowledgeGraphNode{},
		Edges:   []workspace.KnowledgeGraphEdge{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !validKnowledgeKey(fromKey) || !validKnowledgeKey(toKey) || fromKey == toKey {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		snap, err := s.loadFullGraphSnapshotCachedTx(ctx, tx, owner, false, "")
		if err != nil {
			return err
		}
		if (snap.allNodes[fromKey] == nil && snap.excludedSelfKeys[fromKey]) || (snap.allNodes[toKey] == nil && snap.excludedSelfKeys[toKey]) {
			snap, err = s.loadFullGraphSnapshotCachedTx(ctx, tx, owner, true, "")
			if err != nil {
				return err
			}
		}
		nA, nB := snap.allNodes[fromKey], snap.allNodes[toKey]
		if nA == nil || nB == nil {
			return memory.ErrNotFound
		}

		nodeKeys, edgePath, found := graphintel.FindShortestPath(snap.allEdges, fromKey, toKey, 6, snap.topoNodes...)
		if found {
			out.Found = true
			out.Hops = len(edgePath)
			for _, k := range nodeKeys {
				if n := snap.allNodes[k]; n != nil {
					out.Nodes = append(out.Nodes, *n)
				}
			}
			for _, e := range edgePath {
				out.Edges = append(out.Edges, toWorkspaceEdge(e))
			}
		} else {
			out.Nodes = []workspace.KnowledgeGraphNode{*nA, *nB}
		}

		// Also compute pgvector semantic centroid cosine similarity between the two entities.
		if nA.EntityID != "" && nB.EntityID != "" {
			if sim, ok := entityPairCentroidSimilarityTx(ctx, tx, owner, nA.EntityID, nB.EntityID); ok {
				out.SemanticSimilarity = math.Round(sim*1000) / 1000
				if sim >= graphintel.SemanticBridgeMinCosine && (!found || out.Hops >= 3) {
					out.SemanticBridge = true
				}
			}
		}
		return nil
	})
	return out, err
}

func entityPairCentroidSimilarityTx(ctx context.Context, tx pgx.Tx, owner, entityA, entityB string) (float64, bool) {
	var sim *float64
	err := tx.QueryRow(ctx, `
WITH active_model AS (
  SELECT model, dimensions
  FROM embeddings e JOIN owner_memory_records r ON (r.owner_id,r.id)=(e.owner_id,e.record_id)
  WHERE e.owner_id = $1
  GROUP BY model, dimensions
  ORDER BY count(*) DESC
  LIMIT 1
),
claims_a AS (
  SELECT DISTINCT r.id, r.version
  FROM owner_memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  LEFT JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND cl.retired = ''
    AND (c.subject_id = $2::uuid OR cm.entity_id = $2::uuid)
),
claims_b AS (
  SELECT DISTINCT r.id, r.version
  FROM owner_memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  LEFT JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND cl.retired = ''
    AND (c.subject_id = $3::uuid OR cm.entity_id = $3::uuid)
),
cent_a AS (
  SELECT avg(e.embedding) AS v
  FROM claims_a ca
  JOIN active_model am ON true
  JOIN embeddings e ON (e.owner_id, e.record_id, e.record_version, e.model) = ($1, ca.id, ca.version, am.model)
),
cent_b AS (
  SELECT avg(e.embedding) AS v
  FROM claims_b cb
  JOIN active_model am ON true
  JOIN embeddings e ON (e.owner_id, e.record_id, e.record_version, e.model) = ($1, cb.id, cb.version, am.model)
)
SELECT 1.0 - (cent_a.v <=> cent_b.v)
FROM cent_a, cent_b
WHERE cent_a.v IS NOT NULL AND cent_b.v IS NOT NULL`, owner, entityA, entityB).Scan(&sim)
	if err != nil || sim == nil || math.IsNaN(*sim) || math.IsInf(*sim, 0) {
		return 0, false
	}
	return *sim, true
}

// SearchKnowledgeEntities searches across ALL active graph entities and aliases in PostgreSQL
// (never trapped inside the Top-50 viewport) with escaped ILIKE matching and claim-volume ranking.
func (s *State) SearchKnowledgeEntities(ctx context.Context, scope memory.Scope, query string, limit int) ([]workspace.KnowledgeSearchHit, error) {
	out := []workspace.KnowledgeSearchHit{}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return out, nil
	}
	if limit <= 0 || limit > 25 {
		limit = 12
	}
	owner := string(scope.OwnerID)
	escaped := "%" + escapeLike(q) + "%"
	prefix := escapeLike(q) + "%"

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
WITH matched AS (
  SELECT er.id, ev.entity_type, ev.name,
    CASE
      WHEN lower(ev.name) = lower($2) THEN 0
      WHEN ev.name ILIKE $4 ESCAPE '\' THEN 1
      WHEN EXISTS (SELECT 1 FROM aliases a WHERE a.owner_id = er.owner_id AND a.entity_id = er.id AND lower(a.alias) = lower($2)) THEN 2
      ELSE 3
    END AS match_rank
  FROM owner_memory_records er
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
  WHERE er.owner_id = $1 AND er.kind = 'entity' AND er.state = 'active'
    AND ev.entity_type IN ('area','project','organization','person','place','topic')
    AND coalesce(ev.disambiguation->>'hidden_in_graph', 'false') <> 'true'
    AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = er.owner_id AND m.merged_id = er.id AND m.undone_at IS NULL)
    AND (
      ev.name ILIKE $3 ESCAPE '\'
      OR EXISTS (SELECT 1 FROM aliases a WHERE a.owner_id = er.owner_id AND a.entity_id = er.id AND a.alias ILIKE $3 ESCAPE '\')
    )
),
scored AS (
  SELECT m.id, m.entity_type, m.name, m.match_rank,
    coalesce((
      SELECT count(DISTINCT x.claim_id)
      FROM (
        SELECT cm.claim_id
        FROM claim_mentions cm
        JOIN owner_memory_records cr ON (cr.owner_id, cr.id, cr.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
        JOIN claims cl ON (cl.owner_id, cl.id) = (cr.owner_id, cr.id)
        WHERE cm.owner_id = $1 AND cm.entity_id = m.id AND cr.state = 'active' AND cl.retired = ''
        UNION
        SELECT c.claim_id
        FROM claim_revisions c
        JOIN owner_memory_records cr ON (cr.owner_id, cr.id, cr.version) = (c.owner_id, c.claim_id, c.version)
        JOIN claims cl ON (cl.owner_id, cl.id) = (cr.owner_id, cr.id)
        WHERE c.owner_id = $1 AND c.subject_id = m.id AND cr.state = 'active' AND cl.retired = ''
      ) x
    ), 0) AS claim_count,
    (
      SELECT max(coalesce(rv.expressed_at, cr.updated_at))
      FROM claim_mentions cm
      JOIN owner_memory_records cr ON (cr.owner_id, cr.id, cr.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
      JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (cr.owner_id, cr.id, cr.version)
      WHERE cm.owner_id = $1 AND cm.entity_id = m.id AND cr.state = 'active' AND rv.state = 'active'
    ) AS latest_at
  FROM matched m
)
SELECT s.id::text, s.entity_type, s.name, s.claim_count, s.latest_at
FROM scored s
WHERE s.claim_count > 0
ORDER BY s.match_rank ASC, s.claim_count DESC, length(s.name) ASC
LIMIT $5`, owner, q, escaped, prefix, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var h workspace.KnowledgeSearchHit
			var latest *time.Time
			if err := rows.Scan(&h.EntityID, &h.Kind, &h.Name, &h.Count, &latest); err != nil {
				return err
			}
			if h.Kind == "place" {
				h.Key = "place:" + h.EntityID
			} else {
				h.Key = "entity:" + h.EntityID
			}
			if latest != nil {
				h.LatestAt = latest.UTC().Format(time.RFC3339)
			}
			out = append(out, h)
		}
		return rows.Err()
	})
	return out, err
}

// ReadEdgeEvidence resolves grounded claim texts and source titles for any clicked graph edge
// so users can inspect and verify every edge directly against original records.
func (s *State) ReadEdgeEvidence(ctx context.Context, scope memory.Scope, claimIDs, sourceIDs []string) ([]workspace.EdgeEvidenceItem, error) {
	out := []workspace.EdgeEvidenceItem{}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	validClaims := make([]string, 0, min(len(claimIDs), 12))
	for _, id := range claimIDs {
		if memory.ID(id).Valid() && len(validClaims) < 12 {
			validClaims = append(validClaims, id)
		}
	}
	validSources := make([]string, 0, min(len(sourceIDs), 8))
	for _, id := range sourceIDs {
		if memory.ID(id).Valid() && len(validSources) < 8 {
			validSources = append(validSources, id)
		}
	}
	if len(validClaims) == 0 && len(validSources) == 0 {
		return out, nil
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		seenSrc := map[string]bool{}
		if len(validClaims) > 0 {
			rows, err := tx.Query(ctx, `
SELECT r.id::text, coalesce(c.value #>> '{}', ''), coalesce(rv.expressed_at, r.updated_at),
  coalesce(ev1.source_id, ''), coalesce(ev1.title, ''), coalesce(ev1.connector, '')
FROM owner_memory_records r
JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
LEFT JOIN LATERAL (
  SELECT e.source_id::text AS source_id, coalesce(sv.title, '') AS title, coalesce(s.connector, '') AS connector
  FROM evidence e
  LEFT JOIN source_versions sv ON (sv.owner_id, sv.source_id, sv.version) = (e.owner_id, e.source_id, e.source_version)
  LEFT JOIN sources s ON (s.owner_id, s.id) = (e.owner_id, e.source_id)
  WHERE e.owner_id = r.owner_id AND e.target_id = r.id AND e.target_version = r.version
  ORDER BY e.id ASC
  LIMIT 1
) ev1 ON true
WHERE r.owner_id = $1 AND r.id = ANY($2::uuid[]) AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
ORDER BY coalesce(rv.expressed_at, r.updated_at) DESC`, owner, validClaims)
			if err != nil {
				return err
			}
			for rows.Next() {
				var it workspace.EdgeEvidenceItem
				var ts time.Time
				if err := rows.Scan(&it.ClaimID, &it.Text, &ts, &it.SourceID, &it.SourceTitle, &it.Connector); err != nil {
					rows.Close()
					return err
				}
				it.ExpressedAt = ts.UTC().Format("2006-01-02")
				if it.SourceID != "" {
					seenSrc[it.SourceID] = true
				}
				out = append(out, it)
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			rows.Close()
		}
		if len(validSources) > 0 && len(out) < 10 {
			rows, err := tx.Query(ctx, `
SELECT r.id::text, coalesce(sv.title, ''), coalesce(s.connector, ''), left(coalesce(sv.body, ''), 240), coalesce(rv.expressed_at, r.updated_at)
FROM owner_memory_records r
JOIN sources s ON (s.owner_id, s.id) = (r.owner_id, r.id)
JOIN source_versions sv ON (sv.owner_id, sv.source_id, sv.version) = (r.owner_id, r.id, r.version)
JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
WHERE r.owner_id = $1 AND r.id = ANY($2::uuid[]) AND r.state = 'active' AND rv.state = 'active'
ORDER BY coalesce(rv.expressed_at, r.updated_at) DESC`, owner, validSources)
			if err != nil {
				return err
			}
			for rows.Next() {
				var it workspace.EdgeEvidenceItem
				var ts time.Time
				if err := rows.Scan(&it.SourceID, &it.SourceTitle, &it.Connector, &it.Text, &ts); err != nil {
					rows.Close()
					return err
				}
				if seenSrc[it.SourceID] {
					continue
				}
				it.ExpressedAt = ts.UTC().Format("2006-01-02")
				out = append(out, it)
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			rows.Close()
		}
		return nil
	})
	return out, err
}
