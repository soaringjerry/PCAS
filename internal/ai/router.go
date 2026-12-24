package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"net/url"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// PoolProvider is a user-managed model entry in the Phase 5 multi-model pool.
// APIKey is stored only in the private server-side settings file and never returned to clients.
type PoolProvider struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Protocol    string  `json:"protocol"` // openai, responses, anthropic
	BaseURL     string  `json:"base_url"`
	APIKey      string  `json:"api_key,omitempty"`
	Model       string  `json:"model"`
	MaxOutput   int     `json:"max_output_tokens,omitempty"`
	Tier        string  `json:"tier"` // fast, balanced, reasoning, local
	Local       bool    `json:"local"`
	Uncensored  bool    `json:"uncensored"`
	Vision      bool    `json:"vision"`
	Search      bool    `json:"search"`
	InputPrice  float64 `json:"input_usd_per_million"`
	OutputPrice float64 `json:"output_usd_per_million"`
	CostMode    string  `json:"cost_mode,omitempty"` // paid or free
	Enabled     bool    `json:"enabled"`
}

func (p *PoolProvider) UnmarshalJSON(data []byte) error {
	type alias struct {
		ID         string   `json:"id"`
		Name       string   `json:"name"`
		Protocol   string   `json:"protocol"`
		BaseURL    string   `json:"base_url"`
		APIKey     string   `json:"api_key,omitempty"`
		Model      string   `json:"model"`
		MaxOutput  int      `json:"max_output_tokens,omitempty"`
		Tier       string   `json:"tier"`
		Local      bool     `json:"local"`
		Uncensored bool     `json:"uncensored"`
		Vision     bool     `json:"vision"`
		Search     bool     `json:"search"`
		InputUSD   *float64 `json:"input_usd_per_million"`
		OutputUSD  *float64 `json:"output_usd_per_million"`
		InputCNY   *float64 `json:"input_cny_per_million"`
		OutputCNY  *float64 `json:"output_cny_per_million"`
		CostMode   string   `json:"cost_mode,omitempty"`
		Enabled    bool     `json:"enabled"`
	}
	var raw alias
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	p.ID = raw.ID
	p.Name = raw.Name
	p.Protocol = raw.Protocol
	p.BaseURL = raw.BaseURL
	p.APIKey = raw.APIKey
	p.Model = raw.Model
	p.MaxOutput = raw.MaxOutput
	p.Tier = raw.Tier
	p.Local = raw.Local
	p.Uncensored = raw.Uncensored
	p.Vision = raw.Vision
	p.Search = raw.Search
	p.CostMode = raw.CostMode
	p.Enabled = raw.Enabled
	if raw.InputUSD != nil {
		p.InputPrice = *raw.InputUSD
	} else if raw.InputCNY != nil {
		p.InputPrice = *raw.InputCNY
	}
	if raw.OutputUSD != nil {
		p.OutputPrice = *raw.OutputUSD
	} else if raw.OutputCNY != nil {
		p.OutputPrice = *raw.OutputCNY
	}
	return nil
}

// PoolProviderView is the safe public view of any configured provider (built-in or custom pool).
type PoolProviderView struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Protocol      string  `json:"protocol"`
	BaseURL       string  `json:"base_url,omitempty"`
	Model         string  `json:"model"`
	MaxOutput     int     `json:"max_output_tokens,omitempty"`
	Tier          string  `json:"tier"`
	Local         bool    `json:"local"`
	Uncensored    bool    `json:"uncensored"`
	Vision        bool    `json:"vision"`
	Search        bool    `json:"search"`
	InputPrice    float64 `json:"input_usd_per_million"`
	OutputPrice   float64 `json:"output_usd_per_million"`
	CostMode      string  `json:"cost_mode"`
	Enabled       bool    `json:"enabled"`
	Available     bool    `json:"available"`
	KeyConfigured bool    `json:"key_configured"`
	Managed       bool    `json:"managed"` // true for user-added pool items
}

// RoutingPolicy controls Phase 5 automatic multi-model selection.
type RoutingPolicy struct {
	AutoEnabled           bool   `json:"auto_enabled"`
	BudgetDowngradePct    int    `json:"budget_downgrade_pct"` // 0 disables budget downgrade; default 80
	PreferLocalBackground bool   `json:"prefer_local_background"`
	SecretaryProvider     string `json:"secretary_provider,omitempty"`
	DeputyProvider        string `json:"deputy_provider,omitempty"`
	BackgroundProvider    string `json:"background_provider,omitempty"`
	PrivateProvider       string `json:"private_provider,omitempty"`
}

