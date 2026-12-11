package statestore

import (
	"sort"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

func assembleFullGraphSnapshot(snap *fullGraphSnapshot, raw rawGraphSnapshotData, includeSelf bool) {
	ownerHints := raw.ownerHints
	storedRels := raw.storedRels
	nowUTC := raw.nowUTC
	rawNodes := raw.rawNodes
	claimNodes := raw.claimNodes
	claimConn := raw.claimConn
	claimTS := raw.claimTS
	convNodes := raw.convNodes
	convConn := raw.convConn
	convTS := raw.convTS
	hiddenKeys := raw.hiddenKeys
	monthSet := raw.monthSet

	// Populate sorted available months for Time Scrubber (capped to latest 24 months).
	for m := range monthSet {
		snap.months = append(snap.months, m)
	}
	sort.Strings(snap.months)
	if len(snap.months) > 24 {
		snap.months = snap.months[len(snap.months)-24:]
	}

	snap.hiddenCount = len(hiddenKeys)
	snap.totalClaimsProcessed = max(1, len(claimNodes))

	// 5. Ego-debiasing: exclude Owner Self person node from topology unless includeSelf is true.
	excludedSelfKeys := map[string]bool{}
	for k, acc := range rawNodes {
		isSelf := graphintel.IsOwnerSelfName(acc.node.Kind, acc.node.Name, acc.node.Count, snap.stats.TotalMemories, ownerHints)
		if isSelf && !includeSelf {
			excludedSelfKeys[k] = true
			snap.excludedSelfKeys[k] = true
			snap.selfNodeHidden = true
			if snap.selfNodeName == "" {
				snap.selfNodeName = acc.node.Name
			}
			continue
		}
		acc.node.LatestAt = acc.latest.UTC().Format(time.RFC3339)
		cp := acc.node
		snap.allNodes[k] = &cp
		if _, exists := snap.keyByEntityID[cp.EntityID]; !exists || cp.Kind != "place" {
			snap.keyByEntityID[cp.EntityID] = k
		}
		if cp.Woven {
			snap.wovenCount++
		}
	}

	// 6. Build explicit property-graph edges from entity_relations.
	type edgePair struct{ a, b string }
	explicitUndir := map[edgePair]bool{}
	for _, sr := range storedRels {
		fk, fok := snap.keyByEntityID[sr.FromEntityID]
		tk, tok := snap.keyByEntityID[sr.ToEntityID]
		if !fok || !tok || fk == tk {
			continue
		}
		a, b := fk, tk
		if a > b {
			a, b = b, a
		}
		explicitUndir[edgePair{a, b}] = true

		srcKey, dstKey := fk, tk
		kind := "relation"
		reversedForHierarchy := false
		if graphintel.IsHierarchyPredicate(sr.RelationType) {
			kind = "hierarchy"
			child := snap.allNodes[fk]
			parent := snap.allNodes[tk]
			if child != nil && parent != nil && child.ParentKey == "" {
				child.ParentKey = parent.Key
				child.ParentName = parent.Name
				parent.ChildrenCount++
			}
			// Keep parent -> child orientation for hierarchy rendering.
			srcKey, dstKey = tk, fk
			reversedForHierarchy = true
		} else if sr.EpistemicTier == graphintel.TierHypothesis {
			kind = "hypothesis"
		} else if sr.EpistemicTier == graphintel.TierSelector {
			kind = "selector"
		}

		label := strings.TrimSpace(sr.Label)
		if reversedForHierarchy {
			label = graphintel.FormatReversedHierarchyLabel(label)
		} else if label == "" {
			label = graphintel.DefaultPredicateLabel(sr.RelationType)
		}
		evCount := max(len(sr.EvidenceClaimIDs), len(sr.EvidenceSourceIDs))
		if evCount == 0 {
			evCount = 1
		}
		te := graphintel.TopologyEdge{
			ID:               sr.ID,
			Source:           srcKey,
			Target:           dstKey,
			Weight:           max(3, evCount+1),
			Score:            12.0 + sr.Confidence*5.0,
			Kind:             kind,
			RelationType:     sr.RelationType,
			EpistemicTier:    sr.EpistemicTier,
			Origin:           sr.Origin,
			Label:            label,
			EvidenceQuote:    sr.EvidenceQuote,
			Confidence:       sr.Confidence,
			EvidenceCount:    evCount,
			EvidenceClaimIDs: sr.EvidenceClaimIDs,
			EvidenceSources:  sr.EvidenceSourceIDs,
			Metrics:          sr.Properties,
		}
		if sr.ValidFrom != nil {
			te.ValidFrom = sr.ValidFrom.UTC().Format("2006-01-02")
		}
		if sr.ValidTo != nil {
			te.ValidTo = sr.ValidTo.UTC().Format("2006-01-02")
		}
		snap.explicitEdges = append(snap.explicitEdges, te)
	}

	// 7. Build PMI + cross-channel co-occurrence edges over all active claims & conversations.
	type coAcc struct {
		weight   int
		channels map[string]bool
		latest   time.Time
		kind     string
	}
	coMap := map[edgePair]*coAcc{}
	addCo := func(a, b, conn, kind string, ts time.Time) {
		if a > b {
			a, b = b, a
		}
		ep := edgePair{a, b}
		if explicitUndir[ep] {
			return
		}
		cur := coMap[ep]
		if cur == nil {
			cur = &coAcc{channels: map[string]bool{}, kind: kind, latest: ts}
			coMap[ep] = cur
		}
		cur.weight++
		if kind == "claim" {
			cur.kind = "claim"
		}
		if conn != "" {
			cur.channels[conn] = true
		}
		if ts.After(cur.latest) {
			cur.latest = ts
		}
	}

	for cid, keys := range claimNodes {
		filtered := make([]string, 0, len(keys))
		for _, k := range keys {
			if snap.allNodes[k] != nil && !excludedSelfKeys[k] {
				filtered = append(filtered, k)
			}
		}
		if len(filtered) < 2 || len(filtered) > 24 {
			continue
		}
		conn := claimConn[cid]
		ts := claimTS[cid]
		for i := 0; i < len(filtered); i++ {
			for j := i + 1; j < len(filtered); j++ {
				addCo(filtered[i], filtered[j], conn, "claim", ts)
			}
		}
	}

	totalConvs := max(1, len(convNodes))
	for convKey, keySet := range convNodes {
		filtered := make([]string, 0, len(keySet))
		for k := range keySet {
			if snap.allNodes[k] != nil && !excludedSelfKeys[k] {
				filtered = append(filtered, k)
			}
		}
		if len(filtered) < 2 || len(filtered) > 32 {
			continue
		}
		conn := convConn[convKey]
		for i := 0; i < len(filtered); i++ {
			for j := i + 1; j < len(filtered); j++ {
				a, b := filtered[i], filtered[j]
				if snap.allNodes[a].Kind == "area" && snap.allNodes[b].Kind == "area" {
					continue
				}
				if a > b {
					a, b = b, a
				}
				if cur := coMap[edgePair{a, b}]; cur != nil && cur.kind == "claim" {
					if conn != "" {
						cur.channels[conn] = true
					}
					continue
				}
				// Only link via conversation if neither entity is ubiquitous across >35% of all conversations.
				aConvs := len(rawNodes[a].convSet)
				bConvs := len(rawNodes[b].convSet)
				if float64(aConvs)/float64(totalConvs) >= 0.35 || float64(bConvs)/float64(totalConvs) >= 0.35 {
					continue
				}
				cts := convTS[convKey]
				if cts.IsZero() {
					cts = nowUTC
				}
				addCo(a, b, conn, "conversation", cts)
			}
		}
	}

	snap.coEdges = make([]graphintel.TopologyEdge, 0, len(coMap))
	for ep, acc := range coMap {
		na, nb := snap.allNodes[ep.a], snap.allNodes[ep.b]
		if na == nil || nb == nil {
			continue
		}
		pmi, score := graphintel.ComputePMI(acc.weight, na.Count, nb.Count, snap.totalClaimsProcessed, len(acc.channels), acc.latest, nowUTC)
		snap.coEdges = append(snap.coEdges, graphintel.TopologyEdge{
			Source:       ep.a,
			Target:       ep.b,
			Weight:       acc.weight,
			Score:        score,
			PMI:          pmi,
			ChannelCount: len(acc.channels),
			Kind:         acc.kind,
		})
	}

	// 8. Run Louvain community detection & Brandes betweenness across the FULL de-biased graph!
	snap.topoNodes = make([]graphintel.TopologyNode, 0, len(snap.allNodes))
	for _, n := range snap.allNodes {
		snap.topoNodes = append(snap.topoNodes, graphintel.TopologyNode{
			Key:       n.Key,
			EntityID:  n.EntityID,
			Kind:      n.Kind,
			Name:      n.Name,
			Count:     n.Count,
			ParentKey: n.ParentKey,
		})
	}
	sort.Slice(snap.topoNodes, func(i, j int) bool { return snap.topoNodes[i].Key < snap.topoNodes[j].Key })

	snap.allEdges = make([]graphintel.TopologyEdge, 0, len(snap.explicitEdges)+len(snap.coEdges))
	snap.allEdges = append(snap.allEdges, snap.explicitEdges...)
	snap.allEdges = append(snap.allEdges, snap.coEdges...)

	// Use balanced backbone edges for clean community & betweenness geometry without hairball noise.
	allKeySet := make(map[string]bool, len(snap.allNodes))
	for k := range snap.allNodes {
		allKeySet[k] = true
	}
	geoEdges := graphintel.SelectBalancedEdges(allKeySet, snap.explicitEdges, snap.coEdges, 3, max(len(snap.allNodes)*4, 240))
	snap.commIDByKey, snap.commNameByID = graphintel.DetectCommunities(snap.topoNodes, geoEdges)
	snap.betweennessByKey = graphintel.ComputeBetweenness(snap.topoNodes, geoEdges)

	for i := range snap.topoNodes {
		k := snap.topoNodes[i].Key
		cid := snap.commIDByKey[k]
		cname := snap.commNameByID[cid]
		bet := snap.betweennessByKey[k]
		snap.topoNodes[i].CommunityID = cid
		snap.topoNodes[i].CommunityName = cname
		snap.topoNodes[i].Betweenness = bet
		if n := snap.allNodes[k]; n != nil {
			n.CommunityID = cid
			n.CommunityName = cname
			n.Betweenness = bet
		}
	}

}
