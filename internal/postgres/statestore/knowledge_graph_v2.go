package statestore

import (
	"context"
	"encoding/json"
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

type fullGraphSnapshot struct {
	stats                workspace.KnowledgeStats
	pendingProposals     int
	activeInsights       int
	wovenCount           int
	hiddenCount          int
	selfNodeHidden       bool
	selfNodeName         string
	months               []string
	allNodes             map[string]*workspace.KnowledgeGraphNode
	keyByEntityID        map[string]string
	explicitEdges        []graphintel.TopologyEdge
	coEdges              []graphintel.TopologyEdge
	allEdges             []graphintel.TopologyEdge
	topoNodes            []graphintel.TopologyNode
	commIDByKey          map[string]int
	commNameByID         map[int]string
	betweennessByKey     map[string]float64
	alertEntityIDs       map[string]bool
	wovenEntityIDs       map[string]bool
	totalClaimsProcessed int
}

// ReadKnowledgeGraph preserves backwards-compatible callers with ego-debiasing enabled by default.
func (s *State) ReadKnowledgeGraph(ctx context.Context, scope memory.Scope, maxNodes int) (workspace.KnowledgeGraph, error) {
	return s.ReadKnowledgeGraphWithOptions(ctx, scope, workspace.KnowledgeGraphOptions{
		MaxNodes:    maxNodes,
		IncludeSelf: false,
	})
}

// ReadKnowledgeGraphWithOptions projects the full multi-entity relational property graph
// (including organizations, ego-debiasing, PMI + cross-channel weighting, per-node guaranteed
// connectivity, Louvain communities, Brandes betweenness, and optional month time-scrubbing).
func (s *State) ReadKnowledgeGraphWithOptions(ctx context.Context, scope memory.Scope, opts workspace.KnowledgeGraphOptions) (workspace.KnowledgeGraph, error) {
	out := workspace.KnowledgeGraph{
		Nodes:       []workspace.KnowledgeGraphNode{},
		Edges:       []workspace.KnowledgeGraphEdge{},
		Communities: []workspace.KnowledgeCommunity{},
		Months:      []string{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	maxNodes := opts.MaxNodes
	if maxNodes <= 0 {
		maxNodes = 95
	}
	if maxNodes < 20 {
		maxNodes = 20
	}
	if maxNodes > 180 {
		maxNodes = 180
	}
	owner := string(scope.OwnerID)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		snap, err := loadFullGraphSnapshotTx(ctx, tx, owner, opts.IncludeSelf, opts.UntilMonth)
		if err != nil {
			return err
		}

		out.Stats = snap.stats
		out.PendingProposalCount = snap.pendingProposals
		out.ActiveInsightCount = snap.activeInsights
		out.WovenEntityCount = snap.wovenCount
		out.HiddenCount = snap.hiddenCount
		out.SelfNodeHidden = snap.selfNodeHidden
		out.SelfNodeName = snap.selfNodeName
		out.Months = snap.months
		out.TotalNodes = len(snap.allNodes)

		// Group nodes by kind (now including organization as a first-class kind).
		byKind := map[string][]*workspace.KnowledgeGraphNode{}
		for _, n := range snap.allNodes {
			byKind[n.Kind] = append(byKind[n.Kind], n)
		}
		for k := range byKind {
			sort.Slice(byKind[k], func(i, j int) bool {
				if byKind[k][i].Count != byKind[k][j].Count {
					return byKind[k][i].Count > byKind[k][j].Count
				}
				return byKind[k][i].Name < byKind[k][j].Name
			})
		}
		out.Stats.ProjectCount = len(byKind["project"])
		out.Stats.OrganizationCount = len(byKind["organization"])
		out.Stats.AreaCount = len(byKind["area"])
		out.Stats.PeopleCount = len(byKind["person"])
		out.Stats.PlaceCount = len(byKind["place"])
		out.Stats.TopicCount = len(byKind["topic"])
		out.Stats.EntityCount = len(snap.allNodes)

		selected := map[string]*workspace.KnowledgeGraphNode{}
		takeFrom := func(kind string, quota int) {
			list := byKind[kind]
			for i := 0; i < len(list) && i < quota && len(selected) < maxNodes; i++ {
				selected[list[i].Key] = list[i]
			}
		}
		takeFrom("area", max(8, maxNodes/7))
		takeFrom("project", max(16, maxNodes/4))
		takeFrom("organization", max(10, maxNodes/7))
		takeFrom("person", max(14, maxNodes/5))
		takeFrom("place", max(8, maxNodes/9))
		takeFrom("topic", maxNodes-len(selected))

		if len(selected) < maxNodes && len(selected) < len(snap.allNodes) {
			var rest []*workspace.KnowledgeGraphNode
			for k, n := range snap.allNodes {
				if selected[k] == nil {
					rest = append(rest, n)
				}
			}
			sort.Slice(rest, func(i, j int) bool {
				if rest[i].Count != rest[j].Count {
					return rest[i].Count > rest[j].Count
				}
				return rest[i].Name < rest[j].Name
			})
			for _, n := range rest {
				if len(selected) >= maxNodes {
					break
				}
				selected[n.Key] = n
			}
		}

		// Ensure explicit ancestors and directly typed-relation partners of alert/selected nodes stay connected.
		queue := make([]string, 0, len(selected))
		for k := range selected {
			queue = append(queue, k)
		}
		for len(queue) > 0 {
			k := queue[0]
			queue = queue[1:]
			n := selected[k]
			if n != nil && n.ParentKey != "" && selected[n.ParentKey] == nil {
				if p := snap.allNodes[n.ParentKey]; p != nil {
					selected[p.Key] = p
					queue = append(queue, p.Key)
				}
			}
		}
		out.Truncated = len(snap.allNodes) > len(selected)

		selectedKeys := make(map[string]bool, len(selected))
		for k := range selected {
			selectedKeys[k] = true
		}

		// Balanced per-node guaranteed PMI edge selection (ZERO false orphans!).
		edgeCap := max(maxNodes*4, 240)
		chosen := graphintel.SelectBalancedEdges(selectedKeys, snap.explicitEdges, snap.coEdges, 3, edgeCap)

		out.TotalEdges = len(chosen)
		out.Edges = make([]workspace.KnowledgeGraphEdge, 0, len(chosen))
		deg := map[string]int{}
		for _, e := range chosen {
			if e.Weight > out.MaxWeight {
				out.MaxWeight = e.Weight
			}
			switch e.Kind {
			case "hierarchy":
				out.HierarchyEdgeCount++
			case "relation":
				out.TypedEdgeCount++
			case "selector":
				out.SelectorEdgeCount++
			case "hypothesis":
				out.HypothesisEdgeCount++
			}
			deg[e.Source]++
			deg[e.Target]++
			out.Edges = append(out.Edges, toWorkspaceEdge(e))
		}

		commCounts := map[int]int{}
		nodes := make([]workspace.KnowledgeGraphNode, 0, len(selected))
		for _, n := range selected {
			cp := *n
			cp.Degree = deg[cp.Key]
			if cp.Degree == 0 {
				out.OrphanCount++
			}
			commCounts[cp.CommunityID]++
			nodes = append(nodes, cp)
		}
		sort.Slice(nodes, func(i, j int) bool {
			if nodes[i].Count != nodes[j].Count {
				return nodes[i].Count > nodes[j].Count
			}
			return nodes[i].Name < nodes[j].Name
		})
		out.Nodes = nodes

		for cid, cnt := range commCounts {
			out.Communities = append(out.Communities, workspace.KnowledgeCommunity{
				ID:    cid,
				Name:  snap.commNameByID[cid],
				Count: cnt,
			})
		}
		sort.Slice(out.Communities, func(i, j int) bool {
			if out.Communities[i].Count != out.Communities[j].Count {
				return out.Communities[i].Count > out.Communities[j].Count
			}
			return out.Communities[i].ID < out.Communities[j].ID
		})
		return nil
	})
	return out, err
}

// ReadKnowledgeSubgraph extracts the full-DB 1..2 hop neighborhood around ANY entity key,
// breaking past the Top-N global viewport limit for investigative link-board drill-down.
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

func loadFullGraphSnapshotTx(ctx context.Context, tx pgx.Tx, owner string, includeSelf bool, untilMonth string) (*fullGraphSnapshot, error) {
	snap := &fullGraphSnapshot{
		allNodes:       map[string]*workspace.KnowledgeGraphNode{},
		keyByEntityID:  map[string]string{},
		alertEntityIDs: map[string]bool{},
		wovenEntityIDs: map[string]bool{},
	}

	// Optional YYYY-MM time scrubber upper bound (exclusive first day of next month).
	var untilTime *time.Time
	if len(untilMonth) == 7 {
		if t, err := time.Parse("2006-01", untilMonth); err == nil {
			nextMonth := t.UTC().AddDate(0, 1, 0)
			untilTime = &nextMonth
		}
	}

	// 1. Core counts & owner hints.
	if err := tx.QueryRow(ctx, `
WITH active_claims AS (
  SELECT r.id, c.memory_layer
  FROM memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
    AND ($2::timestamptz IS NULL OR coalesce(rv.expressed_at, r.updated_at) < $2::timestamptz)
)
SELECT
  (SELECT count(*) FROM active_claims),
  (SELECT count(*) FROM active_claims WHERE memory_layer = 'semantic'),
  (SELECT count(*) FROM active_claims WHERE memory_layer = 'episodic'),
  (SELECT count(*) FROM active_claims WHERE memory_layer = 'reference'),
  (SELECT count(*) FROM sources s JOIN memory_records r ON (r.owner_id, r.id) = (s.owner_id, s.id) WHERE s.owner_id = $1 AND r.state = 'active')`, owner, untilTime).Scan(
		&snap.stats.TotalMemories,
		&snap.stats.SemanticCount,
		&snap.stats.EpisodicCount,
		&snap.stats.ReferenceCount,
		&snap.stats.SourceCount,
	); err != nil {
		return nil, err
	}

	_ = tx.QueryRow(ctx, `SELECT count(*) FROM entity_curation_proposals WHERE owner_id = $1 AND state = 'pending'`, owner).Scan(&snap.pendingProposals)
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM memory_patterns WHERE owner_id = $1 AND state = 'active'`, owner).Scan(&snap.activeInsights)

	// Load woven entity set for coverage metrics.
	wRows, wErr := tx.Query(ctx, `SELECT entity_id::text FROM graph_weaver_state WHERE owner_id = $1 AND rule_version >= $2`, owner, graphintel.WeaveRuleVersion)
	if wErr == nil {
		for wRows.Next() {
			var eid string
			if wRows.Scan(&eid) == nil {
				snap.wovenEntityIDs[eid] = true
			}
		}
		wRows.Close()
	}

	// Load active alert entity IDs (active insights or deadlines/relations expiring soon).
	alRows, alErr := tx.Query(ctx, `
SELECT entity_id::text, coalesce(secondary_entity_id::text, '')
FROM memory_patterns
WHERE owner_id = $1 AND state = 'active' AND entity_id IS NOT NULL`, owner)
	if alErr == nil {
		for alRows.Next() {
			var e1, e2 string
			if alRows.Scan(&e1, &e2) == nil {
				if e1 != "" {
					snap.alertEntityIDs[e1] = true
				}
				if e2 != "" {
					snap.alertEntityIDs[e2] = true
				}
			}
		}
		alRows.Close()
	}

	// Owner self hints (from self entity aliases & owner_situation) for ego-debiasing.
	var ownerHints []string
	ohRows, ohErr := tx.Query(ctx, `
SELECT a.alias FROM aliases a
JOIN memory_records r ON (r.owner_id, r.id, r.version) = (a.owner_id, a.entity_id, a.entity_version)
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (r.owner_id, r.id, r.version)
WHERE a.owner_id = $1 AND r.state = 'active' AND ev.entity_type = 'self'`, owner)
	if ohErr == nil {
		for ohRows.Next() {
			var al string
			if ohRows.Scan(&al) == nil {
				ownerHints = append(ownerHints, al)
			}
		}
		ohRows.Close()
	}
	var sitIdentity string
	if tx.QueryRow(ctx, `SELECT identity_summary FROM owner_situation WHERE owner_id = $1`, owner).Scan(&sitIdentity) == nil && sitIdentity != "" {
		ownerHints = append(ownerHints, sitIdentity)
	}

	// 2. Project work_items metadata.
	type projInfo struct {
		id        string
		openTasks int
	}
	projByID := map[string]int{}
	projByName := map[string]projInfo{}
	pRows, err := tx.Query(ctx, `
SELECT w.id::text, lower(trim(w.title)),
  (SELECT count(*) FROM work_items t WHERE t.owner_id = w.owner_id AND t.kind = 'task' AND t.project_id = w.id AND t.status IN ('todo','doing','waiting'))
FROM work_items w
WHERE w.owner_id = $1 AND w.kind = 'project'`, owner)
	if err != nil {
		return nil, err
	}
	for pRows.Next() {
		var id, lowName string
		var openTasks int
		if err := pRows.Scan(&id, &lowName, &openTasks); err != nil {
			pRows.Close()
			return nil, err
		}
		projByID[id] = openTasks
		if lowName != "" {
			projByName[lowName] = projInfo{id: id, openTasks: openTasks}
		}
	}
	if err := pRows.Err(); err != nil {
		pRows.Close()
		return nil, err
	}
	pRows.Close()

	// 3. Active property-graph relations from entity_relations.
	var storedRels []graphintel.StoredRelation
	rRows, err := tx.Query(ctx, `
SELECT from_entity_id::text, to_entity_id::text, relation_type, epistemic_tier,
  label, confidence, origin, evidence_note, valid_from, valid_to,
  evidence_claim_ids, evidence_source_ids, properties, updated_at
FROM entity_relations
WHERE owner_id = $1 AND undone_at IS NULL`, owner)
	if err != nil {
		return nil, err
	}
	nowUTC := time.Now().UTC()
	for rRows.Next() {
		var sr graphintel.StoredRelation
		var claimRaw, srcRaw, propRaw []byte
		if err := rRows.Scan(
			&sr.FromEntityID, &sr.ToEntityID, &sr.RelationType, &sr.EpistemicTier,
			&sr.Label, &sr.Confidence, &sr.Origin, &sr.EvidenceNote, &sr.ValidFrom, &sr.ValidTo,
			&claimRaw, &srcRaw, &propRaw, &sr.UpdatedAt,
		); err != nil {
			rRows.Close()
			return nil, err
		}
		_ = json.Unmarshal(claimRaw, &sr.EvidenceClaimIDs)
		_ = json.Unmarshal(srcRaw, &sr.EvidenceSourceIDs)
		_ = json.Unmarshal(propRaw, &sr.Properties)
		if sr.ValidTo != nil {
			daysLeft := sr.ValidTo.Sub(nowUTC).Hours() / 24.0
			if daysLeft >= -3 && daysLeft <= 14 {
				snap.alertEntityIDs[sr.FromEntityID] = true
				snap.alertEntityIDs[sr.ToEntityID] = true
			}
		}
		storedRels = append(storedRels, sr)
	}
	if err := rRows.Err(); err != nil {
		rRows.Close()
		return nil, err
	}
	rRows.Close()

	// 4. Single materialized scan over active claims -> all 6 entity kinds + connector + conversation_key.
	rows, err := tx.Query(ctx, `
WITH current_claims AS MATERIALIZED (
  SELECT r.id AS claim_id, r.version AS claim_version, c.subject_id, coalesce(rv.expressed_at, r.updated_at) AS ts
  FROM memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
    AND ($2::timestamptz IS NULL OR coalesce(rv.expressed_at, r.updated_at) < $2::timestamptz)
),
claim_src AS MATERIALIZED (
  SELECT DISTINCT ON (c.claim_id) c.claim_id,
    coalesce(sc.conversation_key, '') AS conv_key,
    coalesce(s.connector, '') AS connector
  FROM current_claims c
  JOIN evidence e ON (e.owner_id, e.target_id, e.target_version) = ($1, c.claim_id, c.claim_version)
  LEFT JOIN sources s ON (s.owner_id, s.id) = ($1, e.source_id)
  LEFT JOIN source_contexts sc ON (sc.owner_id, sc.source_id, sc.source_version) = ($1, e.source_id, e.source_version)
  ORDER BY c.claim_id, (coalesce(sc.conversation_key, '') = ''), e.id
),
links AS (
  SELECT c.claim_id, 'entity:' || er.id::text AS key, ev.entity_type AS kind, er.id::text AS entity_id,
    ev.name, coalesce(ev.disambiguation->>'work_item_id', '') AS work_item_id,
    coalesce(ev.disambiguation->>'hidden_in_graph', 'false') = 'true' AS hidden, c.ts
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version)
  JOIN memory_records er ON (er.owner_id, er.id) = ($1, cm.entity_id) AND er.state = 'active'
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
  WHERE ev.entity_type IN ('project', 'area', 'organization', 'person', 'topic')
  UNION
  SELECT c.claim_id, 'entity:' || er.id::text AS key, ev.entity_type AS kind, er.id::text AS entity_id,
    ev.name, coalesce(ev.disambiguation->>'work_item_id', '') AS work_item_id,
    coalesce(ev.disambiguation->>'hidden_in_graph', 'false') = 'true' AS hidden, c.ts
  FROM current_claims c
  JOIN memory_records er ON (er.owner_id, er.id) = ($1, c.subject_id) AND er.state = 'active'
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
  WHERE c.subject_id IS NOT NULL AND ev.entity_type IN ('project', 'area', 'organization', 'person', 'topic')
  UNION
  SELECT c.claim_id, 'place:' || er.id::text AS key, 'place' AS kind, er.id::text AS entity_id,
    ev.name, '' AS work_item_id,
    coalesce(ev.disambiguation->>'hidden_in_graph', 'false') = 'true' AS hidden, c.ts
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version) AND cm.role = 'place'
  JOIN memory_records er ON (er.owner_id, er.id) = ($1, cm.entity_id) AND er.state = 'active'
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
)
SELECT l.claim_id::text, l.key, l.kind, l.entity_id, l.name, l.work_item_id, l.hidden, l.ts,
  coalesce(cs.conv_key, ''), coalesce(cs.connector, '')
