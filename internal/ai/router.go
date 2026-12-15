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
	"sort"
	"strings"
	"time"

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

func inferProviderTier(p Provider) string {
	if p.Tier != "" {
		return p.Tier
	}
	if p.Local {
		return "local"
	}
	m := strings.ToLower(p.Model)
	switch {
	case strings.Contains(m, "neon"), strings.Contains(m, "mini"), strings.Contains(m, "flash"), strings.Contains(m, "haiku"), strings.Contains(m, "nano"), strings.Contains(m, "8b"), strings.Contains(m, "7b"):
		return "fast"
	case strings.Contains(m, "pro"), strings.Contains(m, "opus"), strings.Contains(m, "o1"), strings.Contains(m, "o3"), strings.Contains(m, "r1"), strings.Contains(m, "reason"):
		return "reasoning"
	default:
		return "balanced"
	}
}

func providerCostScore(p Provider) float64 {
	if p.Local || (p.CostMode == "free" && p.Protocol != "codex" && p.Protocol != "siwc") {
		return 0
	}
	in, out, _ := p.accountingRates()
	return in + out*2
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
		p := Provider{ID: roleID(entry.role), Name: "OpenAI 兼容 API", Protocol: "openai", BaseURL: c.BaseURL, Model: c.Model, MaxOutput: 4096, InputPerMillion: c.InputPrice, OutputPerMillion: c.OutputPrice, Embedding: entry.role == "embedding", apiKey: apiKey, managed: true}
		if p.Embedding {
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
			MaxOutput:        4096,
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

// RoutingPolicy returns the saved routing policy or safe defaults.
func (r *Registry) RoutingPolicy() RoutingPolicy {
	if r == nil {
		return defaultRoutingPolicy()
	}
	settings, err := r.readSettings()
	if err != nil {
		return defaultRoutingPolicy()
	}
	return routingPolicyFromSettings(settings)
}

// SelectProvider chooses the optimal available provider for req and explains why.
func (r *Registry) SelectProvider(req SelectionRequest) SelectionDecision {
	role := normalizeRoutingRole(req.Role)
	out := SelectionDecision{Role: role}
	if r == nil {
		out.Reason = "模型注册表未初始化"
		return out
	}
	settings, _ := r.readSettings()
	return r.selectFromSnapshot(routingPolicyFromSettings(settings), r.providersFromSettings(settings), req)
}

// RoutineBackground reports which generation purposes prefer low-cost providers.
func RoutineBackground(purpose string) bool {
	switch strings.ToLower(strings.TrimSpace(purpose)) {
	case "organize", "alias_scan", "alias_confirm", "extraction", "date_tidy", "topic_project", "compare":
		return true
	}
	return false
}

func normalizeRoutingRole(raw string) string {
	role := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasPrefix(role, "shop:") {
		return "deputy"
	}
	if RoutineBackground(role) {
		return "background"
	}
	switch role {
	case "", "secretary":
		return "secretary"
	case "deputy":
		return "deputy"
	case "background", "ontology", "handover", "datereview", "graph_weave", "graph_detective", "persona", "archivist", "scout", "butler", "auditor", "selfcheck":
		return "background"
	case "private":
		return "private"
	default:
		return "secretary"
	}
}

func normalizePreferredTier(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "fast", "balanced", "reasoning", "local":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

func (r *Registry) selectFromSnapshot(policy RoutingPolicy, providers []Provider, req SelectionRequest) SelectionDecision {
	role := normalizeRoutingRole(req.Role)
	preferredTier := normalizePreferredTier(req.PreferredTier)
	out := SelectionDecision{Role: role, RoleKey: strings.TrimSpace(req.RoleKey)}

	// Collect all available text-generation candidates.
	var candidates []Provider
	for _, p := range providers {
		if p.ID == r.Config.JEVShadowProvider || p.Protocol == DecisionProtocol || p.Embedding || p.Transcription || p.Disabled || !r.providerAvailable(p) {
			continue
		}
		candidates = append(candidates, p)
	}
	out.CandidatesCount = len(candidates)
	if len(candidates) == 0 {
		out.Reason = "当前没有可用的文本模型，请在设置中连接模型"
		return out
	}

	pick := func(p Provider, reason string, fallback, sticky bool) SelectionDecision {
		out.ProviderID = p.ID
		out.ProviderName = p.Name
		out.Model = p.Model
		out.Tier = inferProviderTier(p)
		out.Local = p.Local
		out.Reason = reason
		out.StickyUsed = sticky
		out.FallbackUsed = fallback
		return out
	}

	findByID := func(list []Provider, id string) (Provider, bool) {
		for _, c := range list {
			if c.ID == id {
				return c, true
			}
		}
		return Provider{}, false
	}

	// 1. Explicit manual override wins if available.
	if req.ManualProviderID != "" && req.ManualProviderID != "auto" {
		if p, ok := findByID(candidates, req.ManualProviderID); ok {
			reason := "按用户手动指定模型执行"
			if out.RoleKey != "" {
				reason = "按角色说明书指定的固定模型执行"
			}
			return pick(p, reason, false, false)
		}
	}

	// 2. Filter by strict capability constraints if matching candidates exist.
	pool := candidates
	fallback := false
	filter := func(fn func(Provider) bool) {
		var next []Provider
		for _, p := range pool {
			if fn(p) {
				next = append(next, p)
			}
		}
		if len(next) > 0 {
			pool = next
		} else {
			fallback = true
		}
	}
	if req.RequireUncensored {
		filter(func(p Provider) bool { return p.Uncensored || p.Local })
	}
	hasExtSearch := r.HasExternalWebSearch()
	if req.RequireSearch {
		filter(func(p Provider) bool {
			return p.Search || p.Protocol == "codex" || (hasExtSearch && p.Protocol != "siwc")
		})
	}
	if req.RequireVision {
		filter(func(p Provider) bool {
			return p.Vision || p.Protocol == "codex" || p.Protocol == "openai" || p.Protocol == "anthropic"
		})
	}

	// 3. Budget-aware downgrade when utilization crosses configured threshold.
	budgetTriggered := policy.BudgetDowngradePct > 0 && req.BudgetUtilization >= float64(policy.BudgetDowngradePct)/100.0
	if budgetTriggered {
		sort.SliceStable(pool, func(i, j int) bool {
			ci, cj := providerCostScore(pool[i]), providerCostScore(pool[j])
			if ci != cj {
				return ci < cj
			}
			return pool[i].ID < pool[j].ID
		})
		return pick(pool[0], fmt.Sprintf("当日预算使用已达 %.0f%%（阈值 %d%%），自动降级至低成本/本地模型", req.BudgetUtilization*100, policy.BudgetDowngradePct), fallback, false)
	}

	// 4. Role-specific pin in RoutingPolicy (honored when no explicit role preferredTier overrides it).
	if preferredTier == "" {
		var pinned string
		switch role {
		case "secretary":
			pinned = policy.SecretaryProvider
		case "deputy":
			pinned = policy.DeputyProvider
		case "background":
			// Automatic routine jobs choose by cost below. Keep the general
			// background pin for specialist work and manual routing.
			if !policy.AutoEnabled || !RoutineBackground(req.Role) {
				pinned = policy.BackgroundProvider
			}
		case "private":
			pinned = policy.PrivateProvider
		}
		if pinned != "" && pinned != "auto" {
			if p, ok := findByID(pool, pinned); ok {
				return pick(p, fmt.Sprintf("按 %s 场景固定策略选用", roleLabel(role)), fallback, false)
			}
		}
	}

	if preferredTier == "" && RoutineBackground(req.Role) {
		if policy.PreferLocalBackground {
			for _, p := range pool {
				if p.Local {
					return pick(p, "后台任务优先使用本地模型", fallback, p.ID == req.StickyProviderID)
				}
			}
		}
		preferredTier = "fast"
	}
	// A warm but expensive provider should not anchor routine work. Prefer
	// fast models, then the lowest accounting cost across the remaining tiers.
	if role == "background" && preferredTier == "fast" {
		sort.SliceStable(pool, func(i, j int) bool {
			a, b := pool[i], pool[j]
			if fastA, fastB := inferProviderTier(a) == "fast", inferProviderTier(b) == "fast"; fastA != fastB {
				return fastA
			}
			if ca, cb := providerCostScore(a), providerCostScore(b); ca != cb {
				return ca < cb
			}
			if a.ID == req.StickyProviderID || b.ID == req.StickyProviderID {
				return a.ID == req.StickyProviderID && b.ID != req.StickyProviderID
			}
			return a.ID < b.ID
		})
		best := pool[0]
		reason := "后台整理优先选用低成本快速模型"
		if inferProviderTier(best) != "fast" {
			fallback = true
			reason = "快速模型不可用，已回退至当前可用的最低成本模型"
		}
		return pick(best, reason, fallback, best.ID == req.StickyProviderID)
	}

	// 5. Prompt-cache stickiness: reuse this role's recent provider when it is still
	// healthy in the capability-filtered pool and matches any configured preferredTier.
	if stickyID := strings.TrimSpace(req.StickyProviderID); stickyID != "" && stickyID != "auto" {
		if p, ok := findByID(pool, stickyID); ok {
			stickyTier := inferProviderTier(p)
			if preferredTier == "" || stickyTier == preferredTier {
				reason := fmt.Sprintf("同角色缓存粘性：沿用上次命中的 %s 档模型，保持 Prompt 缓存热命中", stickyTier)
				if preferredTier != "" {
					reason = fmt.Sprintf("按角色岗位档位（%s）并保持缓存粘性，持续复用 Prompt 缓存前缀", preferredTier)
				}
				if fallback {
					reason += "（部分能力约束已自动回退）"
				}
				return pick(p, reason, fallback, true)
			}
		}
	}

	// 6. Score candidates by explicit preferredTier (if set) or role preference & cost efficiency.
	score := func(p Provider) int {
		tier := inferProviderTier(p)
		s := 0
		if preferredTier != "" {
			switch preferredTier {
			case "reasoning":
				switch tier {
				case "reasoning":
					s += 100
				case "balanced":
					s += 65
				case "local":
					s += 35
				case "fast":
					s += 20
				}
			case "balanced":
				switch tier {
				case "balanced":
					s += 100
				case "fast":
					s += 60
				case "reasoning":
					s += 55
				case "local":
					s += 35
				}
			case "fast":
				switch tier {
				case "fast":
					s += 100
				case "local":
					s += 75
				case "balanced":
					s += 45
				case "reasoning":
					s += 15
				}
			case "local":
				switch tier {
				case "local":
					s += 100
				case "fast":
					s += 55
				case "balanced":
					s += 30
				case "reasoning":
					s += 10
				}
			}
			if role == "deputy" && (p.Search || p.Protocol == "codex") {
				s += 10
			}
			if role == "secretary" && (p.Protocol == "codex" || p.Protocol == "siwc") {
				s += 12
			}
			if req.PreferLocal && p.Local {
				s += 35
			}
			return s
		}
		switch role {
		case "background":
			if policy.PreferLocalBackground && p.Local {
				s += 60
			}
			switch tier {
			case "local":
				s += 45
			case "fast":
				s += 40
			case "balanced":
				s += 25
			case "reasoning":
				s += 10
			}
			if p.CostMode == "free" {
				s += 20
			}
		case "deputy":
			switch tier {
			case "reasoning":
				s += 55
			case "balanced":
				s += 40
			case "local":
				s += 20
			case "fast":
				s += 15
			}
			if p.Search || p.Protocol == "codex" {
				s += 10
			}
		case "private":
			if p.Local {
				s += 80
			}
			if p.Uncensored {
				s += 40
			}
			if tier == "balanced" || tier == "reasoning" {
				s += 15
			}
		default: // secretary
			switch tier {
			case "balanced":
				s += 50
			case "fast":
				s += 38
			case "reasoning":
				s += 32
			case "local":
				s += 25
			}
			if p.Protocol == "codex" || p.Protocol == "siwc" {
				s += 12
			}
		}
		if req.PreferLocal && p.Local {
			s += 35
		}
		return s
	}

	sort.SliceStable(pool, func(i, j int) bool {
		si, sj := score(pool[i]), score(pool[j])
		if si != sj {
			return si > sj
		}
		ci, cj := providerCostScore(pool[i]), providerCostScore(pool[j])
		if ci != cj {
			return ci < cj
		}
		return pool[i].ID < pool[j].ID
	})

	chosen := pool[0]
	chosenTier := inferProviderTier(chosen)
	var reason string
	if preferredTier != "" {
		if chosenTier == preferredTier {
			reason = fmt.Sprintf("按角色岗位档位（%s）自动路由，兼顾质量与缓存复用", preferredTier)
		} else {
			reason = fmt.Sprintf("岗位偏好 %s 档暂不可用，已平滑回退至 %s 档模型", preferredTier, chosenTier)
			fallback = true
		}
	} else {
		switch role {
		case "background":
			if chosen.Local || chosen.CostMode == "free" {
				reason = "后台记忆整理自动优先本地/免费模型，零 Token 消耗"
			} else {
				reason = fmt.Sprintf("后台高频整理自动选用轻量高性价比档（%s）控成本", chosenTier)
			}
		case "deputy":
			reason = fmt.Sprintf("副手深度起草/规划自动选用强能力档（%s）保障质量", chosenTier)
		case "private":
			if chosen.Local {
				reason = "隐私/本地场景自动路由至本地模型，数据不出本机"
			} else if chosen.Uncensored {
				reason = "隐私/无审查场景自动匹配无审查模型"
			} else {
				reason = "未配置本地/无审查模型，自动回退至当前可用主力模型"
				fallback = true
			}
		default:
			reason = fmt.Sprintf("日常秘书对话自动匹配均衡响应档（%s）", chosenTier)
		}
	}
	if fallback && !strings.Contains(reason, "回退") {
		reason += "（部分能力约束已自动回退）"
	}
	return pick(chosen, reason, fallback, false)
}

func roleLabel(role string) string {
	switch role {
	case "secretary":
		return "秘书对话"
	case "deputy":
		return "副手深度工作"
	case "background":
		return "后台记忆整理"
	case "private":
		return "隐私/本地任务"
	default:
		return role
	}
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

func formatProviderTestError(err error) string {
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

// TestProvider runs a minimal live generation probe against a configured provider.
func (r *Registry) TestProvider(ctx context.Context, id string) (ProviderTestResult, error) {
	if r == nil {
		return ProviderTestResult{}, memory.ErrUnavailable
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return ProviderTestResult{}, memory.ErrInvalid
	}
	p, ok := r.Get(id)
	if !ok {
		return ProviderTestResult{}, memory.ErrNotFound
	}
	out := ProviderTestResult{
		ProviderID:   p.ID,
		ProviderName: p.Name,
		Model:        p.Model,
		Protocol:     p.Protocol,
	}
	if !r.providerAvailable(p) {
		out.Error = "该模型尚未配置可用密钥或登录状态"
		return out, nil
	}
	probe := p
	if probe.Protocol != "codex" && probe.Protocol != "siwc" && (probe.MaxOutput == 0 || probe.MaxOutput > 64) {
		probe.MaxOutput = 64
	}
	testCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	start := time.Now()
	res, err := r.GenerateProvider(testCtx, probe, "Connectivity check. Reply briefly.", "Reply with OK.")
	out.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		out.Error = formatProviderTestError(err)
		return out, nil
	}
	preview := strings.TrimSpace(res.Text)
	if runes := []rune(preview); len(runes) > 80 {
		preview = string(runes[:80]) + "…"
	}
	out.OK = true
	out.ReplyPreview = preview
	return out, nil
}
