package workspace

import (
	"context"
	"errors"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

type OntologyUnknownSweepOptions struct {
	DryRun     bool `json:"dryRun"`
	AutoApply  bool `json:"autoApply"`
	UseAI      bool `json:"useAI"`
	MaxBatches int  `json:"maxBatches"`
}

type OntologyUnknownSweepResult struct {
	DryRun             bool                `json:"dryRun"`
	ScannedUnknowns    int                 `json:"scannedUnknowns"`
	ProposedRetypes    int                 `json:"proposedRetypes"`
	ProposedMerges     int                 `json:"proposedMerges"`
	AutoApplied        int                 `json:"autoApplied"`
	AppliedProposalIDs []string            `json:"appliedProposalIds"`
	RemainingUnknowns  int                 `json:"remainingUnknowns"`
	Cost               float64             `json:"cost"`
	InputTokens        int                 `json:"inputTokens"`
	OutputTokens       int                 `json:"outputTokens"`
	DurationMS         int64               `json:"durationMs"`
	Report             OntologyAuditReport `json:"report"`
	SampleProposals    []OntologyProposal  `json:"sampleProposals,omitempty"`
	AIIncomplete       bool                `json:"aiIncomplete,omitempty"`
	Skipped            int                 `json:"skipped,omitempty"`
}

type OntologyUnknownSweeper interface {
	SweepOntologyUnknowns(context.Context, memory.Scope, OntologyUnknownSweepOptions) (OntologyUnknownSweepResult, error)
}

type OntologyUnknownSweepStore interface {
	ReadUnknownOntologyDigest(context.Context, memory.Scope, int) (OntologyDigest, error)
	ReadOntologyReport(context.Context, memory.Scope) (OntologyAuditReport, error)
	SaveLLMOntologyProposals(context.Context, memory.Scope, []OntologyLLMProposalInput) (int, error)
	ApplyOntologyProposal(context.Context, memory.Scope, string) (OntologyProposal, error)
}

const (
	ontologySweepBatchSize      = 80
	maxUnknownSourcesPerAIBatch = 22 // Leave room under the audit's 25-proposal output limit.
	minSweepAutoApplyConfidence = 0.90
)

func (e OntologyDigestEntity) identity() OntologyIdentity {
	return OntologyIdentity{ID: e.EntityID, Kind: e.Kind, Name: e.Name, Claims: e.Count, Aliases: e.Aliases, Selectors: e.Selectors, Roles: e.Roles}
}

// IdentityProposalKey matches the curator's unique key across all origins.
func IdentityProposalKey(action, source, target, newType string) string {
	if action == "retype" {
		target = newType
	}
	return action + ":" + source + "->" + target
}

// RunOntologyUnknownSweep uses the existing digest and proposal contracts. Never
// refresh the structural audit here: even a first-time preview must be read-only.
func RunOntologyUnknownSweep(ctx context.Context, scope memory.Scope, store OntologyUnknownSweepStore, models OntologyModelSelector, opts OntologyUnknownSweepOptions) (OntologyUnknownSweepResult, error) {
	started := time.Now()
	out := OntologyUnknownSweepResult{DryRun: opts.DryRun, AppliedProposalIDs: []string{}}
	if !scope.IsOwner || !scope.OwnerID.Valid() {
		return out, memory.ErrForbidden
	}
	if opts.MaxBatches <= 0 {
		opts.MaxBatches = 12
	}
	// Bound the work of one interactive request, even for untrusted limits.
	opts.MaxBatches = min(opts.MaxBatches, 24)
	// Keep rule coverage broad even when the AI call budget is small.
	limit := max(opts.MaxBatches*maxUnknownSourcesPerAIBatch*2, 480)
	digest, err := store.ReadUnknownOntologyDigest(ctx, scope, limit)
	if err != nil {
		return out, err
	}
	byID := make(map[string]OntologyDigestEntity, len(digest.Entities))
	var identities []OntologyIdentity
	for _, e := range digest.Entities {
		identities = append(identities, e.identity())
		byID[e.EntityID] = e
		if e.Kind == "unknown" {
			out.ScannedUnknowns++
		}
	}

	closed := map[string]bool{}
	for _, k := range digest.ClosedProposalKeys {
		closed[k] = true
	}
	var proposed []OntologyLLMProposalInput
	accept := func(items []OntologyLLMProposalInput) error {
		eligible := items[:0]
		for _, it := range items {
			if !closed[IdentityProposalKey(it.Action, it.SourceEntityID, it.TargetEntityID, it.NewType)] {
				eligible = append(eligible, it)
			}
		}
		items = eligible
		if len(items) == 0 {
			return nil
		}
		if !opts.DryRun {
			if _, err := store.SaveLLMOntologyProposals(ctx, scope, items); err != nil {
				return err
			}
		}
		for _, item := range items {
			if item.Action == "retype" {
				out.ProposedRetypes++
			} else {
				out.ProposedMerges++
			}
			if opts.DryRun && len(out.SampleProposals) < 10 {
				src, tgt := byID[item.SourceEntityID], byID[item.TargetEntityID]
				out.SampleProposals = append(out.SampleProposals, OntologyProposal{
					Action: item.Action, SourceEntityID: src.EntityID, SourceName: src.Name, SourceKind: src.Kind, SourceCount: src.Count,
					TargetEntityID: tgt.EntityID, TargetName: tgt.Name, TargetKind: tgt.Kind, TargetCount: tgt.Count,
					Payload: OntologyProposalPayload{NewType: item.NewType}, Reason: item.Reason, Confidence: item.Confidence, Origin: item.Origin,
				})
			}
		}
		proposed = append(proposed, items...)
		return nil
	}

	var rules []OntologyLLMProposalInput
	resolved := map[string]bool{}
	for _, p := range UnknownIdentityProposals(identities) {
		resolved[p.SourceEntityID] = true
		rules = append(rules, OntologyLLMProposalInput{Action: p.Action, SourceEntityID: p.SourceEntityID,
			ExpectedSourceKind: p.Payload.ExpectedSourceKind, ExpectedTargetKind: p.Payload.ExpectedTargetKind,
			TargetEntityID: p.TargetEntityID, NewType: p.Payload.NewType, Confidence: p.Confidence, Reason: p.Reason, Origin: "auto_audit"})
	}
	if err := accept(rules); err != nil {
		return out, err
	}
	if opts.UseAI {
		var remaining []OntologyDigestEntity
		for _, e := range digest.Entities {
			if e.Kind == "unknown" && !resolved[e.EntityID] && OntologyNameKey(e.Name) != "" {
				remaining = append(remaining, e)
			}
		}
		if len(remaining) > 0 {
			if err := out.scanUnknownsWithAI(ctx, scope, models, opts.MaxBatches, remaining, digest.Entities, accept); err != nil {
				return out, err
			}
		}
	}
	out.Report, err = store.ReadOntologyReport(ctx, scope)
	if err != nil {
		return out, err
	}
	if opts.AutoApply && !opts.DryRun {
		if err := out.applyUnknownProposals(ctx, scope, store, proposed); err != nil {
			return out, err
		}
		if out.AutoApplied > 0 {
			out.Report, err = store.ReadOntologyReport(ctx, scope)
			if err != nil {
				return out, err
			}
		}
	}
	out.RemainingUnknowns = out.Report.Metrics.UnknownEntities
	out.DurationMS = time.Since(started).Milliseconds()
	return out, nil
}

// A normal audit may have inserted the same suggestion first. Match both
// endpoints or the exact new kind, and never apply an unrelated pending item.
func (out *OntologyUnknownSweepResult) applyUnknownProposals(ctx context.Context, scope memory.Scope, store OntologyUnknownSweepStore, items []OntologyLLMProposalInput) error {
	pending := map[string][]OntologyProposal{}
	for _, p := range out.Report.Pending {
		if p.Confidence >= minSweepAutoApplyConfidence && (p.Action == "merge" || p.Action == "retype") {
			pending[p.SourceEntityID] = append(pending[p.SourceEntityID], p)
		}
	}
	retyped := map[string]bool{}
	for _, item := range items {
		if item.Confidence < minSweepAutoApplyConfidence {
			continue
		}
		matches := pending[item.SourceEntityID]
		if len(matches) != 1 {
			out.Skipped++
			continue
		}
		p := matches[0]
		if p.Action != item.Action || p.Payload.NewType != item.NewType || p.TargetEntityID != item.TargetEntityID ||
			p.SourceKind != "unknown" || (p.TargetKind == "unknown" && !retyped[p.TargetEntityID]) {
			out.Skipped++
			continue
		}
		_, err := store.ApplyOntologyProposal(ctx, scope, p.ID)
		if err != nil {
			if errors.Is(err, memory.ErrConflict) || errors.Is(err, memory.ErrInvalid) || errors.Is(err, memory.ErrNotFound) {
				out.Skipped++
				continue
			}
			return err
		}
		if p.Action == "retype" {
			retyped[p.SourceEntityID] = true
		}
		out.AppliedProposalIDs = append(out.AppliedProposalIDs, p.ID)
		out.AutoApplied++
	}
	return nil
}
