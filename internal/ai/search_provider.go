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

// SearchConfig persists one external web search provider in the private
// server-side settings file. APIKey is never returned to browser clients.
type SearchConfig struct {
	ID       string `json:"id,omitempty"`
	Provider string `json:"provider"` // tavily, parallel, brave, serper, exa, bocha, jina, searxng, custom
	Name     string `json:"name,omitempty"`
	BaseURL  string `json:"base_url"`
	APIKey   string `json:"api_key,omitempty"`
	Local    bool   `json:"local,omitempty"`
	Enabled  bool   `json:"enabled"`
}

// SearchProviderItem is the safe public view of one configured web search provider.
type SearchProviderItem struct {
	ID            string `json:"id"`
	Provider      string `json:"provider"`
	Name          string `json:"name"`
	BaseURL       string `json:"base_url"`
	Local         bool   `json:"local"`
	Enabled       bool   `json:"enabled"`
	KeyConfigured bool   `json:"key_configured"`
}

// SearchConfigStatus is the safe public view of all configured web search providers.
// Top-level fields mirror the primary enabled (or first) provider for backward compatibility.
type SearchConfigStatus struct {
	Editable      bool                 `json:"editable"`
	Provider      string               `json:"provider"`
	Name          string               `json:"name"`
	BaseURL       string               `json:"base_url"`
	Local         bool                 `json:"local"`
	Enabled       bool                 `json:"enabled"`
	KeyConfigured bool                 `json:"key_configured"`
	Providers     []SearchProviderItem `json:"providers"`
	ActiveCount   int                  `json:"active_count"`
}

// SearchHit is one normalized web search result returned by a search provider.
type SearchHit struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet,omitempty"`
	Source  string `json:"source,omitempty"`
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
	if len(c.ID) > 64 || len(c.Name) > 80 || len(c.APIKey) > 8192 || strings.ContainsAny(c.APIKey, "\r\n") {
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

func slugSearchID(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	for _, ch := range raw {
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' {
			b.WriteRune(ch)
		} else if ch == ' ' || ch == '.' || ch == '/' {
			b.WriteByte('-')
		}
		if b.Len() >= 56 {
			break
		}
	}
	s := strings.Trim(b.String(), "-_")
	return s
}

func ensureUniqueSearchID(desired, provider string, existing []SearchConfig) string {
	base := slugSearchID(desired)
	if base == "" {
		base = slugSearchID(provider)
	}
	if base == "" {
		base = "search"
	}
	taken := make(map[string]bool, len(existing))
	for _, item := range existing {
		if item.ID != "" {
			taken[item.ID] = true
		}
	}
	if !taken[base] {
		return base
	}
	for i := 2; i < 1000; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if !taken[cand] {
			return cand
		}
	}
	return fmt.Sprintf("%s-%d", base, time.Now().Unix()%100000)
}

// resolveSearchProviders returns the ordered list of search providers,
// transparently promoting the legacy single-provider settings.Search field.
func resolveSearchProviders(settings connectionFile) []SearchConfig {
	var raw []SearchConfig
	if len(settings.SearchProviders) > 0 {
		raw = append(raw, settings.SearchProviders...)
	} else if settings.Search != nil && settings.Search.Provider != "" {
		raw = append(raw, *settings.Search)
	}
	out := make([]SearchConfig, 0, len(raw))
	for _, c := range raw {
		c.Provider = strings.ToLower(strings.TrimSpace(c.Provider))
		if c.Name == "" {
			c.Name = defaultSearchName(c.Provider)
		}
		c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
		if c.BaseURL == "" {
			c.BaseURL = defaultSearchURL(c.Provider)
		}
		if c.Provider == "searxng" {
			c.Local = true
		}
		if c.ID == "" {
			c.ID = ensureUniqueSearchID("", c.Provider, out)
		}
		out = append(out, c)
	}
	return out
}

func syncLegacySearchField(settings *connectionFile, list []SearchConfig) {
	settings.SearchProviders = list
	settings.Search = nil
	for i := range list {
		if list[i].Enabled {
			copyCfg := list[i]
			settings.Search = &copyCfg
			return
		}
	}
	if len(list) > 0 {
		copyCfg := list[0]
		settings.Search = &copyCfg
	}
}