// SelectionRequest describes a task needing a model provider.
type SelectionRequest struct {
	RequireLocal      bool
	Role              string  `json:"role"` // secretary, deputy, background, private
	RoleKey           string  `json:"role_key,omitempty"`
	PreferredTier     string  `json:"preferred_tier,omitempty"` // fast, balanced, reasoning, local
	StickyProviderID  string  `json:"sticky_provider_id,omitempty"`
	BudgetUtilization float64 `json:"budget_utilization,omitempty"`
	RequireSearch     bool    `json:"require_search,omitempty"`
	RequireVision     bool    `json:"require_vision,omitempty"`
	RequireUncensored bool    `json:"require_uncensored,omitempty"`
	PreferLocal       bool    `json:"prefer_local,omitempty"`
	ManualProviderID  string  `json:"manual_provider_id,omitempty"`
}

// SelectionDecision is the transparent, observable routing outcome.
type SelectionDecision struct {
	Role            string `json:"role"`
	RoleKey         string `json:"role_key,omitempty"`
	ProviderID      string `json:"provider_id"`
	ProviderName    string `json:"provider_name"`
	Model           string `json:"model"`
	Tier            string `json:"tier"`
	Local           bool   `json:"local"`
	Reason          string `json:"reason"`
	StickyUsed      bool   `json:"sticky_used,omitempty"`
	FallbackUsed    bool   `json:"fallback_used"`
	CandidatesCount int    `json:"candidates_count"`
}

// PoolStatus bundles the model pool, routing policy, and live preview decisions for the UI.
type PoolStatus struct {
	Editable  bool                `json:"editable"`
	Providers []PoolProviderView  `json:"providers"`
	Routing   RoutingPolicy       `json:"routing"`
	Previews  []SelectionDecision `json:"previews"`
}

func defaultRoutingPolicy() RoutingPolicy {
	return RoutingPolicy{
		AutoEnabled:           false,
		BudgetDowngradePct:    80,
		PreferLocalBackground: true,
	}
}

// PoolStatus returns all text generation providers, routing settings, and per-role routing previews.
func (r *Registry) PoolStatus() PoolStatus {
	if r == nil {
		return PoolStatus{Providers: []PoolProviderView{}, Routing: defaultRoutingPolicy()}
	}
	settings, _ := r.readSettings()
	policy := routingPolicyFromSettings(settings)
	providers := r.providersFromSettings(settings)
	return r.poolStatusFromSnapshot(settings, policy, providers)
}

func (r *Registry) poolStatusFromSnapshot(settings connectionFile, policy RoutingPolicy, providers []Provider) PoolStatus {
	managedIDs := map[string]bool{}
	for _, cp := range settings.Pool {
		managedIDs[cp.ID] = true
	}

	views := []PoolProviderView{}
	for _, p := range providers {
		if p.Embedding || p.Transcription || p.Protocol == DecisionProtocol {
			continue
		}
		costMode := p.CostMode
		if costMode == "" {
			if p.Protocol == "codex" || p.Protocol == "siwc" {
				costMode = "subscription"
			} else if p.Local && p.InputPerMillion+p.OutputPerMillion == 0 {
				costMode = "free"
			} else {
				costMode = "paid"
			}
		}
		views = append(views, PoolProviderView{
			ID:            p.ID,
			Name:          p.Name,
			Protocol:      p.Protocol,
			BaseURL:       p.BaseURL,
			Model:         p.Model,
			MaxOutput:     p.MaxOutput,
			Tier:          inferProviderTier(p),
			Local:         p.Local,
			Uncensored:    p.Uncensored,
			Vision:        p.Vision || p.Protocol == "codex" || p.Protocol == "openai" || p.Protocol == "anthropic",
			Search:        p.Search || p.Protocol == "codex",
			InputPrice:    p.InputPerMillion,
			OutputPrice:   p.OutputPerMillion,
			CostMode:      costMode,
			Enabled:       !p.Disabled,
			Available:     r.providerAvailable(p),
			KeyConfigured: p.Local || p.apiKey != "" || r.providerAvailable(p),
			Managed:       managedIDs[p.ID],
		})
	}

	previews := []SelectionDecision{
		r.selectFromSnapshot(policy, providers, SelectionRequest{Role: "secretary"}),
		r.selectFromSnapshot(policy, providers, SelectionRequest{Role: "deputy"}),
		r.selectFromSnapshot(policy, providers, SelectionRequest{Role: "background"}),
		r.selectFromSnapshot(policy, providers, SelectionRequest{Role: "private", PreferLocal: true, RequireUncensored: false}),
	}
	return PoolStatus{
		Editable:  r.SettingsPath != "",
		Providers: views,
		Routing:   policy,
		Previews:  previews,
	}
}

