package workspace

import (
	"context"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// KnowledgeRepoReader provides a read-only virtual repository & graph projection
// over the relational memory core. Implementations must never mutate data.
type KnowledgeRepoReader interface {
	ReadKnowledgeTree(context.Context, memory.Scope) (KnowledgeTree, error)
	ReadKnowledgeNode(context.Context, memory.Scope, string, int) (KnowledgeNodeDossier, error)
	ReadKnowledgeGraph(context.Context, memory.Scope, int) (KnowledgeGraph, error)
	ReadKnowledgeExport(context.Context, memory.Scope) (KnowledgeExportBundle, error)
}

type KnowledgeStats struct {
	TotalMemories    int `json:"totalMemories"`
	SemanticCount    int `json:"semanticCount"`
	EpisodicCount    int `json:"episodicCount"`
	ReferenceCount   int `json:"referenceCount"`
	EntityCount      int `json:"entityCount"`
	ProjectCount     int `json:"projectCount"`
	PeopleCount      int `json:"peopleCount"`
	PlaceCount       int `json:"placeCount"`
	AreaCount        int `json:"areaCount"`
	TopicCount       int `json:"topicCount"`
	SourceCount      int `json:"sourceCount"`
	DeadlineCount    int `json:"deadlineCount"`
	RequirementCount int `json:"requirementCount"`
	SignalCount      int `json:"signalCount"`
	PatternCount     int `json:"patternCount"`
}

type PlaceGeo struct {
	Lat     *float64 `json:"lat,omitempty"`
	Lng     *float64 `json:"lng,omitempty"`
	RadiusM *int     `json:"radiusM,omitempty"`
	Address string   `json:"address,omitempty"`
}

type KnowledgeTreeEntry struct {
	Key       string               `json:"key"`
	Kind      string               `json:"kind"` // self, project, person, area, topic, place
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
	Stats    KnowledgeStats       `json:"stats"`
	Me       []KnowledgeTreeEntry `json:"me"`
	Projects []KnowledgeTreeEntry `json:"projects"`
	People   []KnowledgeTreeEntry `json:"people"`
	Areas    []KnowledgeTreeEntry `json:"areas"`
	Places   []KnowledgeTreeEntry `json:"places"`
	Topics   []KnowledgeTreeEntry `json:"topics"`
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
	Key         string `json:"key"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	SharedCount int    `json:"sharedCount"`
}

type KnowledgeMemoryItem struct {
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
	Node              KnowledgeTreeEntry       `json:"node"`
	Parent            *KnowledgeRelationEdge   `json:"parent,omitempty"`
	Children          []KnowledgeRelationEdge  `json:"children,omitempty"`
	Hidden            bool                     `json:"hidden,omitempty"`
	EarliestAt        string                   `json:"earliestAt,omitempty"`
	LatestAt          string                   `json:"latestAt,omitempty"`
	LayerBreakdown    KnowledgeLayerBreakdown  `json:"layerBreakdown"`
	CategoryBreakdown []KnowledgeCategoryCount `json:"categoryBreakdown"`
	MonthlyActivity   []KnowledgeMonthCount    `json:"monthlyActivity"`
	RelatedNodes      []KnowledgeRelationEdge  `json:"relatedNodes"`
	Deadlines         []LibraryDeadline        `json:"deadlines"`
	Memories          []KnowledgeMemoryItem    `json:"memories"`
	TotalMemories     int                      `json:"totalMemories"`
	HasMore           bool                     `json:"hasMore"`
}

// KnowledgeGraphNode is one entity node in the global interactive knowledge graph.
type KnowledgeGraphNode struct {
	Key           string `json:"key"`
	Kind          string `json:"kind"` // project, area, person, place, topic
	Name          string `json:"name"`
	Count         int    `json:"count"`
	Degree        int    `json:"degree"`
	EntityID      string `json:"entityId,omitempty"`
	ProjectID     string `json:"projectId,omitempty"`
	OpenTasks     int    `json:"openTasks,omitempty"`
	LatestAt      string `json:"latestAt,omitempty"`
	ParentKey     string `json:"parentKey,omitempty"`
	ParentName    string `json:"parentName,omitempty"`
	ChildrenCount int    `json:"childrenCount,omitempty"`
	Hidden        bool   `json:"hidden,omitempty"`
}

// KnowledgeGraphEdge is a semantic link between two entities:
//   - "hierarchy": explicit belongs_to / part_of parent-child relationship
//   - "claim": direct single-claim co-occurrence
//   - "conversation": shared conversation thread (source_contexts.conversation_key) association
type KnowledgeGraphEdge struct {
	Source       string `json:"source"`
	Target       string `json:"target"`
	Weight       int    `json:"weight"`
	Kind         string `json:"kind,omitempty"`         // hierarchy, claim, conversation
	RelationType string `json:"relationType,omitempty"` // belongs_to, part_of, etc.
}

// KnowledgeGraph is the full-canvas network projection for the Library main view.
type KnowledgeGraph struct {
	Stats                KnowledgeStats       `json:"stats"`
	Nodes                []KnowledgeGraphNode `json:"nodes"`
	Edges                []KnowledgeGraphEdge `json:"edges"`
	TotalNodes           int                  `json:"totalNodes"`
	TotalEdges           int                  `json:"totalEdges"`
	MaxWeight            int                  `json:"maxWeight"`
	Truncated            bool                 `json:"truncated"`
	HiddenCount          int                  `json:"hiddenCount,omitempty"`
	OrphanCount          int                  `json:"orphanCount,omitempty"`
	HierarchyEdgeCount   int                  `json:"hierarchyEdgeCount,omitempty"`
	PendingProposalCount int                  `json:"pendingProposalCount,omitempty"`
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
