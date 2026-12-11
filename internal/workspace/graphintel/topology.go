package graphintel

import (
	"math"
	"sort"
	"strings"
	"time"
)

// TopologyNode is the domain representation of one entity participating in full-graph topology math.
type TopologyNode struct {
	Key           string
	EntityID      string
	Kind          string
	Name          string
	Count         int
	LatestAt      time.Time
	IsOwnerSelf   bool
	ParentKey     string
	CommunityID   int
	CommunityName string
	Betweenness   float64
}

// TopologyEdge is one weighted or typed link between two graph nodes.
type TopologyEdge struct {
	Source           string
	Target           string
	Weight           int
	Score            float64
	PMI              float64
	ChannelCount     int
	Kind             string // hierarchy, relation, selector, claim, conversation, hypothesis
	RelationType     string
	EpistemicTier    string // fact, selector, hypothesis
	Label            string
	Confidence       float64
	ValidFrom        string
	ValidTo          string
	EvidenceCount    int
	EvidenceClaimIDs []string
	EvidenceSources  []string
	Metrics          map[string]any
}

// ComputePMI computes smoothed Pointwise Mutual Information + cross-channel diversity
// + recency score so rare, specific business links outrank ubiquitous generic co-occurrences.
func ComputePMI(shared, countA, countB, totalDocs, distinctChannels int, latest time.Time, now time.Time) (pmi float64, score float64) {
	if shared <= 0 || countA <= 0 || countB <= 0 || totalDocs <= 0 {
		return 0, 0
	}
	num := float64(shared) * float64(totalDocs)
	den := float64(countA) * float64(countB)
	if den <= 0 {
		return 0, 0
	}
	raw := math.Log2(num / den)
	// Positive PMI clamped gently above 0 so real weak links remain orderable.
	if raw < 0.05 {
		pmi = 0.05
	} else {
		pmi = raw
	}
	channelBoost := 1.0
	if distinctChannels > 1 {
		channelBoost += 0.65 * float64(min(distinctChannels-1, 4))
	}
	recencyBoost := 1.0
	if !latest.IsZero() && !now.IsZero() {
		days := now.Sub(latest).Hours() / 24.0
		if days < 0 {
			days = 0
		}
		recencyBoost = 0.65 + 0.35*math.Exp(-days/90.0)
	}
	// Combine log-frequency evidence with specificity (PMI), cross-channel corroboration, and recency.
	score = math.Log1p(float64(shared)) * pmi * channelBoost * recencyBoost
	return math.Round(pmi*100) / 100, math.Round(score*1000) / 1000
}

// IsOwnerSelfName checks whether a person entity name matches the owner's own identity
// (via explicit owner names/aliases or ubiquitous self-ratio > 55% of all claims).
func IsOwnerSelfName(kind, name string, claimCount, totalClaims int, ownerHints []string) bool {
	if kind == "self" {
		return true
	}
	if kind != "person" {
		return false
	}
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return false
	}
	switch low {
	case "我", "本人", "用户", "用户本人", "self", "me", "owner":
		return true
	}
	for _, h := range ownerHints {
		hl := strings.ToLower(strings.TrimSpace(h))
		if hl == "" || len([]rune(hl)) < 2 {
			continue
		}
		if low == hl {
			return true
		}
	}
	// If one single person entity appears on >55% of a substantial library (>=40 claims), it is the owner ego node.
	if totalClaims >= 40 && float64(claimCount)/float64(totalClaims) >= 0.55 {
		return true
	}
	return false
}

