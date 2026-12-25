package graphintel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
)

const (
	// WeaveBatchMaxEntities caps how many related entities one AI weave call inspects.
	WeaveBatchMaxEntities = 22
	// WeaveBatchMaxClaims caps how many representative claims are included in one weave call.
	WeaveBatchMaxClaims = 48
	// WeaveBatchMaxBytes caps JSON payload size to keep input tokens compact and focused.
	WeaveBatchMaxBytes = 20000
	// WeaveMaxRelationsPerCall caps validated relations persisted per batch.
	WeaveMaxRelationsPerCall = 25
	// WeaveMaxCurationsPerCall caps curation proposals emitted per batch.
	WeaveMaxCurationsPerCall = 8
	// WeaveMinConfidence is the hard floor for AI-woven relations.
	WeaveMinConfidence = 0.78
)

// WeaveEntityInput is one entity passed to the AI Graph Weaver prompt.
type WeaveEntityInput struct {
	Alias     string   `json:"e"`
	EntityID  string   `json:"-"`
	Kind      string   `json:"kind"`
	Name      string   `json:"name"`
	Count     int      `json:"count"`
	Aliases   []string `json:"aliases,omitempty"`
	Selectors []string `json:"selectors,omitempty"`
	Parent    string   `json:"parent,omitempty"`
}

// WeaveSourceMeta is one deduplicated source entry referenced by WeaveClaimInput.SourceAlias.
type WeaveSourceMeta struct {
	Alias     string `json:"s"`
	Title     string `json:"title,omitempty"`
	Connector string `json:"connector,omitempty"`
}

// WeaveClaimInput is one grounded claim passed to the AI Graph Weaver prompt.
type WeaveClaimInput struct {
	Alias       string   `json:"c"`
	ClaimID     string   `json:"-"`
	SourceID    string   `json:"-"`
	Entities    []string `json:"entities"`
	Date        string   `json:"date,omitempty"`
	SourceAlias string   `json:"s,omitempty"`
	SourceTitle string   `json:"sourceTitle,omitempty"`
	Connector   string   `json:"connector,omitempty"`
	Text        string   `json:"text"`
}

// WeaveExistingEdge informs the AI which edges already exist in this cluster.
type WeaveExistingEdge struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Relation string `json:"relation"`
	Label    string `json:"label,omitempty"`
	ValidTo  string `json:"validTo,omitempty"`
}

// WeaveClusterPayload is the complete deterministic JSON prompt sent to the AI Graph Weaver.
// Stable entity and existing/rejected edge context precedes per-batch sources and claims so
// consecutive cluster passes maximize prompt-cache prefix sharing.
type WeaveClusterPayload struct {
	Entities      []WeaveEntityInput  `json:"entities"`
	ExistingEdges []WeaveExistingEdge `json:"existingEdges,omitempty"`
	RejectedEdges []WeaveExistingEdge `json:"rejectedEdges,omitempty"`
	Sources       []WeaveSourceMeta   `json:"sources,omitempty"`
	Claims        []WeaveClaimInput   `json:"claims"`
}

// WeaveClusterData bundles the prompt payload alongside DB entity IDs & hashes for watermarking.
type WeaveClusterData struct {
	ClusterKey        string
	EntityIDs         []string
	CompleteEntityIDs []string
	EntityHash        map[string]string
	Payload           WeaveClusterPayload
	Refs              []memory.Ref
	FocusEntity       string
}

// WovenRelation is one strictly validated, evidence-backed directional edge emitted by the AI Weaver.
type WovenRelation struct {
	FromEntityID      string
	ToEntityID        string
	RelationType      string
	Label             string
	Confidence        float64
	ValidFrom         *time.Time
	ValidTo           *time.Time
	EvidenceClaimIDs  []string
	EvidenceSourceIDs []string
}

// WovenCuration is one strictly validated retype/merge proposal emitted by the AI Weaver.
type WovenCuration struct {
	Action         string // retype or merge
	SourceEntityID string
	TargetEntityID string
	NewType        string
	Confidence     float64
	Reason         string
}

// WeaveApplySummary reports what one weave execution produced.
type WeaveApplySummary struct {
	EntitiesWoven   int     `json:"entitiesWoven"`
	RelationsSaved  int     `json:"relationsSaved"`
	CurationsSaved  int     `json:"curationsSaved"`
	SelectorsSynced int     `json:"selectorsSynced"`
	Provider        string  `json:"provider,omitempty"`
	Model           string  `json:"model,omitempty"`
	InputTokens     int     `json:"inputTokens,omitempty"`
	OutputTokens    int     `json:"outputTokens,omitempty"`
	Cost            float64 `json:"cost,omitempty"`
	DurationMS      int64   `json:"durationMs,omitempty"`
	CoverageWoven   int     `json:"coverageWoven"`
	CoverageTotal   int     `json:"coverageTotal"`
}

