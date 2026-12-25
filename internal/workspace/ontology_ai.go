package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

// OntologyAIAuditor exposes the production-AI-assisted deep ontology audit
// (1 compact call using the user's configured model pool / router).
type OntologyAIAuditor interface {
	AuditOntologyWithAI(ctx context.Context, scope memory.Scope) (OntologyAIAuditResult, error)
}

type OntologyDigestEntity struct {
	N                         int      `json:"n"`
	EntityID                  string   `json:"-"`
	Aliases, Selectors, Roles []string `json:"-"`
	Kind                      string   `json:"kind"`
	Name                      string   `json:"name"`
	Count                     int      `json:"count"`
	CurrentParent             string   `json:"currentParent,omitempty"`
	Samples                   []string `json:"samples,omitempty"`
	Titles                    []string `json:"titles,omitempty"`
}

type OntologyDigest struct {
	ClosedProposalKeys []string               `json:"-"`
	Entities           []OntologyDigestEntity `json:"entities"`
}

type OntologyLLMProposalInput struct {
	ExpectedSourceKind string
	ExpectedTargetKind string
	Origin             string
	Action             string
	SourceEntityID     string
	TargetEntityID     string
	RelationType       string
	NewType            string
	Confidence         float64
	Reason             string
}

type OntologyAIAuditResult struct {
	Report       OntologyAuditReport `json:"report"`
	Added        int                 `json:"added"`
	Provider     string              `json:"provider"`
	Model        string              `json:"model"`
	InputTokens  int                 `json:"inputTokens"`
	OutputTokens int                 `json:"outputTokens"`
	Cost         float64             `json:"cost"`
	DurationMS   int64               `json:"durationMs"`
}

// OntologyDigestStore is the pure storage contract consumed by RunOntologyAIAudit.
type OntologyDigestStore interface {
	AuditOntology(ctx context.Context, scope memory.Scope, refresh bool) (OntologyAuditReport, error)
	ReadOntologyDigest(ctx context.Context, scope memory.Scope, maxEntities int) (OntologyDigest, error)
	SaveLLMOntologyProposals(ctx context.Context, scope memory.Scope, items []OntologyLLMProposalInput) (int, error)
}

// OntologyModelSelector abstracts provider selection & gateway invocation for domain testability.
type OntologyModelSelector interface {
	SelectOntologyProvider() (ai.Provider, bool)
	CallOntologyModel(ctx context.Context, scope memory.Scope, p ai.Provider, instructions prompts.Definition, digestJSON json.RawMessage) (*modelcall.PaidResult, error)
}

type gatewayOntologyModels struct {
	reg     *ai.Registry
	gateway *modelcall.Gateway
}

// NewGatewayOntologyModels adapts *ai.Registry + *modelcall.Gateway so every
// ontology AI call goes through the canonical gateway with full call & usage journaling.
func NewGatewayOntologyModels(reg *ai.Registry, gateway *modelcall.Gateway) OntologyModelSelector {
	return gatewayOntologyModels{reg: reg, gateway: gateway}
}

func (r gatewayOntologyModels) SelectOntologyProvider() (ai.Provider, bool) {
	if r.reg == nil || r.gateway == nil {
		return ai.Provider{}, false
	}
	decision := r.reg.SelectProvider(ai.SelectionRequest{Role: "background"})
	if decision.ProviderID != "" {
		if p, ok := r.reg.Get(decision.ProviderID); ok && r.reg.Available(p.ID) {
			return p, true
		}
	}
	if extID := r.reg.ExtractionID(); extID != "" {
		if p, ok := r.reg.Get(extID); ok && r.reg.Available(p.ID) {
			return p, true
		}
	}
	for _, p := range r.reg.Providers() {
		if p.Embedding || p.Transcription || p.Protocol == "openrouter_decisions" {
			continue
		}
		if r.reg.Available(p.ID) {
			return p, true
		}
	}
	return ai.Provider{}, false
}

type ontologyRefsKey struct{}

func withOntologyRefs(ctx context.Context, entities []OntologyDigestEntity) context.Context {
	refs := make([]memory.Ref, 0, len(entities))
	seen := make(map[memory.ID]bool, len(entities))
	for _, e := range entities {
		id := memory.ID(e.EntityID)
		if id.Valid() && !seen[id] {
			seen[id] = true
			refs = append(refs, memory.Ref{ID: id, Version: 1, Kind: memory.EntityKind})
		}
	}
	if len(refs) == 0 {
		return ctx
	}
	return context.WithValue(ctx, ontologyRefsKey{}, refs)
}

