package graphintel

import (
	"math"
	"sort"
)

// DetectCommunities runs fast deterministic Louvain-style modularity optimization
// over the undirected weighted graph and names each community after its strongest anchor node.
func DetectCommunities(nodes []TopologyNode, edges []TopologyEdge) (commIDByKey map[string]int, commNameByID map[int]string) {
	commIDByKey = make(map[string]int, len(nodes))
	commNameByID = map[int]string{}
	if len(nodes) == 0 {
		return commIDByKey, commNameByID
	}

	idxByKey := make(map[string]int, len(nodes))
	for i, n := range nodes {
		idxByKey[n.Key] = i
	}

	type adj struct {
		to int
		w  float64
	}
	graph := make([][]adj, len(nodes))
	deg := make([]float64, len(nodes))
	totalW := 0.0
	for _, e := range edges {
		u, okU := idxByKey[e.Source]
		v, okV := idxByKey[e.Target]
		if !okU || !okV || u == v {
			continue
		}
		w := e.Score
		if w <= 0 {
			w = math.Max(1, float64(e.Weight))
		}
		if e.EpistemicTier == TierFact || e.EpistemicTier == TierSelector || e.Kind == "hierarchy" {
			w *= 2.2
		} else if e.EpistemicTier == TierInferred {
			w *= 1.65
		}
		graph[u] = append(graph[u], adj{to: v, w: w})
		graph[v] = append(graph[v], adj{to: u, w: w})
		deg[u] += w
		deg[v] += w
		totalW += w
	}

	comm := make([]int, len(nodes))
	commTot := make([]float64, len(nodes))
	for i := range nodes {
		comm[i] = i
		commTot[i] = deg[i]
	}

	if totalW > 0 {
		m2 := 2.0 * totalW
		// Deterministic node visit order: highest degree first.
		order := make([]int, len(nodes))
		for i := range order {
			order[i] = i
		}
		sort.Slice(order, func(i, j int) bool {
			if deg[order[i]] != deg[order[j]] {
				return deg[order[i]] > deg[order[j]]
			}
			return nodes[order[i]].Key < nodes[order[j]].Key
		})

		const maxPasses = 12
		for pass := 0; pass < maxPasses; pass++ {
			moved := false
			for _, u := range order {
				if len(graph[u]) == 0 {
					continue
				}
				oldC := comm[u]
				ki := deg[u]
				commTot[oldC] -= ki

				weightsByComm := map[int]float64{}
				for _, nb := range graph[u] {
					weightsByComm[comm[nb.to]] += nb.w
				}

				bestC := oldC
				// Baseline gain MUST be the modularity contribution of staying in oldC (not 0.0).
				bestGain := weightsByComm[oldC] - (commTot[oldC]*ki)/m2
				// Iterate in sorted community order for strict determinism.
				cKeys := make([]int, 0, len(weightsByComm))
				for c := range weightsByComm {
					cKeys = append(cKeys, c)
				}
				sort.Ints(cKeys)
				for _, c := range cKeys {
					kIn := weightsByComm[c]
					gain := kIn - (commTot[c]*ki)/m2
					if gain > bestGain+1e-9 {
						bestGain = gain
						bestC = c
					}
				}
				comm[u] = bestC
				commTot[bestC] += ki
				if bestC != oldC {
					moved = true
				}
			}
			if !moved {
				break
			}
		}

		// Phase 2 Louvain aggregation: collapse communities into super-nodes and run a coarse modularity pass
		// so strongly interconnected micro-clusters merge into coherent topical islands.
		superMap := map[int]int{}
		var superIDs []int
		for _, c := range comm {
			if _, ok := superMap[c]; !ok {
				superMap[c] = len(superIDs)
				superIDs = append(superIDs, c)
			}
		}
		if len(superIDs) > 1 && len(superIDs) < len(nodes) {
			ns := len(superIDs)
			type spair struct{ a, b int }
			superEdgeW := map[spair]float64{}
			superDeg := make([]float64, ns)
			for u := range graph {
				su := superMap[comm[u]]
				for _, nb := range graph[u] {
					sv := superMap[comm[nb.to]]
					superDeg[su] += nb.w
					if su < sv {
						superEdgeW[spair{su, sv}] += nb.w
					}
				}
			}
			superAdj := make([][]adj, ns)
			for p, w := range superEdgeW {
				superAdj[p.a] = append(superAdj[p.a], adj{to: p.b, w: w})
				superAdj[p.b] = append(superAdj[p.b], adj{to: p.a, w: w})
			}
			sComm := make([]int, ns)
			sTot := make([]float64, ns)
			for i := 0; i < ns; i++ {
				sComm[i] = i
				sTot[i] = superDeg[i]
			}
			for pass := 0; pass < 6; pass++ {
				sMoved := false
				for su := 0; su < ns; su++ {
					if len(superAdj[su]) == 0 {
						continue
					}
					oldS := sComm[su]
					ki := superDeg[su]
					sTot[oldS] -= ki
					wByS := map[int]float64{}
					for _, nb := range superAdj[su] {
						wByS[sComm[nb.to]] += nb.w
					}
					bestS := oldS
					bestG := wByS[oldS] - (sTot[oldS]*ki)/m2
					keys := make([]int, 0, len(wByS))
					for c := range wByS {
						keys = append(keys, c)
					}
					sort.Ints(keys)
					for _, c := range keys {
						g := wByS[c] - (sTot[c]*ki)/m2
						if g > bestG+1e-9 {
							bestG = g
							bestS = c
						}
					}
					sComm[su] = bestS
					sTot[bestS] += ki
					if bestS != oldS {
						sMoved = true
					}
				}
				if !sMoved {
					break
				}
			}
			for i := range comm {
				comm[i] = sComm[superMap[comm[i]]]
			}
		}
	}

	// Renumber communities cleanly by descending member claim volume.
	members := map[int][]int{}
	for i, c := range comm {
		members[c] = append(members[c], i)
	}
	type cSummary struct {
		rawID      int
		totalCount int
		anchorName string
		memberIdx  []int
	}
	summaries := make([]cSummary, 0, len(members))
	for cid, idxs := range members {
		totalCnt := 0
		bestAnchorScore := -1.0
		anchorName := ""
		for _, idx := range idxs {
			n := nodes[idx]
			totalCnt += n.Count
			kindBoost := 1.0
			switch n.Kind {
			case "area":
				kindBoost = 1.65
			case "project":
				kindBoost = 1.35
			case "organization":
				kindBoost = 1.25
			}
			sc := float64(n.Count)*kindBoost + deg[idx]*0.2
			if sc > bestAnchorScore || (sc == bestAnchorScore && n.Name < anchorName) {
				bestAnchorScore = sc
				anchorName = n.Name
			}
		}
		summaries = append(summaries, cSummary{
			rawID:      cid,
			totalCount: totalCnt,
			anchorName: anchorName,
			memberIdx:  idxs,
		})
	}
	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].totalCount != summaries[j].totalCount {
			return summaries[i].totalCount > summaries[j].totalCount
		}
		return summaries[i].anchorName < summaries[j].anchorName
	})

	for newID, s := range summaries {
		commNameByID[newID] = s.anchorName
		for _, idx := range s.memberIdx {
			commIDByKey[nodes[idx].Key] = newID
		}
	}
	return commIDByKey, commNameByID
}

