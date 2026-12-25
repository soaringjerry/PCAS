package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

func openAIResponsesToolDefs(defs []ToolDef) []any {
	out := make([]any, 0, len(defs))
	for _, d := range defs {
		params := d.Parameters
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, map[string]any{
			"type":        "function",
			"name":        d.Name,
			"description": d.Description,
			"parameters":  params,
		})
	}
	return out
}

func (r *Registry) generateResponsesWithTools(ctx context.Context, p Provider, system, prompt string, cache GenerationMode, rt *toolLoopRuntime) (outcome Result, callErr error) {
	defer measureInvocation(ctx, &outcome)()
	isOR := isOpenRouterURL(p.BaseURL)
	if isOR && cache.CacheKey != "" {
		ctx = withOpenRouterSessionID(ctx, cache.CacheKey)
	}
	inputItems := []any{
		map[string]any{"role": "user", "content": prompt},
	}
	var total Result
	orCostRounds := 0
	defer func() {
		outcome.applyOpenRouterRoundCost(isOR, orCostRounds)
	}()
	tools := openAIResponsesToolDefs(rt.defs)

	synthesisRetry := false
	retentionAllowed := true
	lastRound := rt.maxRounds
	for round := 0; round <= lastRound; round++ {
		roundStart := time.Now()
		offerTools := !synthesisRetry && !rt.shouldStopOfferingTools(ctx, round)
		body := map[string]any{
			"model":             p.Model,
			"instructions":      system,
			"input":             inputItems,
			"max_output_tokens": p.MaxOutput,
			"store":             false,
		}
		p.setPromptCacheKey(body, cache.CacheKey)
		if !retentionAllowed {
			delete(body, "prompt_cache_retention")
		}
		hadRetention := body["prompt_cache_retention"] != nil
		if len(tools) > 0 {
			// Keep the tool catalog attached on non-tool finalization turns to
			// preserve the token-0 prompt-cache prefix; forbid tool use via tool_choice.
			body["tools"] = tools
			if !offerTools {
				body["tool_choice"] = "none"
			}
		}
		var resp responsesStreamResp
		if err := r.callResponses(ctx, p, body, round, rt.onTextDelta, &resp); err != nil {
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
		usage := Result{InputTokens: resp.Usage.Input, OutputTokens: resp.Usage.Output, CachedInputTokens: resp.Usage.InputTokensDetails.CachedTokens, CacheWriteTokens: resp.Usage.InputTokensDetails.CacheWriteTokens}
		if isOR && resp.Usage.Cost > 0 && !math.IsNaN(resp.Usage.Cost) && !math.IsInf(resp.Usage.Cost, 0) {
			usage.Cost = resp.Usage.Cost
			orCostRounds++
		}
		total.recordRound(p, round, usage, body, false)

		var textParts []string
		var batch []ToolCall
		var callIDs []string
		var preservedItems []any
		maxBatch := rt.maxBatchSize()
		for idx, rawItem := range resp.Output {
			var item struct {
				Type      string `json:"type"`
				CallID    string `json:"call_id"`
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
				Content   []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			}
			_ = json.Unmarshal(rawItem, &item)
			for _, c := range item.Content {
				if c.Type == "output_text" {
					textParts = append(textParts, c.Text)
				}
			}
			if item.Type == "function_call" && offerTools && len(batch) < maxBatch {
				callID := strings.TrimSpace(item.CallID)
				if callID == "" {
					callID = fmt.Sprintf("call_%d_%d", round, idx)
				}
				callIDs = append(callIDs, callID)
				batch = append(batch, ToolCall{
					ID:        callID,
					Name:      item.Name,
					Arguments: json.RawMessage(item.Arguments),
				})
				preservedItems = append(preservedItems, map[string]any{
					"type":      "function_call",
					"call_id":   callID,
					"name":      item.Name,
					"arguments": item.Arguments,
				})
			} else if item.Type == "reasoning" {
				var verbatim any
				if json.Unmarshal(rawItem, &verbatim) == nil && verbatim != nil {
					preservedItems = append(preservedItems, verbatim)
				}
			}
		}
		finishReason := ""
		if resp.IncompleteDetails != nil {
			finishReason = strings.TrimSpace(resp.IncompleteDetails.Reason)
		}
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
			inputItems = append(inputItems, preservedItems...)
			for idx := range batch {
				inputItems = append(inputItems, map[string]any{
					"type":    "function_call_output",
					"call_id": callIDs[idx],
					"output":  outputs[idx],
				})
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
