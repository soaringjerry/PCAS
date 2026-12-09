package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// SearchConfig persists an external web search provider in the private
// server-side settings file. APIKey is never returned to browser clients.
type SearchConfig struct {
	Provider string `json:"provider"` // tavily, parallel, brave, serper, exa, bocha, jina, searxng, custom
	Name     string `json:"name,omitempty"`
	BaseURL  string `json:"base_url"`
	APIKey   string `json:"api_key,omitempty"`
	Local    bool   `json:"local,omitempty"`
	Enabled  bool   `json:"enabled"`
}

// SearchConfigStatus is the safe public view of the configured search provider.
type SearchConfigStatus struct {
	Editable      bool   `json:"editable"`
	Provider      string `json:"provider"`
	Name          string `json:"name"`
	BaseURL       string `json:"base_url"`
	Local         bool   `json:"local"`
	Enabled       bool   `json:"enabled"`
	KeyConfigured bool   `json:"key_configured"`
}

// SearchHit is one normalized web search result returned by a search provider.
type SearchHit struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet,omitempty"`
}

func defaultSearchURL(provider string) string {
	switch provider {
	case "tavily":
		return "https://api.tavily.com/search"
	case "parallel":
		return "https://api.parallel.ai/v1/search"
	case "brave":
		return "https://api.search.brave.com/res/v1/web/search"
	case "serper":
		return "https://google.serper.dev/search"
	case "exa":
		return "https://api.exa.ai/search"
	case "bocha":
		return "https://api.bochaai.com/v1/web-search"
	case "jina":
		return "https://s.jina.ai"
	case "searxng":
		return "http://127.0.0.1:8080/search"
	default:
		return ""
	}
}

func defaultSearchName(provider string) string {
	switch provider {
	case "tavily":
		return "Tavily"
	case "parallel":
		return "Parallel Search"
	case "brave":
		return "Brave Search"
	case "serper":
		return "Serper (Google)"
	case "exa":
		return "Exa"
	case "bocha":
		return "博查 Bocha"
	case "jina":
		return "Jina Search"
	case "searxng":
		return "SearXNG（自建）"
	case "custom":
		return "自定义搜索接口"
	default:
		return provider
	}
}

func validSearchConfig(c SearchConfig) bool {
	switch c.Provider {
	case "tavily", "parallel", "brave", "serper", "exa", "bocha", "jina", "searxng", "custom":
	default:
		return false
	}
	if len(c.Name) > 80 || len(c.APIKey) > 8192 || strings.ContainsAny(c.APIKey, "\r\n") {
		return false
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if !c.Local && isBlockedCloudEndpoint(u.Hostname()) {
		return false
	}
	return true
}

// SearchStatus returns the configured web search provider without credentials.
func (r *Registry) SearchStatus() SearchConfigStatus {
	out := SearchConfigStatus{
		Editable: r != nil && r.SettingsPath != "",
		Provider: "tavily",
		Name:     defaultSearchName("tavily"),
		BaseURL:  defaultSearchURL("tavily"),
	}
	if r == nil {
		return out
	}
	settings, err := r.readSettings()
	if err != nil || settings.Search == nil {
		return out
	}
	s := settings.Search
	out.Provider = s.Provider
	out.Name = s.Name
	if out.Name == "" {
		out.Name = defaultSearchName(s.Provider)
	}
	out.BaseURL = s.BaseURL
	out.Local = s.Local
	out.Enabled = s.Enabled
	out.KeyConfigured = s.APIKey != "" || s.Local || s.Provider == "searxng"
	return out
}

// SaveSearchConfig validates and atomically persists the web search provider.
// A blank APIKey preserves the existing key when provider and BaseURL are unchanged.
func (r *Registry) SaveSearchConfig(in SearchConfig) (SearchConfigStatus, error) {
	if r == nil || r.SettingsPath == "" {
		return SearchConfigStatus{}, memory.ErrUnavailable
	}
	in.Provider = strings.ToLower(strings.TrimSpace(in.Provider))
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = defaultSearchName(in.Provider)
	}
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	if in.BaseURL == "" {
		in.BaseURL = defaultSearchURL(in.Provider)
	}
	in.APIKey = strings.TrimSpace(in.APIKey)
	if in.Provider == "searxng" {
		in.Local = true
	}
	if !validSearchConfig(in) {
		return SearchConfigStatus{}, memory.ErrInvalid
	}

	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return SearchConfigStatus{}, err
	}
	if in.APIKey == "" && settings.Search != nil && settings.Search.Provider == in.Provider && strings.TrimRight(settings.Search.BaseURL, "/") == in.BaseURL {
		in.APIKey = settings.Search.APIKey
	}
	keyOptional := in.Local || in.Provider == "searxng" || in.Provider == "jina"
	if in.Enabled && !keyOptional && in.APIKey == "" {
		return SearchConfigStatus{}, memory.ErrInvalid
	}
	cfg := in
	settings.Search = &cfg
	if err := r.writeSettings(settings); err != nil {
		return SearchConfigStatus{}, err
	}
	return SearchConfigStatus{
		Editable:      true,
		Provider:      cfg.Provider,
		Name:          cfg.Name,
		BaseURL:       cfg.BaseURL,
		Local:         cfg.Local,
		Enabled:       cfg.Enabled,
		KeyConfigured: cfg.APIKey != "" || cfg.Local || cfg.Provider == "searxng",
	}, nil
}

