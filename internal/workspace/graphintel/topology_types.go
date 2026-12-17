package graphintel

import "time"

// TopologyNode is the domain representation of one entity participating in full-graph topology math.
type TopologyNode struct {
	Origin        string `json:"origin,omitempty"`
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
	ID               string
	Source           string
	Target           string
	Weight           int
	Score            float64
	PMI              float64
	ChannelCount     int
	Kind             string // hierarchy, relation, selector, claim, conversation, hypothesis
	RelationType     string
	EpistemicTier    string // fact, inferred, selector, hypothesis
	Origin           string `json:"origin,omitempty"`
	Label            string
	EvidenceQuote    string
	Confidence       float64
	ValidFrom        string
	ValidTo          string
	EvidenceCount    int
	EvidenceClaimIDs []string
	EvidenceSources  []string
	Metrics          map[string]any
}
