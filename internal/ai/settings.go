package ai

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
)

// Connection stores credentials only in the private server-side settings file.
type Connection struct {
	BaseURL     string  `json:"base_url"`
	APIKey      string  `json:"api_key,omitempty"`
	Model       string  `json:"model"`
	MaxOutput   int     `json:"max_output_tokens,omitempty"`
	InputPrice  float64 `json:"input_usd_per_million"`
	OutputPrice float64 `json:"output_usd_per_million"`
	Default     bool    `json:"default"`
}

func (c *Connection) UnmarshalJSON(data []byte) error {
	type alias struct {
		BaseURL   string   `json:"base_url"`
		APIKey    string   `json:"api_key,omitempty"`
		Model     string   `json:"model"`
		MaxOutput int      `json:"max_output_tokens,omitempty"`
		InputUSD  *float64 `json:"input_usd_per_million"`
		OutputUSD *float64 `json:"output_usd_per_million"`
		InputCNY  *float64 `json:"input_cny_per_million"`
		OutputCNY *float64 `json:"output_cny_per_million"`
		Default   bool     `json:"default"`
	}
	var raw alias
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	c.BaseURL = raw.BaseURL
	c.APIKey = raw.APIKey
	c.Model = raw.Model
	c.MaxOutput = raw.MaxOutput
	c.Default = raw.Default
	if raw.InputUSD != nil {
		c.InputPrice = *raw.InputUSD
	} else if raw.InputCNY != nil {
		c.InputPrice = *raw.InputCNY
	}
	if raw.OutputUSD != nil {
		c.OutputPrice = *raw.OutputUSD
	} else if raw.OutputCNY != nil {
		c.OutputPrice = *raw.OutputCNY
	}
	return nil
}

type connectionFile struct {
	Accounts          []ProviderAccount    `json:"accounts,omitempty"`
	Text              *Connection          `json:"text,omitempty"`
	Embedding         *Connection          `json:"embedding,omitempty"`
	Transcription     *TranscriptionConfig `json:"transcription,omitempty"`
	OpenRouter        *OpenRouterConfig    `json:"openrouter,omitempty"`
	Pool              []PoolProvider       `json:"pool,omitempty"`
	DisabledProviders []string             `json:"disabled_providers,omitempty"`
	Routing           *RoutingPolicy       `json:"routing,omitempty"`
	Search            *SearchConfig        `json:"search,omitempty"`
	SearchProviders   []SearchConfig       `json:"search_providers,omitempty"`
	Decision          *DecisionSettings    `json:"decision,omitempty"`
}

type ConnectionStatus struct {
	BaseURL       string  `json:"base_url"`
	Model         string  `json:"model"`
	MaxOutput     int     `json:"max_output_tokens,omitempty"`
	InputPrice    float64 `json:"input_usd_per_million"`
	OutputPrice   float64 `json:"output_usd_per_million"`
	Default       bool    `json:"default"`
	KeyConfigured bool    `json:"key_configured"`
}

func (r *Registry) readSettings() (connectionFile, error) {
	var settings connectionFile
	if r == nil || r.SettingsPath == "" {
		return settings, nil
	}
	f, err := os.Open(r.SettingsPath)
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 1<<20))
	d.DisallowUnknownFields()
	err = d.Decode(&settings)
	// The retired desk router stored only api_key. Never forward that
	// unrelated credential to OpenRouter. New saves always include a model.
	if c := settings.Decision; c != nil && c.Enabled == nil && c.Model == "" && c.BaseURL == "" && c.InputUSDPer1M == 0 {
		settings.Decision = nil
	}
	return settings, err
}

func roleID(role string) string {
	if role == "text" {
		return "openai-api"
	}
	return "openai-embedding"
}

// Providers reads an atomically replaced file, so API and worker see the same
// settings without mutating shared registry state or restarting either process.
func (r *Registry) Providers() []Provider {
	if r == nil {
		return nil
	}
	settings, err := r.readSettings()
	if err != nil {
		out := append([]Provider(nil), r.Config.Providers...)
		// A damaged credential file must not silently fall back to old keys.
		for i := range out {
			if out[i].ID == "openai-api" || out[i].ID == "openai-embedding" {
				out[i].managed = true
			}
		}
		return out
	}
	return r.providersFromSettings(settings)
}

