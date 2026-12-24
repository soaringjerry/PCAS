// Package ai adapts model providers without exposing credentials to clients or
// making their response formats part of canonical memory.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/ai/siwc"
	"github.com/soaringjerry/PCAS/internal/memory"
)

type Provider struct {
	apiKey               string
	managed              bool
	EmbeddingQueryPrefix string  `json:"embedding_query_prefix,omitempty"`
	ID                   string  `json:"id"`
	Name                 string  `json:"name"`
	Protocol             string  `json:"protocol"` // openai, responses, anthropic, codex
	BaseURL              string  `json:"base_url,omitempty"`
	KeyEnv               string  `json:"key_env,omitempty"`
	Model                string  `json:"model"`
	InputPerMillion      float64 `json:"input_usd_per_million"`
	OutputPerMillion     float64 `json:"output_usd_per_million"`
	MaxOutput            int     `json:"max_output_tokens"`
	Embedding            bool    `json:"embedding,omitempty"`
	CostMode             string  `json:"cost_mode,omitempty"` // free must be explicitly configured
	Transcription        bool    `json:"transcription,omitempty"`
	AudioPerMinute       float64 `json:"audio_usd_per_minute,omitempty"`
	Language             string  `json:"language,omitempty"`
	Tier                 string  `json:"tier,omitempty"` // fast, balanced, reasoning, local
	Local                bool    `json:"local,omitempty"`
	Uncensored           bool    `json:"uncensored,omitempty"`
	Vision               bool    `json:"vision,omitempty"`
	Search               bool    `json:"search,omitempty"`
	Disabled             bool    `json:"disabled,omitempty"`
}

func (p *Provider) UnmarshalJSON(data []byte) error {
	type alias struct {
		EmbeddingQueryPrefix string   `json:"embedding_query_prefix,omitempty"`
		ID                   string   `json:"id"`
		Name                 string   `json:"name"`
		Protocol             string   `json:"protocol"`
		BaseURL              string   `json:"base_url,omitempty"`
		KeyEnv               string   `json:"key_env,omitempty"`
		Model                string   `json:"model"`
		InputUSD             *float64 `json:"input_usd_per_million"`
		OutputUSD            *float64 `json:"output_usd_per_million"`
		AudioUSD             *float64 `json:"audio_usd_per_minute"`
		InputCNY             *float64 `json:"input_cny_per_million"`
		OutputCNY            *float64 `json:"output_cny_per_million"`
		AudioCNY             *float64 `json:"audio_cny_per_minute"`
		MaxOutput            int      `json:"max_output_tokens"`
		Embedding            bool     `json:"embedding,omitempty"`
		CostMode             string   `json:"cost_mode,omitempty"`
		Transcription        bool     `json:"transcription,omitempty"`
		Language             string   `json:"language,omitempty"`
		Tier                 string   `json:"tier,omitempty"`
		Local                bool     `json:"local,omitempty"`
		Uncensored           bool     `json:"uncensored,omitempty"`
		Vision               bool     `json:"vision,omitempty"`
		Search               bool     `json:"search,omitempty"`
		Disabled             bool     `json:"disabled,omitempty"`
	}
	var raw alias
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	p.EmbeddingQueryPrefix = raw.EmbeddingQueryPrefix
	p.ID = raw.ID
	p.Name = raw.Name
	p.Protocol = raw.Protocol
	p.BaseURL = raw.BaseURL
	p.KeyEnv = raw.KeyEnv
	p.Model = raw.Model
	p.MaxOutput = raw.MaxOutput
	p.Embedding = raw.Embedding
	p.CostMode = raw.CostMode
	p.Transcription = raw.Transcription
	p.Language = raw.Language
	p.Tier = raw.Tier
	p.Local = raw.Local
	p.Uncensored = raw.Uncensored
	p.Vision = raw.Vision
	p.Search = raw.Search
	p.Disabled = raw.Disabled
	if raw.InputUSD != nil {
		p.InputPerMillion = *raw.InputUSD
	} else if raw.InputCNY != nil {
		p.InputPerMillion = *raw.InputCNY
	}
	if raw.OutputUSD != nil {
		p.OutputPerMillion = *raw.OutputUSD
	} else if raw.OutputCNY != nil {
		p.OutputPerMillion = *raw.OutputCNY
	}
	if raw.AudioUSD != nil {
		p.AudioPerMinute = *raw.AudioUSD
	} else if raw.AudioCNY != nil {
		p.AudioPerMinute = *raw.AudioCNY
	}
	return nil
}