FROM links l
LEFT JOIN claim_src cs ON cs.claim_id = l.claim_id`, owner, untilTime)
	if err != nil {
		return nil, err
	}

	type nodeAcc struct {
		node     workspace.KnowledgeGraphNode
		latest   time.Time
		claimSet map[string]bool
		convSet  map[string]bool
	}
	rawNodes := map[string]*nodeAcc{}
	claimNodes := map[string][]string{}
	claimSeen := map[string]map[string]bool{}
	claimConn := map[string]string{}
	claimTS := map[string]time.Time{}
	convNodes := map[string]map[string]bool{}
	convConn := map[string]string{}
	hiddenKeys := map[string]bool{}
	monthSet := map[string]bool{}

	for rows.Next() {
		var cid, key, kind, eid, name, workItemID, convKey, connector string
		var hidden bool
		var ts time.Time
		if err := rows.Scan(&cid, &key, &kind, &eid, &name, &workItemID, &hidden, &ts, &convKey, &connector); err != nil {
			rows.Close()
			return nil, err
		}
		if hidden {
			hiddenKeys[key] = true
			continue
		}
		monthSet[ts.UTC().Format("2006-01")] = true
		claimConn[cid] = connector
		if ts.After(claimTS[cid]) {
			claimTS[cid] = ts
		}
		acc := rawNodes[key]
		if acc == nil {
			n := workspace.KnowledgeGraphNode{
				Key:      key,
				Kind:     kind,
				Name:     name,
				EntityID: eid,
				HasAlert: snap.alertEntityIDs[eid],
				Woven:    snap.wovenEntityIDs[eid],
			}
			if kind == "project" {
				if workItemID != "" {
					n.ProjectID = workItemID
					n.OpenTasks = projByID[workItemID]
				} else if pi, ok := projByName[strings.ToLower(strings.TrimSpace(name))]; ok {
					n.ProjectID = pi.id
					n.OpenTasks = pi.openTasks
				}
			}
			acc = &nodeAcc{node: n, latest: ts, claimSet: map[string]bool{}, convSet: map[string]bool{}}
			rawNodes[key] = acc
		}
		if ts.After(acc.latest) {
			acc.latest = ts
		}
		if !acc.claimSet[cid] {
			acc.claimSet[cid] = true
			acc.node.Count++
		}
		if claimSeen[cid] == nil {
			claimSeen[cid] = map[string]bool{}
		}
		if !claimSeen[cid][key] {
			claimSeen[cid][key] = true
			claimNodes[cid] = append(claimNodes[cid], key)
		}
		if convKey != "" {
			acc.convSet[convKey] = true
			if convNodes[convKey] == nil {
				convNodes[convKey] = map[string]bool{}
			}
			convNodes[convKey][key] = true
			if connector != "" {
				convConn[convKey] = connector
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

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
		} else if sr.EpistemicTier == graphintel.TierHypothesis {
			kind = "hypothesis"
		} else if sr.EpistemicTier == graphintel.TierSelector {
			kind = "selector"
		}

		label := strings.TrimSpace(sr.Label)
		if label == "" {
			label = graphintel.DefaultPredicateLabel(sr.RelationType)
		}
		evCount := max(len(sr.EvidenceClaimIDs), len(sr.EvidenceSourceIDs))
		if evCount == 0 {
			evCount = 1
		}
		te := graphintel.TopologyEdge{
			Source:           srcKey,
			Target:           dstKey,
			Weight:           max(3, evCount+1),
			Score:            12.0 + sr.Confidence*5.0,
			Kind:             kind,
			RelationType:     sr.RelationType,
			EpistemicTier:    sr.EpistemicTier,
			Label:            label,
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
				addCo(a, b, conn, "conversation", nowUTC)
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

	return snap, nil
}

func toWorkspaceEdge(e graphintel.TopologyEdge) workspace.KnowledgeGraphEdge {
	return workspace.KnowledgeGraphEdge{
		Source:            e.Source,
		Target:            e.Target,
		Weight:            e.Weight,
		Score:             e.Score,
		PMI:               e.PMI,
		ChannelCount:      e.ChannelCount,
		Kind:              e.Kind,
		RelationType:      e.RelationType,
		EpistemicTier:     e.EpistemicTier,
		Label:             e.Label,
		Confidence:        e.Confidence,
		ValidFrom:         e.ValidFrom,
		ValidTo:           e.ValidTo,
		EvidenceCount:     e.EvidenceCount,
		EvidenceClaimIDs:  e.EvidenceClaimIDs,
		EvidenceSourceIDs: e.EvidenceSources,
		Metrics:           e.Metrics,
	}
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
