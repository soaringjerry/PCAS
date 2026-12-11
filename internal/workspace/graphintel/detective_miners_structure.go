package graphintel

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// 3. pgvector Semantic Dark Bridges: graph-distant (>=3 hops or disconnected) entity pairs
// whose claim embedding centroids have cosine similarity >= 0.78.
func mineSemanticDarkBridges(ds DetectiveDataset, nodeByID map[string]TopologyNode, nodeByKey map[string]TopologyNode) []DetectiveCandidate {
	if len(ds.Centroids) < 2 {
		return nil
	}
	// Precompute unweighted adjacency for fast 2-hop distance check.
	adj := map[string]map[string]bool{}
	for _, e := range ds.Edges {
		if adj[e.Source] == nil {
			adj[e.Source] = map[string]bool{}
		}
		if adj[e.Target] == nil {
			adj[e.Target] = map[string]bool{}
		}
		adj[e.Source][e.Target] = true
		adj[e.Target][e.Source] = true
	}
	withinTwoHops := func(ka, kb string) bool {
		if ka == kb || adj[ka][kb] {
			return true
		}
		for mid := range adj[ka] {
			if adj[mid][kb] {
				return true
			}
		}
		return false
	}

	// Cap centroid pairs to top 160 well-supported entities to stay sub-50ms.
	valid := make([]EntityCentroid, 0, len(ds.Centroids))
	for _, c := range ds.Centroids {
		n, ok := nodeByID[c.EntityID]
		if !ok || c.ClaimCount < 2 || len(c.Vector) == 0 || n.Kind == "area" {
			continue
		}
		valid = append(valid, c)
	}
	sort.Slice(valid, func(i, j int) bool {
		if valid[i].ClaimCount != valid[j].ClaimCount {
			return valid[i].ClaimCount > valid[j].ClaimCount
		}
		return valid[i].EntityID < valid[j].EntityID
	})
	if len(valid) > 160 {
		valid = valid[:160]
	}

	var out []DetectiveCandidate
	for i := 0; i < len(valid); i++ {
		na := nodeByID[valid[i].EntityID]
		for j := i + 1; j < len(valid); j++ {
			nb := nodeByID[valid[j].EntityID]
			if len(valid[i].Vector) != len(valid[j].Vector) {
				continue
			}
			// Skip trivial name duplicates/substrings (ontology merge candidates, not hidden bridges).
			la, lb := compactAlphaNum(na.Name), compactAlphaNum(nb.Name)
			if la != "" && lb != "" && (la == lb || strings.Contains(la, lb) || strings.Contains(lb, la)) {
				continue
			}
			if withinTwoHops(na.Key, nb.Key) {
				continue
			}
			sim := cosineSimilarity(valid[i].Vector, valid[j].Vector)
			if sim < SemanticBridgeMinCosine {
				continue
			}
			ev := append(pickRecentEvidence(ds.ActivityByEntity[na.EntityID], 3), pickRecentEvidence(ds.ActivityByEntity[nb.EntityID], 3)...)
			aID, bID := na.EntityID, nb.EntityID
			if aID > bID {
				aID, bID = bID, aID
			}
			out = append(out, DetectiveCandidate{
				Kind:                InsightSemanticBridge,
				DedupeKey:           fmt.Sprintf("sembridge:%s:%s", aID, bID),
				EntityID:            na.EntityID,
				EntityName:          na.Name,
				EntityKind:          na.Kind,
				SecondaryEntityID:   nb.EntityID,
				SecondaryEntityName: nb.Name,
				SecondaryEntityKind: nb.Kind,
				Headline:            fmt.Sprintf("「%s」与「%s」在图上无直接连线，但深层语义高度相通（相似度 %.2f）", na.Name, nb.Name, sim),
				SampleCount:         valid[i].ClaimCount + valid[j].ClaimCount,
				CounterexampleCount: 0,
				WindowDays:          365,
				Score:               4.0 + (sim-SemanticBridgeMinCosine)*22.0,
				Metrics: map[string]any{
					"cosineSimilarity": math.Round(sim*1000) / 1000,
					"graphHops":        ">=3",
					"claimsA":          valid[i].ClaimCount,
					"claimsB":          valid[j].ClaimCount,
				},
				Evidence: ev,
			})
		}
	}
	// Keep only top 6 dark bridges so they don't crowd out other insight families.
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

// 5. Structural Bridge Hubs: non-area entities with top Brandes betweenness spanning >= 2 distinct communities.
func mineStructuralHubs(ds DetectiveDataset, nodeByKey map[string]TopologyNode) []DetectiveCandidate {
	if len(ds.Nodes) < 12 {
		return nil
	}
	commNeighbors := map[string]map[int]bool{}
	for _, e := range ds.Edges {
		na, okA := nodeByKey[e.Source]
		nb, okB := nodeByKey[e.Target]
		if !okA || !okB {
			continue
		}
		if commNeighbors[na.Key] == nil {
			commNeighbors[na.Key] = map[int]bool{}
		}
		if commNeighbors[nb.Key] == nil {
			commNeighbors[nb.Key] = map[int]bool{}
		}
		commNeighbors[na.Key][nb.CommunityID] = true
		commNeighbors[nb.Key][na.CommunityID] = true
	}

	var out []DetectiveCandidate
	for _, n := range ds.Nodes {
		if n.IsOwnerSelf || n.Kind == "area" || n.Betweenness < 0.45 || n.EntityID == "" {
			continue
		}
		bridged := len(commNeighbors[n.Key])
		if bridged < 2 {
			continue
		}
		ev := pickRecentEvidence(ds.ActivityByEntity[n.EntityID], 5)
		if len(ev) < 3 {
			continue
		}
		out = append(out, DetectiveCandidate{
			Kind:                InsightStructuralHub,
			DedupeKey:           fmt.Sprintf("hub:%s", n.EntityID),
			EntityID:            n.EntityID,
			EntityName:          n.Name,
			EntityKind:          n.Kind,
			Headline:            fmt.Sprintf("「%s」是横跨 %d 个不同生活/工作社区的隐藏关键枢纽（介数 %.2f）", n.Name, bridged, n.Betweenness),
			SampleCount:         n.Count,
			CounterexampleCount: 0,
			WindowDays:          365,
			Score:               4.2 + n.Betweenness*2.5 + float64(bridged)*0.4,
			Metrics: map[string]any{
				"betweenness":        n.Betweenness,
				"communitiesBridged": bridged,
				"memoryCount":        n.Count,
			},
			Evidence: ev,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// 6. Rule/Goal/Decision Potential Conflicts (high-similarity semantic pairs passed to AI falsifier).
func mineConflicts(ds DetectiveDataset, nodeByID map[string]TopologyNode) []DetectiveCandidate {
	var out []DetectiveCandidate
	for _, cp := range ds.ConflictPairs {
		if cp.ClaimAID == "" || cp.ClaimBID == "" || cp.ClaimAID == cp.ClaimBID {
			continue
		}
		aID, bID := cp.ClaimAID, cp.ClaimBID
		if aID > bID {
			aID, bID = bID, aID
		}
		var eName, eKind string
		if n, ok := nodeByID[cp.EntityID]; ok {
			eName, eKind = n.Name, n.Kind
		}
		out = append(out, DetectiveCandidate{
			Kind:                InsightConflict,
			DedupeKey:           fmt.Sprintf("conflict:%s:%s", aID, bID),
			EntityID:            cp.EntityID,
			EntityName:          eName,
			EntityKind:          eKind,
			Headline:            fmt.Sprintf("两条高相关目标/规则可能存在隐性张力（相似度 %.2f）", cp.Similarity),
			SampleCount:         2,
			CounterexampleCount: 0,
			WindowDays:          365,
			Score:               4.6 + (cp.Similarity-0.75)*10.0,
			Metrics: map[string]any{
				"similarity": math.Round(cp.Similarity*1000) / 1000,
			},
			Evidence: []InsightSource{
				{ClaimID: cp.ClaimAID, SourceID: cp.SourceAID, Excerpt: clipRunes(cp.TextA, 240), At: cp.DateA},
				{ClaimID: cp.ClaimBID, SourceID: cp.SourceBID, Excerpt: clipRunes(cp.TextB, 240), At: cp.DateB},
			},
		})
		if len(out) >= 3 {
			break
		}
	}
	return out
}
func cosineSimilarity(a, b []float64) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