// ClusterInputHash computes a deterministic SHA-256 hash of an entity's claims & selectors
// so the incremental weaver skips unchanged entities and re-weaves only when new evidence arrives.
func ClusterInputHash(entityID string, claimIDs, selectors []string) string {
	h := sha256.New()
	h.Write([]byte(entityID))
	h.Write([]byte{0})
	cCopy := append([]string(nil), claimIDs...)
	sort.Strings(cCopy)
	for _, id := range cCopy {
		h.Write([]byte(id))
		h.Write([]byte{','})
	}
	h.Write([]byte{0})
	sCopy := append([]string(nil), selectors...)
	sort.Strings(sCopy)
	for _, s := range sCopy {
		h.Write([]byte(s))
		h.Write([]byte{','})
	}
	return hex.EncodeToString(h.Sum(nil))[:24]
}

// ParseWeaveOutput parses and strictly validates the AI Graph Weaver's JSON response
// against the exact E*/C* tables supplied in the prompt. Invalid IDs, cycles, self-loops,
// ungrounded edges, and low-confidence guesses are deterministically rejected.
func ParseWeaveOutput(raw string, payload WeaveClusterPayload) ([]WovenRelation, []WovenCuration, bool) {
	text := strings.TrimSpace(raw)
	if idx := strings.Index(text, "{"); idx >= 0 {
		if end := strings.LastIndex(text, "}"); end > idx {
			text = text[idx : end+1]
		}
	}
	var env struct {
		Relations []struct {
			From       string   `json:"from"`
			To         string   `json:"to"`
			Relation   string   `json:"relation"`
			Label      string   `json:"label"`
			ValidFrom  string   `json:"validFrom"`
			ValidTo    string   `json:"validTo"`
			Evidence   []string `json:"evidence"`
			Confidence float64  `json:"confidence"`
		} `json:"relations"`
		Curations []struct {
			Action     string  `json:"action"`
			Source     string  `json:"source"`
			Target     string  `json:"target"`
			NewType    string  `json:"newType"`
			Confidence float64 `json:"confidence"`
			Reason     string  `json:"reason"`
		} `json:"curations"`
	}
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		return nil, nil, false
	}

	entityByAlias := make(map[string]WeaveEntityInput, len(payload.Entities))
	for _, e := range payload.Entities {
		entityByAlias[strings.ToUpper(strings.TrimSpace(e.Alias))] = e
	}
	claimByAlias := make(map[string]WeaveClaimInput, len(payload.Claims))
	for _, c := range payload.Claims {
		claimByAlias[strings.ToUpper(strings.TrimSpace(c.Alias))] = c
	}

	// Track belongs_to/part_of parent pointers to prevent cycles.
	parentOf := map[string]string{}
	wouldCycle := func(child, parent string) bool {
		cur := parent
		for hops := 0; hops < 24 && cur != ""; hops++ {
			if cur == child {
				return true
			}
			cur = parentOf[cur]
		}
		return false
	}

	rejectedSet := make(map[string]bool, len(payload.RejectedEdges))
	for _, re := range payload.RejectedEdges {
		if fe, ok1 := entityByAlias[strings.ToUpper(strings.TrimSpace(re.From))]; ok1 {
			if te, ok2 := entityByAlias[strings.ToUpper(strings.TrimSpace(re.To))]; ok2 {
				if p, okP := NormalizePredicate(re.Relation); okP {
					rejectedSet[fe.EntityID+"->"+te.EntityID+":"+p] = true
				}
			}
		}
	}

	sharesSelector := func(a, b WeaveEntityInput) bool {
		if len(a.Selectors) == 0 || len(b.Selectors) == 0 {
			return false
		}
		set := make(map[string]bool, len(a.Selectors))
		for _, s := range a.Selectors {
			set[strings.ToLower(strings.TrimSpace(s))] = true
		}
		for _, s := range b.Selectors {
			if set[strings.ToLower(strings.TrimSpace(s))] {
				return true
			}
		}
		return false
	}

	rels := make([]WovenRelation, 0, min(len(env.Relations), WeaveMaxRelationsPerCall))
	seenRel := map[string]bool{}
	for _, r := range env.Relations {
		if len(rels) >= WeaveMaxRelationsPerCall {
			break
		}
		if r.Confidence < WeaveMinConfidence {
			continue
		}
		if r.Confidence > 0.99 {
			r.Confidence = 0.99
		}
		fromE, okF := entityByAlias[strings.ToUpper(strings.TrimSpace(r.From))]
		toE, okT := entityByAlias[strings.ToUpper(strings.TrimSpace(r.To))]
		if !okF || !okT || fromE.EntityID == "" || toE.EntityID == "" || fromE.EntityID == toE.EntityID {
			continue
		}
		pred, okP := NormalizePredicate(r.Relation)
		if !okP || !WeaveAllowedPredicate(pred) || !ValidPredicateSignature(fromE.Kind, toE.Kind, pred) {
			continue
		}
		dk := fromE.EntityID + "->" + toE.EntityID + ":" + pred
		if rejectedSet[dk] {
			continue
		}
		if IsHierarchyPredicate(pred) && wouldCycle(fromE.EntityID, toE.EntityID) {
			continue
		}
		// Strict dual-endpoint grounding: require at least one cited C* claim mentioning BOTH endpoints,
		// OR one endpoint mentioned in C* when the two entities share a deterministic hard selector.
		var claimIDs, sourceIDs []string
		fromAliasUpper := strings.ToUpper(fromE.Alias)
		toAliasUpper := strings.ToUpper(toE.Alias)
		dualHit := false
		singleHit := false
		for _, rawC := range r.Evidence {
			c, ok := claimByAlias[strings.ToUpper(strings.TrimSpace(rawC))]
			if !ok || c.ClaimID == "" {
				continue
			}
			claimIDs = appendUnique(claimIDs, c.ClaimID)
			if c.SourceID != "" {
				sourceIDs = appendUnique(sourceIDs, c.SourceID)
			}
			hasFrom, hasTo := false, false
			for _, ea := range c.Entities {
				u := strings.ToUpper(strings.TrimSpace(ea))
				if u == fromAliasUpper {
					hasFrom = true
				}
				if u == toAliasUpper {
					hasTo = true
				}
			}
			if hasFrom && hasTo {
				dualHit = true
			}
			if hasFrom || hasTo {
				singleHit = true
			}
		}
		if len(claimIDs) == 0 || (!dualHit && !(singleHit && sharesSelector(fromE, toE))) {
			continue
		}

		label := clipRunes(strings.TrimSpace(r.Label), 36)
		if label == "" {
			label = DefaultPredicateLabel(pred)
		}
		vf := parseOptionalDate(r.ValidFrom)
		vt := parseOptionalDate(r.ValidTo)
		if vf != nil && vt != nil && vt.Before(*vf) {
			vt = nil
		}

		if seenRel[dk] {
			continue
		}
		seenRel[dk] = true
		if IsHierarchyPredicate(pred) {
			parentOf[fromE.EntityID] = toE.EntityID
		}
		rels = append(rels, WovenRelation{
			FromEntityID:      fromE.EntityID,
			ToEntityID:        toE.EntityID,
			RelationType:      pred,
			Label:             label,
			Confidence:        r.Confidence,
			ValidFrom:         vf,
			ValidTo:           vt,
			EvidenceClaimIDs:  claimIDs,
			EvidenceSourceIDs: sourceIDs,
		})
	}

	curations := make([]WovenCuration, 0, min(len(env.Curations), WeaveMaxCurationsPerCall))
	seenCur := map[string]bool{}
	for _, c := range env.Curations {
		if len(curations) >= WeaveMaxCurationsPerCall {
			break
		}
		if c.Confidence < 0.85 {
			continue
		}
		if c.Confidence > 0.99 {
			c.Confidence = 0.99
		}
		srcE, okS := entityByAlias[strings.ToUpper(strings.TrimSpace(c.Source))]
		if !okS || srcE.EntityID == "" {
			continue
		}
		reason := clipRunes(strings.TrimSpace(c.Reason), 120)
		if reason == "" {
			continue
		}
		switch strings.TrimSpace(c.Action) {
		case "retype":
			nt := strings.TrimSpace(strings.ToLower(c.NewType))
			if !ValidGraphEntityKind(nt) || nt == srcE.Kind || srcE.Kind == "area" {
				continue
			}
			dk := "retype:" + srcE.EntityID + "->" + nt
			if seenCur[dk] {
				continue
			}
			seenCur[dk] = true
			curations = append(curations, WovenCuration{
				Action:         "retype",
				SourceEntityID: srcE.EntityID,
				NewType:        nt,
				Confidence:     c.Confidence,
				Reason:         reason,
			})
		case "merge":
			tgtE, okT := entityByAlias[strings.ToUpper(strings.TrimSpace(c.Target))]
			if !okT || tgtE.EntityID == "" || tgtE.EntityID == srcE.EntityID || srcE.Kind == "area" {
				continue
			}
			dk := "merge:" + srcE.EntityID + "->" + tgtE.EntityID
			if seenCur[dk] {
				continue
			}
			seenCur[dk] = true
			curations = append(curations, WovenCuration{
				Action:         "merge",
				SourceEntityID: srcE.EntityID,
				TargetEntityID: tgtE.EntityID,
				Confidence:     c.Confidence,
				Reason:         reason,
			})
		}
	}

	return rels, curations, true
}

