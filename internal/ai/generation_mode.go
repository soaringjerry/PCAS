package ai

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// PromptSectionSpan uses half-open UTF-8 byte ranges in the masked user input.
type PromptSectionSpan struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Role  string `json:"role"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

// GenerationMode specifies required capabilities and provider cache hints.
// Empty mode preserves the existing ordinary generation request.
type GenerationMode struct {
	Search         bool
	ExternalSearch func(context.Context, string, int) ([]SearchHit, error)
	Schema         json.RawMessage
	// CacheKey is an opaque routing hint for official OpenAI endpoints.
	CacheKey string
	// CachePrefixBytes marks the byte boundary separating the stable prefix
	// from the dynamic tail. Anthropic and eligible OpenRouter models
	// receive an explicit cache breakpoint at this split.
	CachePrefixBytes   int
	StaticPrefixBytes  int
	HistoryPrefixBytes int
	HistoryTurnOffsets []int
	PromptSections     []PromptSectionSpan
	// LongTTL marks interactive foreground turns whose static BP1/BP2 prefixes
	// may use extended TTL when opted in via PCAS_ANTHROPIC_CACHE_TTL=1h.
	LongTTL bool
	// PassiveTools is set internally for one-shot tool_choice="none" calls
	// (such as self-check) that keep the tool catalog at token 0 without
	// invoking tools.
	PassiveTools bool
	// Tools, Execute, OnProgress, and MaxRounds enable a bounded multi-turn
	// function-calling loop on HTTP protocols (openai, responses, anthropic).
	ToolDirectives ToolDirectives
	Tools          []ToolDef
	Execute        ToolExecutor
	OnProgress     ToolProgressFunc
	OnTextDelta    TextDeltaFunc
	MaxRounds      int
}

// TextDelta carries one incremental assistant text chunk from a streaming round.
type TextDelta struct {
	Round int
	Reset bool
	Delta string
}

// TextDeltaFunc receives incremental assistant text chunks during generation.
type TextDeltaFunc func(TextDelta)

var ErrUnsupportedCapability = errors.New("provider_capability_unsupported")

// CapabilityError contains no provider messages or private request contents.
type CapabilityError struct{ Capability string }

func (e *CapabilityError) Error() string { return ErrUnsupportedCapability.Error() }
func (e *CapabilityError) Unwrap() error { return ErrUnsupportedCapability }

// CheckGeneration checks the selected snapshot against implemented adapters.
// Legacy ID-based methods retain their behavior until their callers migrate.
func (r *Registry) CheckGeneration(p Provider, mode GenerationMode) error {
	if len(mode.Schema) > 0 {
		var schema map[string]json.RawMessage
		if json.Unmarshal(mode.Schema, &schema) != nil || schema == nil {
			return memory.ErrInvalid
		}
	}
	if !r.providerAvailable(p) || p.Embedding || p.Transcription {
		return memory.ErrUnavailable
	}
	if p.Protocol == DecisionProtocol {
		switch {
		case len(mode.Tools) > 0:
			return &CapabilityError{Capability: "tools"}
		case mode.Search:
			return &CapabilityError{Capability: "web_search"}
		}
		return nil
	}
	if len(mode.Schema) > 0 && p.Protocol != "codex" {
		return &CapabilityError{Capability: "output_schema"}
	}
	if len(mode.Tools) > 0 && (p.Protocol == "codex" || p.Protocol == "siwc") {
		return &CapabilityError{Capability: "tools"}
	}
	if mode.Search && p.Protocol != "codex" && !p.Search && !(r.HasExternalWebSearch() && p.Protocol != "siwc") {
		return &CapabilityError{Capability: "web_search"}
	}
	return nil
}