func toSearchStatus(editable bool, list []SearchConfig) SearchConfigStatus {
	out := SearchConfigStatus{
		Editable:  editable,
		Provider:  "tavily",
		Name:      defaultSearchName("tavily"),
		BaseURL:   defaultSearchURL("tavily"),
		Providers: make([]SearchProviderItem, 0, len(list)),
	}
	var primary *SearchConfig
	for i := range list {
		s := list[i]
		name := s.Name
		if name == "" {
			name = defaultSearchName(s.Provider)
		}
		keyConfigured := s.APIKey != "" || s.Local || s.Provider == "searxng"
		out.Providers = append(out.Providers, SearchProviderItem{
			ID:            s.ID,
			Provider:      s.Provider,
			Name:          name,
			BaseURL:       s.BaseURL,
			Local:         s.Local,
			Enabled:       s.Enabled,
			KeyConfigured: keyConfigured,
		})
		if s.Enabled {
			out.ActiveCount++
			if primary == nil {
				primary = &list[i]
			}
		}
	}
	if primary == nil && len(list) > 0 {
		primary = &list[0]
	}
	if primary != nil {
		out.Provider = primary.Provider
		out.Name = primary.Name
		if out.Name == "" {
			out.Name = defaultSearchName(primary.Provider)
		}
		out.BaseURL = primary.BaseURL
		out.Local = primary.Local
		out.Enabled = primary.Enabled
		out.KeyConfigured = primary.APIKey != "" || primary.Local || primary.Provider == "searxng"
	}
	return out
}

// HasExternalWebSearch reports whether at least one valid external web search
// provider is configured and enabled.
func (r *Registry) HasExternalWebSearch() bool {
	if r == nil || r.SettingsPath == "" {
		return false
	}
	settings, err := r.readSettings()
	if err != nil {
		return false
	}
	for _, cfg := range resolveSearchProviders(settings) {
		if cfg.Enabled && validSearchConfig(cfg) {
			return true
		}
	}
	return false
}

// SearchStatus returns all configured web search providers without credentials.
func (r *Registry) SearchStatus() SearchConfigStatus {
	editable := r != nil && r.SettingsPath != ""
	if r == nil {
		return toSearchStatus(false, nil)
	}
	settings, err := r.readSettings()
	if err != nil {
		return toSearchStatus(editable, nil)
	}
	return toSearchStatus(editable, resolveSearchProviders(settings))
}

func prepareSearchInput(in SearchConfig) (SearchConfig, error) {
	in.ID = slugSearchID(in.ID)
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
		return SearchConfig{}, memory.ErrInvalid
	}
	return in, nil
}

// SaveSearchConfig validates and atomically persists a search provider via the
// legacy single-provider PUT endpoint while keeping the multi-provider list in sync.
func (r *Registry) SaveSearchConfig(in SearchConfig) (SearchConfigStatus, error) {
	if r == nil || r.SettingsPath == "" {
		return SearchConfigStatus{}, memory.ErrUnavailable
	}
	prepared, err := prepareSearchInput(in)
	if err != nil {
		return SearchConfigStatus{}, err
	}

	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return SearchConfigStatus{}, err
	}
	list := resolveSearchProviders(settings)

	matchIdx := -1
	if prepared.ID != "" {
		for i := range list {
			if list[i].ID == prepared.ID {
				matchIdx = i
				break
			}
		}
	}
	if matchIdx == -1 && len(list) == 1 && len(settings.SearchProviders) == 0 {
		// Legacy single-config replacement behavior when only the old Search field existed.
		matchIdx = 0
	} else if matchIdx == -1 {
		for i := range list {
			if list[i].Provider == prepared.Provider && strings.TrimRight(list[i].BaseURL, "/") == prepared.BaseURL {
				matchIdx = i
				break
			}
		}
	}
	if prepared.APIKey == "" {
		if matchIdx >= 0 && list[matchIdx].Provider == prepared.Provider && strings.TrimRight(list[matchIdx].BaseURL, "/") == prepared.BaseURL {
			prepared.APIKey = list[matchIdx].APIKey
		} else if settings.Search != nil && settings.Search.Provider == prepared.Provider && strings.TrimRight(settings.Search.BaseURL, "/") == prepared.BaseURL {
			prepared.APIKey = settings.Search.APIKey
		}
	}
	keyOptional := prepared.Local || prepared.Provider == "searxng" || prepared.Provider == "jina"
	if prepared.Enabled && !keyOptional && prepared.APIKey == "" {
		return SearchConfigStatus{}, memory.ErrInvalid
	}
	if matchIdx >= 0 {
		if prepared.ID == "" {
			prepared.ID = list[matchIdx].ID
		}
		list[matchIdx] = prepared
	} else {
		if prepared.ID == "" {
			prepared.ID = ensureUniqueSearchID("", prepared.Provider, list)
		}
		// Put newly saved primary provider first when enabled.
		if prepared.Enabled {
			list = append([]SearchConfig{prepared}, list...)
		} else {
			list = append(list, prepared)
		}
	}
	syncLegacySearchField(&settings, list)
	if err := r.writeSettings(settings); err != nil {
		return SearchConfigStatus{}, err
	}
	status := toSearchStatus(true, list)
	// Preserve exact response fields of the saved config for legacy PUT callers.
	status.Provider = prepared.Provider
	status.Name = prepared.Name
	status.BaseURL = prepared.BaseURL
	status.Local = prepared.Local
	status.Enabled = prepared.Enabled
	status.KeyConfigured = prepared.APIKey != "" || prepared.Local || prepared.Provider == "searxng"
	return status, nil
}

