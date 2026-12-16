package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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
	var sysMsg any = system
	var userMsg any = prompt
	cacheable := isOR && isOpenRouterCacheableModel(p.Model)
	var breakpoint toolCacheBreakpoint
	if cacheable {
		sysMsg = cacheableSystemContent(system, rt.defs)
		userMsg = openRouterUserContent(prompt, cache.CachePrefixBytes, nil)
	}
	messages := []any{
		map[string]any{"role": "system", "content": sysMsg},
		map[string]any{"role": "user", "content": userMsg},
	}
	var total Result
	var openRouterCostUSD float64
	defer func() {
		if openRouterCostUSD > 0 {
			outcome.Cost = openRouterCostUSD
			outcome.CostEstimated = false
		}
	}()
	tools := openAIChatToolDefs(rt.defs)

	synthesisRetry := false
	lastRound := rt.maxRounds
	for round := 0; round <= lastRound; round++ {
		offerTools := !synthesisRetry && !rt.shouldStopOfferingTools(ctx, round)
		body := map[string]any{
			"model":                 p.Model,
			"messages":              messages,
			"max_completion_tokens": p.MaxOutput,
			"stream":                false,
		}
		p.setPromptCacheKey(body, cache.CacheKey)
		if offerTools {
			body["tools"] = tools
			body["tool_choice"] = "auto"
		}
		var resp struct {
			Choices []struct {
				FinishReason string          `json:"finish_reason"`
				Message      json.RawMessage `json:"message"`
			} `json:"choices"`
			Usage struct {
				Prompt              int     `json:"prompt_tokens"`
				Completion          int     `json:"completion_tokens"`
				Input               int     `json:"input_tokens"`
				Output              int     `json:"output_tokens"`
				Cost                float64 `json:"cost"`
				PromptTokensDetails struct {
					CachedTokens     int `json:"cached_tokens"`
					CacheWriteTokens int `json:"cache_write_tokens"`
				} `json:"prompt_tokens_details"`
				InputTokensDetails struct {
					CachedTokens     int `json:"cached_tokens"`
					CacheWriteTokens int `json:"cache_write_tokens"`
				} `json:"input_tokens_details"`
			} `json:"usage"`
		}
		if err := r.call(ctx, p, "/chat/completions", body, &resp); err != nil {
			if round == 0 && isToolUnsupportedHTTPStatus(err) {
				return r.generateProviderWithCache(ctx, p, system, prompt, nil, cache)
			}
			total.Searches = rt.searches
			total.ToolTraces = rt.traces
			return p.accountWithError(total, system+prompt, nil, err), err
		}
		total.InputTokens += max(resp.Usage.Input, resp.Usage.Prompt)
		total.OutputTokens += max(resp.Usage.Output, resp.Usage.Completion)
		total.CachedInputTokens += max(resp.Usage.PromptTokensDetails.CachedTokens, resp.Usage.InputTokensDetails.CachedTokens)
		total.CacheWriteTokens += max(resp.Usage.PromptTokensDetails.CacheWriteTokens, resp.Usage.InputTokensDetails.CacheWriteTokens)
		if isOR && resp.Usage.Cost > 0 {
			openRouterCostUSD += resp.Usage.Cost
		}

		if len(resp.Choices) == 0 {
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

			outputs := rt.executeBatch(ctx, round, msg.Content, batch)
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
