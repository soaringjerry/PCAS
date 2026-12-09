package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
)

const (
	webSearchToolName   = "web_search"
	maxWebSearchRounds  = 3
	maxWebSearchQueries = 6
	maxSearchSnippetLen = 400
	maxSearchPayloadLen = 4000
)

func isNativeServerSearchProvider(p Provider) bool {
	if p.Protocol == "codex" {
		return true
	}
	if !p.Search {
		return false
	}
	base := strings.ToLower(p.BaseURL)
	model := strings.ToLower(p.Model)
	return strings.Contains(base, "perplexity.ai") || strings.HasPrefix(model, "sonar") || strings.HasPrefix(model, "perplexity/") || strings.HasSuffix(model, ":online")
}

func (r *Registry) shouldUseExternalSearchTool(p Provider, mode GenerationMode) bool {
	if !mode.Search || len(mode.Schema) > 0 {
		return false
	}
	if p.Protocol == "codex" || p.Protocol == "siwc" || isNativeServerSearchProvider(p) {
		return false
	}
	return r.HasExternalWebSearch()
}

func isToolUnsupportedHTTPStatus(err error) bool {
	var pe *ProviderError
	if !errors.As(err, &pe) {
		return false
	}
	return pe.HTTPStatus == 400 || pe.HTTPStatus == 422 || pe.HTTPStatus == 501
}

func truncateRunes(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen]) + "…"
}

func parseWebSearchQuery(rawArgs json.RawMessage, argStr string) string {
	var parsed struct {
		Query string `json:"query"`
		Q     string `json:"q"`
	}
	if len(rawArgs) > 0 {
		_ = json.Unmarshal(rawArgs, &parsed)
	}
	if parsed.Query == "" && parsed.Q == "" && strings.TrimSpace(argStr) != "" {
		_ = json.Unmarshal([]byte(argStr), &parsed)
	}
	q := strings.TrimSpace(parsed.Query)
	if q == "" {
		q = strings.TrimSpace(parsed.Q)
	}
	return q
}

func (r *Registry) executeWebSearchTool(ctx context.Context, name, query string, searches *[]string, seen map[string]bool) string {
	if name != webSearchToolName {
		return `{"error":"unsupported tool"}`
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return `{"error":"query is required"}`
	}
	if len(*searches) >= maxWebSearchQueries {
		return `{"error":"search limit reached for this turn; answer using results already gathered"}`
	}
	if !seen[query] {
		seen[query] = true
		*searches = append(*searches, query)
	}
	hits, err := r.WebSearch(ctx, query, 5)
	if err != nil {
		out, _ := json.Marshal(map[string]any{
			"query": query,
			"error": "web search request failed temporarily",
			"hits":  []any{},
		})
		return string(out)
	}
	type compactHit struct {
		Title   string `json:"title"`
		URL     string `json:"url"`
		Source  string `json:"source,omitempty"`
		Snippet string `json:"snippet,omitempty"`
	}
	compact := make([]compactHit, 0, len(hits))
	for _, h := range hits {
		compact = append(compact, compactHit{
			Title:   truncateRunes(h.Title, 140),
			URL:     strings.TrimSpace(h.URL),
			Source:  h.Source,
			Snippet: truncateRunes(h.Snippet, maxSearchSnippetLen),
		})
	}
	out, _ := json.Marshal(map[string]any{
		"query": query,
		"count": len(compact),
		"hits":  compact,
	})
	return truncateRunes(string(out), maxSearchPayloadLen)
}

func openAIChatSearchTools() []any {
	return []any{
		map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        webSearchToolName,
				"description": "Search the live web for real-time news, current events, dates, prices, documentation, or external facts via configured search engines. Call only when live external web information is needed.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{
							"type":        "string",
							"description": "Focused web search query for up-to-date information.",
						},
					},
					"required": []string{"query"},
				},
			},
		},
	}
}

func openAIResponsesSearchTools() []any {
	return []any{
		map[string]any{
			"type":        "function",
			"name":        webSearchToolName,
			"description": "Search the live web for real-time news, current events, dates, prices, documentation, or external facts via configured search engines. Call only when live external web information is needed.",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Focused web search query for up-to-date information.",
					},
				},
				"required": []string{"query"},
			},
		},
	}
}

