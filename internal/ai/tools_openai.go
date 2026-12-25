package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

func openAIChatToolDefs(defs []ToolDef) []any {
	out := make([]any, 0, len(defs))
	for _, d := range defs {
		params := d.Parameters
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        d.Name,
				"description": d.Description,
				"parameters":  params,
			},
		})
	}
	return out
}

func (r *Registry) generateOpenAIChatWithTools(ctx context.Context, p Provider, system, prompt string, cache GenerationMode, rt *toolLoopRuntime) (outcome Result, callErr error) {
	defer measureInvocation(ctx, &outcome)()
	isOR := isOpenRouterURL(p.BaseURL)
	if isOR && cache.CacheKey != "" {
		ctx = withOpenRouterSessionID(ctx, cache.CacheKey)
	}
	var sysMsg any = system
	var userMsg any = prompt
	cacheable := isOR && isOpenRouterCacheableModel(p.Model)
	var breakpoint toolCacheBreakpoint
	if cacheable {
		sysMsg, userMsg, cacheable = p.cacheContents(system, prompt, rt.defs, cache, nil)
	} else if p.Protocol == "openai" && isGoogleGeminiOpenAIURL(p.BaseURL) {
		userMsg, _ = p.geminiImplicitUserContent(prompt, cache, nil)
	}
	messages := []any{
		map[string]any{"role": "system", "content": sysMsg},
		map[string]any{"role": "user", "content": userMsg},
	}
	var total Result
	orCostRounds := 0
	defer func() {
		outcome.applyOpenRouterRoundCost(isOR, orCostRounds)
	}()
	tools := openAIChatToolDefs(rt.defs)

	synthesisRetry := false
	retentionAllowed := true
	lastRound := rt.maxRounds
	for round := 0; round <= lastRound; round++ {
		roundStart := time.Now()
		offerTools := !synthesisRetry && !rt.shouldStopOfferingTools(ctx, round)
		body := map[string]any{
			"model":                 p.Model,
			"messages":              messages,
			"max_completion_tokens": p.MaxOutput,
			"stream":                false,
		}
		p.setPromptCacheKey(body, cache.CacheKey)
		if !retentionAllowed {
			delete(body, "prompt_cache_retention")
		}
		hadRetention := body["prompt_cache_retention"] != nil
		if len(tools) > 0 {
			// Keep the tool catalog in the request on non-tool finalization turns
			// so token-0 prompt-cache prefixes stay intact; disable calls via tool_choice.
			body["tools"] = tools
			if offerTools {
				body["tool_choice"] = "auto"
			} else {
				body["tool_choice"] = "none"
			}
		}
		var resp openAIChatStreamResp
		if err := r.callOpenAIChat(ctx, p, body, round, rt.onTextDelta, &resp); err != nil {
			if round == 0 && isToolUnsupportedHTTPStatus(err) {
				return r.generateProviderWithCache(ctx, p, system, prompt, nil, cache)
			}
			total.Searches = rt.searches
			total.ToolTraces = rt.traces
			return p.accountWithError(total, system+prompt, nil, err), err
		}
		if hadRetention && body["prompt_cache_retention"] == nil {
			retentionAllowed = false
		}
		usage := Result{InputTokens: max(resp.Usage.Input, resp.Usage.Prompt), OutputTokens: max(resp.Usage.Output, resp.Usage.Completion), CachedInputTokens: max(resp.Usage.PromptTokensDetails.CachedTokens, resp.Usage.InputTokensDetails.CachedTokens, resp.Usage.PromptCacheHit), CacheWriteTokens: max(resp.Usage.PromptTokensDetails.CacheWriteTokens, resp.Usage.InputTokensDetails.CacheWriteTokens)}
		if isOR && resp.Usage.Cost > 0 && !math.IsNaN(resp.Usage.Cost) && !math.IsInf(resp.Usage.Cost, 0) {
			usage.Cost = resp.Usage.Cost
			orCostRounds++
		}
		total.recordRound(p, round, usage, body, breakpoint.previous != nil)

		if len(resp.Choices) == 0 {
			rt.captureRound(&total, roundStart, synthesisRetry, "", "")
			total.Searches = rt.searches
			total.ToolTraces = rt.traces
			return p.account(total, system+prompt, nil), fmt.Errorf("provider returned no text")
		}
		finishReason := strings.TrimSpace(resp.Choices[0].FinishReason)
		var msg struct {
			Content   string `json:"content"`
			ToolCalls []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		}
		_ = json.Unmarshal(resp.Choices[0].Message, &msg)
		entry := rt.captureRound(&total, roundStart, synthesisRetry, finishReason, msg.Content)
		if strings.TrimSpace(msg.Content) == "" && IsOutputLimit(finishReason) && !synthesisRetry && ctx.Err() == nil {
			synthesisRetry = true
			lastRound = round + 1
			p.MaxOutput = synthesisLimit(p.MaxOutput)
			continue
		}
		if len(msg.ToolCalls) > 0 && offerTools {
			var verbatim map[string]any
			_ = json.Unmarshal(resp.Choices[0].Message, &verbatim)
			if verbatim == nil {
				verbatim = map[string]any{}
			}
			verbatim["role"] = "assistant"
			rawToolCalls, _ := verbatim["tool_calls"].([]any)

			limit := min(len(msg.ToolCalls), rt.maxBatchSize())
			batch := make([]ToolCall, 0, limit)
			callIDs := make([]string, 0, limit)
			for idx := 0; idx < limit; idx++ {
				tc := msg.ToolCalls[idx]
				callID := strings.TrimSpace(tc.ID)
				if callID == "" {
					callID = fmt.Sprintf("call_%d_%d", round, idx)
					if idx < len(rawToolCalls) {
						if tcMap, ok := rawToolCalls[idx].(map[string]any); ok {
							tcMap["id"] = callID
						}
					}
				}
				callIDs = append(callIDs, callID)
				batch = append(batch, ToolCall{
					ID:        callID,
					Name:      tc.Function.Name,
					Arguments: json.RawMessage(tc.Function.Arguments),
				})
			}
			// Keep verbatim tool_calls length matching the tool response messages we append.
			if len(rawToolCalls) > limit {
				verbatim["tool_calls"] = rawToolCalls[:limit]
			}

			outputs, traces := rt.executeBatch(ctx, round, msg.Content, batch)
			rt.captureBatch(entry, batch, outputs, traces)
			messages = append(messages, verbatim)
			var toolMessage map[string]any
			for idx, call := range batch {
				toolMessage = map[string]any{
					"role":         "tool",
					"tool_call_id": callIDs[idx],
					"name":         call.Name,
					"content":      outputs[idx],
				}
				messages = append(messages, toolMessage)
			}
			if cacheable && len(system)+len(prompt)+rt.cumulativeBytes >= minCachePrefixBytes {
				breakpoint.markOpenRouter(toolMessage, outputs[len(outputs)-1])
			}
			continue
		}

		total.Text = msg.Content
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
