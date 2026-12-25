package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
)

// PoolProvider is a user-managed model entry in the unified multi-modality model catalog.
// APIKey is stored only in the private server-side settings file and never returned to clients.
type PoolProvider struct {
	ID                   string  `json:"id"`
	AccountID            string  `json:"account_id,omitempty"`
	Modality             string  `json:"modality,omitempty"` // chat, embedding, transcription, decision
	Name                 string  `json:"name"`
	Protocol             string  `json:"protocol"` // openai, responses, anthropic, codex, siwc, gemini, openrouter_decisions
	BaseURL              string  `json:"base_url,omitempty"`
	APIKey               string  `json:"api_key,omitempty"`
	Model                string  `json:"model"`
	MaxOutput            int     `json:"max_output_tokens,omitempty"`
	Tier                 string  `json:"tier,omitempty"` // fast, balanced, reasoning, local
	Local                bool    `json:"local,omitempty"`
	Uncensored           bool    `json:"uncensored,omitempty"`
	Vision               bool    `json:"vision,omitempty"`
	Search               bool    `json:"search,omitempty"`
	InputPrice           float64 `json:"input_usd_per_million"`
	OutputPrice          float64 `json:"output_usd_per_million"`
	AudioPerMinute       float64 `json:"audio_usd_per_minute,omitempty"`
	Language             string  `json:"language,omitempty"`
	Dimensions           int     `json:"dimensions,omitempty"`
	EmbeddingQueryPrefix string  `json:"embedding_query_prefix,omitempty"`
	CostMode             string  `json:"cost_mode,omitempty"` // paid, free, subscription
	Enabled              bool    `json:"enabled"`
}

func (p *PoolProvider) UnmarshalJSON(data []byte) error {
	type alias struct {
		ID                   string   `json:"id"`
		AccountID            string   `json:"account_id,omitempty"`
		Modality             string   `json:"modality,omitempty"`
		Name                 string   `json:"name"`
		Protocol             string   `json:"protocol"`
		BaseURL              string   `json:"base_url,omitempty"`
		APIKey               string   `json:"api_key,omitempty"`
		Model                string   `json:"model"`
		MaxOutput            int      `json:"max_output_tokens,omitempty"`
		Tier                 string   `json:"tier,omitempty"`
		Local                bool     `json:"local,omitempty"`
		Uncensored           bool     `json:"uncensored,omitempty"`
		Vision               bool     `json:"vision,omitempty"`
		Search               bool     `json:"search,omitempty"`
		InputUSD             *float64 `json:"input_usd_per_million"`
		OutputUSD            *float64 `json:"output_usd_per_million"`
		AudioUSD             *float64 `json:"audio_usd_per_minute"`
		InputCNY             *float64 `json:"input_cny_per_million"`
		OutputCNY            *float64 `json:"output_cny_per_million"`
		AudioCNY             *float64 `json:"audio_cny_per_minute"`
		Language             string   `json:"language,omitempty"`
		Dimensions           int      `json:"dimensions,omitempty"`
		EmbeddingQueryPrefix string   `json:"embedding_query_prefix,omitempty"`
		CostMode             string   `json:"cost_mode,omitempty"`
		Enabled              bool     `json:"enabled"`
	}
	var raw alias
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	p.ID = raw.ID
	p.AccountID = raw.AccountID
	p.Modality = raw.Modality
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
	p.Language = raw.Language
	p.Dimensions = raw.Dimensions
	p.EmbeddingQueryPrefix = raw.EmbeddingQueryPrefix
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
	if raw.AudioUSD != nil {
		p.AudioPerMinute = *raw.AudioUSD
	} else if raw.AudioCNY != nil {
		p.AudioPerMinute = *raw.AudioCNY
	}
	return nil
}

