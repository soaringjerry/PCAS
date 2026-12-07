package workspace

import (
	"context"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// OntologyManager owns structured memory taxonomy health audits, automatic
// curation proposals (split-by-source, parent-child reparent, cross-type merge,
// retype, hide), and reversible manual entity governance actions.
type OntologyManager interface {
	AuditOntology(ctx context.Context, scope memory.Scope, refresh bool) (OntologyAuditReport, error)
	ApplyOntologyProposal(ctx context.Context, scope memory.Scope, proposalID string) (OntologyProposal, error)
	ApplyOntologyProposalsBatch(ctx context.Context, scope memory.Scope, req OntologyBatchApplyRequest) (OntologyBatchApplyResult, error)
	DismissOntologyProposal(ctx context.Context, scope memory.Scope, proposalID string) (OntologyProposal, error)
	UndoOntologyProposal(ctx context.Context, scope memory.Scope, proposalID string) (OntologyProposal, error)
	ReparentEntity(ctx context.Context, scope memory.Scope, entityID string, req EntityReparentRequest) error
	MergeEntityGovernance(ctx context.Context, scope memory.Scope, sourceEntityID string, req EntityMergeRequest) (OntologyProposal, error)
	RetypeEntity(ctx context.Context, scope memory.Scope, entityID string, req EntityRetypeRequest) (OntologyProposal, error)
	SetEntityVisibility(ctx context.Context, scope memory.Scope, entityID string, hidden bool) error
	SplitEntityBySource(ctx context.Context, scope memory.Scope, entityID string) (OntologyProposal, error)
}

type OntologyHealthMetrics struct {
	Score               int `json:"score"` // 0..100
	TotalEntities       int `json:"totalEntities"`
	ConnectedEntities   int `json:"connectedEntities"`
	OrphanEntities      int `json:"orphanEntities"`
	HierarchyLinks      int `json:"hierarchyLinks"`
	CrossTypeDuplicates int `json:"crossTypeDuplicates"`
	GenericLabels       int `json:"genericLabels"`
	HiddenEntities      int `json:"hiddenEntities"`
}

type SplitTargetPreview struct {
	TargetEntityID     string   `json:"targetEntityId"`
	TargetName         string   `json:"targetName"`
	TargetKind         string   `json:"targetKind"`
	ClaimCount         int      `json:"claimCount"`
	ClaimIDs           []string `json:"claimIds,omitempty"`
	ConversationTitles []string `json:"conversationTitles,omitempty"`
}

type OntologyProposalPayload struct {
	RelationType   string               `json:"relationType,omitempty"`
	NewType        string               `json:"newType,omitempty"`
	Hidden         *bool                `json:"hidden,omitempty"`
	SplitTargets   []SplitTargetPreview `json:"splitTargets,omitempty"`
	UnmatchedCount int                  `json:"unmatchedCount,omitempty"`
	SharedConvs    int                  `json:"sharedConvs,omitempty"`
	TotalConvs     int                  `json:"totalConvs,omitempty"`
}

type OntologyProposal struct {
	ID             string                  `json:"id"`
	Action         string                  `json:"action"` // merge, reparent, split_by_source, retype, hide
	SourceEntityID string                  `json:"sourceEntityId"`
	SourceName     string                  `json:"sourceName"`
	SourceKind     string                  `json:"sourceKind"`
	SourceCount    int                     `json:"sourceCount"`
	TargetEntityID string                  `json:"targetEntityId,omitempty"`
	TargetName     string                  `json:"targetName,omitempty"`
	TargetKind     string                  `json:"targetKind,omitempty"`
	TargetCount    int                     `json:"targetCount,omitempty"`
	Payload        OntologyProposalPayload `json:"payload"`
	Reason         string                  `json:"reason"`
	Confidence     float64                 `json:"confidence"`
	Origin         string                  `json:"origin"`
	State          string                  `json:"state"` // pending, applied, dismissed, undone
	CreatedAt      string                  `json:"createdAt"`
	AppliedAt      string                  `json:"appliedAt,omitempty"`
	UndoneAt       string                  `json:"undoneAt,omitempty"`
}

type OntologyAuditReport struct {
	Metrics   OntologyHealthMetrics `json:"metrics"`
	Pending   []OntologyProposal    `json:"pending"`
	Applied   []OntologyProposal    `json:"applied"`
	Dismissed int                   `json:"dismissed"`
}

type OntologyBatchApplyRequest struct {
	ProposalIDs   []string `json:"proposalIds,omitempty"`
	MinConfidence float64  `json:"minConfidence,omitempty"`
	Actions       []string `json:"actions,omitempty"`
}

type OntologyBatchApplyResult struct {
	Applied int                `json:"applied"`
	Skipped int                `json:"skipped"`
	Items   []OntologyProposal `json:"items"`
}

type EntityReparentRequest struct {
	ParentEntityID string `json:"parentEntityId"` // empty clears parent
	RelationType   string `json:"relationType,omitempty"`
	Note           string `json:"note,omitempty"`
}

type EntityMergeRequest struct {
	TargetEntityID string `json:"targetEntityId"`
	Reason         string `json:"reason,omitempty"`
}

type EntityRetypeRequest struct {
	EntityType string `json:"entityType"` // area, project, person, place, topic
}
