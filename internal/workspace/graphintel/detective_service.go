package graphintel

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
)

// MineCandidates executes all 6 deterministic zero-LLM criminological & behavioral miners
// with strict anti-pseudoscience thresholds, per-miner diversity quotas (min 1, max 4),
// within-miner percentile ranking, and Beta feedback prior weighting.
func MineCandidates(ds DetectiveDataset) []DetectiveCandidate {
	cands, _ := MineCandidatesWithFunnel(ds)
	return cands
}

// MineCandidatesWithFunnel executes all 6 miners and returns both the diversified candidates
// and the per-miner funnel counts (Mined / Sent) for observability.
func MineCandidatesWithFunnel(ds DetectiveDataset) ([]DetectiveCandidate, map[string]DetectiveKindFunnel) {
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

	minerOrder := []string{
		InsightSilenceCliff,
		InsightSayDoGap,
		InsightTemporalResonance,
		InsightSemanticBridge,
		InsightStructuralHub,
		InsightConflict,
	}
	rawByKind := map[string][]DetectiveCandidate{
		InsightSilenceCliff:      mineSilenceAndExpiryCliffs(ds, nodeByID, now),
		InsightSayDoGap:          mineSayDoGaps(ds, nodeByID, now),
		InsightSemanticBridge:    mineSemanticDarkBridges(ds, nodeByID, nodeByKey),
		InsightTemporalResonance: mineTemporalResonance(ds, nodeByID, now),
		InsightStructuralHub:     mineStructuralHubs(ds, nodeByKey),
		InsightConflict:          mineConflicts(ds, nodeByID),
	}

	funnel := map[string]DetectiveKindFunnel{}
	cleanByKind := map[string][]DetectiveCandidate{}

	// Feedback Beta prior: high user dismiss rate tightens acceptance weight for that insight kind.
	priorWeight := func(kind string) float64 {
		fb := ds.KindFeedback[kind]
		total := fb.Confirmed + fb.Dismissed
		if total < 3 {
			return 1.0
		}
		acceptRate := float64(fb.Confirmed+1) / float64(total+2)
		return 0.55 + acceptRate*0.65
	}

	for _, kind := range minerOrder {
		list := distinctCandidates(rawByKind[kind], ds)
		cleanByKind[kind] = list
		funnel[kind] = DetectiveKindFunnel{Mined: len(list)}
	}
	// Keep the highest ranked expiry before applying the silence quota.
	// An expiry-only scan still gets the normal four slots.
	cliffs := cleanByKind[InsightSilenceCliff]
	hasOther := slices.ContainsFunc(cliffs, func(c DetectiveCandidate) bool { return !strings.HasPrefix(c.DedupeKey, "expiry:") })
	for _, kind := range minerOrder[1:] {
		hasOther = hasOther || len(cleanByKind[kind]) > 0
	}
	if hasOther {
		seen := false
		cleanByKind[InsightSilenceCliff] = slices.DeleteFunc(cliffs, func(c DetectiveCandidate) bool {
			if !strings.HasPrefix(c.DedupeKey, "expiry:") {
				return false
			}
			duplicate := seen
			seen = true
			return duplicate
		})
	}
	for kind, list := range cleanByKind {
		const maxPerKind = 4
		if len(list) > maxPerKind {
			list = list[:maxPerKind]
		}
		cleanByKind[kind] = list
	}

	// Pass 1: Guarantee at least 1 top slot for every miner that produced a valid candidate.
	selected := make([]DetectiveCandidate, 0, DetectiveMaxCandidates)
	takenPerKind := map[string]int{}
	for _, kind := range minerOrder {
		if len(selected) >= DetectiveMaxCandidates {
			break
		}
		if len(cleanByKind[kind]) > 0 {
			selected = append(selected, cleanByKind[kind][0])
			takenPerKind[kind] = 1
		}
	}

	// Pass 2: Fill remaining slots by within-miner normalized percentile * Beta prior weight.
	type rankedCand struct {
		cand     DetectiveCandidate
		normRank float64
	}
	var overflow []rankedCand
	for _, kind := range minerOrder {
		list := cleanByKind[kind]
		pw := priorWeight(kind)
		for idx := takenPerKind[kind]; idx < len(list); idx++ {
			pct := 1.0 - float64(idx)/float64(max(1, len(list)))
			overflow = append(overflow, rankedCand{
				cand:     list[idx],
				normRank: pct * pw,
			})
		}
	}
	sort.Slice(overflow, func(i, j int) bool {
		if overflow[i].normRank != overflow[j].normRank {
			return overflow[i].normRank > overflow[j].normRank
		}
		if overflow[i].cand.Score != overflow[j].cand.Score {
			return overflow[i].cand.Score > overflow[j].cand.Score
		}
		return overflow[i].cand.DedupeKey < overflow[j].cand.DedupeKey
	})
	for _, r := range overflow {
		if len(selected) >= DetectiveMaxCandidates {
			break
		}
		selected = append(selected, r.cand)
		takenPerKind[r.cand.Kind]++
	}

	for i := range selected {
		selected[i].Alias = fmt.Sprintf("K%d", i+1)
		f := funnel[selected[i].Kind]
		f.Sent++
		funnel[selected[i].Kind] = f
	}
	return selected, funnel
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
	candidates, _ := MineCandidatesWithFunnel(ds)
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

// RunNow runs one owner-triggered detective discovery pass through modelcall.Gateway
// with in-flight deduplication and per-hour call cap enforcement.
func (s DetectiveService) RunNow(ctx context.Context, scope memory.Scope) (DetectiveRunResult, error) {
	var out DetectiveRunResult
	out.Insights = []Insight{}
	if !scope.IsOwner || !scope.OwnerID.Valid() {
		return out, memory.ErrForbidden
	}
	if s.Store == nil {
		return out, memory.ErrInvalid
	}
	release, err := AcquireManualGuard("detective", scope.OwnerID, DetectiveHourlyCalls)
	if err != nil {
		return out, err
	}
	defer release()

	ds, err := s.Store.LoadDetectiveDataset(ctx, scope.OwnerID, s.now())
	if err != nil {
		return out, err
	}
	candidates, funnel := MineCandidatesWithFunnel(ds)
	out.CandidatesMined = len(candidates)
	out.Funnel = funnel
	if len(candidates) == 0 {
		out.Insights, err = s.Store.ListInsights(ctx, scope, "active")
		return out, err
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
		ContextBuilderVersion: "graph-detective-v2",
		Prompt:                payloadBytes,
		ModelInput:            string(payloadBytes),
		Refs:                  refs,
		Policy: modelcall.InteractivePolicy{
			Kind:    "owner_action",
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
	for _, v := range verified {
		f := funnel[v.Candidate.Kind]
		f.Passed++
		funnel[v.Candidate.Kind] = f
	}
	saved, linked, err := s.Store.SaveDetectiveInsights(ctx, scope.OwnerID, verified)
	if err != nil {
		return out, err
	}
	list, err := s.Store.ListInsights(ctx, scope, "active")
	if err != nil {
		return out, err
	}
	out.InsightsSaved = saved
	out.HypothesesLinked = linked
	out.Funnel = funnel
	out.Provider = paid.Provider
	out.Model = paid.Model
	out.InputTokens = paid.InputTokens
	out.OutputTokens = paid.OutputTokens
	out.Cost = paid.Cost
	out.DurationMS = durMS
	out.Insights = list
	return out, nil
}
