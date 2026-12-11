package graphintel

import (
	"math"
	"sort"
	"strings"
	"time"
)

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
