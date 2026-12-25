package ai

import (
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
)

const (
	decisionID                = "openrouter-decision"
	DecisionProtocol          = "openrouter_decisions"
	DefaultDecisionModel      = "typesafe/jev-1.14"
	DefaultDecisionInputPrice = 0.042
)

// DecisionSettings stores only a dedicated override. Resolve the shared key
// at selection time so rotation and removal take effect on the next call.
type DecisionSettings struct {
	Enabled       *bool   `json:"enabled,omitempty"`
	BaseURL       string  `json:"base_url"`
	APIKey        string  `json:"api_key,omitempty"`
	Model         string  `json:"model"`
	InputUSDPer1M float64 `json:"input_usd_per_million"`
}

type DecisionStatus struct {
	Editable               bool    `json:"editable"`
	Enabled                bool    `json:"enabled"`
	Automatic              bool    `json:"automatic"`
	Available              bool    `json:"available"`
	BaseURL                string  `json:"base_url"`
	Model                  string  `json:"model"`
	InputUSDPer1M          float64 `json:"input_usd_per_million"`
	KeyConfigured          bool    `json:"key_configured"`
	OpenRouterKeyAvailable bool    `json:"openrouter_key_available"`
	UsingSharedKey         bool    `json:"using_shared_key"`
}

func (c DecisionSettings) normalized() DecisionSettings {
	c.Model = strings.TrimSpace(c.Model)
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	c.APIKey = strings.TrimSpace(c.APIKey)
	if c.Model == "" {
		c.Model = DefaultDecisionModel
	}
	if c.BaseURL == "" {
		c.BaseURL = DefaultOpenRouterBaseURL
	}
	if strings.HasSuffix(c.Model, ":free") {
		c.InputUSDPer1M = 0
	} else if c.InputUSDPer1M == 0 {
		c.InputUSDPer1M = DefaultDecisionInputPrice
	}
	return c
}

func decisionFromSettings(settings connectionFile) (Provider, DecisionStatus) {
	var c DecisionSettings
	if settings.Decision != nil {
		c = *settings.Decision
	}
	c = c.normalized()
	shared := openRouterSharedKey(settings)
	key := c.APIKey
	if key == "" {
		key = shared
	}
	enabled := key != ""
	if c.Enabled != nil {
		enabled = *c.Enabled
	}
	p := Provider{
		ID: decisionID, Name: "OpenRouter Decisions", Protocol: DecisionProtocol,
		Model: c.Model, BaseURL: c.BaseURL, managed: true, apiKey: key,
		Disabled: !enabled, InputPerMillion: c.InputUSDPer1M, CostMode: "paid",
	}
	if c.InputUSDPer1M == 0 {
		p.CostMode = "free"
	}
	return p, DecisionStatus{
		Enabled: enabled, Automatic: c.Enabled == nil, Available: enabled && key != "",
		BaseURL: c.BaseURL, Model: c.Model, InputUSDPer1M: c.InputUSDPer1M,
		KeyConfigured: key != "", OpenRouterKeyAvailable: shared != "", UsingSharedKey: shared != "" && c.APIKey == "",
	}
}

// DecisionProvider is addressable by ID for accounting, but is never a
// candidate for general text generation or automatic chat routing.
func (r *Registry) DecisionProvider() (Provider, bool) {
	settings, err := r.readSettings()
	if err != nil {
		return Provider{}, false
	}
	providers := r.providersFromSettings(settings)
	pinned := ""
	if settings.Routing != nil {
		pinned = strings.TrimSpace(settings.Routing.DecisionProvider)
		switch pinned {
		case "off":
			return Provider{}, false
		case "", "auto", decisionID:
		default:
			for _, p := range providers {
				if p.ID == pinned && p.Protocol == DecisionProtocol && !p.Disabled && r.providerAvailable(p) {
					return p, true
				}
			}
		}
	}
	p, status := decisionFromSettings(settings)
	if status.Available {
		return p, true
	}
	if pinned != decisionID {
		for _, cand := range providers {
			if cand.Protocol == DecisionProtocol && !cand.Disabled && r.providerAvailable(cand) {
				return cand, true
			}
		}
	}
	return Provider{}, false
}

func (r *Registry) DecisionStatus() (DecisionStatus, error) {
	settings, err := r.readSettings()
	if err != nil {
		return DecisionStatus{}, err
	}
	_, status := decisionFromSettings(settings)
	status.Editable = r != nil && r.SettingsPath != ""
	return status, nil
}

func (r *Registry) SaveDecisionSettings(c DecisionSettings, keepKey bool) (DecisionStatus, error) {
	if r == nil || r.SettingsPath == "" {
		return DecisionStatus{}, memory.ErrUnavailable
	}
	c = c.normalized()
	if !validConnection(Connection{BaseURL: c.BaseURL, Model: c.Model, APIKey: c.APIKey, InputPrice: c.InputUSDPer1M}, "text") ||
		!validOpenRouterConfig(OpenRouterConfig{BaseURL: c.BaseURL, APIKey: c.APIKey}) {
		return DecisionStatus{}, memory.ErrInvalid
	}
	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return DecisionStatus{}, err
	}
	if keepKey {
		if c.APIKey != "" || settings.Decision == nil || settings.Decision.normalized().BaseURL != c.BaseURL {
			return DecisionStatus{}, memory.ErrInvalid
		}
		c.APIKey = settings.Decision.APIKey
	}
	if c.APIKey == openRouterSharedKey(settings) {
		c.APIKey = ""
	}
	settings.Decision = &c
	if err := r.writeSettings(settings); err != nil {
		return DecisionStatus{}, err
	}
	_, status := decisionFromSettings(settings)
	status.Editable = true
	return status, nil
}