func parseOptionalDate(raw string) *time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			u := t.UTC()
			return &u
		}
	}
	return nil
}

func clipRunes(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen])
}

// WeaveStore is the narrow storage contract required by the Graph Weaver service.
type WeaveStore interface {
	SyncSelectorsForOwner(ctx context.Context, owner memory.ID) (int, error)
	PrepareWeaveCluster(ctx context.Context, owner memory.ID, focusKey string, maxEntities int) (WeaveClusterData, bool, error)
	ApplyWeaveResult(ctx context.Context, owner memory.ID, cluster WeaveClusterData, rels []WovenRelation, curations []WovenCuration, ruleVersion int) (WeaveApplySummary, error)
	ApplyWeaveJobResult(ctx context.Context, job worker.Job, cluster WeaveClusterData, rels []WovenRelation, curations []WovenCuration, ruleVersion int) error
	FinishEmptyWeaveJob(ctx context.Context, job worker.Job) error
	DiscardWeaveJobResult(ctx context.Context, job worker.Job) error
	WeaveCoverage(ctx context.Context, owner memory.ID, ruleVersion int) (woven int, total int, err error)
}

// JobGenerator submits background model calls through modelcall.Gateway via jobcall.
type JobGenerator interface {
	GenerateForJob(ctx context.Context, job worker.Job, purpose string, instructions prompts.Definition, modelInput string, record json.RawMessage, refs []memory.Ref) (json.RawMessage, string, error)
}