type Configuration struct {
	JEVShadowProvider string     `json:"jevShadowProvider,omitempty"`
	JEVCanaryPercent  int        `json:"jevCanaryPercent,omitempty"`
	Providers         []Provider `json:"providers"`
	Extraction        string     `json:"extraction_provider"`
	Embedding         string     `json:"embedding_provider"`
	Transcription     string     `json:"transcription_provider"`
}
type Result struct {
	DurationMS        *int64 // nil means no invocation was made or duration is unknown.
	Text              string
	Searches          []string
	ToolTraces        []ToolTrace
	RoundUsages       []RoundUsage
	RoundTranscripts  []RoundTranscript
	Cost              float64
	CacheSavings      float64
	InputTokens       int
	CachedInputTokens int
	CacheWriteTokens  int
	OutputTokens      int
	InputEstimated    bool
	OutputEstimated   bool
	CostEstimated     bool
}
type Registry struct {
	SettingsPath               string
	settingsMu                 sync.Mutex
	catalogMu                  sync.Mutex
	catalogCache               map[string]openRouterCatalogCache
	ReloadSubscription         bool // Force-close Codex after every call (used by process-reaping tests).
	ReloadSubscriptionOnChange bool // Restart Codex only when auth.json changes on disk or auth fails.
	BackgroundPacing           bool // Enable proactive quota headroom & gentle spacing for background calls.
	Config                     Configuration
	HTTP                       *http.Client
	Codex                      *Codex
	ChatGPT                    *siwc.Manager
	limiterOnce                sync.Once
	limiter                    *rateLimiter
}

func Load(path string, codex *Codex, direct ...*siwc.Manager) (*Registry, error) {
	r := &Registry{SettingsPath: os.Getenv("PCAS_MODEL_SETTINGS_FILE"), HTTP: &http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, Codex: codex}
	if len(direct) > 0 {
		r.ChatGPT = direct[0]
	}
	if path != "" {
		file, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("cannot open PCAS_MODELS_FILE")
		}
		defer file.Close()
		decoder := json.NewDecoder(io.LimitReader(file, 1<<20))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&r.Config); err != nil {
			return nil, fmt.Errorf("invalid model configuration: %w", err)
		}
	}
	seen := map[string]bool{}
	for i := range r.Config.Providers {
		p := &r.Config.Providers[i]
		if p.ID == "" || p.ID == "manual" || p.ID == decisionID || seen[p.ID] || p.Name == "" || p.Model == "" {
			return nil, fmt.Errorf("model provider requires unique id, name and model")
		}
		seen[p.ID] = true
		if p.MaxOutput == 0 {
			p.MaxOutput = 4096
		}
		if p.MaxOutput < 1 || p.MaxOutput > 65536 {
			return nil, fmt.Errorf("invalid max_output_tokens")
		}
		if p.InputPerMillion < 0 || p.OutputPerMillion < 0 || p.AudioPerMinute < 0 || math.IsNaN(p.InputPerMillion+p.OutputPerMillion+p.AudioPerMinute) || math.IsInf(p.InputPerMillion+p.OutputPerMillion+p.AudioPerMinute, 0) {
			return nil, fmt.Errorf("invalid model prices")
		}
		if p.Embedding && p.Transcription {
			return nil, fmt.Errorf("provider roles must be separate")
		}
		if p.Protocol == "gemini" && !p.Embedding {
			return nil, fmt.Errorf("gemini requires an embedding provider")
		}
		if (p.Embedding || p.Transcription) && p.Protocol != "openai" && p.Protocol != "gemini" {
			return nil, fmt.Errorf("unsupported embedding or transcription protocol")
		}
		if p.Transcription && p.AudioPerMinute == 0 && p.CostMode != "free" {
			return nil, fmt.Errorf("configure audio_usd_per_minute or cost_mode=free")
		}
		switch p.Protocol {
		case "openai", "responses", "anthropic", "gemini":
			if p.Protocol == "gemini" && p.BaseURL == "" {
				p.BaseURL = "https://generativelanguage.googleapis.com/v1beta"
			}
			if p.InputPerMillion+p.OutputPerMillion+p.AudioPerMinute == 0 && p.CostMode != "free" {
				return nil, fmt.Errorf("configure provider prices or explicitly set cost_mode=free")
			}
			u, err := url.Parse(p.BaseURL)
			if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return nil, fmt.Errorf("invalid provider base_url")
			}
		case "codex":
			if p.Embedding || p.Transcription {
				return nil, fmt.Errorf("ChatGPT subscription does not provide embeddings")
			}
		default:
			return nil, fmt.Errorf("unsupported provider protocol %q", p.Protocol)
		}
	}
	if err := r.validateJEV(); err != nil {
		return nil, err
	}
	if codex != nil && !seen["chatgpt"] {
		r.Config.Providers = append(r.Config.Providers, Provider{ID: "chatgpt", Name: "ChatGPT · Codex 登录", Protocol: "codex", Model: "gpt-6.1-sol", MaxOutput: 4096})
	}
	if r.ChatGPT != nil {
		if seen["chatgpt-direct"] {
			return nil, fmt.Errorf("chatgpt-direct is reserved for Sign in with ChatGPT")
		}
		directModel := strings.TrimSpace(r.ChatGPT.ActiveModel())
		if directModel == "" {
			directModel = "gpt-6.1-sol"
		}
		r.Config.Providers = append(r.Config.Providers, Provider{ID: "chatgpt-direct", Name: "ChatGPT · 套餐授权", Protocol: "siwc", Model: directModel, MaxOutput: 4096})
	}
	for _, id := range []string{r.Config.Extraction, r.Config.Embedding, r.Config.Transcription} {
		if id != "" {
			if id == r.Config.Extraction && id == "chatgpt" && codex == nil && r.ChatGPT != nil {
				continue
			}
			if _, ok := r.Get(id); !ok {
				return nil, fmt.Errorf("unknown provider reference")
			}
		}
	}
	if p, ok := r.Get(r.Config.Extraction); ok && (p.Embedding || p.Transcription) {
		return nil, fmt.Errorf("extraction requires a text generation provider")
	}
	if p, ok := r.Get(r.Config.Embedding); ok && !p.Embedding {
		return nil, fmt.Errorf("embedding provider requires the embedding role")
	}
	if p, ok := r.Get(r.Config.Transcription); ok && (!p.Transcription || p.Protocol != "openai" || p.AudioPerMinute < 0) {
		return nil, fmt.Errorf("invalid transcription provider")
	}
	return r, nil
}
func (r *Registry) Get(id string) (Provider, bool) {
	if r != nil {
		if id == decisionID {
			return r.DecisionProvider()
		}
		for _, p := range r.Providers() {
			if p.ID == id {
				return p, true
			}
		}
	}
	return Provider{}, false
}
func (r *Registry) Available(id string) bool {
	p, ok := r.Get(id)
	if !ok {
		return false
	}
	return r.providerAvailable(p)
}

