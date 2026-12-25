package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
)

const (
	DefaultOpenRouterBaseURL = "https://openrouter.ai/api/v1"
	DefaultOpenRouterAppName = "PCAS"
	DefaultOpenRouterSiteURL = "https://github.com/soaringjerry/PCAS"
	openRouterCatalogTTL     = 15 * time.Minute
)

// OpenRouterConfig stores the user's shared OpenRouter API credentials and
// attribution headers in the private server-side settings file (mode 0600).
// APIKey is never serialized to HTTP clients.
type OpenRouterConfig struct {
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key,omitempty"`
	SiteURL string `json:"site_url,omitempty"`
	AppName string `json:"app_name,omitempty"`
}

// OpenRouterStatus is the safe public view of the OpenRouter account, live key
// credit diagnostics, and current PCAS modality bindings.
type OpenRouterStatus struct {
	Editable                     bool     `json:"editable"`
	Configured                   bool     `json:"configured"`
	BaseURL                      string   `json:"base_url"`
	SiteURL                      string   `json:"site_url"`
	AppName                      string   `json:"app_name"`
	KeyChecked                   bool     `json:"key_checked,omitempty"`
	KeyValid                     bool     `json:"key_valid,omitempty"`
	KeyLabel                     string   `json:"key_label,omitempty"`
	IsFreeTier                   bool     `json:"is_free_tier,omitempty"`
	LimitUSD                     *float64 `json:"limit_usd,omitempty"`
	LimitRemainingUSD            *float64 `json:"limit_remaining_usd,omitempty"`
	UsageUSD                     float64  `json:"usage_usd,omitempty"`
	UsageDailyUSD                float64  `json:"usage_daily_usd,omitempty"`
	KeyError                     string   `json:"key_error,omitempty"`
	DecisionUsingOpenRouter      bool     `json:"decision_using_openrouter"`
	DecisionModel                string   `json:"decision_model,omitempty"`
	ChatModelsCount              int      `json:"chat_models_count"`
	EmbeddingUsingOpenRouter     bool     `json:"embedding_using_openrouter"`
	EmbeddingModel               string   `json:"embedding_model,omitempty"`
	TranscriptionUsingOpenRouter bool     `json:"transcription_using_openrouter"`
	TranscriptionModel           string   `json:"transcription_model,omitempty"`
}

// OpenRouterCatalogItem is a normalized model entry across OpenRouter's chat,
// embedding, and speech-to-text catalogs with native USD pricing.
type OpenRouterCatalogItem struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Description    string   `json:"description,omitempty"`
	Kind           string   `json:"kind"` // chat, embedding, transcription
	ContextLength  int      `json:"context_length,omitempty"`
	InputUSDPer1M  float64  `json:"input_usd_per_million"`
	OutputUSDPer1M float64  `json:"output_usd_per_million"`
	AudioUSDPerMin float64  `json:"audio_usd_per_minute,omitempty"`
	Free           bool     `json:"free"`
	Vision         bool     `json:"vision,omitempty"`
	AudioInput     bool     `json:"audio_input,omitempty"`
	Reasoning      bool     `json:"reasoning,omitempty"`
	Search         bool     `json:"search,omitempty"`
	Tier           string   `json:"tier,omitempty"`
	Providers      []string `json:"providers,omitempty"`
	Recommended    bool     `json:"recommended,omitempty"`
}

// OpenRouterCatalogResult wraps a searchable slice of OpenRouter catalog items.
type OpenRouterCatalogResult struct {
	Kind      string                  `json:"kind"`
	Total     int                     `json:"total"`
	Cached    bool                    `json:"cached"`
	UpdatedAt time.Time               `json:"updated_at"`
	Items     []OpenRouterCatalogItem `json:"items"`
}

type openRouterCatalogCache struct {
	fetchedAt time.Time
	items     []OpenRouterCatalogItem
}

func isOpenRouterURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return false
	}
	h := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	return h == "openrouter.ai" || strings.HasSuffix(h, ".openrouter.ai")
}

func isAnthropicModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.HasPrefix(m, "anthropic/") || strings.HasPrefix(m, "claude")
}

func isOpenRouterCacheableModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return isAnthropicModel(m) || strings.HasPrefix(m, "google/gemini") || strings.HasPrefix(m, "gemini")
}

func openRouterMasterKey(settings connectionFile) string {
	if settings.OpenRouter != nil {
		return strings.TrimSpace(settings.OpenRouter.APIKey)
	}
	return ""
}

func openRouterSharedKey(settings connectionFile) string {
	if k := openRouterMasterKey(settings); k != "" {
		return k
	}
	// If no dedicated OpenRouter master key is saved yet, fall back to an
	// existing OpenRouter provider key so adding ASR/embeddings stays smooth.
	for _, cp := range settings.Pool {
		if isOpenRouterURL(cp.BaseURL) && strings.TrimSpace(cp.APIKey) != "" {
			return strings.TrimSpace(cp.APIKey)
		}
	}
	if settings.Transcription != nil && isOpenRouterURL(settings.Transcription.BaseURL) && strings.TrimSpace(settings.Transcription.APIKey) != "" {
		return strings.TrimSpace(settings.Transcription.APIKey)
	}
	if settings.Embedding != nil && isOpenRouterURL(settings.Embedding.BaseURL) && strings.TrimSpace(settings.Embedding.APIKey) != "" {
		return strings.TrimSpace(settings.Embedding.APIKey)
	}
	if settings.Text != nil && isOpenRouterURL(settings.Text.BaseURL) && strings.TrimSpace(settings.Text.APIKey) != "" {
		return strings.TrimSpace(settings.Text.APIKey)
	}
	return ""
}

func (r *Registry) openRouterAttribution() (siteURL, appName string) {
	siteURL = strings.TrimSpace(os.Getenv("PCAS_PUBLIC_URL"))
	appName = DefaultOpenRouterAppName
	if r != nil {
		if settings, err := r.readSettings(); err == nil && settings.OpenRouter != nil {
			if s := strings.TrimSpace(settings.OpenRouter.SiteURL); s != "" {
				siteURL = s
			}
			if a := strings.TrimSpace(settings.OpenRouter.AppName); a != "" {
				appName = a
			}
		}
	}
	if siteURL == "" {
		siteURL = DefaultOpenRouterSiteURL
	}
	return siteURL, appName
}

func (r *Registry) applyOpenRouterHeaders(req *http.Request, baseURL string) {
	if !isOpenRouterURL(baseURL) {
		return
	}
	siteURL, appName := r.openRouterAttribution()
	req.Header.Set("HTTP-Referer", siteURL)
	req.Header.Set("X-Title", appName)
	req.Header.Set("X-OpenRouter-Title", appName)
	if sid := openRouterSessionID(req.Context()); sid != "" {
		req.Header.Set("x-session-id", sid)
	}
}

func (r *Registry) httpClient() *http.Client {
	if r != nil && r.HTTP != nil {
		return r.HTTP
	}
	return defaultProviderClient
}

func (r *Registry) openRouterMetadataClient(timeout time.Duration) *http.Client {
	// Keep custom injected transports (unit tests) intact; in production use
	// GuardedHTTPClient for dial-time DNS/private-IP SSRF protection.
	if r != nil && r.HTTP != nil && r.HTTP.Transport != nil {
		return r.HTTP
	}
	return connectors.GuardedHTTPClient(timeout, false)
}