func routingPolicyFromSettings(settings connectionFile) RoutingPolicy {
	pol := defaultRoutingPolicy()
	if settings.Routing != nil {
		pol = *settings.Routing
		if pol.BudgetDowngradePct < 0 || pol.BudgetDowngradePct > 100 {
			pol.BudgetDowngradePct = 80
		}
	}
	return pol
}

func (r *Registry) providersFromSettings(settings connectionFile) []Provider {
	out := append([]Provider(nil), r.Config.Providers...)
	if r.ChatGPT != nil {
		for i := range out {
			if out[i].Protocol == "siwc" {
				if m := strings.TrimSpace(r.ChatGPT.ActiveModel()); m != "" {
					out[i].Model = m
				} else if strings.TrimSpace(out[i].Model) == "" {
					out[i].Model = "gpt-6.1-sol"
				}
			}
		}
	}
	for _, entry := range []struct {
		role       string
		connection *Connection
	}{{"text", settings.Text}, {"embedding", settings.Embedding}} {
		if entry.connection == nil {
			continue
		}
		c := entry.connection
		apiKey := c.APIKey
		if apiKey == "" && isOpenRouterURL(c.BaseURL) {
			apiKey = openRouterSharedKey(settings)
		}
		p := Provider{ID: roleID(entry.role), Name: "OpenAI 兼容 API", Protocol: "openai", BaseURL: c.BaseURL, Model: c.Model, MaxOutput: managedOutputLimit(c.MaxOutput), InputPerMillion: c.InputPrice, OutputPerMillion: c.OutputPrice, Embedding: entry.role == "embedding", apiKey: apiKey, managed: true}
		if p.Embedding {
			p.MaxOutput = 4096
			p.Name = "OpenAI 向量索引"
		}
		found := false
		for i := range out {
			if out[i].ID == p.ID {
				out[i] = p
				found = true
				break
			}
		}
		if !found {
			out = append(out, p)
		}
	}
	for _, cp := range settings.Pool {
		apiKey := cp.APIKey
		if apiKey == "" && isOpenRouterURL(cp.BaseURL) {
			apiKey = openRouterSharedKey(settings)
		}
		if cp.Local && apiKey == "" {
			apiKey = "local"
		}
		p := Provider{
			ID:               cp.ID,
			Name:             cp.Name,
			Protocol:         cp.Protocol,
			BaseURL:          cp.BaseURL,
			Model:            cp.Model,
			MaxOutput:        managedOutputLimit(cp.MaxOutput),
			InputPerMillion:  cp.InputPrice,
			OutputPerMillion: cp.OutputPrice,
			Tier:             cp.Tier,
			Local:            cp.Local,
			Uncensored:       cp.Uncensored,
			Vision:           cp.Vision,
			Search:           cp.Search,
			CostMode:         cp.CostMode,
			Disabled:         !cp.Enabled,
			apiKey:           apiKey,
			managed:          true,
		}
		found := false
		for i := range out {
			if out[i].ID == p.ID {
				out[i] = p
				found = true
				break
			}
		}
		if !found {
			out = append(out, p)
		}
	}
	if tr, ok := transcriptionProviderFromConfig(settings.Transcription, settings); ok {
		found := false
		for i := range out {
			if out[i].ID == tr.ID {
				out[i] = tr
				found = true
				break
			}
		}
		if !found {
			out = append(out, tr)
		}
	}
	return out
}

