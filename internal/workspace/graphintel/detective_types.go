package graphintel

import (
	"context"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/worker"
)

const (
	// DetectiveMaxCandidates limits statistical candidates sent to the AI falsifier.
	DetectiveMaxCandidates = 18
	// DetectiveMaxInsights limits verified insights saved per pass.
	DetectiveMaxInsights = 8
	// ResonanceMinLift is the minimum conditional probability lift required.
	ResonanceMinLift = 2.5
	// ResonanceMinWeeks is the minimum independent ISO weeks required to prevent single-burst coincidences.
	ResonanceMinWeeks = 3
	// ResonanceMaxPValue is the strict Fisher exact p-value cutoff before BH-FDR adjustment.
	ResonanceMaxPValue = 0.05
	// SemanticBridgeMinCosine is the minimum centroid cosine similarity between graph-distant entities.
	SemanticBridgeMinCosine = 0.78
)

// EntityActivityPoint is one dated memory observation attached to an entity.
type EntityActivityPoint struct {
	ClaimID      string
	ClaimVersion int
	SourceID     string
	Connector    string
	Nature       string // fact, preference, decision, intention, plan
	Category     string
	MemoryLayer  string
	Text         string
	SourceTitle  string
	At           time.Time
}

// WorkItemActivity summarizes actual execution behavior for a project/entity.
type WorkItemActivity struct {
	ItemID        string
	Title         string
	Kind          string // task, project, idea
	Status        string // todo, doing, waiting, done, canceled
	ProjectID     string
	DeferredCount int
	UpdatedAt     time.Time
}

// DeadlineHint captures upcoming or recently expired deadlines linked to entities.
type DeadlineHint struct {
	ClaimID   string
	SourceID  string
	EntityIDs []string
	Title     string
	At        time.Time
}

// EntityCentroid holds the L2-normalized mean pgvector embedding of an entity's active claims.
type EntityCentroid struct {
	EntityID   string
	ClaimCount int
	Vector     []float64
}

// ConflictPairInput is a high-similarity pair of active rule/goal/decision claims for contradiction review.
type ConflictPairInput struct {
	ClaimAID   string
	SourceAID  string
	TextA      string
	DateA      string
	ClaimBID   string
	SourceBID  string
	TextB      string
	DateB      string
	EntityID   string
	Similarity float64
}

// FeedbackStats tracks historical owner confirmations vs dismissals per insight kind
// for Beta-prior adaptive threshold tightening.
type FeedbackStats struct {
	Confirmed int
	Dismissed int
}

// DetectiveKindFunnel reports per-miner funnel counts (mined -> sent -> passed) for telemetry.
type DetectiveKindFunnel struct {
	Mined  int `json:"mined"`
	Sent   int `json:"sent"`
	Passed int `json:"passed"`
}

// ExistingInsightSummary contains the owner-scoped history needed for duplicate checks.
type ExistingInsightSummary struct {
	ID, Kind, State             string
	EntityID, SecondaryEntityID string
	DedupeKey, ExpiryDate       string
	Evidence                    []InsightSource
}

// DetectiveDataset is the pure read-only snapshot loaded by storage for 0-LLM mining.
type DetectiveDataset struct {
	Now              time.Time
	Nodes            []TopologyNode
	Edges            []TopologyEdge
	ActivityByEntity map[string][]EntityActivityPoint
	WorkItems        []WorkItemActivity
	Deadlines        []DeadlineHint
	Centroids        []EntityCentroid
	ConflictPairs    []ConflictPairInput
	DismissedKeys    map[string]bool
	ExistingInsights []ExistingInsightSummary
	KindFeedback     map[string]FeedbackStats
}

// DetectiveCandidate is one statistically qualified hypothesis ready for AI falsification.
type DetectiveCandidate struct {
	Alias               string          `json:"candidate"`
	Kind                string          `json:"kind"`
	DedupeKey           string          `json:"-"`
	TriggerClaimID      string          `json:"-"`
	EntityID            string          `json:"-"`
	EntityName          string          `json:"entityName,omitempty"`
	EntityKind          string          `json:"entityKind,omitempty"`
	SecondaryEntityID   string          `json:"-"`
	SecondaryEntityName string          `json:"secondaryEntityName,omitempty"`
	SecondaryEntityKind string          `json:"secondaryEntityKind,omitempty"`
	Headline            string          `json:"headline"`
	SampleCount         int             `json:"sampleCount"`
	CounterexampleCount int             `json:"counterexampleCount"`
	WindowDays          int             `json:"windowDays"`
	Score               float64         `json:"score"`
	Metrics             map[string]any  `json:"metrics"`
	Evidence            []InsightSource `json:"evidence"`
}

// VerifiedInsight is one falsification-checked discovery ready to persist.
type VerifiedInsight struct {
	Candidate         DetectiveCandidate
	Title             string
	Summary           string
	ActionHint        string
	LinkEntities      bool
	EdgeLabel         string
	Confidence        float64
	EvidenceClaimIDs  []string
	EvidenceSourceIDs []string
}

// DetectiveRunResult summarizes a detective discovery pass.
type DetectiveRunResult struct {
	CandidatesMined  int                            `json:"candidatesMined"`
	InsightsSaved    int                            `json:"insightsSaved"`
	HypothesesLinked int                            `json:"hypothesesLinked"`
	Funnel           map[string]DetectiveKindFunnel `json:"funnel,omitempty"`
	Provider         string                         `json:"provider,omitempty"`
	Model            string                         `json:"model,omitempty"`
	InputTokens      int                            `json:"inputTokens,omitempty"`
	OutputTokens     int                            `json:"outputTokens,omitempty"`
	Cost             float64                        `json:"cost,omitempty"`
	DurationMS       int64                          `json:"durationMs,omitempty"`
	Insights         []Insight                      `json:"insights"`
}

// DetectiveStore is the narrow storage contract required by DetectiveService.
type DetectiveStore interface {
	LoadDetectiveDataset(ctx context.Context, owner memory.ID, now time.Time) (DetectiveDataset, error)
	SaveDetectiveInsights(ctx context.Context, owner memory.ID, items []VerifiedInsight) (saved int, linked int, err error)
	SaveDetectiveJobInsights(ctx context.Context, job worker.Job, items []VerifiedInsight) error
	FinishEmptyDetectiveJob(ctx context.Context, job worker.Job) error
	DiscardDetectiveJobResult(ctx context.Context, job worker.Job) error
	ListInsights(ctx context.Context, scope memory.Scope, state string) ([]Insight, error)
}
