package graphintel

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
)

// MineCandidates executes all 5 deterministic zero-LLM criminological & behavioral miners
// with strict anti-pseudoscience thresholds and returns ranked candidates for AI falsification.
func MineCandidates(ds DetectiveDataset) []DetectiveCandidate {
	now := ds.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nodeByID := make(map[string]TopologyNode, len(ds.Nodes))
	nodeByKey := make(map[string]TopologyNode, len(ds.Nodes))
	for _, n := range ds.Nodes {
		if n.IsOwnerSelf {
			continue
		}
		if n.EntityID != "" {
			nodeByID[n.EntityID] = n
		}
		nodeByKey[n.Key] = n
	}

	var all []DetectiveCandidate
	all = append(all, mineSilenceAndExpiryCliffs(ds, nodeByID, now)...)
	all = append(all, mineSayDoGaps(ds, nodeByID, now)...)
	all = append(all, mineSemanticDarkBridges(ds, nodeByID, nodeByKey)...)
	all = append(all, mineTemporalResonance(ds, nodeByID, now)...)
	all = append(all, mineStructuralHubs(ds, nodeByKey)...)
	all = append(all, mineConflicts(ds, nodeByID)...)

	// Drop previously user-dismissed patterns (permanent negative feedback memory).
	filtered := make([]DetectiveCandidate, 0, len(all))
	seenKey := map[string]bool{}
	for _, c := range all {
		if c.DedupeKey == "" || seenKey[c.DedupeKey] || ds.DismissedKeys[c.DedupeKey] {
			continue
		}
		seenKey[c.DedupeKey] = true
		filtered = append(filtered, c)
	}

	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].Score != filtered[j].Score {
			return filtered[i].Score > filtered[j].Score
		}
		return filtered[i].DedupeKey < filtered[j].DedupeKey
	})
	if len(filtered) > DetectiveMaxCandidates {
		filtered = filtered[:DetectiveMaxCandidates]
	}
	for i := range filtered {
		filtered[i].Alias = fmt.Sprintf("K%d", i+1)
	}
	return filtered
}

// DetectiveService runs the 2-stage criminological/behavioral discovery pipeline
// (0-LLM statistical mining + single-call AI falsification through modelcall.Gateway).
type DetectiveService struct {
	Store     DetectiveStore
	Generator JobGenerator
	Gateway   *modelcall.Gateway
	Now       func() time.Time
}

func (s DetectiveService) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}

// Process executes one background memory.graph_detective job via jobcall.Generator.
func (s DetectiveService) Process(ctx context.Context, job worker.Job) error {
	if s.Store == nil || s.Generator == nil {
		return &worker.JobError{Code: "provider_not_configured"}
	}
	ds, err := s.Store.LoadDetectiveDataset(ctx, job.OwnerID, s.now())
	if err != nil {
		return err
	}
	candidates := MineCandidates(ds)
	if len(candidates) == 0 {
		return s.Store.FinishEmptyDetectiveJob(ctx, job)
	}
	payloadBytes, refs, err := marshalDetectivePrompt(candidates)
	if err != nil {
		return err
	}
	_, output, err := s.Generator.GenerateForJob(
		ctx,
		job,
		"graph_detective",
		prompts.Must("graph-detective"),
		string(payloadBytes),
		payloadBytes,
		refs,
	)
	if err != nil {
		return err
	}
	verified, ok := ParseDetectiveOutput(output, candidates)
	if !ok {
		_ = s.Store.DiscardDetectiveJobResult(ctx, job)
		return &worker.JobError{Code: "graph_detective_output_invalid", Retry: true}
	}
	return s.Store.SaveDetectiveJobInsights(ctx, job, verified)
}

// RunNow runs one owner-triggered detective discovery pass through modelcall.Gateway.
func (s DetectiveService) RunNow(ctx context.Context, scope memory.Scope) (DetectiveRunResult, error) {
	var out DetectiveRunResult
	out.Insights = []Insight{}
	if !scope.IsOwner || !scope.OwnerID.Valid() {
		return out, memory.ErrForbidden
	}
	if s.Store == nil {
		return out, memory.ErrInvalid
	}
	ds, err := s.Store.LoadDetectiveDataset(ctx, scope.OwnerID, s.now())
	if err != nil {
		return out, err
	}
	candidates := MineCandidates(ds)
	out.CandidatesMined = len(candidates)
	if len(candidates) == 0 {
		list, _ := s.Store.ListInsights(ctx, scope, "")
		out.Insights = list
		return out, nil
	}
	if s.Gateway == nil {
		return out, ErrGraphAIUnavailable
	}
	payloadBytes, refs, err := marshalDetectivePrompt(candidates)
	if err != nil {
		return out, err
	}
	execID := memory.NewID()
	token := memory.NewID()
	req := modelcall.Request{
		OwnerID:               scope.OwnerID,
		ExecutionID:           execID,
		RootExecutionID:       execID,
		Function:              "graph_detective",
		Stage:                 "answer",
		ProviderID:            "auto",
		Instructions:          prompts.Must("graph-detective"),
		ModeFallback:          true,
		ContextBuilderVersion: "graph-detective-v1",
		Prompt:                payloadBytes,
		ModelInput:            string(payloadBytes),
		Refs:                  refs,
		Policy: modelcall.InteractivePolicy{
			Kind:    "ontology",
			Token:   string(token),
			Origin:  time.Now().UTC().Format(time.RFC3339Nano),
			AgentID: "archivist",
			Usage: modelcall.Usage{
				Purpose:    "graph_detective",
				Tier:       "light",
				MemoryRefs: refs,
			},
		},
	}

	started := time.Now()
	paid, err := s.Gateway.Call(modelcall.Timed(ctx, "graph_detective"), req)
	durMS := time.Since(started).Milliseconds()
	if err != nil {
		if errors.Is(err, modelcall.ErrNotConfigured) || errors.Is(err, modelcall.ErrNotAvailable) {
			return out, fmt.Errorf("%w: %v", ErrGraphAIUnavailable, err)
		}
		return out, err
	}
	verified, ok := ParseDetectiveOutput(paid.Output, candidates)
	if !ok {
		return out, memory.ErrInvalid
	}
	saved, linked, err := s.Store.SaveDetectiveInsights(ctx, scope.OwnerID, verified)
	if err != nil {
		return out, err
	}
	list, err := s.Store.ListInsights(ctx, scope, "")
	if err != nil {
		return out, err
	}
	out.InsightsSaved = saved
	out.HypothesesLinked = linked
	out.Provider = paid.Provider
	out.Model = paid.Model
	out.InputTokens = paid.InputTokens
	out.OutputTokens = paid.OutputTokens
	out.Cost = paid.Cost
	out.DurationMS = durMS
	out.Insights = list
	return out, nil
}