func (r *Registry) providerAvailable(p Provider) bool {
	if p.Disabled {
		return false
	}
	if p.Protocol == "siwc" {
		return r.ChatGPT != nil && r.ChatGPT.Available()
	}
	if p.managed {
		if p.Local {
			return true
		}
		return p.apiKey != ""
	}
	return (p.Protocol == "codex" && r.Codex != nil) || (p.Protocol != "codex" && (p.KeyEnv == "" || os.Getenv(p.KeyEnv) != ""))
}

// Keep legacy provider IDs intact. Only the implicit subscription default moves
// after the direct account has passed the complete live lifecycle verification.
func (r *Registry) ExtractionID() string {
	if r == nil {
		return ""
	}
	if settings, err := r.readSettings(); err == nil {
		if settings.Routing != nil {
			if settings.Routing.AutoEnabled {
				if dec := r.SelectProvider(SelectionRequest{Role: "background"}); dec.ProviderID != "" {
					return dec.ProviderID
				}
			} else if bg := strings.TrimSpace(settings.Routing.BackgroundProvider); bg != "" && bg != "auto" && r.Available(bg) {
				return bg
			}
		}
		if settings.Text != nil && settings.Text.Default && r.Available("openai-api") {
			return "openai-api"
		}
	}
	p, exists := r.Get(r.Config.Extraction)
	subscriptionDefault := r.Config.Extraction == "" || r.Config.Extraction == "chatgpt" && (!exists || p.Protocol == "codex")
	if subscriptionDefault && r.ChatGPT != nil && r.ChatGPT.DefaultReady() {
		return "chatgpt-direct"
	}
	return r.Config.Extraction
}

