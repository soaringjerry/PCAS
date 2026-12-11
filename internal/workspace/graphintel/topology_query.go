package graphintel

import "sort"

// FindShortestPath finds the shortest undirected path between fromKey and toKey (up to maxHops),
// preferring explicit typed/selector edges over weak co-occurrence edges at equal hop length.
func FindShortestPath(edges []TopologyEdge, fromKey, toKey string, maxHops int) (nodePath []string, edgePath []TopologyEdge, found bool) {
	if fromKey == "" || toKey == "" || fromKey == toKey {
		return nil, nil, false
	}
	if maxHops <= 0 || maxHops > 6 {
		maxHops = 5
	}
	adj := map[string][]TopologyEdge{}
	for _, e := range edges {
		adj[e.Source] = append(adj[e.Source], e)
		adj[e.Target] = append(adj[e.Target], e)
	}
	// Prefer explicit semantic/selector edges first when exploring each node's neighbors.
	edgeRank := func(e TopologyEdge) float64 {
		bonus := 0.0
		switch e.EpistemicTier {
		case TierFact, TierSelector:
			bonus = 1000
		case TierHypothesis:
			bonus = 200
		}
		if e.Kind == "hierarchy" {
			bonus += 500
		}
		return bonus + e.Score + float64(e.Weight)*0.1
	}
	for k := range adj {
		list := adj[k]
		sort.Slice(list, func(i, j int) bool {
			return edgeRank(list[i]) > edgeRank(list[j])
		})
	}

	type step struct {
		node  string
		depth int
	}
	visited := map[string]bool{fromKey: true}
	prevNode := map[string]string{}
	prevEdge := map[string]TopologyEdge{}
	queue := []step{{node: fromKey, depth: 0}}

	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		if cur.depth >= maxHops {
			continue
		}
		for _, e := range adj[cur.node] {
			next := e.Target
			if next == cur.node {
				next = e.Source
			}
			if visited[next] {
				continue
			}
			visited[next] = true
			prevNode[next] = cur.node
			prevEdge[next] = e
			if next == toKey {
				// Reconstruct path.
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
			queue = append(queue, step{node: next, depth: cur.depth + 1})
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
	if maxNodes < 12 {
		maxNodes = 45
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
				if !pickedKeys[nb] {
					pickedKeys[nb] = true
					nextFrontier = append(nextFrontier, nb)
					added++
				}
			}
		}
		frontier = nextFrontier
	}

	// Collect induced edges among pickedKeys (preserving all explicit edges + balanced co-occurrence edges).
	var explicit, co []TopologyEdge
	for _, e := range allEdges {
		if !pickedKeys[e.Source] || !pickedKeys[e.Target] {
			continue
		}
		if e.EpistemicTier == TierFact || e.EpistemicTier == TierSelector || e.EpistemicTier == TierHypothesis || e.Kind == "hierarchy" || e.Kind == "relation" {
			explicit = append(explicit, e)
		} else {
			co = append(co, e)
		}
	}
	pickedEdges = SelectBalancedEdges(pickedKeys, explicit, co, 3, max(len(pickedKeys)*4, 80))
	return pickedKeys, pickedEdges
}
