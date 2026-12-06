package ai

import (
	"fmt"
	"math"
	"net/url"
	"sort"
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
	Tier        string  `json:"tier"` // fast, balanced, reasoning, local
	Local       bool    `json:"local"`
	Uncensored  bool    `json:"uncensored"`
	Vision      bool    `json:"vision"`
	Search      bool    `json:"search"`
	InputPrice  float64 `json:"input_cny_per_million"`
	OutputPrice float64 `json:"output_cny_per_million"`
	CostMode    string  `json:"cost_mode,omitempty"` // paid or free
	Enabled     bool    `json:"enabled"`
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
	InputPrice    float64 `json:"input_cny_per_million"`
	OutputPrice   float64 `json:"output_cny_per_million"`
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
	ProviderID      string `json:"provider_id"`
	ProviderName    string `json:"provider_name"`
	Model           string `json:"model"`
	Tier            string `json:"tier"`
	Local           bool   `json:"local"`
	Reason          string `json:"reason"`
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
	case strings.Contains(m, "mini"), strings.Contains(m, "flash"), strings.Contains(m, "haiku"), strings.Contains(m, "nano"), strings.Contains(m, "8b"), strings.Contains(m, "7b"):
		return "fast"
	case strings.Contains(m, "pro"), strings.Contains(m, "opus"), strings.Contains(m, "o1"), strings.Contains(m, "o3"), strings.Contains(m, "r1"), strings.Contains(m, "reason"):
		return "reasoning"
	default:
		return "balanced"
	}
}

func providerCostScore(p Provider) float64 {
	if p.Local || p.CostMode == "free" {
		return 0
	}
	in, out, _ := p.accountingRates()
	return in + out*2
}

