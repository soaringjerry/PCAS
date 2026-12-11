package statestore

import (
	"context"
	"math"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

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
	if maxNodes <= 0 || maxNodes > 80 {
		maxNodes = 48
	}
	owner := string(scope.OwnerID)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		// Allow self node if the user explicitly focused it; otherwise stay de-biased.
		snap, err := loadFullGraphSnapshotTx(ctx, tx, owner, false, "")
		if err != nil {
			return err
		}
		if snap.allNodes[centerKey] == nil {
			// Retry with includeSelf=true in case the requested center node is the owner self entity.
			snap, err = loadFullGraphSnapshotTx(ctx, tx, owner, true, "")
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
		snap, err := loadFullGraphSnapshotTx(ctx, tx, owner, false, "")
		if err != nil {
			return err
		}
		if snap.allNodes[fromKey] == nil || snap.allNodes[toKey] == nil {
			snap, err = loadFullGraphSnapshotTx(ctx, tx, owner, true, "")
			if err != nil {
				return err
			}
		}
		nA, nB := snap.allNodes[fromKey], snap.allNodes[toKey]
		if nA == nil || nB == nil {
			return memory.ErrNotFound
		}

		nodeKeys, edgePath, found := graphintel.FindShortestPath(snap.allEdges, fromKey, toKey, 6)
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
  FROM embeddings
  WHERE owner_id = $1
  GROUP BY model, dimensions
  ORDER BY count(*) DESC
  LIMIT 1
),
claims_a AS (
  SELECT DISTINCT r.id, r.version
  FROM memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  LEFT JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND cl.retired = ''
    AND (c.subject_id = $2::uuid OR cm.entity_id = $2::uuid)
),
claims_b AS (
  SELECT DISTINCT r.id, r.version
  FROM memory_records r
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
