package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

type RoundUsage struct {
	Round             int     `json:"round"`
	InputTokens       int     `json:"inputTokens"`
	CachedInputTokens int     `json:"cachedInputTokens"`
	CacheWriteTokens  int     `json:"cacheWriteTokens"`
	OutputTokens      int     `json:"outputTokens"`
	CostUSD           float64 `json:"costUsd"`
	ToolsHash         string  `json:"toolsHash"`
	ToolsOffered      bool    `json:"toolsOffered"`
	MovingBreakpoint  bool    `json:"movingBreakpoint"`
}

func contentHash(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func toolFingerprint(tools []any) (string, int) {
	if len(tools) == 0 {
		return "", 0
	}
	data, _ := json.Marshal(tools)
	return contentHash(data), len(data)
}

func toolChoiceDisabled(choice any) bool {
	switch v := choice.(type) {
	case string:
		return v == "none"
	case map[string]string:
		return v["type"] == "none"
	case map[string]any:
		t, _ := v["type"].(string)
		return t == "none"
	default:
		return false
	}
}

func (total *Result) recordRound(p Provider, round int, usage Result, body map[string]any, moving bool) {
	tools, _ := body["tools"].([]any)
	hash, _ := toolFingerprint(tools)
	if usage.Cost == 0 {
		usage = p.account(usage, "", nil)
	}
	total.RoundUsages = append(total.RoundUsages, RoundUsage{
		Round:             round + 1,
		InputTokens:       usage.InputTokens,
		CachedInputTokens: usage.CachedInputTokens,
		CacheWriteTokens:  usage.CacheWriteTokens,
		OutputTokens:      usage.OutputTokens,
		CostUSD:           usage.Cost,
		ToolsHash:         hash,
		ToolsOffered:      len(tools) > 0 && !toolChoiceDisabled(body["tool_choice"]),
		MovingBreakpoint:  moving,
	})
	total.InputTokens += usage.InputTokens
	total.OutputTokens += usage.OutputTokens
	total.CachedInputTokens += usage.CachedInputTokens
	total.CacheWriteTokens += usage.CacheWriteTokens
}

// applyOpenRouterRoundCost adopts exact per-round OpenRouter usage.cost values
// while retaining per-round estimated fallbacks for any round that omitted cost.
func (r *Result) applyOpenRouterRoundCost(isOR bool, orCostRounds int) {
	if !isOR || orCostRounds <= 0 || len(r.RoundUsages) == 0 {
		return
	}
	var sum float64
	for _, ru := range r.RoundUsages {
		sum += ru.CostUSD
	}
	if sum > 0 {
		r.Cost = sum
		r.CostEstimated = orCostRounds < len(r.RoundUsages)
	}
}

// CacheMetadata uses the same provider adapters and effective capabilities
// as the first round. Each continuation records its own tool catalog.
func (r *Registry) CacheMetadata(ctx context.Context, p Provider, system, prompt string, m GenerationMode) map[string]any {
	var defs []ToolDef
	if r.shouldUseToolLoop(p, m) {
		rt := r.newToolLoopRuntime(m)
		if !rt.shouldStopOfferingTools(ctx, 0) {
			defs = rt.defs
		}
	} else if m.Execute == nil && len(m.Tools) > 0 {
		defs = m.Tools
		m.PassiveTools = true
	}
	var tools []any
	switch p.Protocol {
	case "anthropic":
		tools = anthropicToolDefs(defs)
	case "responses":
		tools = openAIResponsesToolDefs(defs)
	case "openai":
		tools = openAIChatToolDefs(defs)
	}
	hash, size := toolFingerprint(tools)
	plan := p.cachePlan(system, prompt, defs, m)
	points := []map[string]any{}
	if plan.system {
		points = append(points, map[string]any{"key": "system", "end": len(system)})
	}
	if plan.static > 0 {
		points = append(points, map[string]any{"key": "static", "end": plan.static})
	}
	if plan.history > 0 {
		points = append(points, map[string]any{"key": "history", "end": plan.history})
	}
	route := "direct"
	if isOpenRouterURL(p.BaseURL) {
		route = "openrouter"
	}
	in, _, _ := p.accountingRates()
	read, write := p.cachePricingFactors()
	meta := map[string]any{
		"cacheMetadataVersion":   2,
		"providerProtocol":       p.Protocol,
		"providerRoute":          route,
		"cacheStrategy":          plan.strategy,
		"toolsHash":              hash,
		"toolCount":              len(tools),
		"toolsBytes":             size,
		"systemHash":             contentHash([]byte(system)),
		"schemaHash":             contentHash(m.Schema),
		"staticCachePrefixBytes": m.StaticPrefixBytes,
		"historyPrefixBytes":     m.HistoryPrefixBytes,
		"sections":               m.PromptSections,
		"breakpoints":            points,
		"pricing":                map[string]float64{"inputUsdPerMillion": in, "readFactor": read, "writeFactor": write},
	}
	keyBody := map[string]any{}
	p.setPromptCacheKey(keyBody, m.CacheKey)
	if key, ok := keyBody["prompt_cache_key"]; ok {
		meta["promptCacheKey"] = key
	}
	return meta
}