// UpsertSearchProvider adds a new web search provider or updates an existing
// one by ID, enabling multiple concurrent search services in priority order.
func (r *Registry) UpsertSearchProvider(in SearchConfig) (SearchConfigStatus, error) {
	if r == nil || r.SettingsPath == "" {
		return SearchConfigStatus{}, memory.ErrUnavailable
	}
	prepared, err := prepareSearchInput(in)
	if err != nil {
		return SearchConfigStatus{}, err
	}

	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return SearchConfigStatus{}, err
	}
	list := resolveSearchProviders(settings)

	matchIdx := -1
	if prepared.ID != "" {
		for i := range list {
			if list[i].ID == prepared.ID {
				matchIdx = i
				break
			}
		}
	}
	if matchIdx >= 0 {
		if prepared.APIKey == "" && list[matchIdx].Provider == prepared.Provider && strings.TrimRight(list[matchIdx].BaseURL, "/") == prepared.BaseURL {
			prepared.APIKey = list[matchIdx].APIKey
		}
	}
	keyOptional := prepared.Local || prepared.Provider == "searxng" || prepared.Provider == "jina"
	if prepared.Enabled && !keyOptional && prepared.APIKey == "" {
		return SearchConfigStatus{}, memory.ErrInvalid
	}
	if matchIdx >= 0 {
		list[matchIdx] = prepared
	} else {
		if len(list) >= 16 {
			return SearchConfigStatus{}, memory.ErrInvalid
		}
		prepared.ID = ensureUniqueSearchID(prepared.ID, prepared.Provider, list)
		list = append(list, prepared)
	}
	syncLegacySearchField(&settings, list)
	if err := r.writeSettings(settings); err != nil {
		return SearchConfigStatus{}, err
	}
	return toSearchStatus(true, list), nil
}

// DeleteSearchProvider removes a search provider by ID.
func (r *Registry) DeleteSearchProvider(id string) (SearchConfigStatus, error) {
	if r == nil || r.SettingsPath == "" {
		return SearchConfigStatus{}, memory.ErrUnavailable
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return SearchConfigStatus{}, memory.ErrInvalid
	}
	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return SearchConfigStatus{}, err
	}
	list := resolveSearchProviders(settings)
	next := make([]SearchConfig, 0, len(list))
	found := false
	for _, item := range list {
		if item.ID == id {
			found = true
			continue
		}
		next = append(next, item)
	}
	if !found {
		return SearchConfigStatus{}, memory.ErrNotFound
	}
	syncLegacySearchField(&settings, next)
	if err := r.writeSettings(settings); err != nil {
		return SearchConfigStatus{}, err
	}
	return toSearchStatus(true, next), nil
}

// TestSearchProvider runs a bounded connectivity check against one specific
// configured search provider by ID (works even if paused so users can verify before enabling).
func (r *Registry) TestSearchProvider(ctx context.Context, id, query string, maxResults int) ([]SearchHit, string, int64, error) {
	if r == nil || r.SettingsPath == "" {
		return nil, "", 0, memory.ErrUnavailable
	}
	id = strings.TrimSpace(id)
	query = strings.TrimSpace(query)
	if query == "" {
		query = "OpenAI"
	}
	if maxResults <= 0 || maxResults > 10 {
		maxResults = 3
	}
	settings, err := r.readSettings()
	if err != nil {
		return nil, "", 0, err
	}
	var target *SearchConfig
	for _, item := range resolveSearchProviders(settings) {
		if item.ID == id {
			copyItem := item
			target = &copyItem
			break
		}
	}
	if target == nil {
		return nil, "", 0, memory.ErrNotFound
	}
	if !validSearchConfig(*target) {
		return nil, target.Name, 0, memory.ErrInvalid
	}
	start := time.Now()
	hits, err := r.runWebSearch(ctx, *target, query, maxResults)
	latency := time.Since(start).Milliseconds()
	for i := range hits {
		hits[i].Source = target.Name
	}
	return hits, target.Name, latency, err
}