// Subscription channels have no per-request invoice. These conservative internal
// accounting rates keep the owner's daily cap effective; they are not prices.
func (p Provider) accountingRates() (float64, float64, bool) {
	if (p.Protocol == "codex" || p.Protocol == "siwc") && p.InputPerMillion+p.OutputPerMillion == 0 {
		return 3, 12, true
	}
	if p.CostMode == "free" && p.InputPerMillion+p.OutputPerMillion == 0 {
		return 0, 0, false
	}
	return p.InputPerMillion, p.OutputPerMillion, p.Protocol == "codex" || p.Protocol == "siwc"
}
func (p Provider) Reserve(input string) float64 {
	in, out, _ := p.accountingRates()
	// Estimate input tokens from rune count (avoiding 3x UTF-8 byte inflation
	// on CJK text) plus protocol framing overhead, and reserve a realistic
	// output budget instead of assuming every call saturates MaxOutput.
	framing := 512
	if p.Protocol == "codex" || p.Protocol == "siwc" {
		framing = 4096
	}
	estInput := utf8.RuneCountInString(input) + framing
	estOutput := min(p.MaxOutput, 4096)
	if estOutput > 1024 {
		estOutput = max(1024, estOutput/4)
	}
	return (float64(estInput)*in + float64(estOutput)*out) / 1e6
}

// cachePricingFactors returns the input-rate multiplier for cached reads and
// cache writes. Anthropic discounts cache reads by 90% (0.10x) and charges
// 1.25x for cache creation; OpenAI/Responses/Codex discount cached reads by 75%
// (0.25x) with 1.0x writes.
func (p Provider) cachePricingFactors() (readFactor, writeFactor float64) {
	if p.Protocol == "anthropic" || (isOpenRouterURL(p.BaseURL) && strings.HasPrefix(strings.ToLower(p.Model), "anthropic/")) {
		return 0.10, 1.25
	}
	return 0.25, 1.0
}

func (p Provider) account(result Result, input string, image *Image) Result {
	if result.InputTokens < 0 {
		result.InputTokens = 0
	}
	if result.OutputTokens < 0 {
		result.OutputTokens = 0
	}
	if result.CachedInputTokens < 0 {
		result.CachedInputTokens = 0
	}
	if result.CacheWriteTokens < 0 {
		result.CacheWriteTokens = 0
	}
	if result.InputTokens == 0 {
		result.InputTokens = len([]rune(input))
		if image != nil {
			result.InputTokens += len(image.DataURL())
		}
		result.InputEstimated = true
	}
	if result.OutputTokens == 0 {
		result.OutputTokens = len([]rune(result.Text))
		result.OutputEstimated = true
	}
	if result.CachedInputTokens > result.InputTokens {
		result.CachedInputTokens = result.InputTokens
	}
	remaining := result.InputTokens - result.CachedInputTokens
	if result.CacheWriteTokens > remaining {
		result.CacheWriteTokens = remaining
	}
	uncached := result.InputTokens - result.CachedInputTokens - result.CacheWriteTokens
	in, out, estimate := p.accountingRates()
	readFactor, writeFactor := p.cachePricingFactors()
	inputWeighted := float64(uncached)*in + float64(result.CachedInputTokens)*in*readFactor + float64(result.CacheWriteTokens)*in*writeFactor
	savings := (float64(result.InputTokens)*in - inputWeighted) / 1e6
	if savings < 0 {
		savings = 0
	}
	result.CacheSavings = savings
	result.Cost = (inputWeighted + float64(result.OutputTokens)*out) / 1e6
	result.CostEstimated = estimate || in+out > 0 && (result.InputEstimated || result.OutputEstimated)
	return result
}

func (p Provider) accountWithError(result Result, input string, image *Image, err error) Result {
	// An upstream rate-limit rejection (HTTP 429 / quota limit) that returned
	// zero usage was rejected before inference: do not fabricate phantom token
	// counts or cost in model_usage.
	if err != nil && IsRateLimited(err) && result.InputTokens == 0 && result.OutputTokens == 0 {
		result.Cost = 0
		result.CacheSavings = 0
		result.InputEstimated = false
		result.OutputEstimated = false
		result.CostEstimated = false
		return result
	}
	return p.account(result, input, image)
}

func isCodexAuthError(err error) bool {
	var codexErr *CodexError
	if !errors.As(err, &codexErr) {
		return false
	}
	switch codexErr.Category {
	case "unauthorized", "sign_in_required", "refresh_token_reused", "refresh_token_expired", "refresh_token_invalidated":
		return true
	}
	return false
}

func (r *Registry) finishCodexCall(err error) {
	if r.Codex == nil {
		return
	}
	if r.ReloadSubscription {
		r.Codex.Close()
		return
	}
	if isCodexAuthError(err) {
		r.Codex.Close()
	}
}

func (r *Registry) prepareCodexCall() {
	if r.ReloadSubscriptionOnChange && !r.ReloadSubscription && r.Codex != nil {
		r.Codex.RefreshAuthIfChanged()
	}
}