// ComputeBetweenness computes normalized Brandes shortest-path betweenness centrality
// across the unweighted connected topology (fast O(V*E) for V <= 1000).
func ComputeBetweenness(nodes []TopologyNode, edges []TopologyEdge) map[string]float64 {
	n := len(nodes)
	out := make(map[string]float64, n)
	if n < 3 {
		return out
	}
	idxByKey := make(map[string]int, n)
	for i, nd := range nodes {
		idxByKey[nd.Key] = i
	}
	adj := make([][]int, n)
	seen := map[[2]int]bool{}
	for _, e := range edges {
		u, okU := idxByKey[e.Source]
		v, okV := idxByKey[e.Target]
		if !okU || !okV || u == v {
			continue
		}
		a, b := u, v
		if a > b {
			a, b = b, a
		}
		if seen[[2]int{a, b}] {
			continue
		}
		seen[[2]int{a, b}] = true
		adj[u] = append(adj[u], v)
		adj[v] = append(adj[v], u)
	}

	cb := make([]float64, n)
	for s := 0; s < n; s++ {
		if len(adj[s]) == 0 {
			continue
		}
		stack := make([]int, 0, n)
		pred := make([][]int, n)
		sigma := make([]float64, n)
		dist := make([]int, n)
		for i := range dist {
			dist[i] = -1
		}
		sigma[s] = 1
		dist[s] = 0
		queue := []int{s}
		for head := 0; head < len(queue); head++ {
			v := queue[head]
			stack = append(stack, v)
			for _, w := range adj[v] {
				if dist[w] < 0 {
					queue = append(queue, w)
					dist[w] = dist[v] + 1
				}
				if dist[w] == dist[v]+1 {
					sigma[w] += sigma[v]
					pred[w] = append(pred[w], v)
				}
			}
		}
		delta := make([]float64, n)
		for i := len(stack) - 1; i >= 0; i-- {
			w := stack[i]
			for _, v := range pred[w] {
				if sigma[w] > 0 {
					delta[v] += (sigma[v] / sigma[w]) * (1 + delta[w])
				}
			}
			if w != s {
				cb[w] += delta[w]
			}
		}
	}

	maxVal := 0.0
	for i := range cb {
		cb[i] /= 2.0 // undirected graph
		if cb[i] > maxVal {
			maxVal = cb[i]
		}
	}
	if maxVal > 0 {
		for i, nd := range nodes {
			out[nd.Key] = math.Round((cb[i]/maxVal)*1000) / 1000
		}
	}
	return out
}
