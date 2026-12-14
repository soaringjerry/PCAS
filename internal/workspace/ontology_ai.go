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
	N             int      `json:"n"`
	EntityID      string   `json:"-"`
	Kind          string   `json:"kind"`
	Name          string   `json:"name"`
	Count         int      `json:"count"`
	CurrentParent string   `json:"currentParent,omitempty"`
	Samples       []string `json:"samples,omitempty"`
	Titles        []string `json:"titles,omitempty"`
}

type OntologyDigest struct {
	Entities []OntologyDigestEntity `json:"entities"`
}

type OntologyLLMProposalInput struct {
	Action         string
	SourceEntityID string
	TargetEntityID string
	RelationType   string
	NewType        string
	Confidence     float64
	Reason         string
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
		if p.Embedding || p.Transcription {
			continue
		}
		if r.reg.Available(p.ID) {
			return p, true
		}
	}
	return ai.Provider{}, false
}

func (r gatewayOntologyModels) CallOntologyModel(ctx context.Context, scope memory.Scope, p ai.Provider, instructions prompts.Definition, digestJSON json.RawMessage) (*modelcall.PaidResult, error) {
	execID := memory.NewID()
	token := memory.NewID()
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
		Policy: modelcall.InteractivePolicy{
			Kind:    "ontology",
			Token:   string(token),
			Origin:  time.Now().UTC().Format(time.RFC3339Nano),
			AgentID: p.ID,
			Usage: modelcall.Usage{
				Purpose: "organize",
				Tier:    "light",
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
	paid, err := models.CallOntologyModel(ctx, scope, provider, prompts.Must("ontology-audit"), digestBytes)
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
		if item.Confidence < 0.80 {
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