// GenerateWithSearch is Generate with web search where the provider offers it
// (the ChatGPT subscription through Codex); other providers answer offline.
func (r *Registry) GenerateWithSearch(ctx context.Context, id, system, prompt string) (Result, error) {
	return r.GenerateWithSearchSchema(ctx, id, system, prompt, nil)
}

// GenerateWithSearchSchema uses Codex's turn-scoped structured output. Other
// providers retain their existing generation request and instruction format.
func (r *Registry) GenerateWithSearchSchema(ctx context.Context, id, system, prompt string, schema json.RawMessage) (outcome Result, callErr error) {
	p, ok := r.Get(id)
	if !ok || p.Protocol != "codex" || !r.providerAvailable(p) {
		return r.Generate(ctx, id, system, prompt)
	}
	defer measureInvocation(ctx, &outcome)()
	r.prepareCodexCall()
	result, err := r.Codex.generateResult(ctx, p.Model, system, prompt, true, schema, nil)
	r.finishCodexCall(err)
	return p.accountWithError(result, system+prompt, nil, err), err
}

// GenerateSchema keeps readers and selfchecks on the supplied context only.
func (r *Registry) GenerateSchema(ctx context.Context, id, system, prompt string, schema json.RawMessage) (outcome Result, callErr error) {
	p, ok := r.Get(id)
	if !ok || p.Protocol != "codex" || !r.providerAvailable(p) {
		return r.Generate(ctx, id, system, prompt)
	}
	defer measureInvocation(ctx, &outcome)()
	r.prepareCodexCall()
	result, err := r.Codex.generateResult(ctx, p.Model, system, prompt, false, schema, nil)
	r.finishCodexCall(err)
	return p.accountWithError(result, system+prompt, nil, err), err
}

func (r *Registry) Generate(ctx context.Context, id, system, prompt string) (Result, error) {
	return r.generate(ctx, id, system, prompt, nil)
}
func (r *Registry) generate(ctx context.Context, id, system, prompt string, image *Image) (Result, error) {
	p, ok := r.Get(id)
	if !ok {
		return Result{}, memory.ErrUnavailable
	}
	return r.generateProvider(ctx, p, system, prompt, image)
}

// GenerateProvider uses the gateway's selected provider snapshot. Settings
// changes during reservation cannot change the recorded model or its rates.
func (r *Registry) GenerateProvider(ctx context.Context, p Provider, system, prompt string, modes ...GenerationMode) (outcome Result, callErr error) {
	if len(modes) > 1 {
		return Result{}, memory.ErrInvalid
	}
	var mode GenerationMode
	if len(modes) == 1 {
		mode = modes[0]
	}
	if err := r.CheckGeneration(p, mode); err != nil {
		return Result{}, err
	}
	if r.shouldUseToolLoop(p, mode) {
		return r.generateWithTools(ctx, p, system, prompt, mode)
	}
	if p.Protocol == DecisionProtocol {
		return Result{}, memory.ErrUnavailable
	}
	if (!mode.Search && len(mode.Schema) == 0) || (p.Protocol != "codex" && p.Search && len(mode.Schema) == 0) {
		return r.generateProviderWithCache(ctx, p, system, prompt, nil, mode)
	}
	defer measureInvocation(ctx, &outcome)()
	r.prepareCodexCall()
	codexCtx := ctx
	if mode.OnTextDelta != nil {
		mode.OnTextDelta(TextDelta{Round: 0, Reset: true})
		codexCtx = withCodexDelta(ctx, func(d string) { mode.OnTextDelta(TextDelta{Round: 0, Delta: d}) })
	}
	result, err := r.Codex.generateResult(codexCtx, p.Model, system, prompt, mode.Search, mode.Schema, nil)
	r.finishCodexCall(err)
	return p.accountWithError(result, system+prompt, nil, err), err
}

func (r *Registry) generateProvider(ctx context.Context, p Provider, system, prompt string, image *Image) (outcome Result, callErr error) {
	return r.generateProviderWithCache(ctx, p, system, prompt, image, GenerationMode{})
}