// WeaveService orchestrates both background (memory.graph_weave) and interactive
// on-demand AI graph weaving through modelcall.Gateway.
type WeaveService struct {
	Store     WeaveStore
	Generator JobGenerator
	Gateway   *modelcall.Gateway
}

var (
	ErrGraphAIUnavailable = errors.New("graph_ai_provider_unavailable")
	ErrGraphRunInFlight   = errors.New("graph_ai_run_already_in_flight")
	ErrGraphRateLimited   = errors.New("graph_ai_hourly_limit_reached")

	manualRunMu      sync.Mutex
	manualInFlight   = map[string]bool{}
	manualHourlyHits = map[string][]time.Time{}
)

// AcquireManualGuard enforces singleflight in-flight deduplication and per-hour call ceilings
// on owner-triggered manual WeaveNow / RunNow requests so rapid clicks cannot bypass billing caps.
func AcquireManualGuard(kind string, owner memory.ID, maxPerHour int) (release func(), err error) {
	key := kind + ":" + string(owner)
	now := time.Now().UTC()
	cutoff := now.Add(-time.Hour)
	manualRunMu.Lock()
	defer manualRunMu.Unlock()
	if manualInFlight[key] {
		return nil, ErrGraphRunInFlight
	}
	hits := manualHourlyHits[key]
	kept := hits[:0]
	for _, t := range hits {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if maxPerHour > 0 && len(kept) >= maxPerHour {
		manualHourlyHits[key] = kept
		return nil, ErrGraphRateLimited
	}
	manualHourlyHits[key] = append(kept, now)
	manualInFlight[key] = true
	return func() {
		manualRunMu.Lock()
		delete(manualInFlight, key)
		manualRunMu.Unlock()
	}, nil
}

// Process executes one background memory.graph_weave job via jobcall.Generator.
func (s WeaveService) Process(ctx context.Context, job worker.Job) error {
	if s.Store == nil || s.Generator == nil {
		return &worker.JobError{Code: "provider_not_configured"}
	}
	// Keep hard selectors freshly synced (0-LLM) before weaving so AI sees domain/thread links.
	_, _ = s.Store.SyncSelectorsForOwner(ctx, job.OwnerID)

	cluster, found, err := s.Store.PrepareWeaveCluster(ctx, job.OwnerID, "", WeaveBatchMaxEntities)
	if err != nil {
		return err
	}
	if !found || len(cluster.Payload.Entities) < 2 || len(cluster.Payload.Claims) == 0 {
		return s.Store.FinishEmptyWeaveJob(ctx, job)
	}
	payloadBytes, err := json.Marshal(cluster.Payload)
	if err != nil {
		return err
	}
	_, output, err := s.Generator.GenerateForJob(
		ctx,
		job,
		"graph_weave",
		prompts.Must("graph-weave"),
		string(payloadBytes),
		payloadBytes,
		cluster.Refs,
	)
	if err != nil {
		return err
	}
	rels, curations, ok := ParseWeaveOutput(output, cluster.Payload)
	if !ok {
		_ = s.Store.DiscardWeaveJobResult(ctx, job)
		return &worker.JobError{Code: "graph_weave_output_invalid", Retry: true}
	}
	return s.Store.ApplyWeaveJobResult(ctx, job, cluster, rels, curations, WeaveRuleVersion)
}

// WeaveNow runs one interactive, owner-triggered AI graph weaving batch (optionally
// centered on focusKey) strictly through modelcall.Gateway so the user sees immediate
// woven relations for the neighborhood they are inspecting.
func (s WeaveService) WeaveNow(ctx context.Context, scope memory.Scope, focusKey string) (WeaveApplySummary, error) {
	var out WeaveApplySummary
	if !scope.IsOwner || !scope.OwnerID.Valid() {
		return out, memory.ErrForbidden
	}
	if s.Store == nil {
		return out, memory.ErrInvalid
	}
	release, err := AcquireManualGuard("weave", scope.OwnerID, WeaveHourlyCalls)
	if err != nil {
		return out, err
	}
	defer release()
	selCount, err := s.Store.SyncSelectorsForOwner(ctx, scope.OwnerID)
	if err != nil {
		return out, err
	}
	out.SelectorsSynced = selCount

	cluster, found, err := s.Store.PrepareWeaveCluster(ctx, scope.OwnerID, focusKey, WeaveBatchMaxEntities)
	if err != nil {
		return out, err
	}
	if !found || len(cluster.Payload.Entities) < 2 || len(cluster.Payload.Claims) == 0 {
		woven, total, _ := s.Store.WeaveCoverage(ctx, scope.OwnerID, WeaveRuleVersion)
		out.CoverageWoven, out.CoverageTotal = woven, total
		return out, nil
	}
	if s.Gateway == nil {
		return out, ErrGraphAIUnavailable
	}

	payloadBytes, err := json.Marshal(cluster.Payload)
	if err != nil {
		return out, err
	}
	execID := memory.NewID()
	token := memory.NewID()
	req := modelcall.Request{
		OwnerID:               scope.OwnerID,
		ExecutionID:           execID,
		RootExecutionID:       execID,
		Function:              "graph_weave",
		Stage:                 "answer",
		ProviderID:            "auto",
		Instructions:          prompts.Must("graph-weave"),
		Schema:                prompts.MustSchema("graph-weave"),
		ModeFallback:          true,
		ContextBuilderVersion: "graph-weave-v2",
		Prompt:                payloadBytes,
		ModelInput:            string(payloadBytes),
		Refs:                  cluster.Refs,
		Policy: modelcall.InteractivePolicy{
			Kind:    "owner_action",
			Token:   string(token),
			Origin:  time.Now().UTC().Format(time.RFC3339Nano),
			AgentID: "archivist",
			Usage: modelcall.Usage{
				Purpose:    "graph_weave",
				Tier:       "light",
				MemoryRefs: cluster.Refs,
			},
		},
	}

	started := time.Now()
	paid, err := s.Gateway.Call(modelcall.Timed(ctx, "graph_weave"), req)
	durMS := time.Since(started).Milliseconds()
	if err != nil {
		if errors.Is(err, modelcall.ErrNotConfigured) || errors.Is(err, modelcall.ErrNotAvailable) {
			return out, fmt.Errorf("%w: %v", ErrGraphAIUnavailable, err)
		}
		return out, err
	}

	rels, curations, ok := ParseWeaveOutput(paid.Output, cluster.Payload)
	if !ok {
		return out, memory.ErrInvalid
	}
	applied, err := s.Store.ApplyWeaveResult(ctx, scope.OwnerID, cluster, rels, curations, WeaveRuleVersion)
	if err != nil {
		return out, err
	}
	applied.SelectorsSynced = selCount
	applied.Provider = paid.Provider
	applied.Model = paid.Model
	applied.InputTokens = paid.InputTokens
	applied.OutputTokens = paid.OutputTokens
	applied.Cost = paid.Cost
	applied.DurationMS = durMS
	return applied, nil
}