func anthropicSearchTools() []any {
	return []any{
		map[string]any{
			"name":        webSearchToolName,
			"description": "Search the live web for real-time news, current events, dates, prices, documentation, or external facts via configured search engines. Call only when live external web information is needed.",
			"input_schema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Focused web search query for up-to-date information.",
					},
				},
				"required": []string{"query"},
			},
		},
	}
}

// generateWithExternalSearch runs a bounded tool-calling loop exposing the
// configured external search provider pool as a native `web_search` tool across
// OpenAI Chat Completions, OpenAI Responses, and Anthropic Messages protocols.
func (r *Registry) generateWithExternalSearch(ctx context.Context, p Provider, system, prompt string, cachePrefixBytes int) (outcome Result, callErr error) {
	if !r.providerAvailable(p) || p.Embedding || p.Transcription {
		return Result{}, memory.ErrUnavailable
	}
	switch p.Protocol {
	case "anthropic":
		return r.generateAnthropicWithSearch(ctx, p, system, prompt, cachePrefixBytes)
	case "responses":
		return r.generateResponsesWithSearch(ctx, p, system, prompt)
	default:
		return r.generateOpenAIChatWithSearch(ctx, p, system, prompt, cachePrefixBytes)
	}
}

func (r *Registry) generateOpenAIChatWithSearch(ctx context.Context, p Provider, system, prompt string, cachePrefixBytes int) (outcome Result, callErr error) {
	defer measureInvocation(ctx, &outcome)()
	isOR := isOpenRouterURL(p.BaseURL)
	var sysMsg any = system
	var userMsg any = prompt
	if isOR && isOpenRouterCacheableModel(p.Model) {
		if len(system) >= 2048 {
			sysMsg = []any{map[string]any{
				"type":          "text",
				"text":          system,
				"cache_control": map[string]string{"type": "ephemeral"},
			}}
		}
		userMsg = openRouterUserContent(prompt, cachePrefixBytes, nil)
	}
	messages := []any{
		map[string]any{"role": "system", "content": sysMsg},
		map[string]any{"role": "user", "content": userMsg},
	}
	var total Result
	var openRouterCostUSD float64
	var searches []string
	seenQueries := map[string]bool{}
	tools := openAIChatSearchTools()

	for round := 0; round <= maxWebSearchRounds; round++ {
		body := map[string]any{
			"model":                 p.Model,
			"messages":              messages,
			"max_completion_tokens": p.MaxOutput,
			"stream":                false,
		}
		if round < maxWebSearchRounds {
			body["tools"] = tools
			body["tool_choice"] = "auto"
		}
		var resp struct {
			Choices []struct {
				Message json.RawMessage `json:"message"`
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
			// If the upstream OpenAI-compatible proxy rejects tool parameters on round 0,
			// degrade gracefully to a standard non-tool call instead of failing the turn.
			if round == 0 && isToolUnsupportedHTTPStatus(err) {
				return r.generateProviderWithCache(ctx, p, system, prompt, nil, cachePrefixBytes, false)
			}
			return p.accountWithError(total, system+prompt, nil, err), err
		}
		total.InputTokens += max(resp.Usage.Input, resp.Usage.Prompt)
		total.OutputTokens += max(resp.Usage.Output, resp.Usage.Completion)
		total.CachedInputTokens += max(resp.Usage.PromptTokensDetails.CachedTokens, resp.Usage.InputTokensDetails.CachedTokens)
		total.CacheWriteTokens += max(resp.Usage.PromptTokensDetails.CacheWriteTokens, resp.Usage.InputTokensDetails.CacheWriteTokens)
		if isOR && resp.Usage.Cost > 0 {
			openRouterCostUSD += resp.Usage.Cost
		}

		if len(resp.Choices) == 0 || len(resp.Choices[0].Message) == 0 {
			return p.account(total, system+prompt, nil), fmt.Errorf("provider returned no text")
		}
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
		if len(msg.ToolCalls) > 0 && round < maxWebSearchRounds {
			// Preserve the verbatim assistant message (including provider extensions
			// such as Gemini's extra_content.google.thought_signature or DeepSeek's
			// reasoning_content) so multi-turn tool calls succeed across all gateways.
			var verbatim map[string]any
			_ = json.Unmarshal(resp.Choices[0].Message, &verbatim)
			if verbatim == nil {
				verbatim = map[string]any{}
			}
			verbatim["role"] = "assistant"
			rawToolCalls, _ := verbatim["tool_calls"].([]any)

			toolMessages := make([]any, 0, len(msg.ToolCalls))
			for idx, tc := range msg.ToolCalls {
				callID := strings.TrimSpace(tc.ID)
				if callID == "" {
					callID = fmt.Sprintf("call_%d_%d", round, idx)
					if idx < len(rawToolCalls) {
						if tcMap, ok := rawToolCalls[idx].(map[string]any); ok {
							tcMap["id"] = callID
						}
					}
				}
				q := parseWebSearchQuery(nil, tc.Function.Arguments)
				toolOut := r.executeWebSearchTool(ctx, tc.Function.Name, q, &searches, seenQueries)
				toolMessages = append(toolMessages, map[string]any{
					"role":         "tool",
					"tool_call_id": callID,
					"name":         tc.Function.Name,
					"content":      toolOut,
				})
			}
			messages = append(messages, verbatim)
			messages = append(messages, toolMessages...)
			continue
		}

		total.Text = msg.Content
		total.Searches = searches
		if strings.TrimSpace(total.Text) == "" {
			return p.account(total, system+prompt, nil), fmt.Errorf("provider returned no text")
		}
		accounted := p.account(total, system+prompt, nil)
		if isOR && openRouterCostUSD > 0 {
			accounted.Cost = openRouterCostUSD
			accounted.CostEstimated = false
		}
		return accounted, nil
	}
	return p.account(total, system+prompt, nil), fmt.Errorf("provider returned no text")
}

func (r *Registry) generateResponsesWithSearch(ctx context.Context, p Provider, system, prompt string) (outcome Result, callErr error) {
	defer measureInvocation(ctx, &outcome)()
	inputItems := []any{
		map[string]any{"role": "user", "content": prompt},
	}
	var total Result
	var searches []string
	seenQueries := map[string]bool{}
	tools := openAIResponsesSearchTools()

	for round := 0; round <= maxWebSearchRounds; round++ {
		body := map[string]any{
			"model":             p.Model,
			"instructions":      system,
			"input":             inputItems,
			"max_output_tokens": p.MaxOutput,
			"store":             false,
		}
		if round < maxWebSearchRounds {
			body["tools"] = tools
		}
		var resp struct {
			Output []struct {
				Type      string `json:"type"`
				ID        string `json:"id"`
				CallID    string `json:"call_id"`
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
				Content   []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"output"`
			Usage struct {
				Input              int `json:"input_tokens"`
				Output             int `json:"output_tokens"`
				InputTokensDetails struct {
					CachedTokens int `json:"cached_tokens"`
				} `json:"input_tokens_details"`
			} `json:"usage"`
		}
		if err := r.call(ctx, p, "/responses", body, &resp); err != nil {
			if round == 0 && isToolUnsupportedHTTPStatus(err) {
				return r.generateProvider(ctx, p, system, prompt, nil)
			}
			return p.accountWithError(total, system+prompt, nil, err), err
		}
		total.InputTokens += resp.Usage.Input
		total.OutputTokens += resp.Usage.Output
		total.CachedInputTokens += resp.Usage.InputTokensDetails.CachedTokens

		var textParts []string
		var toolOutputs []any
		for idx, item := range resp.Output {
			if item.Type == "function_call" && round < maxWebSearchRounds {
				callID := strings.TrimSpace(item.CallID)
				if callID == "" {
					callID = fmt.Sprintf("call_%d_%d", round, idx)
				}
				inputItems = append(inputItems, map[string]any{
					"type":      "function_call",
					"call_id":   callID,
					"name":      item.Name,
					"arguments": item.Arguments,
				})
				q := parseWebSearchQuery(nil, item.Arguments)
				toolOut := r.executeWebSearchTool(ctx, item.Name, q, &searches, seenQueries)
				toolOutputs = append(toolOutputs, map[string]any{
					"type":    "function_call_output",
					"call_id": callID,
					"output":  toolOut,
				})
			}
			for _, c := range item.Content {
				if c.Type == "output_text" {
					textParts = append(textParts, c.Text)
				}
			}
		}
		if len(toolOutputs) > 0 && round < maxWebSearchRounds {
			inputItems = append(inputItems, toolOutputs...)
			continue
		}
		total.Text = strings.Join(textParts, "")
		total.Searches = searches
		if strings.TrimSpace(total.Text) == "" {
			return p.account(total, system+prompt, nil), fmt.Errorf("provider returned no text")
		}
		return p.account(total, system+prompt, nil), nil
	}
	return p.account(total, system+prompt, nil), fmt.Errorf("provider returned no text")
}

func (r *Registry) generateAnthropicWithSearch(ctx context.Context, p Provider, system, prompt string, cachePrefixBytes int) (outcome Result, callErr error) {
	defer measureInvocation(ctx, &outcome)()
	var sysField any = system
	if len(system) >= 2048 {
		sysField = []any{map[string]any{
			"type":          "text",
			"text":          system,
			"cache_control": map[string]string{"type": "ephemeral"},
		}}
	}
	messages := []any{
		map[string]any{"role": "user", "content": anthropicUserContent(prompt, cachePrefixBytes, nil)},
	}
	var total Result
	var searches []string
	seenQueries := map[string]bool{}
	tools := anthropicSearchTools()

	for round := 0; round <= maxWebSearchRounds; round++ {
		body := map[string]any{
			"model":      p.Model,
			"system":     sysField,
			"messages":   messages,
			"max_tokens": p.MaxOutput,
		}
		if round < maxWebSearchRounds {
			body["tools"] = tools
		}
		var resp struct {
			Content []json.RawMessage `json:"content"`
			Usage   struct {
				Input              int `json:"input_tokens"`
				Output             int `json:"output_tokens"`
				CacheReadInput     int `json:"cache_read_input_tokens"`
				CacheCreationInput int `json:"cache_creation_input_tokens"`
			} `json:"usage"`
		}
		if err := r.call(ctx, p, "/messages", body, &resp); err != nil {
			if round == 0 && isToolUnsupportedHTTPStatus(err) {
				return r.generateProviderWithCache(ctx, p, system, prompt, nil, cachePrefixBytes, false)
			}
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
		var toolResults []any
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
			if blockObj != nil {
				assistantBlocks = append(assistantBlocks, blockObj)
			}
			switch c.Type {
			case "text":
				textParts = append(textParts, c.Text)
			case "tool_use":
				if round < maxWebSearchRounds {
					callID := strings.TrimSpace(c.ID)
					if callID == "" {
						callID = fmt.Sprintf("toolu_%d_%d", round, idx)
						if m, ok := blockObj.(map[string]any); ok {
							m["id"] = callID
						}
					}
					q := parseWebSearchQuery(c.Input, "")
					toolOut := r.executeWebSearchTool(ctx, c.Name, q, &searches, seenQueries)
					toolResults = append(toolResults, map[string]any{
						"type":        "tool_result",
						"tool_use_id": callID,
						"content":     toolOut,
					})
				}
			}
		}
		if len(toolResults) > 0 && round < maxWebSearchRounds {
			messages = append(messages, map[string]any{"role": "assistant", "content": assistantBlocks})
			messages = append(messages, map[string]any{"role": "user", "content": toolResults})
			continue
		}
		total.Text = strings.Join(textParts, "")
		total.Searches = searches
		if strings.TrimSpace(total.Text) == "" {
			return p.account(total, system+prompt, nil), fmt.Errorf("provider returned no text")
		}
		return p.account(total, system+prompt, nil), nil
	}
	return p.account(total, system+prompt, nil), fmt.Errorf("provider returned no text")
}