func ontologyRefsFromContext(ctx context.Context) []memory.Ref {
	refs, _ := ctx.Value(ontologyRefsKey{}).([]memory.Ref)
	return refs
}

func (r gatewayOntologyModels) CallOntologyModel(ctx context.Context, scope memory.Scope, p ai.Provider, instructions prompts.Definition, digestJSON json.RawMessage) (*modelcall.PaidResult, error) {
	execID := memory.NewID()
	token := memory.NewID()
	refs := ontologyRefsFromContext(ctx)
	req := modelcall.Request{
		OwnerID:               scope.OwnerID,
		ExecutionID:           execID,
		RootExecutionID:       execID,
		Function:              "organize",
		Stage:                 "answer",
		ProviderID:            p.ID,
		Instructions:          instructions,
		ModeFallback:          true,
		ContextBuilderVersion: "ontology-audit-v1",
		Prompt:                digestJSON,
		ModelInput:            string(digestJSON),
		Refs:                  refs,
		Policy: modelcall.InteractivePolicy{
			Kind:    "ontology",
			Token:   string(token),
			Origin:  time.Now().UTC().Format(time.RFC3339Nano),
			AgentID: p.ID,
			Usage: modelcall.Usage{
				Purpose:    "organize",
				Tier:       "light",
				MemoryRefs: refs,
			},
		},
	}
	return r.gateway.Call(modelcall.Timed(ctx, "organize"), req)
}

var ErrOntologyAIUnavailable = errors.New("ontology_ai_provider_unavailable")

// RunOntologyAIAudit runs the 0-token structural audit first, builds a compact
// token-budgeted digest of top entities + sample memories, submits ONE production
// AI call through the configured model pool, validates & persists new proposals
// (origin='llm_curator'), and records exact token usage for /observe.
func RunOntologyAIAudit(
	ctx context.Context,
	scope memory.Scope,
	store OntologyDigestStore,
	models OntologyModelSelector,
) (OntologyAIAuditResult, error) {
	var out OntologyAIAuditResult
	if !scope.IsOwner || !scope.OwnerID.Valid() {
		return out, memory.ErrForbidden
	}
	// 1. Run fast 0-token structural scan first so obvious wins are already covered.
	baseReport, err := store.AuditOntology(ctx, scope, true)
	if err != nil {
		return out, err
	}
	out.Report = baseReport

	if models == nil {
		return out, ErrOntologyAIUnavailable
	}
	provider, ok := models.SelectOntologyProvider()
	if !ok {
		return out, ErrOntologyAIUnavailable
	}

	// 2. Build compact digest of up to 85 top entities (~3.5K-5.5K tokens).
	digest, err := store.ReadOntologyDigest(ctx, scope, 85)
	if err != nil {
		return out, err
	}
	if len(digest.Entities) < 2 {
		out.Provider = provider.ID
		out.Model = provider.Model
		return out, nil
	}
	digestBytes, err := json.Marshal(digest)
	if err != nil {
		return out, err
	}

	// 3. Single production AI call through modelcall.Gateway with registered prompt & full /observe journaling.
	started := time.Now()
	paid, err := models.CallOntologyModel(withOntologyRefs(ctx, digest.Entities), scope, provider, prompts.Must("ontology-audit"), digestBytes)
	durMS := time.Since(started).Milliseconds()
	if err != nil {
		return out, err
	}

	// 4. Strictly parse & validate AI proposals against digest indices.
	parsed := ParseOntologyAIOutput(paid.Output, digest.Entities)
	parsed = complementaryIdentityProposals(parsed, baseReport.Pending)
	added := 0
	if len(parsed) > 0 {
		added, err = store.SaveLLMOntologyProposals(ctx, scope, parsed)
		if err != nil {
			return out, err
		}
	}

	// 5. Return refreshed report including newly saved AI proposals.
	refreshed, err := store.AuditOntology(ctx, scope, false)
	if err != nil {
		return out, err
	}
	out.Report = refreshed
	out.Added = added
	out.Provider = provider.ID
	out.Model = paid.Model
	if out.Model == "" {
		out.Model = provider.Model
	}
	out.InputTokens = paid.InputTokens
	out.OutputTokens = paid.OutputTokens
	out.Cost = paid.Cost
	out.DurationMS = durMS
	return out, nil
}