// PoolStatus returns all text generation providers, routing settings, and per-role routing previews.
func (r *Registry) PoolStatus() PoolStatus {
	policy := r.RoutingPolicy()
	settings, _ := r.readSettings()
	managedIDs := map[string]bool{}
	for _, cp := range settings.Pool {
		managedIDs[cp.ID] = true
	}

	views := []PoolProviderView{}
	if r != nil {
		for _, p := range r.Providers() {
			if p.Embedding || p.Transcription {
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
				Vision:        p.Vision || p.Protocol == "codex" || p.Protocol == "openai",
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
	}

	previews := []SelectionDecision{
		r.SelectProvider(SelectionRequest{Role: "secretary"}),
		r.SelectProvider(SelectionRequest{Role: "deputy"}),
		r.SelectProvider(SelectionRequest{Role: "background"}),
		r.SelectProvider(SelectionRequest{Role: "private", PreferLocal: true, RequireUncensored: false}),
	}
	return PoolStatus{
		Editable:  r != nil && r.SettingsPath != "",
		Providers: views,
		Routing:   policy,
		Previews:  previews,
	}
}

// RoutingPolicy returns the saved routing policy or safe defaults.
func (r *Registry) RoutingPolicy() RoutingPolicy {
	pol := defaultRoutingPolicy()
	if r == nil {
		return pol
	}
	if settings, err := r.readSettings(); err == nil && settings.Routing != nil {
		pol = *settings.Routing
		if pol.BudgetDowngradePct < 0 || pol.BudgetDowngradePct > 100 {
			pol.BudgetDowngradePct = 80
		}
	}
	return pol
}

// SelectProvider chooses the optimal available provider for req and explains why.
func (r *Registry) SelectProvider(req SelectionRequest) SelectionDecision {
	role := strings.ToLower(strings.TrimSpace(req.Role))
	if role == "" {
		role = "secretary"
	}
	out := SelectionDecision{Role: role}
	if r == nil {
		out.Reason = "模型注册表未初始化"
		return out
	}
	policy := r.RoutingPolicy()

	// Collect all available text-generation candidates.
	var candidates []Provider
	for _, p := range r.Providers() {
		if p.Embedding || p.Transcription || p.Disabled || !r.providerAvailable(p) {
			continue
		}
		candidates = append(candidates, p)
	}
	out.CandidatesCount = len(candidates)
	if len(candidates) == 0 {
		out.Reason = "当前没有可用的文本模型，请在设置或模型池中连接模型"
		return out
	}

	pick := func(p Provider, reason string, fallback bool) SelectionDecision {
		out.ProviderID = p.ID
		out.ProviderName = p.Name
		out.Model = p.Model
		out.Tier = inferProviderTier(p)
		out.Local = p.Local
		out.Reason = reason
		out.FallbackUsed = fallback
		return out
	}

	findByID := func(id string) (Provider, bool) {
		for _, c := range candidates {
			if c.ID == id {
				return c, true
			}
		}
		return Provider{}, false
	}

	// 1. Explicit manual override wins if available.
	if req.ManualProviderID != "" && req.ManualProviderID != "auto" {
		if p, ok := findByID(req.ManualProviderID); ok {
			return pick(p, "按用户手动指定模型执行", false)
		}
	}

	// 2. Role-specific pin in RoutingPolicy.
	var pinned string
	switch role {
	case "secretary":
		pinned = policy.SecretaryProvider
	case "deputy":
		pinned = policy.DeputyProvider
	case "background":
		pinned = policy.BackgroundProvider
	case "private":
		pinned = policy.PrivateProvider
	}
	if pinned != "" && pinned != "auto" {
		if p, ok := findByID(pinned); ok {
			return pick(p, fmt.Sprintf("按 %s 场景固定策略选用", roleLabel(role)), false)
		}
	}

	// 3. Filter by strict capability constraints if matching candidates exist.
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
	if req.RequireSearch {
		filter(func(p Provider) bool { return p.Search || p.Protocol == "codex" })
	}
	if req.RequireVision {
		filter(func(p Provider) bool { return p.Vision || p.Protocol == "codex" || p.Protocol == "openai" })
	}

	// 4. Budget-aware downgrade when utilization crosses configured threshold.
	budgetTriggered := policy.BudgetDowngradePct > 0 && req.BudgetUtilization >= float64(policy.BudgetDowngradePct)/100.0
	if budgetTriggered {
		sort.SliceStable(pool, func(i, j int) bool {
			ci, cj := providerCostScore(pool[i]), providerCostScore(pool[j])
			if ci != cj {
				return ci < cj
			}
			return pool[i].ID < pool[j].ID
		})
		return pick(pool[0], fmt.Sprintf("当日预算使用已达 %.0f%%（阈值 %d%%），自动降级至低成本/本地模型", req.BudgetUtilization*100, policy.BudgetDowngradePct), fallback)
	}

	// 5. Score candidates by role preference & cost efficiency.
	score := func(p Provider) int {
		tier := inferProviderTier(p)
		s := 0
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
	var reason string
	switch role {
	case "background":
		if chosen.Local || chosen.CostMode == "free" {
			reason = "后台记忆整理自动优先本地/免费模型，零 Token 消耗"
		} else {
			reason = fmt.Sprintf("后台高频整理自动选用轻量高性价比档（%s）控成本", inferProviderTier(chosen))
		}
	case "deputy":
		reason = fmt.Sprintf("副手深度起草/规划自动选用强能力档（%s）保障质量", inferProviderTier(chosen))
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
		reason = fmt.Sprintf("日常秘书对话自动匹配均衡响应档（%s）", inferProviderTier(chosen))
	}
	if fallback && !strings.Contains(reason, "回退") {
		reason += "（部分能力约束已自动回退）"
	}
	return pick(chosen, reason, fallback)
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
	if id == "" || len(id) > 64 || id == "manual" || id == "auto" || id == "chatgpt" || id == "chatgpt-direct" || id == "openai-api" || id == "openai-embedding" {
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
	// Preserve existing key if editing the same provider with blank key.
	found := -1
	for i, existing := range settings.Pool {
		if existing.ID == p.ID {
			found = i
			if p.APIKey == "" && existing.BaseURL == p.BaseURL {
				p.APIKey = existing.APIKey
			}
			break
		}
	}
	if !p.Local && p.APIKey == "" {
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
	return r.PoolStatus(), nil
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
	return r.PoolStatus(), nil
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
	polCopy := pol
	settings.Routing = &polCopy
	if err := r.writeSettings(settings); err != nil {
		return PoolStatus{}, err
	}
	return r.PoolStatus(), nil
}