func (r *Registry) generateProviderWithCache(ctx context.Context, p Provider, system, prompt string, image *Image, mode GenerationMode) (outcome Result, callErr error) {
	if !r.providerAvailable(p) || p.Embedding || p.Transcription {
		return Result{}, memory.ErrUnavailable
	}
	defer measureInvocation(ctx, &outcome)()
	if p.Protocol == DecisionProtocol {
		return Result{}, memory.ErrUnavailable
	}
	if p.Protocol == "siwc" {
		var result siwc.Result
		var err error
		siwcCtx := ctx
		if mode.OnTextDelta != nil {
			mode.OnTextDelta(TextDelta{Round: 0, Reset: true})
			siwcCtx = siwc.WithDelta(ctx, func(d string) { mode.OnTextDelta(TextDelta{Round: 0, Delta: d}) })
		}
		if image != nil {
			result, err = r.ChatGPT.Vision(siwcCtx, p.Model, prompt, image.DataURL())
		} else {
			result, err = r.ChatGPT.Generate(siwcCtx, p.Model, system, prompt)
		}
		return p.accountWithError(Result{Text: result.Text, InputTokens: result.InputTokens, OutputTokens: result.OutputTokens}, system+prompt, image, err), err
	}
	if p.Protocol == "codex" {
		r.prepareCodexCall()
		codexCtx := ctx
		if mode.OnTextDelta != nil {
			mode.OnTextDelta(TextDelta{Round: 0, Reset: true})
			codexCtx = withCodexDelta(ctx, func(d string) { mode.OnTextDelta(TextDelta{Round: 0, Delta: d}) })
		}
		result, err := r.Codex.generateResult(codexCtx, p.Model, system, prompt, false, nil, image)
		r.finishCodexCall(err)
		return p.accountWithError(result, system+prompt, image, err), err
	}

	first, err := r.generateHTTP(ctx, p, system, prompt, image, mode)
	if empty, ok := err.(noTextError); ok && IsOutputLimit(empty.reason) && p.MaxOutput > 0 && p.MaxOutput < defaultGenerationLimit && ctx.Err() == nil {
		p.MaxOutput = synthesisLimit(p.MaxOutput)
		retry, err := r.generateHTTP(ctx, p, system, prompt, image, mode)
		retry.addUsage(first)
		return retry, err
	}
	return first, err
}