// PoolProviderView is the safe public view of any configured model (built-in or managed).
type PoolProviderView struct {
	ID                   string  `json:"id"`
	AccountID            string  `json:"account_id,omitempty"`
	AccountName          string  `json:"account_name,omitempty"`
	Modality             string  `json:"modality"`
	Name                 string  `json:"name"`
	Protocol             string  `json:"protocol"`
	BaseURL              string  `json:"base_url,omitempty"`
	Model                string  `json:"model"`
	MaxOutput            int     `json:"max_output_tokens,omitempty"`
	Tier                 string  `json:"tier"`
	Local                bool    `json:"local"`
	DefaultTrustTier     string  `json:"default_trust_tier,omitempty"`
	Uncensored           bool    `json:"uncensored"`
	Vision               bool    `json:"vision"`
	Search               bool    `json:"search"`
	InputPrice           float64 `json:"input_usd_per_million"`
	OutputPrice          float64 `json:"output_usd_per_million"`
	AudioPerMinute       float64 `json:"audio_usd_per_minute,omitempty"`
	Language             string  `json:"language,omitempty"`
	Dimensions           int     `json:"dimensions,omitempty"`
	EmbeddingQueryPrefix string  `json:"embedding_query_prefix,omitempty"`
	CostMode             string  `json:"cost_mode"`
	Enabled              bool    `json:"enabled"`
	Available            bool    `json:"available"`
	KeyConfigured        bool    `json:"key_configured"`
	Managed              bool    `json:"managed"`            // true for user-added or legacy-managed items
	BuiltIn              bool    `json:"built_in,omitempty"` // true for built-in static slots like chatgpt/chatgpt-direct
}