// WebSearch executes a bounded live query against the configured search provider.
func (r *Registry) WebSearch(ctx context.Context, query string, maxResults int) ([]SearchHit, error) {
	if r == nil {
		return nil, memory.ErrUnavailable
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, memory.ErrInvalid
	}
	if maxResults <= 0 || maxResults > 10 {
		maxResults = 5
	}
	settings, err := r.readSettings()
	if err != nil || settings.Search == nil || !settings.Search.Enabled {
		return nil, memory.ErrUnavailable
	}
	cfg := *settings.Search
	if !validSearchConfig(cfg) {
		return nil, memory.ErrInvalid
	}
	return r.runWebSearch(ctx, cfg, query, maxResults)
}

func (r *Registry) runWebSearch(ctx context.Context, cfg SearchConfig, query string, maxResults int) ([]SearchHit, error) {
	client := r.HTTP
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var req *http.Request
	var err error
	switch cfg.Provider {
	case "tavily":
		payload, _ := json.Marshal(map[string]any{
			"api_key":     cfg.APIKey,
			"query":       query,
			"max_results": maxResults,
		})
		req, err = http.NewRequestWithContext(reqCtx, http.MethodPost, cfg.BaseURL, bytes.NewReader(payload))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
		}
	case "parallel":
		searchQuery := query
		if runes := []rune(searchQuery); len(runes) > 200 {
			searchQuery = string(runes[:200])
		}
		isBeta := strings.Contains(cfg.BaseURL, "/v1beta/")
		var body map[string]any
		if isBeta {
			body = map[string]any{
				"objective":      query,
				"search_queries": []string{searchQuery},
				"max_results":    maxResults,
			}
		} else {
			body = map[string]any{
				"objective":      query,
				"search_queries": []string{searchQuery},
				"advanced_settings": map[string]any{
					"max_results": maxResults,
				},
			}
		}
		payload, _ := json.Marshal(body)
		req, err = http.NewRequestWithContext(reqCtx, http.MethodPost, cfg.BaseURL, bytes.NewReader(payload))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			if isBeta {
				req.Header.Set("parallel-beta", "search-extract-2025-10-10")
			}
			if cfg.APIKey != "" {
				req.Header.Set("x-api-key", cfg.APIKey)
			}
		}
	case "brave":
		u := cfg.BaseURL + "?q=" + url.QueryEscape(query) + fmt.Sprintf("&count=%d", maxResults)
		req, err = http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
		if err == nil {
			req.Header.Set("Accept", "application/json")
			if cfg.APIKey != "" {
				req.Header.Set("X-Subscription-Token", cfg.APIKey)
			}
		}
	case "serper":
		payload, _ := json.Marshal(map[string]any{"q": query, "num": maxResults})
		req, err = http.NewRequestWithContext(reqCtx, http.MethodPost, cfg.BaseURL, bytes.NewReader(payload))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			if cfg.APIKey != "" {
				req.Header.Set("X-API-KEY", cfg.APIKey)
			}
		}
	case "exa":
		payload, _ := json.Marshal(map[string]any{"query": query, "numResults": maxResults})
		req, err = http.NewRequestWithContext(reqCtx, http.MethodPost, cfg.BaseURL, bytes.NewReader(payload))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			if cfg.APIKey != "" {
				req.Header.Set("x-api-key", cfg.APIKey)
			}
		}
	case "bocha":
		payload, _ := json.Marshal(map[string]any{"query": query, "count": maxResults, "summary": true})
		req, err = http.NewRequestWithContext(reqCtx, http.MethodPost, cfg.BaseURL, bytes.NewReader(payload))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			if cfg.APIKey != "" {
				req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
			}
		}
	case "jina":
		u := strings.TrimRight(cfg.BaseURL, "/") + "/" + url.PathEscape(query)
		req, err = http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
		if err == nil {
			req.Header.Set("Accept", "application/json")
			if cfg.APIKey != "" {
				req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
			}
		}
	case "searxng":
		u := cfg.BaseURL + "?q=" + url.QueryEscape(query) + "&format=json"
		req, err = http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
		if err == nil {
			req.Header.Set("Accept", "application/json")
			if cfg.APIKey != "" {
				req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
			}
		}
	default:
		payload, _ := json.Marshal(map[string]any{"query": query, "max_results": maxResults})
		req, err = http.NewRequestWithContext(reqCtx, http.MethodPost, cfg.BaseURL, bytes.NewReader(payload))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			if cfg.APIKey != "" {
				req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
			}
		}
	}
	if err != nil {
		return nil, err
	}

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return nil, err
		}
		return nil, &ProviderError{OutcomeUnknown: true, Cause: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &ProviderError{HTTPStatus: resp.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, &ProviderError{OutcomeUnknown: true, Cause: err}
	}
	return parseSearchHits(cfg.Provider, raw, maxResults)
}

