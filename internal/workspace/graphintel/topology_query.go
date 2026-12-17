package graphintel

import (
	"container/heap"
	"math"
	"sort"

	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

type pathPQItem struct {
	node  string
	depth int
	cost  float64
}

type pathPQ []pathPQItem

func (p pathPQ) Len() int           { return len(p) }
func (p pathPQ) Less(i, j int) bool { return p[i].cost < p[j].cost }
func (p pathPQ) Swap(i, j int)      { p[i], p[j] = p[j], p[i] }
func (p *pathPQ) Push(x any)        { *p = append(*p, x.(pathPQItem)) }
func (p *pathPQ) Pop() any {
	old := *p
	n := len(old)
	it := old[n-1]
	*p = old[:n-1]
	return it
}

// FindShortestPath runs weighted Dijkstra (bounded by maxHops) between fromKey and toKey,
// using -log(confidence) edge weights plus hub-degree discounting so explicit semantic chains
// beat noisy generic mega-hub shortcuts.
func FindShortestPath(edges []TopologyEdge, fromKey, toKey string, maxHops int, nodes ...TopologyNode) (nodePath []string, edgePath []TopologyEdge, found bool) {
	if fromKey == "" || toKey == "" || fromKey == toKey {
		return nil, nil, false
	}
	if maxHops <= 0 || maxHops > 6 {
		maxHops = 5
	}
	adj := map[string][]TopologyEdge{}
	deg := map[string]int{}
	blocked := make(map[string]bool)
	for _, n := range nodes {
		if n.Origin == selfmemory.OriginSystemSelf {
			blocked[n.Key] = true
		}
	}
	for _, e := range edges {
		if e.Origin == selfmemory.OriginSystemSelf || blocked[e.Source] || blocked[e.Target] {
			continue
		}
		adj[e.Source] = append(adj[e.Source], e)
		adj[e.Target] = append(adj[e.Target], e)
		deg[e.Source]++
		deg[e.Target]++
	}

	edgeCost := func(e TopologyEdge, nextNode string) float64 {
		conf := e.Confidence
		if conf <= 0 {
			switch e.EpistemicTier {
			case TierFact, TierSelector:
				conf = 0.90
			case TierInferred:
				conf = 0.80
			case TierHypothesis:
				conf = 0.65
			default:
				conf = 0.35 + math.Min(0.25, math.Log1p(float64(max(1, e.Weight)))*0.08)
			}
		}
		if conf > 0.98 {
			conf = 0.98
		}
		if conf < 0.15 {
			conf = 0.15
		}
		tierBase := 1.0
		switch e.EpistemicTier {
		case TierFact, TierSelector:
			tierBase = 0.45
		case TierInferred:
			tierBase = 0.70
		case TierHypothesis:
			tierBase = 1.15
		default:
			tierBase = 1.85
		}
		if e.Kind == "hierarchy" {
			tierBase = 0.55
		}
		// Discount generic mega-hubs on intermediate hops (Adamic-Adar style penalty).
		hubPenalty := 0.0
		if nextNode != toKey && deg[nextNode] > 6 {
			hubPenalty = 0.28 * math.Log1p(float64(deg[nextNode]-6))
		}
		return tierBase + (-math.Log(conf)) + hubPenalty
	}

	bestCost := map[string]float64{fromKey: 0}
	prevNode := map[string]string{}
	prevEdge := map[string]TopologyEdge{}

	pq := &pathPQ{{node: fromKey, depth: 0, cost: 0}}
	heap.Init(pq)

	for pq.Len() > 0 {
		cur := heap.Pop(pq).(pathPQItem)
		if cur.cost > bestCost[cur.node]+1e-9 {
			continue
		}
		if cur.node == toKey {
			var revNodes []string
			var revEdges []TopologyEdge
			for p := toKey; p != fromKey; p = prevNode[p] {
				revNodes = append(revNodes, p)
				revEdges = append(revEdges, prevEdge[p])
			}
			revNodes = append(revNodes, fromKey)
			nodePath = make([]string, len(revNodes))
			for i := range revNodes {
				nodePath[i] = revNodes[len(revNodes)-1-i]
			}
			edgePath = make([]TopologyEdge, len(revEdges))
			for i := range revEdges {
				edgePath[i] = revEdges[len(revEdges)-1-i]
			}
			return nodePath, edgePath, true
		}
		if cur.depth >= maxHops {
			continue
		}
		for _, e := range adj[cur.node] {
			next := e.Target
			if next == cur.node {
				next = e.Source
			}
			nextCost := cur.cost + edgeCost(e, next)
			if prev, seen := bestCost[next]; !seen || nextCost+1e-9 < prev {
				bestCost[next] = nextCost
				prevNode[next] = cur.node
				prevEdge[next] = e
				heap.Push(pq, pathPQItem{node: next, depth: cur.depth + 1, cost: nextCost})
			}
		}
	}
	return nil, nil, false
}

// ExtractSubgraph collects the full 1..hops neighborhood around centerKey from the whole-DB edge set.
func ExtractSubgraph(nodesByKey map[string]TopologyNode, allEdges []TopologyEdge, centerKey string, hops, maxNodes int) (pickedKeys map[string]bool, pickedEdges []TopologyEdge) {
	pickedKeys = map[string]bool{}
	if _, ok := nodesByKey[centerKey]; !ok {
		return pickedKeys, nil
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

	adj := map[string][]TopologyEdge{}
	for _, e := range allEdges {
		adj[e.Source] = append(adj[e.Source], e)
		adj[e.Target] = append(adj[e.Target], e)
	}
	edgePriority := func(e TopologyEdge) float64 {
		b := e.Score + float64(e.Weight)*0.15
		switch e.EpistemicTier {
		case TierFact, TierSelector:
			b += 500
		case TierInferred:
			b += 420
		case TierHypothesis:
			b += 350
		}
		if e.Kind == "hierarchy" {
			b += 400
		}
		return b
	}
	for k := range adj {
		list := adj[k]
		sort.Slice(list, func(i, j int) bool {
			return edgePriority(list[i]) > edgePriority(list[j])
		})
	}

	pickedKeys[centerKey] = true
	if nodesByKey[centerKey].Origin == selfmemory.OriginSystemSelf {
		return pickedKeys, nil
	}
	terminal := map[string]bool{}
	frontier := []string{centerKey}
	for h := 0; h < hops && len(pickedKeys) < maxNodes && len(frontier) > 0; h++ {
		var nextFrontier []string
		// Allow generous 1-hop expansion (up to 24), narrower 2-hop expansion (up to 6 per neighbor).
		perNodeCap := 24
		if h >= 1 {
			perNodeCap = 6
		}
		for _, cur := range frontier {
			added := 0
			for _, e := range adj[cur] {
				if len(pickedKeys) >= maxNodes || added >= perNodeCap {
					break
				}
				nb := e.Target
				if nb == cur {
					nb = e.Source
				}
				if _, exists := nodesByKey[nb]; !exists {
					continue
				}
				leaf := e.Origin == selfmemory.OriginSystemSelf || nodesByKey[nb].Origin == selfmemory.OriginSystemSelf
				if leaf && h > 0 {
					continue
				}
				if !pickedKeys[nb] {
					pickedKeys[nb] = true
					terminal[nb] = leaf
					added++
				} else if leaf || !terminal[nb] || h > 0 {
					continue
				}
				if !leaf {
					delete(terminal, nb)
					nextFrontier = append(nextFrontier, nb)
				}
			}
		}
		frontier = nextFrontier
	}

	// Collect induced edges among pickedKeys (preserving all explicit edges + balanced co-occurrence edges).
	var explicit, co []TopologyEdge
	for _, e := range allEdges {
		if e.Source != centerKey && e.Target != centerKey && (terminal[e.Source] || terminal[e.Target] || e.Origin == selfmemory.OriginSystemSelf) {
			continue
		}
		if !pickedKeys[e.Source] || !pickedKeys[e.Target] {
			continue
		}
		if e.EpistemicTier == TierFact || e.EpistemicTier == TierInferred || e.EpistemicTier == TierSelector || e.EpistemicTier == TierHypothesis || e.Kind == "hierarchy" || e.Kind == "relation" {
			explicit = append(explicit, e)
		} else {
			co = append(co, e)
		}
	}
	pickedEdges = SelectBalancedEdges(pickedKeys, explicit, co, 3, max(len(pickedKeys)*4, 80))
	return pickedKeys, pickedEdges
}
