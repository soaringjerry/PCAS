package ai

import (
	"net/url"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
)

const (
	AccountCodex      = "codex"
	AccountSIWC       = "siwc"
	AccountOpenRouter = "openrouter"

	ModalityChat          = "chat"
	ModalityEmbedding     = "embedding"
	ModalityTranscription = "transcription"
	ModalityDecision      = "decision"

	DefaultGeminiBaseURL = "https://generativelanguage.googleapis.com/v1beta"
)

// ProviderAccount represents a Tier-3 upstream provider, subscription,
// aggregator, or local inference server. Credentials live only in the private
// server-side settings file and are never serialized to clients.
type ProviderAccount struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Kind             string `json:"kind"` // openai_compat, anthropic, gemini, openrouter, local
	DefaultProtocol  string `json:"default_protocol,omitempty"`
	BaseURL          string `json:"base_url,omitempty"`
	APIKey           string `json:"api_key,omitempty"`
	Local            bool   `json:"local,omitempty"`
	DefaultTrustTier string `json:"default_trust_tier,omitempty"` // local, trusted_cloud, restricted
	AppName          string `json:"app_name,omitempty"`
	SiteURL          string `json:"site_url,omitempty"`
	Enabled          bool   `json:"enabled"`
}

// AccountView is the safe public representation of a Tier-3 provider account.
type AccountView struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Kind              string `json:"kind"` // codex, siwc, openrouter, openai_compat, anthropic, gemini, local
	DefaultProtocol   string `json:"default_protocol"`
	BaseURL           string `json:"base_url,omitempty"`
	Local             bool   `json:"local"`
	DefaultTrustTier  string `json:"default_trust_tier"`
	AppName           string `json:"app_name,omitempty"`
	SiteURL           string `json:"site_url,omitempty"`
	Enabled           bool   `json:"enabled"`
	Available         bool   `json:"available"`
	KeyConfigured     bool   `json:"key_configured"`
	BuiltIn           bool   `json:"built_in"`
	Managed           bool   `json:"managed"`
	ModelsCount       int    `json:"models_count"`
	SupportsDiscovery bool   `json:"supports_discovery"`
}

// AccountsStatus bundles all Tier-3 accounts and editability for the UI.
type AccountsStatus struct {
	Editable bool          `json:"editable"`
	Accounts []AccountView `json:"accounts"`
}

// ActiveSlots summarizes the currently effective model IDs for specialist and
// multimodal Tier-1 assignments.
type ActiveSlots struct {
	VisionProvider        string `json:"vision_provider,omitempty"`
	EmbeddingProvider     string `json:"embedding_provider,omitempty"`
	TranscriptionProvider string `json:"transcription_provider,omitempty"`
	DecisionProvider      string `json:"decision_provider,omitempty"`
}

func normalizeModality(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", ModalityChat:
		return ModalityChat
	case ModalityEmbedding:
		return ModalityEmbedding
	case ModalityTranscription, "asr", "audio":
		return ModalityTranscription
	case ModalityDecision, "jev":
		return ModalityDecision
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func providerModality(p Provider) string {
	switch {
	case p.Embedding:
		return ModalityEmbedding
	case p.Transcription:
		return ModalityTranscription
	case p.Protocol == DecisionProtocol:
		return ModalityDecision
	default:
		return ModalityChat
	}
}

func normalizeTrustTier(raw string, local bool) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "local", "trusted_cloud", "restricted":
		return strings.ToLower(strings.TrimSpace(raw))
	}
	if local {
		return "local"
	}
	return "trusted_cloud"
}

func defaultProtocolForAccountKind(kind string) string {
	switch kind {
	case AccountCodex:
		return "codex"
	case AccountSIWC:
		return "siwc"
	case "anthropic":
		return "anthropic"
	case "gemini":
		return "gemini"
	default:
		return "openai"
	}
}