// RoutingPolicy controls Tier-1 automatic and explicit multi-modality model selection.
type RoutingPolicy struct {
	AutoEnabled           bool   `json:"auto_enabled"`
	BudgetDowngradePct    int    `json:"budget_downgrade_pct"` // 0 disables budget downgrade; default 80
	PreferLocalBackground bool   `json:"prefer_local_background"`
	AllowCodexCredits     bool   `json:"allow_codex_credits,omitempty"`
	SecretaryProvider     string `json:"secretary_provider,omitempty"`
	DeputyProvider        string `json:"deputy_provider,omitempty"`
	BackgroundProvider    string `json:"background_provider,omitempty"`
	PrivateProvider       string `json:"private_provider,omitempty"`
	VisionProvider        string `json:"vision_provider,omitempty"`
	EmbeddingProvider     string `json:"embedding_provider,omitempty"`
	TranscriptionProvider string `json:"transcription_provider,omitempty"`
	DecisionProvider      string `json:"decision_provider,omitempty"`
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

// PoolStatus bundles the model pool, full multimodal catalog, Tier-3 accounts,
// routing policy, active specialist slots, and live preview decisions for the UI.
type PoolStatus struct {
	Editable    bool                `json:"editable"`
	Providers   []PoolProviderView  `json:"providers"`
	Catalog     []PoolProviderView  `json:"catalog"`
	Accounts    []AccountView       `json:"accounts"`
	Routing     RoutingPolicy       `json:"routing"`
	ActiveSlots ActiveSlots         `json:"active_slots"`
	Previews    []SelectionDecision `json:"previews"`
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
	managedByID := map[string]PoolProvider{}
	for _, cp := range settings.Pool {
		managedByID[cp.ID] = cp
	}

	buildView := func(p Provider, managed bool, cp PoolProvider) PoolProviderView {
		costMode := p.CostMode
		if costMode == "" {
			if p.Protocol == "codex" || p.Protocol == "siwc" {
				costMode = "subscription"
			} else if p.Local && p.InputPerMillion+p.OutputPerMillion+p.AudioPerMinute == 0 {
				costMode = "free"
			} else {
				costMode = "paid"
			}
		}
		mod := providerModality(p)
		accID, accName, trustTier := r.inferAccountInfo(settings, p, cp.AccountID)
		dims := cp.Dimensions
		if dims == 0 && p.Embedding && p.Protocol == "gemini" {
			dims = GeminiDimensions
		}
		return PoolProviderView{
			ID:                   p.ID,
			AccountID:            accID,
			AccountName:          accName,
			Modality:             mod,
			Name:                 p.Name,
			Protocol:             p.Protocol,
			BaseURL:              p.BaseURL,
			Model:                p.Model,
			MaxOutput:            p.MaxOutput,
			Tier:                 inferProviderTier(p),
			Local:                p.Local,
			DefaultTrustTier:     trustTier,
			Uncensored:           p.Uncensored,
			Vision:               mod == ModalityChat && (p.Vision || p.Protocol == "codex" || p.Protocol == "openai" || p.Protocol == "anthropic"),
			Search:               mod == ModalityChat && (p.Search || p.Protocol == "codex"),
			InputPrice:           p.InputPerMillion,
			OutputPrice:          p.OutputPerMillion,
			AudioPerMinute:       p.AudioPerMinute,
			Language:             p.Language,
			Dimensions:           dims,
			EmbeddingQueryPrefix: p.EmbeddingQueryPrefix,
			CostMode:             costMode,
			Enabled:              !p.Disabled,
			Available:            r.providerAvailable(p),
			KeyConfigured:        p.Local || p.apiKey != "" || r.providerAvailable(p),
			Managed:              managed,
			BuiltIn:              isBuiltInSubscriptionID(p.ID) || p.ID == "openai-api",
		}
	}

	views := []PoolProviderView{}
	catalog := []PoolProviderView{}
	hasDecisionID := false
	for _, p := range providers {
		cp, isManagedPool := managedByID[p.ID]
		isManaged := isManagedPool || isLegacyEntryManaged(settings, p.ID)
		v := buildView(p, isManaged, cp)
		catalog = append(catalog, v)
		if v.Modality == ModalityChat {
			views = append(views, v)
		}
		if p.ID == decisionID {
			hasDecisionID = true
		}
	}
	if !hasDecisionID {
		decP, decStatus := decisionFromSettings(settings)
		if decStatus.Enabled && decStatus.KeyConfigured {
			catalog = append(catalog, buildView(decP, isLegacyEntryManaged(settings, decisionID), PoolProvider{AccountID: AccountOpenRouter, Modality: ModalityDecision}))
		}
	}

	accounts := r.accountsFromSnapshot(settings, catalog)
	activeSlots := r.activeSlotsFromSnapshot(settings, policy, providers)

	previews := []SelectionDecision{
		r.selectFromSnapshot(policy, providers, SelectionRequest{Role: "secretary"}),
		r.selectFromSnapshot(policy, providers, SelectionRequest{Role: "deputy"}),
		r.selectFromSnapshot(policy, providers, SelectionRequest{Role: "background"}),
		r.selectFromSnapshot(policy, providers, SelectionRequest{Role: "private", PreferLocal: true, RequireUncensored: false}),
	}
	return PoolStatus{
		Editable:    r.SettingsPath != "",
		Providers:   views,
		Catalog:     catalog,
		Accounts:    accounts,
		Routing:     policy,
		ActiveSlots: activeSlots,
		Previews:    previews,
	}
}

func (r *Registry) activeSlotsFromSnapshot(settings connectionFile, policy RoutingPolicy, providers []Provider) ActiveSlots {
	var slots ActiveSlots
	find := func(id string) (Provider, bool) {
		for _, p := range providers {
			if p.ID == id {
				return p, true
			}
		}
		return Provider{}, false
	}
	// Embedding slot
	if id := strings.TrimSpace(policy.EmbeddingProvider); id != "" && id != "auto" {
		if p, ok := find(id); ok && p.Embedding && !p.Disabled {
			slots.EmbeddingProvider = p.ID
		}
	}
	if slots.EmbeddingProvider == "" {
		if settings.Embedding != nil {
			slots.EmbeddingProvider = "openai-embedding"
		} else {
			slots.EmbeddingProvider = r.Config.Embedding
		}
	}
	// Transcription slot
	if id := strings.TrimSpace(policy.TranscriptionProvider); id != "" && id != "auto" {
		if p, ok := find(id); ok && p.Transcription && !p.Disabled {
			slots.TranscriptionProvider = p.ID
		}
	}
	if slots.TranscriptionProvider == "" {
		if settings.Transcription != nil && settings.Transcription.Enabled {
			slots.TranscriptionProvider = managedTranscriptionID
		} else {
			slots.TranscriptionProvider = r.Config.Transcription
		}
	}
	// Decision slot
	switch id := strings.TrimSpace(policy.DecisionProvider); id {
	case "off":
		slots.DecisionProvider = "off"
	case "", "auto", decisionID:
		if _, st := decisionFromSettings(settings); st.Available {
			slots.DecisionProvider = decisionID
		}
	default:
		if p, ok := find(id); ok && p.Protocol == DecisionProtocol && !p.Disabled && r.providerAvailable(p) {
			slots.DecisionProvider = p.ID
		}
	}
	// Vision slot
	if id := strings.TrimSpace(policy.VisionProvider); id != "" && id != "auto" {
		if p, ok := find(id); ok && p.SupportsVision() && r.providerAvailable(p) {
			slots.VisionProvider = p.ID
		}
	}
	if slots.VisionProvider == "" {
		if sec := r.selectFromSnapshot(policy, providers, SelectionRequest{Role: "secretary", RequireVision: true}); sec.ProviderID != "" {
			slots.VisionProvider = sec.ProviderID
		}
	}
	return slots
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
	for _, rawCP := range settings.Pool {
		cp, accOK := resolveAccountForPool(r, settings, rawCP)
		apiKey := cp.APIKey
		if apiKey == "" && isOpenRouterURL(cp.BaseURL) {
			apiKey = openRouterSharedKey(settings)
		}
		if cp.Local && apiKey == "" {
			apiKey = "local"
		}
		mod := normalizeModality(cp.Modality)
		p := Provider{
			ID:                   cp.ID,
			Name:                 cp.Name,
			Protocol:             cp.Protocol,
			BaseURL:              cp.BaseURL,
			Model:                cp.Model,
			MaxOutput:            managedOutputLimit(cp.MaxOutput),
			InputPerMillion:      cp.InputPrice,
			OutputPerMillion:     cp.OutputPrice,
			AudioPerMinute:       cp.AudioPerMinute,
			Language:             cp.Language,
			Embedding:            mod == ModalityEmbedding,
			EmbeddingQueryPrefix: cp.EmbeddingQueryPrefix,
			Transcription:        mod == ModalityTranscription,
			Tier:                 cp.Tier,
			Local:                cp.Local,
			Uncensored:           cp.Uncensored,
			Vision:               mod == ModalityChat && cp.Vision,
			Search:               mod == ModalityChat && cp.Search,
			CostMode:             cp.CostMode,
			Disabled:             !cp.Enabled || !accOK,
			apiKey:               apiKey,
			managed:              true,
		}
		if p.Embedding {
			p.MaxOutput = 4096
		}
		if mod == ModalityDecision {
			p.Protocol = DecisionProtocol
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
	if id == "" || len(id) > 64 || id == "manual" || id == "auto" || id == "off" || id == "openai-api" || id == "openai-embedding" || id == managedTranscriptionID || id == decisionID {
		return false
	}
	if id == "chatgpt" && (p.Protocol != "codex" || normalizeModality(p.Modality) != ModalityChat) {
		return false
	}
	if id == "chatgpt-direct" && (p.Protocol != "siwc" || normalizeModality(p.Modality) != ModalityChat) {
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
	if strings.TrimSpace(p.Model) == "" || len(p.Model) > 200 {
		return false
	}
	if len(p.APIKey) > 8192 || strings.ContainsAny(p.APIKey, "\r\n") {
		return false
	}
	if len(p.Language) > 16 || strings.ContainsAny(p.Language, "\r\n ") {
		return false
	}
	if len(p.EmbeddingQueryPrefix) > 200 {
		return false
	}
	mod := normalizeModality(p.Modality)
	switch mod {
	case ModalityChat:
		switch p.Protocol {
		case "openai", "responses", "anthropic", "codex", "siwc":
		default:
			return false
		}
		switch p.Tier {
		case "fast", "balanced", "reasoning", "local":
		default:
			return false
		}
	case ModalityEmbedding:
		if p.Protocol != "openai" && p.Protocol != "gemini" {
			return false
		}
	case ModalityTranscription:
		if p.Protocol != "openai" {
			return false
		}
	case ModalityDecision:
		if p.Protocol != DecisionProtocol {
			return false
		}
	default:
		return false
	}

	isSub := p.Protocol == "codex" || p.Protocol == "siwc"
	if !isSub {
		u, err := url.Parse(p.BaseURL)
		if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
			return false
		}
		if !p.Local && isBlockedCloudEndpoint(u.Hostname()) {
			return false
		}
	}
	if p.InputPrice < 0 || p.OutputPrice < 0 || p.AudioPerMinute < 0 ||
		math.IsNaN(p.InputPrice+p.OutputPrice+p.AudioPerMinute) ||
		math.IsInf(p.InputPrice+p.OutputPrice+p.AudioPerMinute, 0) {
		return false
	}
	freeModel := p.CostMode == "free" || p.Local || isSub || strings.HasSuffix(strings.ToLower(p.Model), ":free")
	switch mod {
	case ModalityTranscription:
		if p.AudioPerMinute == 0 && !freeModel {
			return false
		}
	case ModalityEmbedding, ModalityDecision:
		if p.InputPrice == 0 && !freeModel {
			return false
		}
	default:
		if p.InputPrice+p.OutputPrice == 0 && !freeModel {
			return false
		}
	}
	return true
}

// SavePoolProvider adds or updates a managed model in the server-side settings file.
func (r *Registry) SavePoolProvider(p PoolProvider) (PoolStatus, error) {
	if r == nil || r.SettingsPath == "" {
		return PoolStatus{}, memory.ErrUnavailable
	}
	p.ID = strings.ToLower(strings.TrimSpace(p.ID))
	p.AccountID = strings.ToLower(strings.TrimSpace(p.AccountID))
	p.Modality = normalizeModality(p.Modality)
	p.Name = strings.TrimSpace(p.Name)
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	p.Model = strings.TrimSpace(p.Model)
	p.APIKey = strings.TrimSpace(p.APIKey)
	p.Language = strings.TrimSpace(p.Language)
	p.EmbeddingQueryPrefix = strings.TrimSpace(p.EmbeddingQueryPrefix)
	r.normalizeBuiltInSubscriptionEdit(&p)

	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return PoolStatus{}, err
	}

	var linkedAcc ProviderAccount
	hasAcc := false
	if p.AccountID != "" {
		var ok bool
		linkedAcc, ok = r.resolveAccount(settings, p.AccountID)
		if !ok {
			return PoolStatus{}, memory.ErrInvalid
		}
		hasAcc = true
	}

	if hasAcc && p.AccountID != AccountCodex && p.AccountID != AccountSIWC && p.AccountID != AccountOpenRouter {
		existsExplicit := false
		for _, existing := range settings.Accounts {
			if strings.EqualFold(existing.ID, linkedAcc.ID) {
				existsExplicit = true
				break
			}
		}
		if !existsExplicit && len(settings.Accounts) < 32 {
			settings.Accounts = append(settings.Accounts, linkedAcc)
			adoptLegacyEntriesForAccount(&settings, linkedAcc, false)
		}
	}
	if isLegacyManagedModelID(p.ID) {
		if err := r.saveLegacyManagedModel(&settings, p, linkedAcc, hasAcc); err != nil {
			return PoolStatus{}, err
		}
		if err := r.writeSettings(settings); err != nil {
			return PoolStatus{}, err
		}
		return r.poolStatusFromSnapshot(settings, routingPolicyFromSettings(settings), r.providersFromSettings(settings)), nil
	}

	// Preserve existing key when editing a standalone provider with blank key.
	masterKey := openRouterMasterKey(settings)
	found := -1
	for i, existing := range settings.Pool {
		if existing.ID == p.ID {
			found = i
			if !hasAcc && p.APIKey == "" && existing.BaseURL == p.BaseURL && !(isOpenRouterURL(p.BaseURL) && masterKey != "") {
				p.APIKey = existing.APIKey
			}
			break
		}
	}

	if hasAcc {
		// Avoid duplicating credentials or default URLs on account-linked models
		// so account key/URL rotations take effect automatically.
		if p.APIKey == linkedAcc.APIKey {
			p.APIKey = ""
		}
		if p.BaseURL != "" && (strings.EqualFold(p.BaseURL, linkedAcc.BaseURL) || (linkedAcc.Kind == "gemini" && strings.EqualFold(p.BaseURL, linkedAcc.BaseURL+"/openai"))) {
			p.BaseURL = ""
		}
		if linkedAcc.Local {
			p.Local = true
		}
	}

	resolved, ok := resolveAccountForPool(r, settings, p)
	if !ok {
		return PoolStatus{}, memory.ErrInvalid
	}
	if resolved.Protocol == "" {
		switch resolved.Modality {
		case ModalityDecision:
			resolved.Protocol = DecisionProtocol
		default:
			resolved.Protocol = "openai"
		}
		if !hasAcc {
			p.Protocol = resolved.Protocol
		}
	}
	if resolved.Tier == "" {
		if resolved.Local {
			resolved.Tier = "local"
		} else {
			resolved.Tier = "balanced"
		}
		p.Tier = resolved.Tier
	}
	if resolved.Local && resolved.InputPrice+resolved.OutputPrice+resolved.AudioPerMinute == 0 {
		resolved.CostMode = "free"
		p.CostMode = "free"
	}
	if strings.HasSuffix(strings.ToLower(resolved.Model), ":free") && resolved.CostMode == "" {
		resolved.CostMode = "free"
		p.CostMode = "free"
	}
	if !validPoolProvider(resolved) {
		return PoolStatus{}, memory.ErrInvalid
	}

	if !hasAcc && isOpenRouterURL(p.BaseURL) && masterKey != "" && p.APIKey == masterKey {
		p.APIKey = ""
	}
	isSub := resolved.Protocol == "codex" || resolved.Protocol == "siwc"
	effectiveKey := resolved.APIKey
	if effectiveKey == "" && isOpenRouterURL(resolved.BaseURL) {
		effectiveKey = openRouterSharedKey(settings)
	}
	if !resolved.Local && !isSub && effectiveKey == "" {
		return PoolStatus{}, memory.ErrInvalid
	}
	if !hasAcc {
		promoteStandaloneModelToAccount(&settings, &p, resolved)
	}
	if found >= 0 {
		settings.Pool[found] = p
	} else {
		if len(settings.Pool) >= 64 {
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
	if strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".lan") {
		return true
	}
	return connectors.BlockedHTTPHost(host, false)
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
	if isLegacyManagedModelID(id) {
		if !deleteLegacyManagedModel(&settings, id) {
			return PoolStatus{}, memory.ErrNotFound
		}
		if settings.Routing != nil && id != decisionID {
			clearDeletedRoutingRefs(settings.Routing, map[string]bool{id: true})
		}
		if err := r.writeSettings(settings); err != nil {
			return PoolStatus{}, err
		}
		return r.poolStatusFromSnapshot(settings, routingPolicyFromSettings(settings), r.providersFromSettings(settings)), nil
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
	if settings.Routing != nil {
		clearDeletedRoutingRefs(settings.Routing, map[string]bool{id: true})
	}
	if err := r.writeSettings(settings); err != nil {
		return PoolStatus{}, err
	}
	return r.poolStatusFromSnapshot(settings, routingPolicyFromSettings(settings), r.providersFromSettings(settings)), nil
}

// SaveRoutingPolicy persists the Tier-1 multi-modality model routing policy.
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
	knownChat := map[string]bool{"": true, "auto": true}
	knownEmbed := map[string]bool{"": true, "auto": true}
	knownASR := map[string]bool{"": true, "auto": true}
	knownDecision := map[string]bool{"": true, "auto": true, "off": true, decisionID: true}
	for _, p := range providers {
		switch providerModality(p) {
		case ModalityEmbedding:
			knownEmbed[p.ID] = true
		case ModalityTranscription:
			knownASR[p.ID] = true
		case ModalityDecision:
			knownDecision[p.ID] = true
		default:
			knownChat[p.ID] = true
		}
	}
	for _, pin := range []string{pol.SecretaryProvider, pol.DeputyProvider, pol.BackgroundProvider, pol.PrivateProvider, pol.VisionProvider} {
		if !knownChat[pin] {
			return PoolStatus{}, memory.ErrInvalid
		}
	}
	if !knownEmbed[pol.EmbeddingProvider] || !knownASR[pol.TranscriptionProvider] || !knownDecision[pol.DecisionProvider] {
		return PoolStatus{}, memory.ErrInvalid
	}
	polCopy := pol
	settings.Routing = &polCopy
	if err := r.writeSettings(settings); err != nil {
		return PoolStatus{}, err
	}
	if polCopy.AllowCodexCredits {
		r.clearCodexCooldowns(providers)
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