func (r *Registry) generateHTTP(ctx context.Context, p Provider, system, prompt string, image *Image, mode GenerationMode) (Result, error) {
	isOR := isOpenRouterURL(p.BaseURL)
	path := "/chat/completions"
	var sysMsgContent any = system
	var userMsgContent any = prompt
	passiveTools := mode.Tools
	if mode.Execute != nil {
		passiveTools = nil
	}
	if isOR && p.Protocol == "openai" && isOpenRouterCacheableModel(p.Model) {
		sysMsgContent, userMsgContent, _ = p.cacheContents(system, prompt, passiveTools, mode, image)
	}
	body := map[string]any{
		"model":                 p.Model,
		"messages":              []any{map[string]any{"role": "system", "content": sysMsgContent}, map[string]any{"role": "user", "content": userMsgContent}},
		"max_completion_tokens": p.MaxOutput,
		"stream":                false,
	}
	if len(passiveTools) > 0 && p.Protocol == "openai" {
		body["tools"] = openAIChatToolDefs(passiveTools)
		body["tool_choice"] = "none"
	}
	if isOR && p.Protocol == "openai" && mode.Search && p.Search {
		lowModel := strings.ToLower(strings.TrimSpace(p.Model))
		if !strings.HasSuffix(lowModel, ":online") && !strings.HasPrefix(lowModel, "perplexity/") {
			body["plugins"] = []any{map[string]any{"id": "web"}}
		}
	}
	if p.Protocol == "responses" {
		path = "/responses"
		body = map[string]any{"model": p.Model, "instructions": system, "input": prompt, "max_output_tokens": p.MaxOutput, "store": false}
		if len(passiveTools) > 0 {
			body["tools"] = openAIResponsesToolDefs(passiveTools)
			body["tool_choice"] = "none"
		}
	}
	if p.Protocol == "anthropic" {
		path = "/messages"
		sysField, userField, _ := p.cacheContents(system, prompt, passiveTools, mode, image)
		body = map[string]any{"model": p.Model, "system": sysField, "messages": []any{map[string]any{"role": "user", "content": userField}}, "max_tokens": p.MaxOutput}
		if len(passiveTools) > 0 {
			body["tools"] = anthropicToolDefs(passiveTools)
			body["tool_choice"] = map[string]string{"type": "none"}
		}
	}
	p.setPromptCacheKey(body, mode.CacheKey)
	if image != nil {
		switch p.Protocol {
		case "responses":
			body["input"] = []any{map[string]any{"role": "user", "content": visionContent(prompt, *image, true)}}
		case "anthropic":
			// Handled above in anthropicUserContent to preserve any cache_control split.
		default:
			if !(isOR && isOpenRouterCacheableModel(p.Model)) {
				body["messages"] = []any{map[string]any{"role": "system", "content": sysMsgContent}, map[string]any{"role": "user", "content": visionContent(prompt, *image, false)}}
			}
		}
	}
	if mode.OnTextDelta != nil {
		return r.generateHTTPStreamingResult(ctx, p, path, body, system, prompt, image, isOR, mode.OnTextDelta)
	}
	var result struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Output []struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		StopReason string `json:"stop_reason"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage struct {
			Prompt              int     `json:"prompt_tokens"`
			Completion          int     `json:"completion_tokens"`
			Input               int     `json:"input_tokens"`
			Output              int     `json:"output_tokens"`
			Cost                float64 `json:"cost"`
			CacheReadInput      int     `json:"cache_read_input_tokens"`
			CacheCreationInput  int     `json:"cache_creation_input_tokens"`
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
	if err := r.call(ctx, p, path, body, &result); err != nil {
		return p.accountWithError(Result{}, system+prompt, image, err), err
	}
	inputTokens := max(result.Usage.Input, result.Usage.Prompt)
	cachedTokens := max(result.Usage.PromptTokensDetails.CachedTokens, result.Usage.InputTokensDetails.CachedTokens)
	cacheWriteTokens := max(result.Usage.PromptTokensDetails.CacheWriteTokens, result.Usage.InputTokensDetails.CacheWriteTokens)
	if p.Protocol == "anthropic" {
		cachedTokens = max(cachedTokens, result.Usage.CacheReadInput)
		cacheWriteTokens = max(cacheWriteTokens, max(0, result.Usage.CacheCreationInput))
		// Anthropic reports uncached input_tokens separately from cache read/write tokens.
		inputTokens = max(0, result.Usage.Input) + max(0, cachedTokens) + cacheWriteTokens
	}
	out := Result{
		InputTokens:       inputTokens,
		CachedInputTokens: cachedTokens,
		CacheWriteTokens:  cacheWriteTokens,
		OutputTokens:      max(result.Usage.Output, result.Usage.Completion),
	}
	finishReason := strings.TrimSpace(result.StopReason)
	if len(result.Choices) > 0 {
		out.Text = result.Choices[0].Message.Content
		if fr := strings.TrimSpace(result.Choices[0].FinishReason); fr != "" {
			finishReason = fr
		}
	}
	if result.IncompleteDetails != nil && strings.TrimSpace(result.IncompleteDetails.Reason) != "" {
		finishReason = strings.TrimSpace(result.IncompleteDetails.Reason)
	}
	for _, item := range result.Output {
		for _, c := range item.Content {
			if c.Type == "output_text" {
				out.Text += c.Text
			}
		}
	}
	for _, c := range result.Content {
		if c.Type == "text" {
			out.Text += c.Text
		}
	}
	accounted := p.account(out, system+prompt, image)
	// OpenRouter reports exact settled USD billing in usage.cost; adopt it when
	// present so tracked USD spend aligns with the OpenRouter dashboard.
	if isOR && result.Usage.Cost > 0 && !math.IsNaN(result.Usage.Cost) && !math.IsInf(result.Usage.Cost, 0) {
		accounted.Cost = result.Usage.Cost
		accounted.CostEstimated = false
	}
	if strings.TrimSpace(out.Text) == "" {
		return accounted, noTextError{finishReason}
	}
	return accounted, nil
}
func (r *Registry) EmbedQuery(ctx context.Context, query string) ([]memory.Embedding, error) {
	p, _ := r.Get(r.EmbeddingID())
	if p.Protocol == "gemini" {
		v, _, err := r.EmbedMultimodal(ctx, p, EmbeddingInput{Modality: "text", Text: query, Query: true})
		if err != nil {
			return nil, err
		}
		return []memory.Embedding{v}, nil
	}
	return r.EmbedProvider(ctx, p, []string{p.EmbeddingQueryPrefix + query})
}
func (r *Registry) Embed(ctx context.Context, texts []string) ([]memory.Embedding, error) {
	p, ok := r.Get(r.EmbeddingID())
	if !ok {
		return nil, memory.ErrUnavailable
	}
	return r.EmbedProvider(ctx, p, texts)
}

// Pin the provider for an entire indexing job while settings may change.
func (r *Registry) EmbedProvider(ctx context.Context, p Provider, texts []string) ([]memory.Embedding, error) {
	vectors, _, err := r.EmbedProviderUsage(ctx, p, texts)
	return vectors, err
}

func (r *Registry) EmbedProviderUsage(ctx context.Context, p Provider, texts []string) (vectors []memory.Embedding, usage Result, generationErr error) {
	if !p.Embedding || !r.providerAvailable(p) {
		return nil, usage, memory.ErrUnavailable
	}
	if p.Protocol == "gemini" {
		for _, text := range texts {
			v, u, err := r.EmbedMultimodal(ctx, p, EmbeddingInput{Modality: "text", Text: text})
			usage.addUsage(u)
			if err != nil {
				return nil, usage, err
			}
			vectors = append(vectors, v)
		}
		return vectors, usage, nil
	}
	defer measureInvocation(ctx, &usage)()
	var result struct {
		Usage struct {
			Input  int     `json:"input_tokens"`
			Prompt int     `json:"prompt_tokens"`
			Total  int     `json:"total_tokens"`
			Cost   float64 `json:"cost"`
		} `json:"usage"`
		Data []struct {
			Index  int       `json:"index"`
			Vector []float32 `json:"embedding"`
		} `json:"data"`
	}
	generationErr = r.call(ctx, p, "/embeddings", map[string]any{"model": p.Model, "input": texts, "encoding_format": "float"}, &result)
	usage.InputTokens = max(result.Usage.Input, result.Usage.Prompt)
	if usage.InputTokens == 0 {
		usage.InputTokens = result.Usage.Total
	}
	if usage.InputTokens == 0 && !(generationErr != nil && IsRateLimited(generationErr)) {
		for _, text := range texts {
			usage.InputTokens += len([]rune(text))
		}
		usage.InputEstimated = true
	}
	usage.Cost, usage.CostEstimated = float64(usage.InputTokens)*p.InputPerMillion/1e6, usage.InputEstimated && p.InputPerMillion > 0
	if isOpenRouterURL(p.BaseURL) && result.Usage.Cost > 0 && !math.IsNaN(result.Usage.Cost) && !math.IsInf(result.Usage.Cost, 0) {
		usage.Cost, usage.CostEstimated = result.Usage.Cost, false
	}
	if generationErr != nil {
		return nil, usage, generationErr
	}
	if len(result.Data) != len(texts) {
		return nil, usage, fmt.Errorf("incomplete embeddings")
	}
	out := make([]memory.Embedding, len(texts))
	seen := map[int]bool{}
	dim := 0
	for _, d := range result.Data {
		if d.Index < 0 || d.Index >= len(texts) || seen[d.Index] || len(d.Vector) == 0 || len(d.Vector) > 16000 {
			return nil, usage, fmt.Errorf("invalid embeddings")
		}
		seen[d.Index] = true
		if dim != 0 && dim != len(d.Vector) {
			return nil, usage, fmt.Errorf("inconsistent embedding dimensions")
		}
		dim = len(d.Vector)
		for _, v := range d.Vector {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				return nil, usage, fmt.Errorf("non-finite embedding")
			}
		}
		out[d.Index] = memory.Embedding{Model: p.ID + ":" + p.Model, Values: d.Vector}
	}
	return out, usage, nil
}
func (r *Registry) call(ctx context.Context, p Provider, path string, body, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	method := http.MethodPost
	if p.Protocol == "gemini" && body == nil {
		method, data = http.MethodGet, nil
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(p.BaseURL, "/")+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	key := os.Getenv(p.KeyEnv)
	if p.managed {
		key = p.apiKey
	}
	if key != "" {
		switch p.Protocol {
		case "gemini":
			req.Header.Set("x-goog-api-key", key)
		case "anthropic":
			req.Header.Set("x-api-key", key)
			if isOpenRouterURL(p.BaseURL) {
				req.Header.Set("Authorization", "Bearer "+key)
			}
		default:
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}
	if p.Protocol == "anthropic" {
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	r.applyOpenRouterHeaders(req, p.BaseURL)
	response, err := r.httpClient().Do(req)
	if err != nil {
		var networkErr net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &networkErr) && networkErr.Timeout() {
			return context.DeadlineExceeded
		}
		if errors.Is(err, context.Canceled) {
			return context.Canceled
		}
		return &ProviderError{OutcomeUnknown: true, Cause: err}
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var retryAfter time.Duration
		if response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusServiceUnavailable {
			retryAfter = parseRetryAfter(response.Header.Get("Retry-After"), time.Now())
		}
		return httpProviderError(p.Protocol, key, response, retryAfter)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(out); err != nil {
		return &ProviderError{OutcomeUnknown: true, Cause: err}
	}
	return nil
}

// Duration spans the channel invocation (including transport/startup and a
// failed or canceled response), using Go's monotonic clock.
func measureInvocation(ctx context.Context, result *Result) func() {
	started := time.Now()
	return func() { ms := time.Since(started).Milliseconds(); result.DurationMS = &ms; observeInvocation(ctx, ms) }
}
