package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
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

func parseWebSearchQuery(rawArgs json.RawMessage) string {
	var parsed struct {
		Query string `json:"query"`
		Q     string `json:"q"`
	}
	if len(rawArgs) > 0 {
		_ = json.Unmarshal(rawArgs, &parsed)
	}
	q := strings.TrimSpace(parsed.Query)
	if q == "" {
		q = strings.TrimSpace(parsed.Q)
	}
	return q
}

func (rt *toolLoopRuntime) executeWebSearchTool(ctx context.Context, query string) string {
	if rt.externalSearch == nil {
		return `{"error":"unsupported tool"}`
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return `{"error":"query is required"}`
	}
	// Admit concurrent tool calls against one per-turn query limit.
	rt.mu.Lock()
	if len(rt.searches) >= maxWebSearchQueries {
		rt.mu.Unlock()
		return `{"error":"search limit reached for this turn; answer using results already gathered"}`
	}
	if !rt.seenQueries[query] {
		rt.seenQueries[query] = true
		rt.searches = append(rt.searches, query)
	}
	rt.mu.Unlock()
	hits, err := rt.externalSearch(ctx, query, 5)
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
