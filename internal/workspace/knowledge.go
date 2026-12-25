package workspace

import (
	"context"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// KnowledgeGraphOptions controls read-only filtering and ego-debiasing for ReadKnowledgeGraphWithOptions.
type KnowledgeGraphOptions struct {
	MaxNodes    int
	IncludeSelf bool
	UntilMonth  string // optional YYYY-MM time scrubber upper bound
}

// KnowledgeRepoReader provides a read-only virtual repository & graph projection
// over the relational memory core. Implementations must never mutate data.
type KnowledgeRepoReader interface {
	ReadKnowledgeTree(context.Context, memory.Scope) (KnowledgeTree, error)
	ReadKnowledgeNode(context.Context, memory.Scope, string, int) (KnowledgeNodeDossier, error)
	ReadKnowledgeGraph(context.Context, memory.Scope, int) (KnowledgeGraph, error)
	ReadKnowledgeExport(context.Context, memory.Scope) (KnowledgeExportBundle, error)
}

// KnowledgeIntelReader extends KnowledgeRepoReader with investigative subgraph expansion,
// shortest-path/dark-bridge queries, full-DB search, edge evidence inspection, and options-aware global graph reads.
type KnowledgeIntelReader interface {
	ReadKnowledgeGraphWithOptions(context.Context, memory.Scope, KnowledgeGraphOptions) (KnowledgeGraph, error)
	ReadKnowledgeSubgraph(context.Context, memory.Scope, string, int, int) (KnowledgeSubgraph, error)
	ReadKnowledgePath(context.Context, memory.Scope, string, string) (KnowledgePathResult, error)
	SearchKnowledgeEntities(context.Context, memory.Scope, string, int) ([]KnowledgeSearchHit, error)
	ReadEdgeEvidence(context.Context, memory.Scope, []string, []string) ([]EdgeEvidenceItem, error)
}

// KnowledgeSearchHit is one full-DB entity match returned by /v1/workspace/knowledge/search.
type KnowledgeSearchHit struct {
	Key      string `json:"key"`
	EntityID string `json:"entityId"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Count    int    `json:"count"`
	LatestAt string `json:"latestAt,omitempty"`
}

// EdgeEvidenceItem is one clickable grounded claim or source excerpt shown in GraphEdgeSheet.
type EdgeEvidenceItem struct {
	ClaimID     string `json:"claimId,omitempty"`
	SourceID    string `json:"sourceId,omitempty"`
	Text        string `json:"text"`
	SourceTitle string `json:"sourceTitle,omitempty"`
	Connector   string `json:"connector,omitempty"`
	ExpressedAt string `json:"expressedAt,omitempty"`
}

type KnowledgeStats struct {
	TotalMemories     int `json:"totalMemories"`
	SemanticCount     int `json:"semanticCount"`
	EpisodicCount     int `json:"episodicCount"`
	ReferenceCount    int `json:"referenceCount"`
	EntityCount       int `json:"entityCount"`
	ProjectCount      int `json:"projectCount"`
	OrganizationCount int `json:"organizationCount"`
	PeopleCount       int `json:"peopleCount"`
	PlaceCount        int `json:"placeCount"`
	AreaCount         int `json:"areaCount"`
	TopicCount        int `json:"topicCount"`
	SourceCount       int `json:"sourceCount"`
	DeadlineCount     int `json:"deadlineCount"`
	RequirementCount  int `json:"requirementCount"`
	SignalCount       int `json:"signalCount"`
	PatternCount      int `json:"patternCount"`
}

type PlaceGeo struct {
	Lat     *float64 `json:"lat,omitempty"`
	Lng     *float64 `json:"lng,omitempty"`
	RadiusM *int     `json:"radiusM,omitempty"`
	Address string   `json:"address,omitempty"`
}

type KnowledgeTreeEntry struct {
	ShortID   int64                `json:"shortId,omitempty"`
	ShortCode string               `json:"shortCode,omitempty"`
	Key       string               `json:"key"`
	Kind      string               `json:"kind"` // self, project, organization, person, area, topic, place
	Name      string               `json:"name"`
	Path      string               `json:"path"`
	EntityID  string               `json:"entityId,omitempty"`
	ProjectID string               `json:"projectId,omitempty"`
	Count     int                  `json:"count"`
	OpenTasks int                  `json:"openTasks,omitempty"`
	DocCount  int                  `json:"docCount,omitempty"`
	Aliases   []string             `json:"aliases,omitempty"`
	Geo       *PlaceGeo            `json:"geo,omitempty"`
	LatestAt  string               `json:"latestAt,omitempty"`
	Children  []KnowledgeTreeEntry `json:"children,omitempty"`
}

type KnowledgeTree struct {
	Stats         KnowledgeStats       `json:"stats"`
	Me            []KnowledgeTreeEntry `json:"me"`
	Projects      []KnowledgeTreeEntry `json:"projects"`
	Organizations []KnowledgeTreeEntry `json:"organizations"`
	People        []KnowledgeTreeEntry `json:"people"`
	Areas         []KnowledgeTreeEntry `json:"areas"`
	Places        []KnowledgeTreeEntry `json:"places"`
	Topics        []KnowledgeTreeEntry `json:"topics"`
}

type KnowledgeLayerBreakdown struct {
	Semantic  int `json:"semantic"`
	Episodic  int `json:"episodic"`
	Reference int `json:"reference"`
}

type KnowledgeCategoryCount struct {
	Category string `json:"category"`
	Count    int    `json:"count"`
}

type KnowledgeMonthCount struct {
	Month string `json:"month"` // YYYY-MM
	Count int    `json:"count"`
}

type KnowledgeRelationEdge struct {
	Key           string `json:"key"`
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	SharedCount   int    `json:"sharedCount"`
	RelationType  string `json:"relationType,omitempty"`
	EpistemicTier string `json:"epistemicTier,omitempty"`
	Label         string `json:"label,omitempty"`
	Direction     string `json:"direction,omitempty"` // out, in, co
	ValidFrom     string `json:"validFrom,omitempty"`
	ValidTo       string `json:"validTo,omitempty"`
	EvidenceCount int    `json:"evidenceCount,omitempty"`
}

type KnowledgeSelectorBadge struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type KnowledgeMemoryItem struct {
	ShortID     int64    `json:"shortId,omitempty"`
	ShortCode   string   `json:"shortCode,omitempty"`
	ID          string   `json:"id"`
	Text        string   `json:"text"`
	Kind        string   `json:"kind"`
	Category    string   `json:"category"`
	MemoryLayer string   `json:"memoryLayer"`
	Trust       string   `json:"trust"`
	Exposure    float64  `json:"exposure"`
	ExpressedAt string   `json:"expressedAt,omitempty"`
	EventFrom   string   `json:"eventFrom,omitempty"`
	SourceCount int      `json:"sourceCount"`
	Pinned      bool     `json:"pinned"`
	Mentions    []string `json:"mentions,omitempty"`
}

type KnowledgeNodeDossier struct {
	SelfNotes         []SelfNoteRef            `json:"selfNotes,omitempty"`
	Node              KnowledgeTreeEntry       `json:"node"`
	Parent            *KnowledgeRelationEdge   `json:"parent,omitempty"`
	Children          []KnowledgeRelationEdge  `json:"children,omitempty"`
	Hidden            bool                     `json:"hidden,omitempty"`
	EarliestAt        string                   `json:"earliestAt,omitempty"`
	LatestAt          string                   `json:"latestAt,omitempty"`
	LayerBreakdown    KnowledgeLayerBreakdown  `json:"layerBreakdown"`
	CategoryBreakdown []KnowledgeCategoryCount `json:"categoryBreakdown"`
	MonthlyActivity   []KnowledgeMonthCount    `json:"monthlyActivity"`
	TypedRelations    []KnowledgeRelationEdge  `json:"typedRelations,omitempty"`
	Selectors         []KnowledgeSelectorBadge `json:"selectors,omitempty"`
	RelatedNodes      []KnowledgeRelationEdge  `json:"relatedNodes"`
	Deadlines         []LibraryDeadline        `json:"deadlines"`
	Memories          []KnowledgeMemoryItem    `json:"memories"`
	TotalMemories     int                      `json:"totalMemories"`
	HasMore           bool                     `json:"hasMore"`
}

// KnowledgeCommunity describes one Louvain modularity cluster detected over the graph.
type KnowledgeCommunity struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// KnowledgeGraphNode is one entity node in the global interactive knowledge graph.
type KnowledgeGraphNode struct {
	ShortID       int64   `json:"shortId,omitempty"`
	ShortCode     string  `json:"shortCode,omitempty"`
	Key           string  `json:"key"`
	Kind          string  `json:"kind"` // project, area, organization, person, place, topic
	Name          string  `json:"name"`
	Count         int     `json:"count"`
	Degree        int     `json:"degree"`
	EntityID      string  `json:"entityId,omitempty"`
	ProjectID     string  `json:"projectId,omitempty"`
	OpenTasks     int     `json:"openTasks,omitempty"`
	LatestAt      string  `json:"latestAt,omitempty"`
	ParentKey     string  `json:"parentKey,omitempty"`
	ParentName    string  `json:"parentName,omitempty"`
	ChildrenCount int     `json:"childrenCount,omitempty"`
	Hidden        bool    `json:"hidden,omitempty"`
	CommunityID   int     `json:"communityId"`
	CommunityName string  `json:"communityName,omitempty"`
	Betweenness   float64 `json:"betweenness,omitempty"`
	HasAlert      bool    `json:"hasAlert,omitempty"`
	Woven         bool    `json:"woven,omitempty"`
}

// KnowledgeGraphEdge is a semantic, selector, co-occurrence, or detective hypothesis link:
//   - "hierarchy": explicit belongs_to / part_of parent-child relationship
//   - "relation": explicit directional typed property-graph edge (works_at, represents, uses, funds_or_grants, ...)
//   - "selector": deterministic hard-selector edge (email domain, thread, course code)
//   - "hypothesis": detective-discovered statistical/semantic link (rendered dashed with evidence card)
//   - "claim": direct single-claim PMI-weighted co-occurrence
//   - "conversation": shared conversation thread association
type KnowledgeGraphEdge struct {
	EvidenceRefs      []memory.Ref   `json:"-"`
	ID                string         `json:"id,omitempty"`
	Source            string         `json:"source"`
	Target            string         `json:"target"`
	Weight            int            `json:"weight"`
	Score             float64        `json:"score,omitempty"`
	PMI               float64        `json:"pmi,omitempty"`
	ChannelCount      int            `json:"channelCount,omitempty"`
	Kind              string         `json:"kind,omitempty"`          // hierarchy, relation, selector, hypothesis, claim, conversation
	RelationType      string         `json:"relationType,omitempty"`  // works_at, represents, funds_or_grants, belongs_to, ...
	EpistemicTier     string         `json:"epistemicTier,omitempty"` // fact, inferred, selector, hypothesis
	Origin            string         `json:"origin,omitempty"`
	Label             string         `json:"label,omitempty"`
	EvidenceQuote     string         `json:"evidenceQuote,omitempty"`
	Confidence        float64        `json:"confidence,omitempty"`
	ValidFrom         string         `json:"validFrom,omitempty"`
	ValidTo           string         `json:"validTo,omitempty"`
	EvidenceCount     int            `json:"evidenceCount,omitempty"`
	EvidenceClaimIDs  []string       `json:"evidenceClaimIds,omitempty"`
	EvidenceSourceIDs []string       `json:"evidenceSourceIds,omitempty"`
	Metrics           map[string]any `json:"metrics,omitempty"`
}

// KnowledgeGraph is the full-canvas network projection for the Library main view.
type KnowledgeGraph struct {
	Stats                KnowledgeStats       `json:"stats"`
	Nodes                []KnowledgeGraphNode `json:"nodes"`
	Edges                []KnowledgeGraphEdge `json:"edges"`
	Communities          []KnowledgeCommunity `json:"communities,omitempty"`
	Months               []string             `json:"months,omitempty"`
	TotalNodes           int                  `json:"totalNodes"`
	TotalEdges           int                  `json:"totalEdges"`
	MaxWeight            int                  `json:"maxWeight"`
	Truncated            bool                 `json:"truncated"`
	HiddenCount          int                  `json:"hiddenCount,omitempty"`
	OrphanCount          int                  `json:"orphanCount,omitempty"`
	HierarchyEdgeCount   int                  `json:"hierarchyEdgeCount,omitempty"`
	TypedEdgeCount       int                  `json:"typedEdgeCount,omitempty"`
	SelectorEdgeCount    int                  `json:"selectorEdgeCount,omitempty"`
	HypothesisEdgeCount  int                  `json:"hypothesisEdgeCount,omitempty"`
	PendingProposalCount int                  `json:"pendingProposalCount,omitempty"`
	ActiveInsightCount   int                  `json:"activeInsightCount,omitempty"`
	WovenEntityCount     int                  `json:"wovenEntityCount,omitempty"`
	SelfNodeHidden       bool                 `json:"selfNodeHidden,omitempty"`
	SelfNodeName         string               `json:"selfNodeName,omitempty"`
	UnknownEntityCount   int                  `json:"unknownEntityCount,omitempty"`
}

// KnowledgeSubgraph returns the full-DB 1..2 hop neighborhood around one focused node.
type KnowledgeSubgraph struct {
	CenterKey   string               `json:"centerKey"`
	CenterName  string               `json:"centerName"`
	Hops        int                  `json:"hops"`
	Nodes       []KnowledgeGraphNode `json:"nodes"`
	Edges       []KnowledgeGraphEdge `json:"edges"`
	Communities []KnowledgeCommunity `json:"communities,omitempty"`
}

// KnowledgePathResult answers the shortest multi-hop link and semantic similarity between two nodes.
type KnowledgePathResult struct {
	FromKey            string               `json:"fromKey"`
	ToKey              string               `json:"toKey"`
	Found              bool                 `json:"found"`
	Hops               int                  `json:"hops"`
	Nodes              []KnowledgeGraphNode `json:"nodes"`
	Edges              []KnowledgeGraphEdge `json:"edges"`
	SemanticSimilarity float64              `json:"semanticSimilarity,omitempty"`
	SemanticBridge     bool                 `json:"semanticBridge,omitempty"`
}

// KnowledgeExportBundle carries raw owner data for domain-level Markdown repository zip export.
type KnowledgeExportBundle struct {
	ExportedAt   string
	Handover     Handover
	Requirements []AssistantRequirement
	Deadlines    []LibraryDeadline
	Tree         KnowledgeTree
	NodeMemories map[string][]KnowledgeMemoryItem
}