var defaultProviderClient = &http.Client{
	Timeout: 30 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func validOpenRouterConfig(c OpenRouterConfig) bool {
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if isBlockedCloudEndpoint(u.Hostname()) {
		return false
	}
	if len(c.APIKey) > 8192 || strings.ContainsAny(c.APIKey, "\r\n") {
		return false
	}
	if len(c.SiteURL) > 300 || strings.ContainsAny(c.SiteURL, "\r\n") {
		return false
	}
	if c.SiteURL != "" {
		su, serr := url.Parse(c.SiteURL)
		if serr != nil || su.Host == "" || (su.Scheme != "http" && su.Scheme != "https") {
			return false
		}
	}
	if len(c.AppName) > 80 || strings.ContainsAny(c.AppName, "\r\n") {
		return false
	}
	return true
}

func (r *Registry) buildOpenRouterStatus(settings connectionFile) OpenRouterStatus {
	baseURL := DefaultOpenRouterBaseURL
	siteURL := strings.TrimSpace(os.Getenv("PCAS_PUBLIC_URL"))
	appName := DefaultOpenRouterAppName
	configured := false
	if settings.OpenRouter != nil {
		if b := strings.TrimSpace(settings.OpenRouter.BaseURL); b != "" {
			baseURL = b
		}
		if s := strings.TrimSpace(settings.OpenRouter.SiteURL); s != "" {
			siteURL = s
		}
		if a := strings.TrimSpace(settings.OpenRouter.AppName); a != "" {
			appName = a
		}
		configured = strings.TrimSpace(settings.OpenRouter.APIKey) != ""
	}
	if !configured && openRouterSharedKey(settings) != "" {
		configured = true
	}
	if siteURL == "" {
		siteURL = DefaultOpenRouterSiteURL
	}
	chatCount := 0
	for _, p := range r.providersFromSettings(settings) {
		if !p.Embedding && !p.Transcription && isOpenRouterURL(p.BaseURL) {
			chatCount++
		}
	}
	embUsing := false
	embModel := ""
	if emb, ok := r.Get(r.EmbeddingID()); ok && isOpenRouterURL(emb.BaseURL) && r.providerAvailable(emb) {
		embUsing = true
		embModel = emb.Model
	}
	trUsing := false
	trModel := ""
	if tr, ok := r.Get(r.TranscriptionID()); ok && isOpenRouterURL(tr.BaseURL) && r.providerAvailable(tr) {
		trUsing = true
		trModel = tr.Model
	}
	decision, status := decisionFromSettings(settings)
	return OpenRouterStatus{
		DecisionUsingOpenRouter:      status.Available && isOpenRouterURL(decision.BaseURL),
		DecisionModel:                decision.Model,
		Editable:                     r != nil && r.SettingsPath != "",
		Configured:                   configured,
		BaseURL:                      baseURL,
		SiteURL:                      siteURL,
		AppName:                      appName,
		ChatModelsCount:              chatCount,
		EmbeddingUsingOpenRouter:     embUsing,
		EmbeddingModel:               embModel,
		TranscriptionUsingOpenRouter: trUsing,
		TranscriptionModel:           trModel,
	}
}

// OpenRouterStatus returns the safe OpenRouter status and, when checkKey is
// true and a key is configured, queries OpenRouter's /key endpoint for live
// credit and limit telemetry.
func (r *Registry) OpenRouterStatus(ctx context.Context, checkKey bool) OpenRouterStatus {
	if r == nil {
		return OpenRouterStatus{BaseURL: DefaultOpenRouterBaseURL, SiteURL: DefaultOpenRouterSiteURL, AppName: DefaultOpenRouterAppName}
	}
	settings, err := r.readSettings()
	if err != nil {
		return OpenRouterStatus{Editable: r.SettingsPath != "", BaseURL: DefaultOpenRouterBaseURL, SiteURL: DefaultOpenRouterSiteURL, AppName: DefaultOpenRouterAppName}
	}
	out := r.buildOpenRouterStatus(settings)
	if !checkKey {
		return out
	}
	key := openRouterSharedKey(settings)
	if key == "" {
		return out
	}
	out.KeyChecked = true
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, strings.TrimRight(out.BaseURL, "/")+"/key", nil)
	if err != nil {
		out.KeyError = "密钥检测请求构造失败"
		return out
	}
	req.Header.Set("Authorization", "Bearer "+key)
	r.applyOpenRouterHeaders(req, out.BaseURL)
	resp, err := r.openRouterMetadataClient(8 * time.Second).Do(req)
	if err != nil {
		out.KeyError = "无法连接 OpenRouter，请检查网络或代理设置"
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		out.KeyError = fmt.Sprintf("OpenRouter 密钥鉴权失败（HTTP %d）", resp.StatusCode)
		return out
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		out.KeyError = fmt.Sprintf("OpenRouter 状态接口返回 HTTP %d", resp.StatusCode)
		return out
	}
	var payload struct {
		Data struct {
			Label          string   `json:"label"`
			IsFreeTier     bool     `json:"is_free_tier"`
			Limit          *float64 `json:"limit"`
			LimitRemaining *float64 `json:"limit_remaining"`
			Usage          float64  `json:"usage"`
			UsageDaily     float64  `json:"usage_daily"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		out.KeyError = "OpenRouter 密钥状态解析失败"
		return out
	}
	out.KeyValid = true
	out.KeyLabel = strings.TrimSpace(payload.Data.Label)
	out.IsFreeTier = payload.Data.IsFreeTier
	out.LimitUSD = payload.Data.Limit
	out.LimitRemainingUSD = payload.Data.LimitRemaining
	out.UsageUSD = payload.Data.Usage
	out.UsageDailyUSD = payload.Data.UsageDaily
	return out
}

// SaveOpenRouterConfig persists the master OpenRouter API key and attribution settings.
func (r *Registry) SaveOpenRouterConfig(cfg OpenRouterConfig) (OpenRouterStatus, error) {
	if r == nil || r.SettingsPath == "" {
		return OpenRouterStatus{}, memory.ErrUnavailable
	}
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultOpenRouterBaseURL
	}
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	cfg.SiteURL = strings.TrimSpace(cfg.SiteURL)
	cfg.AppName = strings.TrimSpace(cfg.AppName)
	if cfg.AppName == "" {
		cfg.AppName = DefaultOpenRouterAppName
	}
	if !validOpenRouterConfig(cfg) {
		return OpenRouterStatus{}, memory.ErrInvalid
	}

	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return OpenRouterStatus{}, err
	}
	prevKey := openRouterMasterKey(settings)
	if cfg.APIKey == "" {
		if settings.OpenRouter != nil && strings.TrimRight(settings.OpenRouter.BaseURL, "/") == cfg.BaseURL && settings.OpenRouter.APIKey != "" {
			cfg.APIKey = settings.OpenRouter.APIKey
		} else if isOpenRouterURL(cfg.BaseURL) {
			cfg.APIKey = openRouterSharedKey(settings)
		}
	}
	if cfg.APIKey == "" {
		return OpenRouterStatus{}, memory.ErrInvalid
	}
	saved := cfg
	settings.OpenRouter = &saved
	// Keep OpenRouter children dynamically bound to the master key instead of
	// holding stale copies of a rotated key.
	clearIfInherited := func(baseURL string, key *string) {
		if !isOpenRouterURL(baseURL) || *key == "" {
			return
		}
		if *key == prevKey || *key == cfg.APIKey {
			*key = ""
		}
	}
	if settings.Decision != nil {
		clearIfInherited(settings.Decision.BaseURL, &settings.Decision.APIKey)
	}
	if settings.Transcription != nil {
		clearIfInherited(settings.Transcription.BaseURL, &settings.Transcription.APIKey)
	}
	if settings.Text != nil {
		clearIfInherited(settings.Text.BaseURL, &settings.Text.APIKey)
	}
	if settings.Embedding != nil {
		clearIfInherited(settings.Embedding.BaseURL, &settings.Embedding.APIKey)
	}
	for i := range settings.Pool {
		clearIfInherited(settings.Pool[i].BaseURL, &settings.Pool[i].APIKey)
	}
	if err := r.writeSettings(settings); err != nil {
		return OpenRouterStatus{}, err
	}
	return r.buildOpenRouterStatus(settings), nil
}

// DeleteOpenRouterConfig clears the dedicated OpenRouter master key entry.
func (r *Registry) DeleteOpenRouterConfig() (OpenRouterStatus, error) {
	if r == nil || r.SettingsPath == "" {
		return OpenRouterStatus{}, memory.ErrUnavailable
	}
	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return OpenRouterStatus{}, err
	}
	settings.OpenRouter = nil
	if err := r.writeSettings(settings); err != nil {
		return OpenRouterStatus{}, err
	}
	return r.buildOpenRouterStatus(settings), nil
}

func parsePriceFloat(raw any) float64 {
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return 0
		}
		return v
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
			return 0
		}
		return f
	default:
		return 0
	}
}

func roundPrice(v float64) float64 {
	if v <= 0 {
		return 0
	}
	if v < 0.01 {
		return math.Round(v*100000) / 100000
	}
	if v < 0.1 {
		return math.Round(v*10000) / 10000
	}
	return math.Round(v*1000) / 1000
}

func openRouterSTTPriceEstimateUSDPerMin(modelID string) float64 {
	id := strings.ToLower(strings.TrimSpace(modelID))
	switch {
	case strings.Contains(id, "qwen-audio-3.1-asr"), strings.Contains(id, "qwen3-asr"):
		return 0.0015
	case strings.Contains(id, "whisper-large-v3-turbo"), strings.Contains(id, "transcribe-2-nano"):
		return 0.002
	case strings.Contains(id, "gpt-4o-mini-transcribe"), strings.Contains(id, "voxtral-mini"):
		return 0.003
	case strings.Contains(id, "nova-3"), strings.Contains(id, "whisper-1"), strings.Contains(id, "whisper-large-v3"):
		return 0.006
	case strings.Contains(id, "gemini"), strings.Contains(id, "gpt-4o-transcribe"), strings.Contains(id, "gpt-transcribe"), strings.Contains(id, "scribe"), strings.Contains(id, "transcribe-2"):
		return 0.007
	default:
		return 0.004
	}
}

func isRecommendedOpenRouterSTT(modelID string) bool {
	switch strings.ToLower(strings.TrimSpace(modelID)) {
	case "qwen/qwen-audio-3.1-asr-flash",
		"qwen/qwen-audio-3.1-asr-flash-filetrans",
		"openai/gpt-4o-mini-transcribe",
		"openai/whisper-large-v3-turbo",
		"google/gemini-3.5-transcribe",
		"mistralai/voxtral-mini-transcribe-3-0",
		"deepgram/nova-3",
		"elevenlabs/scribe-v2",
		"cohere/transcribe-2":
		return true
	default:
		return false
	}
}

func openRouterSTTRank(modelID string) int {
	switch strings.ToLower(strings.TrimSpace(modelID)) {
	case "qwen/qwen-audio-3.1-asr-flash":
		return 0
	case "qwen/qwen-audio-3.1-asr-flash-filetrans":
		return 1
	case "openai/gpt-4o-mini-transcribe":
		return 2
	case "openai/whisper-large-v3-turbo":
		return 3
	case "google/gemini-3.5-transcribe":
		return 4
	case "cohere/transcribe-2":
		return 5
	case "mistralai/voxtral-mini-transcribe-3-0":
		return 6
	case "deepgram/nova-3":
		return 7
	case "elevenlabs/scribe-v2":
		return 8
	default:
		return 100
	}
}

func isRecommendedOpenRouterEmbedding(modelID string) bool {
	switch strings.ToLower(strings.TrimSpace(modelID)) {
	case "qwen/qwen3-embedding-8b",
		"openai/text-embedding-3-small",
		"openai/text-embedding-3-large",
		"baai/bge-m3",
		"cohere/embed-multilingual-v3.0",
		"google/gemini-embedding-001",
		"nvidia/nemotron-3.5-embed-8b:free":
		return true
	default:
		return false
	}
}

func openRouterEmbeddingRank(modelID string) int {
	switch strings.ToLower(strings.TrimSpace(modelID)) {
	case "qwen/qwen3-embedding-8b":
		return 0
	case "openai/text-embedding-3-small":
		return 1
	case "baai/bge-m3":
		return 2
	case "nvidia/nemotron-3.5-embed-8b:free":
		return 3
	case "cohere/embed-multilingual-v3.0":
		return 4
	case "google/gemini-embedding-001":
		return 5
	case "openai/text-embedding-3-large":
		return 6
	default:
		return 100
	}
}

// OpenRouterCatalog fetches (with 15-minute in-memory caching) and filters
// OpenRouter's live chat, embedding, or speech-to-text model catalog.
func (r *Registry) OpenRouterCatalog(ctx context.Context, kind, query string, limit int) (OpenRouterCatalogResult, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "" {
		kind = "chat"
	}
	var endpoint string
	switch kind {
	case "chat":
		endpoint = "/models"
	case "embedding":
		endpoint = "/embeddings/models"
	case "transcription":
		endpoint = "/audio/transcriptions/models"
	default:
		return OpenRouterCatalogResult{}, memory.ErrInvalid
	}
	if limit <= 0 {
		limit = 60
	}
	if limit > 200 {
		limit = 200
	}

	baseURL := DefaultOpenRouterBaseURL
	apiKey := ""
	if r != nil {
		if settings, err := r.readSettings(); err == nil {
			if settings.OpenRouter != nil && strings.TrimSpace(settings.OpenRouter.BaseURL) != "" {
				baseURL = strings.TrimRight(strings.TrimSpace(settings.OpenRouter.BaseURL), "/")
			}
			apiKey = openRouterSharedKey(settings)
		}
	}

	cacheKey := baseURL + "|" + kind
	var items []OpenRouterCatalogItem
	var updatedAt time.Time
	cached := false

	if r != nil {
		r.catalogMu.Lock()
		if r.catalogCache != nil {
			if entry, ok := r.catalogCache[cacheKey]; ok && time.Since(entry.fetchedAt) < openRouterCatalogTTL {
				items = entry.items
				updatedAt = entry.fetchedAt
				cached = true
			}
		}
		r.catalogMu.Unlock()
	}

	if !cached {
		fetched, err := r.fetchOpenRouterCatalog(ctx, baseURL, endpoint, kind, apiKey)
		if err != nil {
			if r != nil {
				r.catalogMu.Lock()
				if entry, ok := r.catalogCache[cacheKey]; ok && len(entry.items) > 0 {
					items = entry.items
					updatedAt = entry.fetchedAt
					cached = true
				}
				r.catalogMu.Unlock()
			}
			if !cached {
				return OpenRouterCatalogResult{}, err
			}
		} else {
			items = fetched
			updatedAt = time.Now().UTC()
			if r != nil {
				r.catalogMu.Lock()
				if r.catalogCache == nil {
					r.catalogCache = map[string]openRouterCatalogCache{}
				}
				r.catalogCache[cacheKey] = openRouterCatalogCache{fetchedAt: updatedAt, items: items}
				r.catalogMu.Unlock()
			}
		}
	}

	q := strings.ToLower(strings.TrimSpace(query))
	tokens := strings.Fields(q)
	filtered := make([]OpenRouterCatalogItem, 0, min(limit, len(items)))
	total := 0
	for _, item := range items {
		if len(tokens) > 0 {
			hay := strings.ToLower(item.ID + " " + item.Name + " " + item.Description + " " + strings.Join(item.Providers, " "))
			if item.Free {
				hay += " free 免费"
			}
			if item.Vision {
				hay += " vision 视觉"
			}
			if item.AudioInput {
				hay += " audio 语音"
			}
			if item.Reasoning {
				hay += " reasoning 推理"
			}
			matched := true
			for _, tok := range tokens {
				if !strings.Contains(hay, tok) {
					matched = false
					break
				}
			}
			if !matched {
				continue
			}
		}
		total++
		if len(filtered) < limit {
			filtered = append(filtered, item)
		}
	}

	return OpenRouterCatalogResult{
		Kind:      kind,
		Total:     total,
		Cached:    cached,
		UpdatedAt: updatedAt,
		Items:     filtered,
	}, nil
}

func (r *Registry) fetchOpenRouterCatalog(ctx context.Context, baseURL, endpoint, kind, apiKey string) ([]OpenRouterCatalogItem, error) {
	fetchCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, strings.TrimRight(baseURL, "/")+endpoint, nil)
	if err != nil {
		return nil, err
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	r.applyOpenRouterHeaders(req, baseURL)
	resp, err := r.openRouterMetadataClient(12 * time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("无法获取 OpenRouter 模型目录，请检查网络连接")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("OpenRouter 模型目录返回 HTTP %d", resp.StatusCode)
	}

	var raw struct {
		Data []struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			Description   string `json:"description"`
			ContextLength int    `json:"context_length"`
			Architecture  *struct {
				InputModalities  []string `json:"input_modalities"`
				OutputModalities []string `json:"output_modalities"`
			} `json:"architecture"`
			Pricing             map[string]any `json:"pricing"`
			SupportedParameters []string       `json:"supported_parameters"`
			Endpoints           []struct {
				ProviderName string `json:"provider_name"`
			} `json:"endpoints"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 12<<20)).Decode(&raw); err != nil {
		return nil, fmt.Errorf("OpenRouter 模型目录解析失败")
	}

	items := make([]OpenRouterCatalogItem, 0, len(raw.Data))
	for _, m := range raw.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = id
		}
		desc := strings.TrimSpace(m.Description)
		if runes := []rune(desc); len(runes) > 160 {
			desc = string(runes[:160]) + "…"
		}
		inPerTok := parsePriceFloat(m.Pricing["prompt"])
		outPerTok := parsePriceFloat(m.Pricing["completion"])
		inUSD := roundPrice(inPerTok * 1e6)
		outUSD := roundPrice(outPerTok * 1e6)
		isFree := strings.HasSuffix(strings.ToLower(id), ":free") || (inPerTok == 0 && outPerTok == 0 && kind != "transcription")

		item := OpenRouterCatalogItem{
			ID:             id,
			Name:           name,
			Description:    desc,
			Kind:           kind,
			ContextLength:  m.ContextLength,
			InputUSDPer1M:  inUSD,
			OutputUSDPer1M: outUSD,
			Free:           isFree,
		}

		if kind == "transcription" {
			item.AudioInput = true
			item.AudioUSDPerMin = openRouterSTTPriceEstimateUSDPerMin(id)
			item.Recommended = isRecommendedOpenRouterSTT(id)
			seenProv := map[string]bool{}
			for _, ep := range m.Endpoints {
				pn := strings.TrimSpace(ep.ProviderName)
				if pn != "" && !seenProv[pn] {
					seenProv[pn] = true
					item.Providers = append(item.Providers, pn)
				}
			}
		} else if kind == "embedding" {
			item.OutputUSDPer1M = 0
			item.Recommended = isRecommendedOpenRouterEmbedding(id)
		} else {
			if m.Architecture != nil {
				for _, mod := range m.Architecture.InputModalities {
					switch strings.ToLower(mod) {
					case "image":
						item.Vision = true
					case "audio":
						item.AudioInput = true
					}
				}
			}
			for _, sp := range m.SupportedParameters {
				if strings.EqualFold(sp, "reasoning") || strings.EqualFold(sp, "include_reasoning") {
					item.Reasoning = true
					break
				}
			}
			lowID := strings.ToLower(id)
			item.Search = strings.HasSuffix(lowID, ":online") || strings.HasPrefix(lowID, "perplexity/") || parsePriceFloat(m.Pricing["web_search"]) > 0
			item.Tier = inferProviderTier(Provider{Model: id})
			if item.Reasoning && item.Tier == "balanced" {
				item.Tier = "reasoning"
			}
		}
		items = append(items, item)
	}

	switch kind {
	case "transcription":
		sort.SliceStable(items, func(i, j int) bool {
			ri, rj := openRouterSTTRank(items[i].ID), openRouterSTTRank(items[j].ID)
			if ri != rj {
				return ri < rj
			}
			return items[i].ID < items[j].ID
		})
	case "embedding":
		sort.SliceStable(items, func(i, j int) bool {
			ri, rj := openRouterEmbeddingRank(items[i].ID), openRouterEmbeddingRank(items[j].ID)
			if ri != rj {
				return ri < rj
			}
			return items[i].ID < items[j].ID
		})
	}
	return items, nil
}

// ErrOpenRouterNotConfigured indicates no OpenRouter API key is saved.
var ErrOpenRouterNotConfigured = errors.New("openrouter_not_configured")