// A semantic pass must not redirect a pending twin merge, retype its
// source, or absorb the chosen keeper into a different node.
func complementaryIdentityProposals(items []OntologyLLMProposalInput, pending []OntologyProposal) []OntologyLLMProposalInput {
	assigned, merged, kept := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, p := range pending {
		if p.Action == "merge" {
			merged[p.SourceEntityID] = true
			kept[p.TargetEntityID] = true
		}
		if p.Action == "retype" || p.Action == "merge" {
			assigned[p.SourceEntityID] = true
		}
	}
	out := items[:0]
	for _, p := range items {
		if merged[p.SourceEntityID] || merged[p.TargetEntityID] {
			continue
		}
		switch p.Action {
		case "merge":
			if assigned[p.SourceEntityID] || kept[p.SourceEntityID] {
				continue
			}
			merged[p.SourceEntityID] = true
			kept[p.TargetEntityID] = true
		case "retype":
			if assigned[p.SourceEntityID] {
				continue
			}
			assigned[p.SourceEntityID] = true
		}
		out = append(out, p)
	}
	return out
}

// ParseOntologyAIOutput extracts and strictly validates JSON proposals returned by the LLM.
func ParseOntologyAIOutput(raw string, entities []OntologyDigestEntity) []OntologyLLMProposalInput {
	text := strings.TrimSpace(raw)
	if idx := strings.Index(text, "{"); idx >= 0 {
		if end := strings.LastIndex(text, "}"); end > idx {
			text = text[idx : end+1]
		}
	}
	var envelope struct {
		Proposals []struct {
			Action       string  `json:"action"`
			Source       int     `json:"source"`
			Target       int     `json:"target"`
			RelationType string  `json:"relationType"`
			NewType      string  `json:"newType"`
			Confidence   float64 `json:"confidence"`
			Reason       string  `json:"reason"`
		} `json:"proposals"`
	}
	if err := json.Unmarshal([]byte(text), &envelope); err != nil {
		return nil
	}

	byN := make(map[int]OntologyDigestEntity, len(entities))
	for _, e := range entities {
		byN[e.N] = e
	}

	out := make([]OntologyLLMProposalInput, 0, len(envelope.Proposals))
	seen := map[string]bool{}
	for _, item := range envelope.Proposals {
		if len(out) >= 25 {
			break
		}
		if item.Confidence < 0.80 || item.Confidence > 1 {
			continue
		}
		if item.Confidence > 0.99 {
			item.Confidence = 0.99
		}
		src, ok := byN[item.Source]
		if !ok || src.EntityID == "" {
			continue
		}
		reason := strings.TrimSpace(item.Reason)
		if reason == "" {
			continue
		}

		switch item.Action {
		case "reparent":
			tgt, ok := byN[item.Target]
			if !ok || tgt.EntityID == "" || tgt.EntityID == src.EntityID {
				continue
			}
			// Skip if already directly under this exact parent.
			if strings.EqualFold(strings.TrimSpace(src.CurrentParent), strings.TrimSpace(tgt.Name)) {
				continue
			}
			rel := strings.TrimSpace(item.RelationType)
			switch rel {
			case "belongs_to", "part_of", "related_to", "works_on", "located_in", "teaches":
			default:
				rel = "belongs_to"
			}
			dk := "reparent:" + src.EntityID + "->" + tgt.EntityID
			if seen[dk] {
				continue
			}
			seen[dk] = true
			out = append(out, OntologyLLMProposalInput{
				Action:         "reparent",
				SourceEntityID: src.EntityID,
				TargetEntityID: tgt.EntityID,
				RelationType:   rel,
				Confidence:     item.Confidence,
				Reason:         reason,
			})

		case "merge":
			tgt, ok := byN[item.Target]
			if !ok || tgt.EntityID == "" || tgt.EntityID == src.EntityID {
				continue
			}
			if src.Kind == "area" || tgt.Kind == "area" || tgt.Kind == "unknown" && src.Kind != "unknown" {
				continue
			}
			dk := "merge:" + src.EntityID + "->" + tgt.EntityID
			if seen[dk] {
				continue
			}
			seen[dk] = true
			out = append(out, OntologyLLMProposalInput{
				Action:         "merge",
				SourceEntityID: src.EntityID,
				TargetEntityID: tgt.EntityID,
				Confidence:     item.Confidence,
				Reason:         reason,
			})

		case "retype":
			nt := strings.TrimSpace(item.NewType)
			if !ValidEntityKind(nt) {
				continue
			}
			if nt == src.Kind {
				continue
			}
			dk := "retype:" + src.EntityID + "->" + nt
			if seen[dk] {
				continue
			}
			seen[dk] = true
			out = append(out, OntologyLLMProposalInput{
				Action:         "retype",
				SourceEntityID: src.EntityID,
				NewType:        nt,
				Confidence:     item.Confidence,
				Reason:         reason,
			})
		}
	}
	return out
}

