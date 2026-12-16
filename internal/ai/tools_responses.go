package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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
	inputItems := []any{
		map[string]any{"role": "user", "content": prompt},
	}
	var total Result
	tools := openAIResponsesToolDefs(rt.defs)

	synthesisRetry := false
	lastRound := rt.maxRounds
	for round := 0; round <= lastRound; round++ {
		offerTools := !synthesisRetry && !rt.shouldStopOfferingTools(ctx, round)
		body := map[string]any{
			"model":             p.Model,
			"instructions":      system,
			"input":             inputItems,
			"max_output_tokens": p.MaxOutput,
			"store":             false,
		}
		p.setPromptCacheKey(body, cache.CacheKey)
		if offerTools {
			body["tools"] = tools
		}
		var resp struct {
			IncompleteDetails *struct {
				Reason string `json:"reason"`
			} `json:"incomplete_details"`
			Output []json.RawMessage `json:"output"`
			Usage  struct {
				Input              int `json:"input_tokens"`
				Output             int `json:"output_tokens"`
				InputTokensDetails struct {
					CachedTokens int `json:"cached_tokens"`
				} `json:"input_tokens_details"`
			} `json:"usage"`
		}
		if err := r.call(ctx, p, "/responses", body, &resp); err != nil {
			if round == 0 && isToolUnsupportedHTTPStatus(err) {
				return r.generateProviderWithCache(ctx, p, system, prompt, nil, cache)
			}
			total.Searches = rt.searches
			total.ToolTraces = rt.traces
			return p.accountWithError(total, system+prompt, nil, err), err
		}
		total.InputTokens += resp.Usage.Input
		total.OutputTokens += resp.Usage.Output
		total.CachedInputTokens += resp.Usage.InputTokensDetails.CachedTokens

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
		if strings.TrimSpace(strings.Join(textParts, "")) == "" && IsOutputLimit(finishReason) && !synthesisRetry && ctx.Err() == nil {
			synthesisRetry = true
			lastRound = round + 1
			p.MaxOutput = synthesisLimit(p.MaxOutput)
			continue
		}
		if len(batch) > 0 && offerTools {
			outputs := rt.executeBatch(ctx, round, strings.Join(textParts, ""), batch)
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
		total.Text = strings.Join(textParts, "")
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