func normalizeAccount(in ProviderAccount) ProviderAccount {
	in.ID = strings.ToLower(strings.TrimSpace(in.ID))
	in.Name = strings.TrimSpace(in.Name)
	in.Kind = strings.ToLower(strings.TrimSpace(in.Kind))
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	in.APIKey = strings.TrimSpace(in.APIKey)
	in.AppName = strings.TrimSpace(in.AppName)
	in.SiteURL = strings.TrimSpace(in.SiteURL)
	if in.Kind == "" {
		if in.Local {
			in.Kind = "local"
		} else {
			in.Kind = "openai_compat"
		}
	}
	if in.Kind == "local" {
		in.Local = true
	}
	if in.Kind == AccountOpenRouter && in.BaseURL == "" {
		in.BaseURL = DefaultOpenRouterBaseURL
	}
	if in.Kind == "gemini" && in.BaseURL == "" {
		in.BaseURL = DefaultGeminiBaseURL
	}
	if in.DefaultProtocol == "" {
		in.DefaultProtocol = defaultProtocolForAccountKind(in.Kind)
	}
	in.DefaultTrustTier = normalizeTrustTier(in.DefaultTrustTier, in.Local)
	return in
}

func validAccountID(id string) bool {
	if id == "" || len(id) > 64 || id == "auto" || id == "manual" || id == "all" {
		return false
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func validProviderAccount(in ProviderAccount) bool {
	if !validAccountID(in.ID) || in.ID == AccountCodex || in.ID == AccountSIWC {
		return false
	}
	if in.Name == "" || len(in.Name) > 80 {
		return false
	}
	switch in.Kind {
	case "openai_compat", "anthropic", "gemini", AccountOpenRouter, "local":
	default:
		return false
	}
	switch in.DefaultProtocol {
	case "openai", "responses", "anthropic", "gemini":
	default:
		return false
	}
	u, err := url.Parse(in.BaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if !in.Local && isBlockedCloudEndpoint(u.Hostname()) {
		return false
	}
	if len(in.APIKey) > 8192 || strings.ContainsAny(in.APIKey, "\r\n") {
		return false
	}
	if len(in.AppName) > 80 || len(in.SiteURL) > 200 {
		return false
	}
	if in.Kind == AccountOpenRouter {
		return validOpenRouterConfig(OpenRouterConfig{
			BaseURL: in.BaseURL,
			APIKey:  in.APIKey,
			SiteURL: in.SiteURL,
			AppName: in.AppName,
		})
	}
	return true
}

func openRouterAccountFromSettings(settings connectionFile) ProviderAccount {
	base := DefaultOpenRouterBaseURL
	appName := DefaultOpenRouterAppName
	siteURL := DefaultOpenRouterSiteURL
	key := openRouterSharedKey(settings)
	if settings.OpenRouter != nil {
		if strings.TrimSpace(settings.OpenRouter.BaseURL) != "" {
			base = strings.TrimRight(strings.TrimSpace(settings.OpenRouter.BaseURL), "/")
		}
		if strings.TrimSpace(settings.OpenRouter.AppName) != "" {
			appName = strings.TrimSpace(settings.OpenRouter.AppName)
		}
		if strings.TrimSpace(settings.OpenRouter.SiteURL) != "" {
			siteURL = strings.TrimSpace(settings.OpenRouter.SiteURL)
		}
	}
	return ProviderAccount{
		ID:               AccountOpenRouter,
		Name:             "OpenRouter",
		Kind:             AccountOpenRouter,
		DefaultProtocol:  "openai",
		BaseURL:          base,
		APIKey:           key,
		DefaultTrustTier: "trusted_cloud",
		AppName:          appName,
		SiteURL:          siteURL,
		Enabled:          true,
	}
}

func (r *Registry) resolveAccount(settings connectionFile, accountID string) (ProviderAccount, bool) {
	id := strings.ToLower(strings.TrimSpace(accountID))
	switch id {
	case "":
		return ProviderAccount{}, false
	case AccountCodex:
		return ProviderAccount{
			ID:               AccountCodex,
			Name:             "ChatGPT 订阅（Codex）",
			Kind:             AccountCodex,
			DefaultProtocol:  "codex",
			DefaultTrustTier: "trusted_cloud",
			Enabled:          true,
		}, r != nil && r.Codex != nil
	case AccountSIWC:
		return ProviderAccount{
			ID:               AccountSIWC,
			Name:             "ChatGPT 订阅（官方授权）",
			Kind:             AccountSIWC,
			DefaultProtocol:  "siwc",
			DefaultTrustTier: "trusted_cloud",
			Enabled:          true,
		}, r != nil && r.ChatGPT != nil
	case AccountOpenRouter:
		return openRouterAccountFromSettings(settings), true
	}
	for _, acc := range settings.Accounts {
		if strings.EqualFold(acc.ID, id) {
			return normalizeAccount(acc), true
		}
	}
	for _, acc := range r.synthesizedLegacyAccounts(settings) {
		if strings.EqualFold(acc.ID, id) {
			return acc, true
		}
	}
	return ProviderAccount{}, false
}

func resolveAccountForPool(r *Registry, settings connectionFile, cp PoolProvider) (PoolProvider, bool) {
	cp.AccountID = strings.ToLower(strings.TrimSpace(cp.AccountID))
	cp.Modality = normalizeModality(cp.Modality)
	if cp.AccountID == "" {
		return cp, true
	}
	acc, ok := r.resolveAccount(settings, cp.AccountID)
	if !ok {
		return cp, false
	}
	if !acc.Enabled {
		cp.Enabled = false
	}
	switch acc.Kind {
	case AccountCodex:
		cp.Protocol = "codex"
		cp.BaseURL = ""
		cp.APIKey = ""
		if cp.CostMode == "" {
			cp.CostMode = "subscription"
		}
	case AccountSIWC:
		cp.Protocol = "siwc"
		cp.BaseURL = ""
		cp.APIKey = ""
		if cp.CostMode == "" {
			cp.CostMode = "subscription"
		}
	case AccountOpenRouter:
		if cp.BaseURL == "" {
			cp.BaseURL = acc.BaseURL
		}
		if cp.APIKey == "" {
			cp.APIKey = acc.APIKey
		}
		if cp.Modality == ModalityDecision {
			cp.Protocol = DecisionProtocol
		} else if cp.Protocol == "" {
			cp.Protocol = "openai"
		}
	case "gemini":
		if cp.APIKey == "" {
			cp.APIKey = acc.APIKey
		}
		if cp.Modality == ModalityEmbedding {
			if cp.Protocol == "" {
				cp.Protocol = "gemini"
			}
			if cp.BaseURL == "" {
				cp.BaseURL = acc.BaseURL
			}
		} else {
			if cp.Protocol == "" {
				cp.Protocol = "openai"
			}
			if cp.BaseURL == "" {
				base := strings.TrimRight(acc.BaseURL, "/")
				if !strings.HasSuffix(strings.ToLower(base), "/openai") {
					base += "/openai"
				}
				cp.BaseURL = base
			}
		}
	default:
		if cp.BaseURL == "" {
			cp.BaseURL = acc.BaseURL
		}
		if cp.APIKey == "" {
			cp.APIKey = acc.APIKey
		}
		if acc.Local {
			cp.Local = true
		}
		if cp.Modality == ModalityDecision && cp.Protocol == "" {
			cp.Protocol = DecisionProtocol
		} else if cp.Protocol == "" {
			cp.Protocol = acc.DefaultProtocol
		}
	}
	return cp, true
}

func (r *Registry) inferAccountInfo(settings connectionFile, p Provider, explicitAccountID string) (id, name, trustTier string) {
	if explicitAccountID != "" {
		if acc, ok := r.resolveAccount(settings, explicitAccountID); ok {
			return acc.ID, acc.Name, acc.DefaultTrustTier
		}
		return explicitAccountID, explicitAccountID, normalizeTrustTier("", p.Local)
	}
	switch {
	case p.Protocol == "codex":
		return AccountCodex, "ChatGPT 订阅（Codex）", "trusted_cloud"
	case p.Protocol == "siwc":
		return AccountSIWC, "ChatGPT 订阅（官方授权）", "trusted_cloud"
	case isOpenRouterURL(p.BaseURL):
		return AccountOpenRouter, "OpenRouter", "trusted_cloud"
	}
	if !p.managed && !r.providerAvailable(p) {
		return "", "", normalizeTrustTier("", p.Local)
	}
	for _, acc := range settings.Accounts {
		norm := normalizeAccount(acc)
		if matchAccountURL(norm, p.BaseURL) {
			return norm.ID, norm.Name, norm.DefaultTrustTier
		}
	}
	for _, acc := range r.synthesizedLegacyAccounts(settings) {
		if matchAccountURL(acc, p.BaseURL) {
			return acc.ID, acc.Name, acc.DefaultTrustTier
		}
	}
	return "", "", normalizeTrustTier("", p.Local)
}

func (r *Registry) accountsFromSnapshot(settings connectionFile, catalog []PoolProviderView) []AccountView {
	counts := map[string]int{}
	for _, m := range catalog {
		if m.AccountID != "" {
			counts[m.AccountID]++
		}
	}
	views := []AccountView{}
	if r != nil && r.Codex != nil {
		views = append(views, AccountView{
			ID:                AccountCodex,
			Name:              "ChatGPT 订阅（Codex）",
			Kind:              AccountCodex,
			DefaultProtocol:   "codex",
			DefaultTrustTier:  "trusted_cloud",
			Enabled:           true,
			Available:         true,
			KeyConfigured:     true,
			BuiltIn:           true,
			ModelsCount:       counts[AccountCodex],
			SupportsDiscovery: true,
		})
	}
	if r != nil && r.ChatGPT != nil {
		avail := r.ChatGPT.Available()
		views = append(views, AccountView{
			ID:                AccountSIWC,
			Name:              "ChatGPT 订阅（官方授权）",
			Kind:              AccountSIWC,
			DefaultProtocol:   "siwc",
			DefaultTrustTier:  "trusted_cloud",
			Enabled:           true,
			Available:         avail,
			KeyConfigured:     avail,
			BuiltIn:           true,
			ModelsCount:       counts[AccountSIWC],
			SupportsDiscovery: true,
		})
	}
	orAcc := openRouterAccountFromSettings(settings)
	orConfigured := orAcc.APIKey != ""
	views = append(views, AccountView{
		ID:                AccountOpenRouter,
		Name:              orAcc.Name,
		Kind:              AccountOpenRouter,
		DefaultProtocol:   "openai",
		BaseURL:           orAcc.BaseURL,
		DefaultTrustTier:  orAcc.DefaultTrustTier,
		AppName:           orAcc.AppName,
		SiteURL:           orAcc.SiteURL,
		Enabled:           true,
		Available:         orConfigured,
		KeyConfigured:     orConfigured,
		BuiltIn:           true,
		Managed:           settings.OpenRouter != nil,
		ModelsCount:       counts[AccountOpenRouter],
		SupportsDiscovery: true,
	})
	for _, raw := range settings.Accounts {
		acc := normalizeAccount(raw)
		if acc.ID == AccountOpenRouter || acc.ID == AccountCodex || acc.ID == AccountSIWC {
			continue
		}
		keyOK := acc.Local || acc.APIKey != ""
		views = append(views, AccountView{
			ID:                acc.ID,
			Name:              acc.Name,
			Kind:              acc.Kind,
			DefaultProtocol:   acc.DefaultProtocol,
			BaseURL:           acc.BaseURL,
			Local:             acc.Local,
			DefaultTrustTier:  acc.DefaultTrustTier,
			AppName:           acc.AppName,
			SiteURL:           acc.SiteURL,
			Enabled:           acc.Enabled,
			Available:         acc.Enabled && keyOK,
			KeyConfigured:     keyOK,
			Managed:           true,
			ModelsCount:       counts[acc.ID],
			SupportsDiscovery: true,
		})
	}
	for _, acc := range r.synthesizedLegacyAccounts(settings) {
		keyOK := acc.Local || acc.APIKey != ""
		views = append(views, AccountView{
			ID:                acc.ID,
			Name:              acc.Name,
			Kind:              acc.Kind,
			DefaultProtocol:   acc.DefaultProtocol,
			BaseURL:           acc.BaseURL,
			Local:             acc.Local,
			DefaultTrustTier:  acc.DefaultTrustTier,
			AppName:           acc.AppName,
			SiteURL:           acc.SiteURL,
			Enabled:           acc.Enabled,
			Available:         acc.Enabled && keyOK,
			KeyConfigured:     keyOK,
			Managed:           true,
			ModelsCount:       counts[acc.ID],
			SupportsDiscovery: true,
		})
	}
	return views
}

// AccountsStatus returns all Tier-3 provider accounts and subscriptions.
func (r *Registry) AccountsStatus() AccountsStatus {
	if r == nil {
		return AccountsStatus{Accounts: []AccountView{}}
	}
	settings, _ := r.readSettings()
	policy := routingPolicyFromSettings(settings)
	providers := r.providersFromSettings(settings)
	status := r.poolStatusFromSnapshot(settings, policy, providers)
	return AccountsStatus{
		Editable: r.SettingsPath != "",
		Accounts: status.Accounts,
	}
}

// SaveAccount creates or updates a Tier-3 provider account (or updates OpenRouter).
func (r *Registry) SaveAccount(in ProviderAccount) (AccountsStatus, error) {
	if r == nil || r.SettingsPath == "" {
		return AccountsStatus{}, memory.ErrUnavailable
	}
	acc := normalizeAccount(in)
	if !validProviderAccount(acc) {
		return AccountsStatus{}, memory.ErrInvalid
	}

	// Keep the built-in OpenRouter account bidirectionally synced with OpenRouterConfig.
	if acc.ID == AccountOpenRouter || acc.Kind == AccountOpenRouter {
		if _, err := r.SaveOpenRouterConfig(OpenRouterConfig{
			BaseURL: acc.BaseURL,
			APIKey:  acc.APIKey,
			SiteURL: acc.SiteURL,
			AppName: acc.AppName,
		}); err != nil {
			return AccountsStatus{}, err
		}
		return r.AccountsStatus(), nil
	}

	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return AccountsStatus{}, err
	}
	rotatedKey := acc.APIKey != ""
	found := -1
	for i, existing := range settings.Accounts {
		if strings.EqualFold(existing.ID, acc.ID) {
			found = i
			if acc.APIKey == "" && matchAccountURL(normalizeAccount(existing), acc.BaseURL) {
				acc.APIKey = existing.APIKey
			}
			break
		}
	}
	if found < 0 && acc.APIKey == "" {
		for _, legacy := range r.synthesizedLegacyAccounts(settings) {
			if strings.EqualFold(legacy.ID, acc.ID) && matchAccountURL(legacy, acc.BaseURL) {
				acc.APIKey = legacy.APIKey
				break
			}
		}
	}
	if !acc.Local && acc.APIKey == "" {
		return AccountsStatus{}, memory.ErrInvalid
	}
	if found >= 0 {
		settings.Accounts[found] = acc
	} else {
		if len(settings.Accounts) >= 32 {
			return AccountsStatus{}, memory.ErrInvalid
		}
		settings.Accounts = append(settings.Accounts, acc)
	}
	adoptLegacyEntriesForAccount(&settings, acc, rotatedKey)
	if err := r.writeSettings(settings); err != nil {
		return AccountsStatus{}, err
	}
	providers := r.providersFromSettings(settings)
	status := r.poolStatusFromSnapshot(settings, routingPolicyFromSettings(settings), providers)
	return AccountsStatus{Editable: true, Accounts: status.Accounts}, nil
}

// DeleteAccount removes a user-managed Tier-3 account. When cascade is false
// and pool models still depend on it, it returns memory.ErrConflict.
func (r *Registry) DeleteAccount(id string, cascade bool) (AccountsStatus, []string, error) {
	if r == nil || r.SettingsPath == "" {
		return AccountsStatus{}, nil, memory.ErrUnavailable
	}
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" || id == AccountCodex || id == AccountSIWC {
		return AccountsStatus{}, nil, memory.ErrInvalid
	}
	if id == AccountOpenRouter {
		if _, err := r.DeleteOpenRouterConfig(); err != nil {
			return AccountsStatus{}, nil, err
		}
		return r.AccountsStatus(), nil, nil
	}

	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return AccountsStatus{}, nil, err
	}
	var targetAcc ProviderAccount
	foundInAccounts := false
	for _, acc := range settings.Accounts {
		if strings.EqualFold(acc.ID, id) {
			targetAcc = normalizeAccount(acc)
			foundInAccounts = true
			break
		}
	}
	foundLegacy := false
	if !foundInAccounts {
		for _, legacy := range r.synthesizedLegacyAccounts(settings) {
			if strings.EqualFold(legacy.ID, id) {
				targetAcc = legacy
				foundLegacy = true
				break
			}
		}
	}
	if !foundInAccounts && !foundLegacy {
		return AccountsStatus{}, nil, memory.ErrNotFound
	}
	var dependent []string
	for _, cp := range settings.Pool {
		if strings.EqualFold(cp.AccountID, id) || (cp.AccountID == "" && matchAccountURL(targetAcc, cp.BaseURL)) {
			dependent = append(dependent, cp.ID)
		}
	}
	if settings.Text != nil && matchAccountURL(targetAcc, settings.Text.BaseURL) {
		dependent = append(dependent, "openai-api")
	}
	if settings.Embedding != nil && matchAccountURL(targetAcc, settings.Embedding.BaseURL) {
		dependent = append(dependent, "openai-embedding")
	}
	if settings.Transcription != nil && matchAccountURL(targetAcc, settings.Transcription.BaseURL) {
		dependent = append(dependent, managedTranscriptionID)
	}
	if settings.Decision != nil && matchAccountURL(targetAcc, settings.Decision.BaseURL) {
		dependent = append(dependent, decisionID)
	}
	if len(dependent) > 0 && !cascade {
		return AccountsStatus{}, dependent, memory.ErrConflict
	}
	if foundInAccounts {
		nextAccounts := make([]ProviderAccount, 0, len(settings.Accounts))
		for _, acc := range settings.Accounts {
			if strings.EqualFold(acc.ID, id) {
				continue
			}
			nextAccounts = append(nextAccounts, acc)
		}
		settings.Accounts = nextAccounts
	}
	if len(dependent) > 0 {
		depSet := map[string]bool{}
		for _, depID := range dependent {
			depSet[depID] = true
		}
		nextPool := make([]PoolProvider, 0, len(settings.Pool))
		for _, cp := range settings.Pool {
			if !depSet[cp.ID] {
				nextPool = append(nextPool, cp)
			}
		}
		settings.Pool = nextPool
		if depSet["openai-api"] {
			settings.Text = nil
		}
		if depSet["openai-embedding"] {
			settings.Embedding = nil
		}
		if depSet[managedTranscriptionID] {
			settings.Transcription = nil
		}
		if depSet[decisionID] {
			settings.Decision = nil
		}
		if settings.Routing != nil {
			clearDeletedRoutingRefs(settings.Routing, depSet)
		}
	}
	if err := r.writeSettings(settings); err != nil {
		return AccountsStatus{}, nil, err
	}
	providers := r.providersFromSettings(settings)
	status := r.poolStatusFromSnapshot(settings, routingPolicyFromSettings(settings), providers)
	return AccountsStatus{Editable: true, Accounts: status.Accounts}, dependent, nil
}

func clearDeletedRoutingRefs(pol *RoutingPolicy, deleted map[string]bool) {
	if pol == nil {
		return
	}
	if deleted[pol.SecretaryProvider] {
		pol.SecretaryProvider = "auto"
	}
	if deleted[pol.DeputyProvider] {
		pol.DeputyProvider = "auto"
	}
	if deleted[pol.BackgroundProvider] {
		pol.BackgroundProvider = "auto"
	}
	if deleted[pol.PrivateProvider] {
		pol.PrivateProvider = "auto"
	}
	if deleted[pol.VisionProvider] {
		pol.VisionProvider = ""
	}
	if deleted[pol.EmbeddingProvider] {
		pol.EmbeddingProvider = ""
	}
	if deleted[pol.TranscriptionProvider] {
		pol.TranscriptionProvider = ""
	}
	if deleted[pol.DecisionProvider] {
		pol.DecisionProvider = ""
	}
}
