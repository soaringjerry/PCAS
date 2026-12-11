package statestore

import (
	"context"
	"sort"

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
	unknownEntityCount   int
	selfNodeHidden       bool
	selfNodeName         string
	excludedSelfKeys     map[string]bool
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
		snap, err := s.loadFullGraphSnapshotCachedTx(ctx, tx, owner, opts.IncludeSelf, opts.UntilMonth)
		if err != nil {
			return err
		}

		out.Stats = snap.stats
		out.PendingProposalCount = snap.pendingProposals
		out.ActiveInsightCount = snap.activeInsights
		out.WovenEntityCount = snap.wovenCount
		out.HiddenCount = snap.hiddenCount
		out.UnknownEntityCount = snap.unknownEntityCount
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

func toWorkspaceEdge(e graphintel.TopologyEdge) workspace.KnowledgeGraphEdge {
	return workspace.KnowledgeGraphEdge{
		ID:                e.ID,
		Source:            e.Source,
		Target:            e.Target,
		Weight:            e.Weight,
		Score:             e.Score,
		PMI:               e.PMI,
		ChannelCount:      e.ChannelCount,
		Kind:              e.Kind,
		RelationType:      e.RelationType,
		EpistemicTier:     e.EpistemicTier,
		Origin:            e.Origin,
		Label:             e.Label,
		EvidenceQuote:     e.EvidenceQuote,
		Confidence:        e.Confidence,
		ValidFrom:         e.ValidFrom,
		ValidTo:           e.ValidTo,
		EvidenceCount:     e.EvidenceCount,
		EvidenceClaimIDs:  e.EvidenceClaimIDs,
		EvidenceSourceIDs: e.EvidenceSources,
		Metrics:           e.Metrics,
	}
}