// Each call has its own 1-based indices. Only matching typed identities share
// the bounded context with unresolved sources. Identity evidence stays local.
func (out *OntologyUnknownSweepResult) scanUnknownsWithAI(ctx context.Context, scope memory.Scope, models OntologyModelSelector, batches int, remaining, all []OntologyDigestEntity, accept func([]OntologyLLMProposalInput) error) error {
	if models == nil {
		out.AIIncomplete = true
		return nil
	}
	provider, ok := models.SelectOntologyProvider()
	if !ok {
		out.AIIncomplete = true
		return nil
	}
	targets := map[string][]OntologyDigestEntity{}
	for _, e := range all {
		if ValidEntityKind(e.Kind) && e.Kind != "area" {
			for _, k := range identityKeys(e.identity()) {
				targets[k] = append(targets[k], e)
			}
		}
	}
	for len(remaining) > 0 && batches > 0 {
		batches--
		var sources, twins []OntologyDigestEntity
		included := map[string]bool{}
		candidates := map[string]map[string]bool{}
		for len(remaining) > 0 && len(sources) < maxUnknownSourcesPerAIBatch && len(sources)+len(twins) < ontologySweepBatchSize {
			e := remaining[0]
			var extra []OntologyDigestEntity
			candidates[e.EntityID] = map[string]bool{}
			for _, k := range identityKeys(e.identity()) {
				for _, t := range targets[k] {
					candidates[e.EntityID][t.EntityID] = true
					if !included[t.EntityID] {
						included[t.EntityID] = true
						extra = append(extra, t)
					}
				}
			}
			if len(sources)+len(twins)+len(extra) >= ontologySweepBatchSize {
				if len(sources) > 0 {
					break
				}
				// Never show only part of an ambiguous candidate set.
				out.AIIncomplete = true
				clear(included)
				remaining = remaining[1:]
				continue
			}
			sources = append(sources, e)
			twins = append(twins, extra...)
			remaining = remaining[1:]
		}
		if len(sources) == 0 {
			continue
		}
		entities := append(sources, twins...)
		byID := map[string]OntologyDigestEntity{}
		for i, e := range entities {
			entities[i].N = i + 1
			byID[e.EntityID] = e
		}
		raw, err := json.Marshal(OntologyDigest{Entities: entities})
		if err != nil {
			return err
		}
		paid, err := models.CallOntologyModel(withOntologyRefs(ctx, entities), scope, provider, prompts.Must("ontology-audit"), raw)
		if paid != nil {
			out.InputTokens += paid.InputTokens
			out.OutputTokens += paid.OutputTokens
			out.Cost += paid.Cost
		}
		if err != nil || paid == nil {
			out.AIIncomplete = true
			return ctx.Err()
		}
		var items []OntologyLLMProposalInput
		parsed := ParseOntologyAIOutput(paid.Output, entities)
		if parsed == nil {
			out.AIIncomplete = true
			continue
		}
		for _, p := range parsed {
			src := byID[p.SourceEntityID]
			if src.Kind != "unknown" {
				continue
			}
			if p.Action == "merge" {
				// An unrelated candidate for another source in this batch is not a twin.
				if !candidates[p.SourceEntityID][p.TargetEntityID] {
					continue
				}
				p.ExpectedTargetKind = byID[p.TargetEntityID].Kind
			} else if p.Action != "retype" {
				continue
			}
			p.ExpectedSourceKind = src.Kind
			p.Origin = "llm_curator"
			items = append(items, p)
		}
		if err := accept(complementaryIdentityProposals(items, nil)); err != nil {
			return err
		}
	}
	out.AIIncomplete = out.AIIncomplete || len(remaining) > 0
	return nil
}
