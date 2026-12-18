package ai

import (
	"strings"
	"unicode/utf8"
)

type cachePlan struct {
	system, moving  bool
	static, history int
	strategy        string
}

func (p Provider) cachePlan(system, prompt string, defs []ToolDef, m GenerationMode) cachePlan {
	if p.Protocol == "openai" && isGoogleGeminiOpenAIURL(p.BaseURL) {
		plan := cachePlan{strategy: "implicit"}
		split := m.StaticPrefixBytes
		if split == 0 {
			split = m.CachePrefixBytes
		}
		if split >= minCachePrefixBytes && split < len(prompt) && utf8.ValidString(prompt[:split]) {
			plan.strategy = "gemini_implicit_parts"
			plan.static = split
			if end := m.HistoryPrefixBytes; end > split && end <= len(prompt) && utf8.ValidString(prompt[split:end]) {
				plan.history = end
			}
		}
		return plan
	}
	or := p.Protocol == "openai" && isOpenRouterURL(p.BaseURL) && isOpenRouterCacheableModel(p.Model)
	if p.Protocol != "anthropic" && !or {
		return cachePlan{strategy: "implicit"}
	}
	plan := cachePlan{system: shouldCacheSystemBlock(system, defs), moving: true, strategy: "anthropic"}
	split := m.StaticPrefixBytes
	if split == 0 {
		split = m.CachePrefixBytes
	}
	gemini := or && strings.HasPrefix(strings.ToLower(strings.TrimSpace(p.Model)), "google/gemini")
	if (split >= minCachePrefixBytes || !gemini && m.StaticPrefixBytes > 0) && split < len(prompt) && utf8.ValidString(prompt[:split]) {
		plan.static = split
	}
	if gemini {
		plan.strategy = "gemini_static"
		plan.moving = false
		plan.system = plan.static == 0 && len(system) > 0
		return plan
	}
	if m.StaticPrefixBytes > 0 && plan.static > 0 {
		plan.system = len(system) > 0
		if end := m.HistoryPrefixBytes; end > split && end <= len(prompt) && utf8.ValidString(prompt[split:end]) {
			plan.history = end
		}
	}
	return plan
}

// geminiImplicitUserContent splits direct Google Gemini OpenAI-compat prompts
// into plain text parts (no cache_control markers) along static and history
// turn boundaries so Gemini's implicit prefix cache can match across turns.
func (p Provider) geminiImplicitUserContent(prompt string, m GenerationMode, image *Image) (any, bool) {
	plan := p.cachePlan("", prompt, nil, m)
	if plan.strategy != "gemini_implicit_parts" || plan.static <= 0 {
		return prompt, false
	}
	parts := []any{map[string]any{"type": "text", "text": prompt[:plan.static]}}
	tailStart := plan.static
	if plan.history > plan.static {
		start := plan.static
		for _, offset := range m.HistoryTurnOffsets {
			if offset <= start-plan.static || offset >= plan.history-plan.static {
				continue
			}
			end := plan.static + offset
			if !utf8.RuneStart(prompt[end]) {
				continue
			}
			parts = append(parts, map[string]any{"type": "text", "text": prompt[start:end]})
			start = end
		}
		if start < plan.history {
			parts = append(parts, map[string]any{"type": "text", "text": prompt[start:plan.history]})
		}
		tailStart = plan.history
	}
	if tailStart < len(prompt) {
		parts = append(parts, map[string]any{"type": "text", "text": prompt[tailStart:]})
	}
	if image != nil {
		parts = append(parts, map[string]any{
			"type":      "image_url",
			"image_url": map[string]string{"url": image.DataURL()},
		})
	}
	return parts, true
}

func (p Provider) cacheContents(system, prompt string, defs []ToolDef, m GenerationMode, image *Image) (any, any, bool) {
	plan := p.cachePlan(system, prompt, defs, m)
	var sys any = system
	if plan.system {
		sys = []any{cachedTextBlock(system)}
	}
	user := openRouterUserContent
	if p.Protocol == "anthropic" {
		user = anthropicUserContent
	}
	content := user(prompt, plan.static, image)
	if plan.history == 0 {
		return sys, content, plan.moving
	}
	blocks := content.([]any)
	out := []any{blocks[0]}
	start := plan.static
	for _, offset := range m.HistoryTurnOffsets {
		if offset <= start-plan.static || offset >= plan.history-plan.static {
			continue
		}
		end := plan.static + offset
		if !utf8.RuneStart(prompt[end]) {
			continue
		}
		out = append(out, map[string]any{"type": "text", "text": prompt[start:end]})
		start = end
	}
	out = append(out, cachedTextBlock(prompt[start:plan.history]))
	if plan.history < len(prompt) {
		out = append(out, map[string]any{"type": "text", "text": prompt[plan.history:]})
	}
	return sys, append(out, blocks[2:]...), plan.moving
}
