package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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
	sysField := cacheableSystemContent(system, rt.defs)
	var breakpoint toolCacheBreakpoint
	messages := []any{
		map[string]any{"role": "user", "content": anthropicUserContent(prompt, cache.CachePrefixBytes, nil)},
	}
	var total Result
	tools := anthropicToolDefs(rt.defs)

	synthesisRetry := false
	lastRound := rt.maxRounds
	for round := 0; round <= lastRound; round++ {
		offerTools := !synthesisRetry && !rt.shouldStopOfferingTools(ctx, round)
		body := map[string]any{
			"model":      p.Model,
			"system":     sysField,
			"messages":   messages,
			"max_tokens": p.MaxOutput,
		}
		if offerTools {
			body["tools"] = tools
		}
		var resp struct {
			StopReason string            `json:"stop_reason"`
			Content    []json.RawMessage `json:"content"`
			Usage      struct {
				Input              int `json:"input_tokens"`
				Output             int `json:"output_tokens"`
				CacheReadInput     int `json:"cache_read_input_tokens"`
				CacheCreationInput int `json:"cache_creation_input_tokens"`
			} `json:"usage"`
		}
		if err := r.call(ctx, p, "/messages", body, &resp); err != nil {
			if round == 0 && isToolUnsupportedHTTPStatus(err) {
				return r.generateProviderWithCache(ctx, p, system, prompt, nil, cache)
			}
			total.Searches = rt.searches
			total.ToolTraces = rt.traces
			return p.accountWithError(total, system+prompt, nil, err), err
		}
		cached := max(0, resp.Usage.CacheReadInput)
		cacheWrite := max(0, resp.Usage.CacheCreationInput)
		total.InputTokens += max(0, resp.Usage.Input) + cached + cacheWrite
		total.CachedInputTokens += cached
		total.CacheWriteTokens += cacheWrite
		total.OutputTokens += max(0, resp.Usage.Output)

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
		if strings.TrimSpace(strings.Join(textParts, "")) == "" && IsOutputLimit(finishReason) && !synthesisRetry && ctx.Err() == nil {
			synthesisRetry = true
			lastRound = round + 1
			p.MaxOutput = synthesisLimit(p.MaxOutput)
			continue
		}
		if len(batch) > 0 && offerTools {
			outputs := rt.executeBatch(ctx, round, strings.Join(textParts, ""), batch)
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