func validPoolProvider(p PoolProvider) bool {
	id := strings.TrimSpace(p.ID)
	if id == "" || len(id) > 64 || id == "manual" || id == "auto" || id == "chatgpt" || id == "chatgpt-direct" || id == "openai-api" || id == "openai-embedding" || id == managedTranscriptionID || id == decisionID {
		return false
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	if strings.TrimSpace(p.Name) == "" || len(p.Name) > 80 {
		return false
	}
	if p.Protocol != "openai" && p.Protocol != "responses" && p.Protocol != "anthropic" {
		return false
	}
	u, err := url.Parse(p.BaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if !p.Local && isBlockedCloudEndpoint(u.Hostname()) {
		return false
	}
	if strings.TrimSpace(p.Model) == "" || len(p.Model) > 200 {
		return false
	}
	if len(p.APIKey) > 8192 || strings.ContainsAny(p.APIKey, "\r\n") {
		return false
	}
	switch p.Tier {
	case "fast", "balanced", "reasoning", "local":
	default:
		return false
	}
	if p.InputPrice < 0 || p.OutputPrice < 0 || math.IsNaN(p.InputPrice+p.OutputPrice) || math.IsInf(p.InputPrice+p.OutputPrice, 0) {
		return false
	}
	if p.InputPrice+p.OutputPrice == 0 && p.CostMode != "free" && !p.Local {
		return false
	}
	return true
}

// SavePoolProvider adds or updates a custom provider in the server-side settings file.
func (r *Registry) SavePoolProvider(p PoolProvider) (PoolStatus, error) {
	if r == nil || r.SettingsPath == "" {
		return PoolStatus{}, memory.ErrUnavailable
	}
	p.ID = strings.ToLower(strings.TrimSpace(p.ID))
	p.Name = strings.TrimSpace(p.Name)
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	p.Model = strings.TrimSpace(p.Model)
	p.APIKey = strings.TrimSpace(p.APIKey)
	if p.Protocol == "" {
		p.Protocol = "openai"
	}
	if p.Tier == "" {
		if p.Local {
			p.Tier = "local"
		} else {
			p.Tier = "balanced"
		}
	}
	if p.Local && p.InputPrice == 0 && p.OutputPrice == 0 {
		p.CostMode = "free"
	}
	if !validPoolProvider(p) {
		return PoolStatus{}, memory.ErrInvalid
	}

	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return PoolStatus{}, err
	}
	masterKey := openRouterMasterKey(settings)
	// Preserve existing key if editing the same provider with blank key,
	// or inherit the live OpenRouter master key dynamically when targeting OpenRouter.
	found := -1
	for i, existing := range settings.Pool {
		if existing.ID == p.ID {
			found = i
			if p.APIKey == "" && existing.BaseURL == p.BaseURL && !(isOpenRouterURL(p.BaseURL) && masterKey != "") {
				p.APIKey = existing.APIKey
			}
			break
		}
	}
	if isOpenRouterURL(p.BaseURL) && masterKey != "" && p.APIKey == masterKey {
		p.APIKey = ""
	}
	effectiveKey := p.APIKey
	if effectiveKey == "" && isOpenRouterURL(p.BaseURL) {
		effectiveKey = openRouterSharedKey(settings)
	}
	if !p.Local && effectiveKey == "" {
		return PoolStatus{}, memory.ErrInvalid
	}
	if found >= 0 {
		settings.Pool[found] = p
	} else {
		if len(settings.Pool) >= 32 {
			return PoolStatus{}, memory.ErrInvalid
		}
		settings.Pool = append(settings.Pool, p)
	}
	if err := r.writeSettings(settings); err != nil {
		return PoolStatus{}, err
	}
	return r.poolStatusFromSnapshot(settings, routingPolicyFromSettings(settings), r.providersFromSettings(settings)), nil
}

func isBlockedCloudEndpoint(host string) bool {
	h := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(host, ".")))
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".internal") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		if addr, ok := netip.AddrFromSlice(ip); ok {
			addr = addr.Unmap()
			if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsUnspecified() || addr.IsMulticast() {
				return true
			}
		}
	}
	return false
}