func (r *Registry) EmbeddingID() string {
	if r == nil {
		return ""
	}
	if settings, err := r.readSettings(); err == nil {
		if settings.Routing != nil {
			if id := strings.TrimSpace(settings.Routing.EmbeddingProvider); id != "" && id != "auto" {
				for _, p := range r.providersFromSettings(settings) {
					if p.ID == id && p.Embedding && !p.Disabled {
						return p.ID
					}
				}
			}
		}
		if settings.Embedding != nil {
			return "openai-embedding"
		}
	}
	return r.Config.Embedding
}

func (r *Registry) ConnectionStatus(role string) ConnectionStatus {
	id := roleID(role)
	p, ok := r.Get(id)
	if !ok {
		p = Provider{BaseURL: "https://api.openai.com/v1", Model: "gpt-6.1-sol", InputPerMillion: 0.25, OutputPerMillion: 1.0}
		if role == "embedding" {
			p.Model = "text-embedding-3-small"
			p.InputPerMillion = 0.02
			p.OutputPerMillion = 0
		}
	}
	return ConnectionStatus{MaxOutput: p.MaxOutput, BaseURL: p.BaseURL, Model: p.Model, InputPrice: p.InputPerMillion, OutputPrice: p.OutputPerMillion, Default: role == "text" && r.ExtractionID() == id, KeyConfigured: ok && r.Available(id)}
}

func validConnection(c Connection, role string) bool {
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if connectors.BlockedHTTPHost(u.Hostname(), true) {
		return false
	}
	if strings.TrimSpace(c.BaseURL) != c.BaseURL || strings.TrimSpace(c.Model) == "" || len(c.Model) > 200 || len(c.APIKey) > 8192 || strings.ContainsAny(c.APIKey, "\r\n") {
		return false
	}
	if math.IsNaN(c.InputPrice+c.OutputPrice) || math.IsInf(c.InputPrice+c.OutputPrice, 0) || c.InputPrice < 0 || c.OutputPrice < 0 {
		return false
	}
	freeModel := strings.HasSuffix(strings.ToLower(c.Model), ":free")
	if c.InputPrice == 0 && !freeModel {
		return false
	}
	return role == "text" || (c.OutputPrice == 0 && !c.Default)
}

// A blank key preserves an existing key only for the same endpoint, or inherits
// the saved OpenRouter master key when targeting OpenRouter.
func (r *Registry) SaveConnection(role string, c Connection) error {
	if r == nil || r.SettingsPath == "" {
		return memory.ErrUnavailable
	}
	if role != "text" && role != "embedding" {
		return memory.ErrInvalid
	}
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	c.Model = strings.TrimSpace(c.Model)
	c.APIKey = strings.TrimSpace(c.APIKey)
	if !validConnection(c, role) {
		return memory.ErrInvalid
	}
	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return err
	}
	masterKey := openRouterMasterKey(settings)
	if isOpenRouterURL(c.BaseURL) && masterKey != "" {
		if c.APIKey == masterKey {
			c.APIKey = ""
		}
	} else if c.APIKey == "" {
		if p, ok := r.Get(roleID(role)); ok && p.BaseURL == c.BaseURL {
			c.APIKey = p.apiKey
			if !p.managed {
				c.APIKey = os.Getenv(p.KeyEnv)
			}
		}
	}
	effectiveKey := c.APIKey
	if effectiveKey == "" && isOpenRouterURL(c.BaseURL) {
		effectiveKey = openRouterSharedKey(settings)
	}
	if effectiveKey == "" {
		return memory.ErrInvalid
	}
	if role == "text" {
		settings.Text = &c
	} else {
		settings.Embedding = &c
	}
	return r.writeSettings(settings)
}

func (r *Registry) DeleteConnection(role string) error {
	if r == nil || r.SettingsPath == "" {
		return memory.ErrUnavailable
	}
	if role != "text" && role != "embedding" {
		return memory.ErrInvalid
	}
	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return err
	}
	if role == "text" {
		settings.Text = nil
	} else {
		settings.Embedding = nil
	}
	return r.writeSettings(settings)
}

// writeSettings replaces the file atomically; callers hold settingsMu.
func (r *Registry) writeSettings(settings connectionFile) error {
	return writePrivateJSON(r.SettingsPath, settings)
}

func writePrivateJSON(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".model-settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(value); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
