package ai

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

// GenerationMode specifies required capabilities, not fallback preferences.
// Empty mode preserves the existing ordinary generation request.
type GenerationMode struct {
	Search bool
	Schema json.RawMessage
	// CachePrefixBytes marks the byte boundary separating the stable prefix
	// from the per-turn dynamic tail of the user prompt. Providers that require
	// explicit cache breakpoints (Anthropic) emit a cache_control block at this
	// split; other providers receive the single prompt string untouched.
	CachePrefixBytes int
	// Tools, Execute, OnProgress, and MaxRounds enable a bounded multi-turn
	// function-calling loop on HTTP protocols (openai, responses, anthropic).
	Tools      []ToolDef
	Execute    ToolExecutor
	OnProgress ToolProgressFunc
	MaxRounds  int
}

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
		case len(mode.Schema) > 0 && !bytes.Equal(mode.Schema, prompts.MustSchema("jev-sieve").Bytes()):
			return &CapabilityError{Capability: "output_schema"}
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