// WebSearch executes a bounded live query across enabled search providers.
// When multiple providers are enabled, the top two are queried in parallel and
// deduplicated by URL; any additional enabled providers serve as automatic fallbacks.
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
	if err != nil {
		return nil, memory.ErrUnavailable
	}
	var active []SearchConfig
	for _, cfg := range resolveSearchProviders(settings) {
		if cfg.Enabled && validSearchConfig(cfg) {
			active = append(active, cfg)
		}
	}
	if len(active) == 0 {
		return nil, memory.ErrUnavailable
	}
	if len(active) == 1 {
		hits, err := r.runWebSearch(ctx, active[0], query, maxResults)
		for i := range hits {
			hits[i].Source = active[0].Name
		}
		return hits, err
	}

	// Query up to top 2 enabled providers in parallel for speed + diversity.
	// Cap per-provider latency to 8s and allow at most a 3.5s grace window after
	// the first provider returns hits so a slow secondary engine never stalls a turn.
	fanout := active
	var fallback []SearchConfig
	if len(fanout) > 2 {
		fanout = active[:2]
		fallback = active[2:]
	}
	type searchOutcome struct {
		idx  int
		hits []SearchHit
		err  error
	}
	fanCtx, fanCancel := context.WithTimeout(ctx, 8*time.Second)
	defer fanCancel()
	ch := make(chan searchOutcome, len(fanout))
	for i, cfg := range fanout {
		go func(idx int, c SearchConfig) {
			h, e := r.runWebSearch(fanCtx, c, query, maxResults)
			for j := range h {
				h[j].Source = c.Name
			}
			ch <- searchOutcome{idx: idx, hits: h, err: e}
		}(i, cfg)
	}
	results := make([]searchOutcome, len(fanout))
	received := make([]bool, len(fanout))
	gotHits := false
	var graceTimer *time.Timer
	var graceC <-chan time.Time
	defer func() {
		if graceTimer != nil {
			graceTimer.Stop()
		}
	}()
	for done := 0; done < len(fanout); {
		select {
		case res := <-ch:
			results[res.idx] = res
			received[res.idx] = true
			done++
			if res.err == nil && len(res.hits) > 0 && !gotHits && done < len(fanout) {
				gotHits = true
				graceTimer = time.NewTimer(3500 * time.Millisecond)
				graceC = graceTimer.C
			}
		case <-graceC:
			fanCancel()
			done = len(fanout)
		}
	}

	merged := make([]SearchHit, 0, maxResults)
	seenURL := make(map[string]bool, maxResults*2)
	var firstErr error
	anySuccess := false
	for i, res := range results {
		if !received[i] {
			continue
		}
		if res.err != nil {
			if firstErr == nil {
				firstErr = res.err
			}
			continue
		}
		anySuccess = true
		for _, hit := range res.hits {
			key := normalizeSearchURL(hit.URL)
			if key != "" && seenURL[key] {
				continue
			}
			if key != "" {
				seenURL[key] = true
			}
			merged = append(merged, hit)
			if len(merged) >= maxResults {
				return merged, nil
			}
		}
	}
	// If top fan-out providers all failed or produced zero hits, try fallback providers sequentially.
	if len(merged) == 0 {
		for _, cfg := range fallback {
			h, e := r.runWebSearch(ctx, cfg, query, maxResults)
			if e != nil {
				if firstErr == nil {
					firstErr = e
				}
				continue
			}
			anySuccess = true
			for _, hit := range h {
				hit.Source = cfg.Name
				key := normalizeSearchURL(hit.URL)
				if key != "" && seenURL[key] {
					continue
				}
				if key != "" {
					seenURL[key] = true
				}
				merged = append(merged, hit)
				if len(merged) >= maxResults {
					return merged, nil
				}
			}
			if len(merged) > 0 {
				break
			}
		}
	}
	if !anySuccess && firstErr != nil {
		return nil, firstErr
	}
	return merged, nil
}

func normalizeSearchURL(raw string) string {
	s := strings.TrimSpace(strings.ToLower(raw))
	s = strings.TrimRight(s, "/")
	return s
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
		payload, _ := json.Marshal(map[string]any{
			"query":      query,
			"numResults": maxResults,
			"contents": map[string]any{
				"highlights": map[string]any{"maxCharacters": 600},
				"text":       map[string]any{"maxCharacters": 800},
			},
		})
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
				Title      string   `json:"title"`
				URL        string   `json:"url"`
				Link       string   `json:"link"`
				Content    string   `json:"content"`
				Snippet    string   `json:"snippet"`
				Text       string   `json:"text"`
				Highlights []string `json:"highlights"`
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
			var hl []string
			for _, h := range item.Highlights {
				if s := strings.TrimSpace(h); s != "" {
					hl = append(hl, s)
				}
			}
			snippet := strings.Join(hl, "\n")
			if snippet == "" {
				snippet = item.Content
			}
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
