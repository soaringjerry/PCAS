package ai

import (
	"net/url"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func matchAccountURL(acc ProviderAccount, rawURL string) bool {
	a := strings.TrimRight(strings.ToLower(strings.TrimSpace(acc.BaseURL)), "/")
	b := strings.TrimRight(strings.ToLower(strings.TrimSpace(rawURL)), "/")
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	if acc.Kind == "gemini" {
		if strings.TrimSuffix(a, "/openai") == strings.TrimSuffix(b, "/openai") {
			return true
		}
	}
	return false
}

func slugifyAccountHost(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	var b strings.Builder
	lastDash := false
	for _, r := range h {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "custom-provider"
	}
	if len(out) > 48 {
		out = strings.Trim(out[:48], "-")
	}
	if out == AccountCodex || out == AccountSIWC || out == AccountOpenRouter || out == "auto" || out == "manual" || out == "all" {
		out = "provider-" + out
	}
	return out
}

func inferLegacyAccountMeta(rawURL, protocol string, local bool, fallbackName string) (id, name, kind, defaultProto, canonicalURL string, ok bool) {
	trimmed := strings.TrimRight(strings.TrimSpace(rawURL), "/")
	if trimmed == "" || isOpenRouterURL(trimmed) {
		return "", "", "", "", "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "", "", "", "", "", false
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	switch {
	case host == "generativelanguage.googleapis.com":
		return "gemini", "Google Gemini", "gemini", "gemini", DefaultGeminiBaseURL, true
	case host == "api.openai.com":
		return "openai", "OpenAI 官方", "openai_compat", "openai", "https://api.openai.com/v1", true
	case host == "api.anthropic.com":
		return "anthropic", "Anthropic 官方", "anthropic", "anthropic", "https://api.anthropic.com/v1", true
	case host == "api.deepseek.com":
		return "deepseek", "DeepSeek", "openai_compat", "openai", "https://api.deepseek.com/v1", true
	case host == "api.siliconflow.cn":
		return "siliconflow", "硅基流动", "openai_compat", "openai", "https://api.siliconflow.cn/v1", true
	case host == "dashscope.aliyuncs.com":
		return "dashscope", "阿里百炼", "openai_compat", "openai", "https://dashscope.aliyuncs.com/compatible-mode/v1", true
	case host == "open.bigmodel.cn":
		return "zhipu", "智谱 GLM", "openai_compat", "openai", "https://open.bigmodel.cn/api/paas/v4", true
	case host == "api.x.ai":
		return "xai", "xAI", "openai_compat", "openai", "https://api.x.ai/v1", true
	case host == "api.groq.com":
		return "groq", "Groq", "openai_compat", "openai", "https://api.groq.com/openai/v1", true
	case host == "api.moonshot.cn":
		return "moonshot", "Moonshot Kimi", "openai_compat", "openai", "https://api.moonshot.cn/v1", true
	case (host == "127.0.0.1" || host == "localhost" || host == "::1") && port == "11434":
		return "ollama", "本地 Ollama", "local", "openai", trimmed, true
	}

	isLocal := local || host == "127.0.0.1" || host == "localhost" || host == "::1"
	kind = "openai_compat"
	defaultProto = "openai"
	if isLocal {
		kind = "local"
	} else if protocol == "anthropic" {
		kind = "anthropic"
		defaultProto = "anthropic"
	} else if protocol == "responses" {
		defaultProto = "responses"
	}
	name = strings.TrimSpace(fallbackName)
	if name == "" || name == "OpenAI 兼容 API" || name == "OpenAI 向量索引" {
		name = u.Host
	}
	if len(name) > 80 {
		name = name[:80]
	}
	return slugifyAccountHost(u.Host), name, kind, defaultProto, trimmed, true
}

// synthesizedLegacyAccounts derives Tier-3 ProviderAccounts from pre-3-tier
// credentials stored in settings.Pool, settings.Text, settings.Embedding,
// settings.Transcription, settings.Decision, or configured static providers
// that do not yet have an explicit entry in settings.Accounts.
func (r *Registry) synthesizedLegacyAccounts(settings connectionFile) []ProviderAccount {
	explicit := make([]ProviderAccount, 0, len(settings.Accounts))
	usedIDs := map[string]bool{
		AccountCodex:      true,
		AccountSIWC:       true,
		AccountOpenRouter: true,
	}
	for _, raw := range settings.Accounts {
		norm := normalizeAccount(raw)
		explicit = append(explicit, norm)
		usedIDs[norm.ID] = true
	}

	matchesExplicit := func(rawURL string) bool {
		for _, acc := range explicit {
			if matchAccountURL(acc, rawURL) {
				return true
			}
		}
		return false
	}

	out := []ProviderAccount{}
	indexByID := map[string]int{}

	addCandidate := func(rawURL, apiKey, protocol string, local bool, fallbackName string) {
		key := strings.TrimSpace(apiKey)
		if key == "local" && local {
			key = ""
		}
		if !local && key == "" {
			return
		}
		if matchesExplicit(rawURL) {
			return
		}
		id, name, kind, defaultProto, canonicalURL, ok := inferLegacyAccountMeta(rawURL, protocol, local, fallbackName)
		if !ok || usedIDs[id] {
			return
		}
		if idx, exists := indexByID[id]; exists {
			if out[idx].APIKey == "" && key != "" {
				out[idx].APIKey = key
			}
			return
		}
		acc := normalizeAccount(ProviderAccount{
			ID:               id,
			Name:             name,
			Kind:             kind,
			DefaultProtocol:  defaultProto,
			BaseURL:          canonicalURL,
			APIKey:           key,
			Local:            kind == "local" || local,
			DefaultTrustTier: normalizeTrustTier("", kind == "local" || local),
			Enabled:          true,
		})
		indexByID[acc.ID] = len(out)
		out = append(out, acc)
	}

	for _, cp := range settings.Pool {
		if strings.TrimSpace(cp.AccountID) != "" {
			continue
		}
		addCandidate(cp.BaseURL, cp.APIKey, cp.Protocol, cp.Local, cp.Name)
	}
	if settings.Text != nil {
		addCandidate(settings.Text.BaseURL, settings.Text.APIKey, "openai", false, "OpenAI 官方")
	}
	if settings.Embedding != nil {
		addCandidate(settings.Embedding.BaseURL, settings.Embedding.APIKey, "openai", false, "OpenAI 官方")
	}
	if settings.Transcription != nil {
		addCandidate(settings.Transcription.BaseURL, settings.Transcription.APIKey, "openai", settings.Transcription.Local, settings.Transcription.Name)
	}
	if settings.Decision != nil {
		addCandidate(settings.Decision.BaseURL, settings.Decision.APIKey, DecisionProtocol, false, "决策接口")
	}
	if r != nil {
		for _, p := range r.Config.Providers {
			if p.Protocol == "codex" || p.Protocol == "siwc" || p.BaseURL == "" {
				continue
			}
			if !r.providerAvailable(p) {
				continue
			}
			addCandidate(p.BaseURL, r.providerAPIKey(p), p.Protocol, p.Local, p.Name)
		}
	}
	return out
}

// adoptLegacyEntriesForAccount links unlinked legacy pool entries to acc and
// propagates a rotated key to matching legacy text/embedding/ASR/decision entries.
func adoptLegacyEntriesForAccount(settings *connectionFile, acc ProviderAccount, rotatedKey bool) {
	for i := range settings.Pool {
		cp := &settings.Pool[i]
		if cp.AccountID == "" && matchAccountURL(acc, cp.BaseURL) {
			cp.AccountID = acc.ID
			if cp.APIKey == acc.APIKey || rotatedKey {
				cp.APIKey = ""
			}
			if matchAccountURL(acc, cp.BaseURL) {
				cp.BaseURL = ""
			}
		}
	}
	if !rotatedKey || acc.APIKey == "" {
		return
	}
	if settings.Text != nil && matchAccountURL(acc, settings.Text.BaseURL) {
		settings.Text.APIKey = acc.APIKey
	}
	if settings.Embedding != nil && matchAccountURL(acc, settings.Embedding.BaseURL) {
		settings.Embedding.APIKey = acc.APIKey
	}
	if settings.Transcription != nil && matchAccountURL(acc, settings.Transcription.BaseURL) {
		settings.Transcription.APIKey = acc.APIKey
	}
	if settings.Decision != nil && matchAccountURL(acc, settings.Decision.BaseURL) {
		settings.Decision.APIKey = acc.APIKey
	}
}

func isLegacyManagedModelID(id string) bool {
	switch id {
	case "openai-api", "openai-embedding", managedTranscriptionID, decisionID:
		return true
	default:
		return false
	}
}

func isLegacyEntryManaged(settings connectionFile, id string) bool {
	switch id {
	case "openai-api":
		return settings.Text != nil
	case "openai-embedding":
		return settings.Embedding != nil
	case managedTranscriptionID:
		return settings.Transcription != nil
	case decisionID:
		return settings.Decision != nil || openRouterSharedKey(settings) != ""
	default:
		return false
	}
}

// saveLegacyManagedModel lets the unified Tier-2 model editor update legacy
// settings.Text / settings.Embedding / settings.Transcription / settings.Decision
// entries without needing any legacy UI fold.
func (r *Registry) saveLegacyManagedModel(settings *connectionFile, p PoolProvider, linkedAcc ProviderAccount, hasAcc bool) error {
	resolved, ok := resolveAccountForPool(r, *settings, p)
	if !ok {
		return memory.ErrInvalid
	}
	baseURL := strings.TrimRight(strings.TrimSpace(resolved.BaseURL), "/")
	apiKey := strings.TrimSpace(resolved.APIKey)
	if hasAcc && apiKey == "" {
		apiKey = linkedAcc.APIKey
	}
	masterKey := openRouterMasterKey(*settings)

	switch p.ID {
	case "openai-api", "openai-embedding":
		role := "text"
		prev := settings.Text
		if p.ID == "openai-embedding" {
			role = "embedding"
			prev = settings.Embedding
		}
		if apiKey == "" && prev != nil && strings.EqualFold(strings.TrimRight(prev.BaseURL, "/"), baseURL) {
			apiKey = prev.APIKey
		}
		if isOpenRouterURL(baseURL) && masterKey != "" && apiKey == masterKey {
			apiKey = ""
		}
		c := Connection{
			BaseURL:     baseURL,
			APIKey:      apiKey,
			Model:       resolved.Model,
			MaxOutput:   resolved.MaxOutput,
			InputPrice:  resolved.InputPrice,
			OutputPrice: resolved.OutputPrice,
		}
		if prev != nil && role == "text" {
			c.Default = prev.Default
		}
		if role == "embedding" {
			c.OutputPrice = 0
			c.Default = false
		}
		if !validConnection(c, role) {
			return memory.ErrInvalid
		}
		effKey := c.APIKey
		if effKey == "" && isOpenRouterURL(c.BaseURL) {
			effKey = openRouterSharedKey(*settings)
		}
		if !resolved.Local && effKey == "" {
			return memory.ErrInvalid
		}
		if role == "text" {
			settings.Text = &c
		} else {
			settings.Embedding = &c
		}
		return nil

	case managedTranscriptionID:
		prev := settings.Transcription
		if apiKey == "" && prev != nil && strings.EqualFold(strings.TrimRight(prev.BaseURL, "/"), baseURL) {
			apiKey = prev.APIKey
		}
		if isOpenRouterURL(baseURL) && masterKey != "" && apiKey == masterKey {
			apiKey = ""
		}
		providerKind := "custom"
		switch {
		case isOpenRouterURL(baseURL):
			providerKind = "openrouter"
		case strings.Contains(strings.ToLower(baseURL), "api.openai.com"):
			providerKind = "openai"
		case strings.Contains(strings.ToLower(baseURL), "groq.com"):
			providerKind = "groq"
		case strings.Contains(strings.ToLower(baseURL), "siliconflow"):
			providerKind = "siliconflow"
		case resolved.Local:
			providerKind = "local"
		}
		costMode := resolved.CostMode
		if costMode == "" {
			if resolved.AudioPerMinute == 0 {
				costMode = "free"
			} else {
				costMode = "paid"
			}
		}
		cfg := TranscriptionConfig{
			Provider:       providerKind,
			Name:           resolved.Name,
			BaseURL:        baseURL,
			APIKey:         apiKey,
			Model:          resolved.Model,
			Language:       resolved.Language,
			AudioPerMinute: resolved.AudioPerMinute,
			CostMode:       costMode,
			Local:          resolved.Local,
			Enabled:        resolved.Enabled,
		}
		if !validTranscriptionConfig(cfg) {
			return memory.ErrInvalid
		}
		effKey := cfg.APIKey
		if effKey == "" && isOpenRouterURL(cfg.BaseURL) {
			effKey = openRouterSharedKey(*settings)
		}
		if cfg.Enabled && !cfg.Local && effKey == "" {
			return memory.ErrInvalid
		}
		settings.Transcription = &cfg
		return nil

	case decisionID:
		prev := settings.Decision
		if apiKey == "" && prev != nil && strings.EqualFold(strings.TrimRight(prev.BaseURL, "/"), baseURL) {
			apiKey = prev.APIKey
		}
		if apiKey == openRouterSharedKey(*settings) {
			apiKey = ""
		}
		enabled := resolved.Enabled
		cfg := DecisionSettings{
			Enabled:       &enabled,
			BaseURL:       baseURL,
			APIKey:        apiKey,
			Model:         resolved.Model,
			InputUSDPer1M: resolved.InputPrice,
		}.normalized()
		if !validConnection(Connection{BaseURL: cfg.BaseURL, Model: cfg.Model, APIKey: cfg.APIKey, InputPrice: cfg.InputUSDPer1M}, "text") ||
			!validOpenRouterConfig(OpenRouterConfig{BaseURL: cfg.BaseURL, APIKey: cfg.APIKey}) {
			return memory.ErrInvalid
		}
		settings.Decision = &cfg
		return nil
	}
	return memory.ErrInvalid
}

func deleteLegacyManagedModel(settings *connectionFile, id string) bool {
	switch id {
	case "openai-api":
		if settings.Text == nil {
			return false
		}
		settings.Text = nil
		return true
	case "openai-embedding":
		if settings.Embedding == nil {
			return false
		}
		settings.Embedding = nil
		return true
	case managedTranscriptionID:
		if settings.Transcription == nil {
			return false
		}
		settings.Transcription = nil
		return true
	case decisionID:
		if settings.Decision == nil && openRouterSharedKey(*settings) == "" {
			return false
		}
		disabled := false
		base := DefaultOpenRouterBaseURL
		model := DefaultDecisionModel
		if settings.Decision != nil {
			norm := settings.Decision.normalized()
			base = norm.BaseURL
			model = norm.Model
		}
		settings.Decision = &DecisionSettings{
			Enabled: &disabled,
			BaseURL: base,
			Model:   model,
		}
		if settings.Routing == nil {
			pol := defaultRoutingPolicy()
			settings.Routing = &pol
		}
		settings.Routing.DecisionProvider = "off"
		return true
	default:
		return false
	}
}

// promoteStandaloneModelToAccount ensures any new provider API added directly in
// Tier 2 automatically appears in Tier 3's provider repository and shares its
// credential cleanly for future models.
func promoteStandaloneModelToAccount(settings *connectionFile, p *PoolProvider, resolved PoolProvider) {
	if p.AccountID != "" || resolved.BaseURL == "" || resolved.Protocol == "codex" || resolved.Protocol == "siwc" {
		return
	}
	if isOpenRouterURL(resolved.BaseURL) {
		p.AccountID = AccountOpenRouter
		if settings.OpenRouter == nil && p.APIKey != "" {
			cfg := OpenRouterConfig{
				BaseURL: resolved.BaseURL,
				APIKey:  p.APIKey,
				SiteURL: DefaultOpenRouterSiteURL,
				AppName: DefaultOpenRouterAppName,
			}
			if validOpenRouterConfig(cfg) {
				settings.OpenRouter = &cfg
				p.APIKey = ""
				p.BaseURL = ""
			}
		} else if p.APIKey == openRouterMasterKey(*settings) {
			p.APIKey = ""
		}
		return
	}
	for i := range settings.Accounts {
		norm := normalizeAccount(settings.Accounts[i])
		if matchAccountURL(norm, resolved.BaseURL) {
			p.AccountID = norm.ID
			if norm.APIKey == "" && p.APIKey != "" {
				settings.Accounts[i].APIKey = p.APIKey
				norm.APIKey = p.APIKey
			}
			if p.APIKey == norm.APIKey {
				p.APIKey = ""
			}
			if matchAccountURL(norm, p.BaseURL) {
				p.BaseURL = ""
			}
			return
		}
	}
	if len(settings.Accounts) >= 32 {
		return
	}
	baseID, name, kind, defaultProto, canonicalURL, ok := inferLegacyAccountMeta(resolved.BaseURL, resolved.Protocol, resolved.Local, resolved.Name)
	if !ok {
		return
	}
	used := map[string]bool{AccountCodex: true, AccountSIWC: true, AccountOpenRouter: true}
	for _, existing := range settings.Accounts {
		used[strings.ToLower(strings.TrimSpace(existing.ID))] = true
	}
	accID := baseID
	if used[accID] {
		for n := 2; n < 100; n++ {
			cand := baseID
			if len(cand) > 56 {
				cand = cand[:56]
			}
			cand = cand + "-" + string(rune('0'+n/10)) + string(rune('0'+n%10))
			if n < 10 {
				cand = baseID + "-" + string(rune('0'+n))
			}
			if !used[cand] {
				accID = cand
				break
			}
		}
	}
	if used[accID] {
		return
	}
	newAcc := normalizeAccount(ProviderAccount{
		ID:               accID,
		Name:             name,
		Kind:             kind,
		DefaultProtocol:  defaultProto,
		BaseURL:          canonicalURL,
		APIKey:           p.APIKey,
		Local:            kind == "local" || resolved.Local,
		DefaultTrustTier: normalizeTrustTier("", kind == "local" || resolved.Local),
		Enabled:          true,
	})
	if !validProviderAccount(newAcc) {
		return
	}
	settings.Accounts = append(settings.Accounts, newAcc)
	p.AccountID = newAcc.ID
	p.APIKey = ""
	if matchAccountURL(newAcc, p.BaseURL) {
		p.BaseURL = ""
	}
	adoptLegacyEntriesForAccount(settings, newAcc, false)
}

func isBuiltInSubscriptionID(id string) bool {
	return id == "chatgpt" || id == "chatgpt-direct"
}

// normalizeBuiltInSubscriptionEdit enforces immutable subscription protocol and
// account bindings when editing built-in chatgpt (Codex) or chatgpt-direct (SIWC)
// directly in Tier 2, while preserving built-in budget estimation prices.
func (r *Registry) normalizeBuiltInSubscriptionEdit(p *PoolProvider) {
	if !isBuiltInSubscriptionID(p.ID) {
		return
	}
	p.Modality = ModalityChat
	p.BaseURL = ""
	p.APIKey = ""
	p.Local = false
	p.CostMode = "subscription"
	if p.ID == "chatgpt" {
		p.AccountID = AccountCodex
		p.Protocol = "codex"
	} else {
		p.AccountID = AccountSIWC
		p.Protocol = "siwc"
	}
	if r == nil {
		return
	}
	for _, base := range r.Config.Providers {
		if base.ID != p.ID {
			continue
		}
		if p.Name == "" {
			p.Name = base.Name
		}
		if p.InputPrice == 0 && p.OutputPrice == 0 {
			p.InputPrice = base.InputPerMillion
			p.OutputPrice = base.OutputPerMillion
		}
		if p.MaxOutput == 0 {
			p.MaxOutput = base.MaxOutput
		}
		if base.Search && !p.Search {
			p.Search = true
		}
		if base.Vision && !p.Vision {
			p.Vision = true
		}
		break
	}
}
