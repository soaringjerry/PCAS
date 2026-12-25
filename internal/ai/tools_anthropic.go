package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

func anthropicToolDefs(defs []ToolDef) []any {
	out := make([]any, 0, len(defs))
	for _, d := range defs {
		params := d.Parameters
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, map[string]any{
			"name":         d.Name,
			"description":  d.Description,
			"input_schema": params,
		})
	}
	return out
}

func (r *Registry) generateAnthropicWithTools(ctx context.Context, p Provider, system, prompt string, cache GenerationMode, rt *toolLoopRuntime) (outcome Result, callErr error) {
	defer measureInvocation(ctx, &outcome)()
	isOR := isOpenRouterURL(p.BaseURL)
	if isOR && cache.CacheKey != "" {
		ctx = withOpenRouterSessionID(ctx, cache.CacheKey)
	}
	sysField, userField, _ := p.cacheContents(system, prompt, rt.defs, cache, nil)
	var breakpoint toolCacheBreakpoint
	messages := []any{
		map[string]any{"role": "user", "content": userField},
	}
	var total Result
	orCostRounds := 0
	defer func() {
		outcome.applyOpenRouterRoundCost(isOR, orCostRounds)
	}()
	tools := anthropicToolDefs(rt.defs)

	synthesisRetry := false
	lastRound := rt.maxRounds
	for round := 0; round <= lastRound; round++ {
		roundStart := time.Now()
		offerTools := !synthesisRetry && !rt.shouldStopOfferingTools(ctx, round)
		body := map[string]any{
			"model":      p.Model,
			"system":     sysField,
			"messages":   messages,
			"max_tokens": p.MaxOutput,
		}
		if len(tools) > 0 {
			// Keep the tool catalog attached on non-tool finalization turns to
			// preserve the token-0 prompt-cache prefix; forbid tool use explicitly.
			body["tools"] = tools
			if !offerTools {
				body["tool_choice"] = map[string]string{"type": "none"}
			}
		}
		var resp anthropicStreamResp
		if err := r.callAnthropic(ctx, p, body, round, rt.onTextDelta, &resp); err != nil {
			if round == 0 && isToolUnsupportedHTTPStatus(err) {
				return r.generateProviderWithCache(ctx, p, system, prompt, nil, cache)
			}
			total.Searches = rt.searches
			total.ToolTraces = rt.traces
			return p.accountWithError(total, system+prompt, nil, err), err
		}
		cached := max(0, resp.Usage.CacheReadInput)
		cacheWrite := max(0, resp.Usage.CacheCreationInput)
		usage := Result{InputTokens: max(0, resp.Usage.Input) + cached + cacheWrite, CachedInputTokens: cached, CacheWriteTokens: cacheWrite, OutputTokens: max(0, resp.Usage.Output)}
		if isOR && resp.Usage.Cost > 0 && !math.IsNaN(resp.Usage.Cost) && !math.IsInf(resp.Usage.Cost, 0) {
			usage.Cost = resp.Usage.Cost
			orCostRounds++
		}
		total.recordRound(p, round, usage, body, breakpoint.previous != nil)

		var textParts []string
		var assistantBlocks []any
		var batch []ToolCall
		var callIDs []string
		maxBatch := rt.maxBatchSize()
		for idx, rawBlock := range resp.Content {
			var c struct {
				Type  string          `json:"type"`
				Text  string          `json:"text"`
				ID    string          `json:"id"`
				Name  string          `json:"name"`
				Input json.RawMessage `json:"input"`
			}
			_ = json.Unmarshal(rawBlock, &c)
			var blockObj any
			_ = json.Unmarshal(rawBlock, &blockObj)
			switch c.Type {
			case "text":
				textParts = append(textParts, c.Text)
				if blockObj != nil {
					assistantBlocks = append(assistantBlocks, blockObj)
				}
			case "tool_use":
				if offerTools && len(batch) < maxBatch {
					callID := strings.TrimSpace(c.ID)
					if callID == "" {
						callID = fmt.Sprintf("toolu_%d_%d", round, idx)
						if m, ok := blockObj.(map[string]any); ok {
							m["id"] = callID
						}
					}
					callIDs = append(callIDs, callID)
					batch = append(batch, ToolCall{
						ID:        callID,
						Name:      c.Name,
						Arguments: c.Input,
					})
					if blockObj != nil {
						assistantBlocks = append(assistantBlocks, blockObj)
					}
				}
			default:
				// Preserve thinking / redacted_thinking blocks verbatim.
				if blockObj != nil {
					assistantBlocks = append(assistantBlocks, blockObj)
				}
			}
		}
		finishReason := strings.TrimSpace(resp.StopReason)
		assistantText := strings.Join(textParts, "")
		entry := rt.captureRound(&total, roundStart, synthesisRetry, finishReason, assistantText)
		if strings.TrimSpace(assistantText) == "" && IsOutputLimit(finishReason) && !synthesisRetry && ctx.Err() == nil {
			synthesisRetry = true
			lastRound = round + 1
			p.MaxOutput = synthesisLimit(p.MaxOutput)
			continue
		}
		if len(batch) > 0 && offerTools {
			outputs, traces := rt.executeBatch(ctx, round, assistantText, batch)
			rt.captureBatch(entry, batch, outputs, traces)
			toolResults := make([]map[string]any, 0, len(batch))
			for idx := range batch {
				toolResults = append(toolResults, map[string]any{
					"type":        "tool_result",
					"tool_use_id": callIDs[idx],
					"content":     outputs[idx],
				})
			}
			messages = append(messages, map[string]any{"role": "assistant", "content": assistantBlocks})
			messages = append(messages, map[string]any{"role": "user", "content": toolResults})
			if len(system)+len(prompt)+rt.cumulativeBytes >= minCachePrefixBytes {
				breakpoint.markAnthropic(toolResults[len(toolResults)-1])
			}
			continue
		}
		total.Text = assistantText
		total.Searches = rt.searches
		total.ToolTraces = rt.traces
		if strings.TrimSpace(total.Text) == "" {
			return p.account(total, system+prompt, nil), noTextError{finishReason}
		}
		return p.account(total, system+prompt, nil), nil
	}
	total.Searches = rt.searches
	total.ToolTraces = rt.traces
	return p.account(total, system+prompt, nil), fmt.Errorf("provider returned no text")
}