// DeletePoolProvider removes a user-added pool provider by ID.
func (r *Registry) DeletePoolProvider(id string) (PoolStatus, error) {
	if r == nil || r.SettingsPath == "" {
		return PoolStatus{}, memory.ErrUnavailable
	}
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return PoolStatus{}, memory.ErrInvalid
	}
	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return PoolStatus{}, err
	}
	next := make([]PoolProvider, 0, len(settings.Pool))
	removed := false
	for _, p := range settings.Pool {
		if p.ID == id {
			removed = true
			continue
		}
		next = append(next, p)
	}
	if !removed {
		return PoolStatus{}, memory.ErrNotFound
	}
	settings.Pool = next
	if err := r.writeSettings(settings); err != nil {
		return PoolStatus{}, err
	}
	return r.poolStatusFromSnapshot(settings, routingPolicyFromSettings(settings), r.providersFromSettings(settings)), nil
}

// SaveRoutingPolicy persists the Phase 5 automatic model routing policy.
func (r *Registry) SaveRoutingPolicy(pol RoutingPolicy) (PoolStatus, error) {
	if r == nil || r.SettingsPath == "" {
		return PoolStatus{}, memory.ErrUnavailable
	}
	if pol.BudgetDowngradePct < 0 || pol.BudgetDowngradePct > 100 {
		return PoolStatus{}, memory.ErrInvalid
	}
	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return PoolStatus{}, err
	}
	providers := r.providersFromSettings(settings)
	known := map[string]bool{"": true, "auto": true}
	for _, p := range providers {
		if !p.Embedding && !p.Transcription {
			known[p.ID] = true
		}
	}
	for _, pin := range []string{pol.SecretaryProvider, pol.DeputyProvider, pol.BackgroundProvider, pol.PrivateProvider} {
		if !known[pin] {
			return PoolStatus{}, memory.ErrInvalid
		}
	}
	polCopy := pol
	settings.Routing = &polCopy
	if err := r.writeSettings(settings); err != nil {
		return PoolStatus{}, err
	}
	return r.poolStatusFromSnapshot(settings, routingPolicyFromSettings(settings), providers), nil
}

// ProviderTestResult reports a bounded live connectivity probe for one configured model provider.
type ProviderTestResult struct {
	OK           bool   `json:"ok"`
	ProviderID   string `json:"provider_id"`
	ProviderName string `json:"provider_name"`
	Model        string `json:"model"`
	Protocol     string `json:"protocol"`
	LatencyMS    int64  `json:"latency_ms"`
	ReplyPreview string `json:"reply_preview,omitempty"`
	Error        string `json:"error,omitempty"`
}

func FormatProviderTestError(err error) string {
	if errors.Is(err, errOpenRouterGuardrail) {
		return "被 OpenRouter 隐私/ZDR 护栏拦截（HTTP 404），请前往 OpenRouter Guardrails 放行该模型，或改用支持 ZDR 的模型（如 qwen/qwen3-asr-1.7b）"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "连接超时（超过 20 秒未响应），请检查接口地址或网络连通性"
	}
	if IsRateLimited(err) {
		return "触发供应商限流（HTTP 429），密钥已通但当前额度繁忙"
	}
	var pe *ProviderError
	if errors.As(err, &pe) && pe.HTTPStatus > 0 {
		switch {
		case pe.HTTPStatus == 401:
			return "鉴权失败（HTTP 401），请检查 API Key 是否正确"
		case pe.HTTPStatus == 402:
			return "账户余额不足（HTTP 402），请先为 OpenRouter 或供应商账户充值"
		case pe.HTTPStatus == 403:
			return "访问被拒绝（HTTP 403），请检查密钥权限、余额或网络地域限制"
		case pe.HTTPStatus == 404:
			return "接口或模型不存在（HTTP 404），请检查 Base URL 和模型名"
		case pe.HTTPStatus == 400:
			return "请求参数被拒绝（HTTP 400），请检查协议类型与模型名是否匹配"
		case pe.HTTPStatus >= 500:
			return fmt.Sprintf("供应商服务端异常（HTTP %d），请稍后重试", pe.HTTPStatus)
		default:
			return fmt.Sprintf("供应商返回错误（HTTP %d）", pe.HTTPStatus)
		}
	}
	var ce *CodexError
	if errors.As(err, &ce) && ce.Category != "" {
		return fmt.Sprintf("ChatGPT 订阅通道异常（%s）", ce.Category)
	}
	if errors.Is(err, memory.ErrUnavailable) {
		return "该模型当前不可用，请检查配置或账号登录状态"
	}
	return "连接失败，请检查接口地址、网络连通性与协议类型"
}