func parseSearchHits(provider string, raw []byte, limit int) ([]SearchHit, error) {
	var hits []SearchHit
	switch provider {
	case "parallel":
		var body struct {
			Results []struct {
				Title    string   `json:"title"`
				URL      string   `json:"url"`
				Excerpts []string `json:"excerpts"`
				Snippet  string   `json:"snippet"`
				Content  string   `json:"content"`
			} `json:"results"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, fmt.Errorf("invalid search response")
		}
		for _, item := range body.Results {
			var parts []string
			for _, ex := range item.Excerpts {
				if s := strings.TrimSpace(ex); s != "" {
					parts = append(parts, s)
				}
			}
			snippet := strings.Join(parts, "\n")
			if snippet == "" {
				snippet = item.Snippet
			}
			if snippet == "" {
				snippet = item.Content
			}
			hits = append(hits, SearchHit{Title: item.Title, URL: item.URL, Snippet: snippet})
		}
	case "brave":
		var body struct {
			Web struct {
				Results []struct {
					Title       string `json:"title"`
					URL         string `json:"url"`
					Description string `json:"description"`
				} `json:"results"`
			} `json:"web"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, fmt.Errorf("invalid search response")
		}
		for _, item := range body.Web.Results {
			hits = append(hits, SearchHit{Title: item.Title, URL: item.URL, Snippet: item.Description})
		}
	case "serper":
		var body struct {
			Organic []struct {
				Title   string `json:"title"`
				Link    string `json:"link"`
				Snippet string `json:"snippet"`
			} `json:"organic"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, fmt.Errorf("invalid search response")
		}
		for _, item := range body.Organic {
			hits = append(hits, SearchHit{Title: item.Title, URL: item.Link, Snippet: item.Snippet})
		}
	case "bocha":
		var body struct {
			Data struct {
				WebPages struct {
					Value []struct {
						Name    string `json:"name"`
						URL     string `json:"url"`
						Snippet string `json:"snippet"`
						Summary string `json:"summary"`
					} `json:"value"`
				} `json:"webPages"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, fmt.Errorf("invalid search response")
		}
		for _, item := range body.Data.WebPages.Value {
			snippet := item.Summary
			if snippet == "" {
				snippet = item.Snippet
			}
			hits = append(hits, SearchHit{Title: item.Name, URL: item.URL, Snippet: snippet})
		}
	case "jina":
		var body struct {
			Data []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
				Content     string `json:"content"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, fmt.Errorf("invalid search response")
		}
		for _, item := range body.Data {
			snippet := item.Description
			if snippet == "" && len(item.Content) > 0 {
				runes := []rune(item.Content)
				if len(runes) > 200 {
					runes = runes[:200]
				}
				snippet = string(runes)
			}
			hits = append(hits, SearchHit{Title: item.Title, URL: item.URL, Snippet: snippet})
		}
	default:
		// tavily, exa, searxng, custom
		var body struct {
			Results []struct {
				Title   string `json:"title"`
				URL     string `json:"url"`
				Link    string `json:"link"`
				Content string `json:"content"`
				Snippet string `json:"snippet"`
				Text    string `json:"text"`
			} `json:"results"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, fmt.Errorf("invalid search response")
		}
		for _, item := range body.Results {
			u := item.URL
			if u == "" {
				u = item.Link
			}
			snippet := item.Content
			if snippet == "" {
				snippet = item.Snippet
			}
			if snippet == "" {
				snippet = item.Text
			}
			hits = append(hits, SearchHit{Title: item.Title, URL: u, Snippet: snippet})
		}
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	if hits == nil {
		hits = []SearchHit{}
	}
	return hits, nil
}