// SelectBalancedEdges guarantees ZERO false orphans for every visible node:
//  1. Preserves ALL explicit semantic/hierarchy/selector/hypothesis edges.
//  2. Guarantees each node keeps its top `perNodeFloor` highest-PMI edges.
//  3. Adds Maximum Spanning Forest edges across remaining disconnected components.
//  4. Fills remaining budget up to `edgeCap` with highest-score cross-cluster bridges.
func SelectBalancedEdges(nodeKeys map[string]bool, explicitEdges, coEdges []TopologyEdge, perNodeFloor, edgeCap int) []TopologyEdge {
	if perNodeFloor <= 0 {
		perNodeFloor = 3
	}
	if edgeCap < len(nodeKeys)*3 {
		edgeCap = max(120, len(nodeKeys)*4)
	}
	pairKey := func(a, b, rel string) string {
		if rel != "" {
			return a + "->" + b + ":" + rel
		}
		if a > b {
			a, b = b, a
		}
		return a + "|" + b
	}
	undirectedKey := func(a, b string) string {
		if a > b {
			a, b = b, a
		}
		return a + "|" + b
	}

	out := make([]TopologyEdge, 0, min(edgeCap, len(explicitEdges)+len(coEdges)))
	seenExact := map[string]bool{}
	seenUndir := map[string]bool{}
	nodeDeg := map[string]int{}

	// 1. Always preserve explicit typed relations, selectors, hierarchy, and hypotheses.
	for _, e := range explicitEdges {
		if !nodeKeys[e.Source] || !nodeKeys[e.Target] || e.Source == e.Target {
			continue
		}
		ek := pairKey(e.Source, e.Target, e.RelationType)
		if seenExact[ek] {
			continue
		}
		seenExact[ek] = true
		seenUndir[undirectedKey(e.Source, e.Target)] = true
		out = append(out, e)
		nodeDeg[e.Source]++
		nodeDeg[e.Target]++
	}

	// Filter and rank co-occurrence edges by PMI-weighted score (falling back to Weight).
	candidates := make([]TopologyEdge, 0, len(coEdges))
	for _, e := range coEdges {
		if !nodeKeys[e.Source] || !nodeKeys[e.Target] || e.Source == e.Target {
			continue
		}
		if seenUndir[undirectedKey(e.Source, e.Target)] {
			continue
		}
		candidates = append(candidates, e)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		if candidates[i].Weight != candidates[j].Weight {
			return candidates[i].Weight > candidates[j].Weight
		}
		if candidates[i].Source != candidates[j].Source {
			return candidates[i].Source < candidates[j].Source
		}
		return candidates[i].Target < candidates[j].Target
	})

	// 2. Per-node guaranteed floor: every node gets up to perNodeFloor strongest PMI edges.
	byNode := map[string][]int{}
	for idx, e := range candidates {
		byNode[e.Source] = append(byNode[e.Source], idx)
		byNode[e.Target] = append(byNode[e.Target], idx)
	}
	// Deterministic node order: smallest degree / fewest candidates first so small nodes (like 4-memory contacts) are guaranteed protection!
	orderedNodes := make([]string, 0, len(nodeKeys))
	for k := range nodeKeys {
		orderedNodes = append(orderedNodes, k)
	}
	sort.Slice(orderedNodes, func(i, j int) bool {
		li, lj := len(byNode[orderedNodes[i]]), len(byNode[orderedNodes[j]])
		if li != lj {
			return li < lj
		}
		return orderedNodes[i] < orderedNodes[j]
	})

	picked := make([]bool, len(candidates))
	for _, nk := range orderedNodes {
		if nodeDeg[nk] >= perNodeFloor {
			continue
		}
		for _, idx := range byNode[nk] {
			if nodeDeg[nk] >= perNodeFloor {
				break
			}
			if picked[idx] {
				continue
			}
			e := candidates[idx]
			uk := undirectedKey(e.Source, e.Target)
			if seenUndir[uk] {
				continue
			}
			picked[idx] = true
			seenUndir[uk] = true
			out = append(out, e)
			nodeDeg[e.Source]++
			nodeDeg[e.Target]++
		}
	}

	// 3. Maximum Spanning Forest over remaining candidates to unify components.
	parent := make(map[string]string, len(nodeKeys))
	for k := range nodeKeys {
		parent[k] = k
	}
	var find func(string) string
	find = func(x string) string {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	for _, e := range out {
		ra, rb := find(e.Source), find(e.Target)
		if ra != rb {
			parent[ra] = rb
		}
	}
	for idx, e := range candidates {
		if picked[idx] || len(out) >= edgeCap {
			continue
		}
		ra, rb := find(e.Source), find(e.Target)
		if ra != rb {
			parent[ra] = rb
			picked[idx] = true
			seenUndir[undirectedKey(e.Source, e.Target)] = true
			out = append(out, e)
		}
	}

	// 4. Fill remaining budget with highest-score PMI bridges.
	for idx, e := range candidates {
		if len(out) >= edgeCap {
			break
		}
		if picked[idx] {
			continue
		}
		uk := undirectedKey(e.Source, e.Target)
		if seenUndir[uk] {
			continue
		}
		picked[idx] = true
		seenUndir[uk] = true
		out = append(out, e)
	}

	return out
}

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
				bestGain := 0.0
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
