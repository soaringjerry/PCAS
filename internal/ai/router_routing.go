package ai

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
)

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
	if p.Protocol == "codex" || p.Protocol == "siwc" {
		return 0.01
	}
	in, out, _ := p.accountingRates()
	return in + out*2
}

func isSubscriptionProvider(p Provider) bool {
	return p.Protocol == "codex" || p.Protocol == "siwc"
}

func hasLocalOrFreeProvider(list []Provider) bool {
	for _, p := range list {
		if p.Local || (p.CostMode == "free" && !isSubscriptionProvider(p)) {
			return true
		}
	}
	return false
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

// SecretaryID returns the active foreground secretary provider ID,
// honoring Tier-1 "日常对话前台" routing before falling back to ExtractionID.
func (r *Registry) SecretaryID() string {
	if r == nil {
		return ""
	}
	if dec := r.SelectProvider(SelectionRequest{Role: "secretary"}); dec.ProviderID != "" {
		return dec.ProviderID
	}
	return r.ExtractionID()
}

// SetProviderEnabled syncs the Tier-2 agent enable/disable switch into the
// server-side model settings file so both API routing and background workers
// immediately skip disabled built-in or managed providers.
func (r *Registry) SetProviderEnabled(id string, enabled bool) error {
	if r == nil || r.SettingsPath == "" {
		return nil
	}
	norm := strings.ToLower(strings.TrimSpace(id))
	if norm == "" || norm == "manual" {
		return nil
	}
	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return err
	}
	changed := syncDisabledProviders(&settings, norm, enabled)
	for i := range settings.Pool {
		if strings.EqualFold(strings.TrimSpace(settings.Pool[i].ID), norm) && settings.Pool[i].Enabled != enabled {
			settings.Pool[i].Enabled = enabled
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return r.writeSettings(settings)
}

func applyDisabledProviders(out []Provider, disabled []string) {
	if len(disabled) == 0 {
		return
	}
	set := make(map[string]bool, len(disabled))
	for _, id := range disabled {
		if k := strings.ToLower(strings.TrimSpace(id)); k != "" {
			set[k] = true
		}
	}
	for i := range out {
		if set[strings.ToLower(strings.TrimSpace(out[i].ID))] {
			out[i].Disabled = true
		}
	}
}

func syncDisabledProviders(settings *connectionFile, id string, enabled bool) bool {
	norm := strings.ToLower(strings.TrimSpace(id))
	if norm == "" {
		return false
	}
	var next []string
	existed := false
	for _, item := range settings.DisabledProviders {
		k := strings.ToLower(strings.TrimSpace(item))
		if k == "" {
			continue
		}
		if k == norm {
			existed = true
			if !enabled {
				next = append(next, k)
			}
			continue
		}
		next = append(next, k)
	}
	if !enabled && !existed {
		next = append(next, norm)
		settings.DisabledProviders = next
		return true
	}
	if enabled && existed {
		settings.DisabledProviders = next
		return true
	}
	return false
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
	case "background", "ontology", "handover", "project_handover", "effort", "entity_compare", "entity_candidates", "datereview", "graph_weave", "graph_detective", "persona", "archivist", "scout", "butler", "auditor", "selfcheck", "dream_review", "curiosity":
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
		if req.RequireLocal && !p.IsLocalOrLAN() {
			continue
		}
		if p.ID == r.Config.JEVShadowProvider || p.Protocol == DecisionProtocol || p.Embedding || p.Transcription || p.Disabled || !r.providerAvailable(p) {
			continue
		}
		explicitSIWC := req.ManualProviderID == p.ID ||
			(role == "secretary" && policy.SecretaryProvider == p.ID) ||
			(role == "deputy" && policy.DeputyProvider == p.ID) ||
			(role == "background" && policy.BackgroundProvider == p.ID) ||
			(role == "private" && policy.PrivateProvider == p.ID)
		if p.Protocol == "siwc" && (r.ChatGPT == nil || strings.TrimSpace(p.Model) == "" || (!explicitSIWC && !r.ChatGPT.DefaultReady())) {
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

	// Take one shared snapshot. Keep capability constraints ahead of
	// cooldown preferences so an incompatible route cannot displace the
	// only eligible provider.
	lim := r.getRateLimiter()
	state, _ := lim.readShared()
	now := lim.now()
	cooling := func(p Provider) bool { return lim.cooldown(p.ID, state).After(now) }

	// 1. Explicit manual override wins if healthy.
	if req.ManualProviderID != "" && req.ManualProviderID != "auto" {
		if p, ok := findByID(candidates, req.ManualProviderID); ok && !cooling(p) {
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

	var healthy []Provider
	for _, p := range pool {
		if !cooling(p) {
			healthy = append(healthy, p)
		}
	}
	if len(healthy) > 0 {
		if req.ManualProviderID != "" && req.ManualProviderID != "auto" {
			if _, ok := findByID(candidates, req.ManualProviderID); ok {
				fallback = true
			}
		}
		pool = healthy
	} else if p, ok := findByID(pool, req.ManualProviderID); ok {
		return pick(p, "按用户手动指定模型执行", true, false)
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
			// Automatic routine jobs choose by cost below unless the background
			// pin is a zero-marginal-cost subscription and no local model is
			// preferred and available. Keep the general background pin for
			// specialist work and manual routing.
			if !policy.AutoEnabled || !RoutineBackground(req.Role) {
				pinned = policy.BackgroundProvider
			} else if p, ok := findByID(candidates, policy.BackgroundProvider); ok && isSubscriptionProvider(p) {
				if !policy.PreferLocalBackground || !hasLocalOrFreeProvider(pool) {
					pinned = policy.BackgroundProvider
				}
			}
		case "private":
			pinned = policy.PrivateProvider
		}
		if pinned != "" && pinned != "auto" {
			if p, ok := findByID(pool, pinned); ok {
				return pick(p, fmt.Sprintf("按 %s 场景固定策略选用", roleLabel(role)), fallback, false)
			}
			// Preserve an explicit pin during cooldown when auto-routing is off,
			// or when a pinned background subscription would otherwise spill onto
			// pay-per-token cloud APIs; the gateway will cleanly defer the job.
			if p, ok := findByID(candidates, pinned); ok {
				if !policy.AutoEnabled || (role == "background" && isSubscriptionProvider(p) && !hasLocalOrFreeProvider(pool)) {
					return pick(p, fmt.Sprintf("按 %s 场景固定策略选用（冷却中等待恢复）", roleLabel(role)), true, false)
				}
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
	// Never allow a warm foreground reader/specialist cache to anchor background jobs
	// onto an expensive pay-per-token balanced/reasoning model when a local, free,
	// subscription, or fast candidate is available.
	if stickyID := strings.TrimSpace(req.StickyProviderID); stickyID != "" && stickyID != "auto" {
		if p, ok := findByID(pool, stickyID); ok {
			stickyTier := inferProviderTier(p)
			allowSticky := preferredTier == "" || stickyTier == preferredTier
			if allowSticky && role == "background" && preferredTier == "" && providerCostScore(p) > 0.01 && stickyTier != "fast" {
				for _, cand := range pool {
					if providerCostScore(cand) <= 0.01 || inferProviderTier(cand) == "fast" {
						allowSticky = false
						break
					}
				}
			}
			if allowSticky {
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
