package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

const (
	managedTranscriptionID = "transcription-api"
	maxAudioBytes          = 20 << 20
)

var (
	errEmptyTranscription  = errors.New("empty transcription")
	errOpenRouterGuardrail = errors.New("openrouter guardrail blocked")
)

// TranscriptionConfig persists managed audio transcription (ASR) settings in
// the private server-side settings file (mode 0600). APIKey is never returned.
type TranscriptionConfig struct {
	Provider       string  `json:"provider"` // openrouter, openai, groq, siliconflow, local, custom
	Name           string  `json:"name,omitempty"`
	BaseURL        string  `json:"base_url"`
	APIKey         string  `json:"api_key,omitempty"`
	Model          string  `json:"model"`
	Language       string  `json:"language,omitempty"`
	AudioPerMinute float64 `json:"audio_usd_per_minute"`
	CostMode       string  `json:"cost_mode,omitempty"` // paid or free
	Local          bool    `json:"local,omitempty"`
	Enabled        bool    `json:"enabled"`
}

func (c *TranscriptionConfig) UnmarshalJSON(data []byte) error {
	type alias struct {
		Provider       string   `json:"provider"`
		Name           string   `json:"name,omitempty"`
		BaseURL        string   `json:"base_url"`
		APIKey         string   `json:"api_key,omitempty"`
		Model          string   `json:"model"`
		Language       string   `json:"language,omitempty"`
		AudioPerMinute *float64 `json:"audio_usd_per_minute"`
		LegacyAudioCNY *float64 `json:"audio_cny_per_minute"`
		CostMode       string   `json:"cost_mode,omitempty"`
		Local          bool     `json:"local,omitempty"`
		Enabled        bool     `json:"enabled"`
	}
	var raw alias
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	c.Provider = raw.Provider
	c.Name = raw.Name
	c.BaseURL = raw.BaseURL
	c.APIKey = raw.APIKey
	c.Model = raw.Model
	c.Language = raw.Language
	c.CostMode = raw.CostMode
	c.Local = raw.Local
	c.Enabled = raw.Enabled
	switch {
	case raw.AudioPerMinute != nil:
		c.AudioPerMinute = *raw.AudioPerMinute
	case raw.LegacyAudioCNY != nil:
		c.AudioPerMinute = *raw.LegacyAudioCNY
	default:
		c.AudioPerMinute = 0
	}
	return nil
}

// TranscriptionConfigStatus is the safe public view of the active ASR setup.
type TranscriptionConfigStatus struct {
	Editable               bool    `json:"editable"`
	Configured             bool    `json:"configured"`
	Available              bool    `json:"available"`
	Managed                bool    `json:"managed"`
	Provider               string  `json:"provider"`
	Name                   string  `json:"name"`
	BaseURL                string  `json:"base_url"`
	Model                  string  `json:"model"`
	Language               string  `json:"language,omitempty"`
	AudioPerMinute         float64 `json:"audio_usd_per_minute"`
	CostMode               string  `json:"cost_mode"`
	Local                  bool    `json:"local"`
	Enabled                bool    `json:"enabled"`
	KeyConfigured          bool    `json:"key_configured"`
	OpenRouterKeyAvailable bool    `json:"openrouter_key_available"`
}

// TranscriptionTestResult reports a live connectivity test against the
// configured audio transcription endpoint.
type TranscriptionTestResult struct {
	OK          bool   `json:"ok"`
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	Protocol    string `json:"protocol"`
	LatencyMS   int64  `json:"latency_ms"`
	TextPreview string `json:"text_preview,omitempty"`
	Error       string `json:"error,omitempty"`
}

func defaultTranscriptionURL(provider string) string {
	switch provider {
	case "openrouter":
		return DefaultOpenRouterBaseURL
	case "openai":
		return "https://api.openai.com/v1"
	case "groq":
		return "https://api.groq.com/openai/v1"
	case "siliconflow":
		return "https://api.siliconflow.cn/v1"
	case "local":
		return "http://127.0.0.1:8000/v1"
	default:
		return ""
	}
}

func defaultTranscriptionName(provider string) string {
	switch provider {
	case "openrouter":
		return "OpenRouter 语音识别"
	case "openai":
		return "OpenAI 语音转写"
	case "groq":
		return "Groq Whisper"
	case "siliconflow":
		return "硅基流动语音识别"
	case "local":
		return "本地 Whisper"
	case "custom":
		return "自定义语音接口"
	default:
		return "语音转写"
	}
}

func defaultTranscriptionModel(provider string) string {
	switch provider {
	case "openrouter":
		return "qwen/qwen-audio-3.1-asr-flash"
	case "openai":
		return "gpt-4o-mini-transcribe"
	case "groq":
		return "whisper-large-v3-turbo"
	case "siliconflow":
		return "FunAudioLLM/SenseVoiceSmall"
	case "local":
		return "Systran/faster-whisper-small"
	default:
		return ""
	}
}

func validTranscriptionConfig(c TranscriptionConfig) bool {
	switch c.Provider {
	case "openrouter", "openai", "groq", "siliconflow", "local", "custom":
	default:
		return false
	}
	if len(c.Name) > 80 || strings.TrimSpace(c.Model) == "" || len(c.Model) > 200 {
		return false
	}
	if len(c.Language) > 16 || strings.ContainsAny(c.Language, "\r\n ") {
		return false
	}
	if len(c.APIKey) > 8192 || strings.ContainsAny(c.APIKey, "\r\n") {
		return false
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if !c.Local && isBlockedCloudEndpoint(u.Hostname()) {
		return false
	}
	if c.AudioPerMinute < 0 || math.IsNaN(c.AudioPerMinute) || math.IsInf(c.AudioPerMinute, 0) {
		return false
	}
	if c.AudioPerMinute == 0 && c.CostMode != "free" && !c.Local {
		return false
	}
	return true
}

func transcriptionProviderFromConfig(c *TranscriptionConfig, settings connectionFile) (Provider, bool) {
	if c == nil || !c.Enabled || strings.TrimSpace(c.BaseURL) == "" || strings.TrimSpace(c.Model) == "" {
		return Provider{}, false
	}
	apiKey := strings.TrimSpace(c.APIKey)
	if apiKey == "" && isOpenRouterURL(c.BaseURL) {
		apiKey = openRouterSharedKey(settings)
	}
	if c.Local && apiKey == "" {
		apiKey = "local"
	}
	costMode := c.CostMode
	if costMode == "" {
		if c.Local && c.AudioPerMinute == 0 {
			costMode = "free"
		} else {
			costMode = "paid"
		}
	}
	name := strings.TrimSpace(c.Name)
	if name == "" {
		name = defaultTranscriptionName(c.Provider)
	}
	return Provider{
		ID:             managedTranscriptionID,
		Name:           name,
		Protocol:       "openai",
		BaseURL:        strings.TrimRight(strings.TrimSpace(c.BaseURL), "/"),
		Model:          strings.TrimSpace(c.Model),
		Language:       strings.TrimSpace(c.Language),
		Transcription:  true,
		AudioPerMinute: c.AudioPerMinute,
		CostMode:       costMode,
		Local:          c.Local,
		apiKey:         apiKey,
		managed:        true,
	}, true
}

// TranscriptionID returns the active transcription provider ID, preferring
// managed settings in model-api.json over static config/models.json.
func (r *Registry) TranscriptionID() string {
	if r == nil {
		return ""
	}
	if settings, err := r.readSettings(); err == nil && settings.Transcription != nil && settings.Transcription.Enabled {
		return managedTranscriptionID
	}
	return r.Config.Transcription
}

// TranscriptionStatus returns the safe public view of the transcription setup.
func (r *Registry) TranscriptionStatus() TranscriptionConfigStatus {
	def := TranscriptionConfigStatus{
		Editable:       r != nil && r.SettingsPath != "",
		Provider:       "openrouter",
		Name:           "OpenRouter · Qwen-Audio-3.1-ASR Flash",
		BaseURL:        DefaultOpenRouterBaseURL,
		Model:          "qwen/qwen-audio-3.1-asr-flash",
		AudioPerMinute: 0.0015,
		CostMode:       "paid",
	}
	if r == nil {
		return def
	}
	settings, err := r.readSettings()
	if err != nil {
		return def
	}
	orKey := openRouterSharedKey(settings) != ""
	def.OpenRouterKeyAvailable = orKey

	if settings.Transcription != nil {
		c := settings.Transcription
		keyConfigured := c.Local || strings.TrimSpace(c.APIKey) != "" || (isOpenRouterURL(c.BaseURL) && orKey)
		avail := false
		if c.Enabled {
			if p, ok := r.Get(managedTranscriptionID); ok {
				avail = r.providerAvailable(p)
			}
		}
		costMode := c.CostMode
		if costMode == "" {
			if c.Local && c.AudioPerMinute == 0 {
				costMode = "free"
			} else {
				costMode = "paid"
			}
		}
		return TranscriptionConfigStatus{
			Editable:               r.SettingsPath != "",
			Configured:             true,
			Available:              avail,
			Managed:                true,
			Provider:               c.Provider,
			Name:                   c.Name,
			BaseURL:                c.BaseURL,
			Model:                  c.Model,
			Language:               c.Language,
			AudioPerMinute:         c.AudioPerMinute,
			CostMode:               costMode,
			Local:                  c.Local,
			Enabled:                c.Enabled,
			KeyConfigured:          keyConfigured,
			OpenRouterKeyAvailable: orKey,
		}
	}

	if r.Config.Transcription != "" {
		if p, ok := r.Get(r.Config.Transcription); ok && p.Transcription {
			providerKind := "custom"
			if isOpenRouterURL(p.BaseURL) {
				providerKind = "openrouter"
			} else if strings.Contains(strings.ToLower(p.BaseURL), "api.openai.com") {
				providerKind = "openai"
			} else if strings.Contains(strings.ToLower(p.BaseURL), "groq.com") {
				providerKind = "groq"
			} else if strings.Contains(strings.ToLower(p.BaseURL), "siliconflow") {
				providerKind = "siliconflow"
			} else if p.Local {
				providerKind = "local"
			}
			costMode := p.CostMode
			if costMode == "" {
				costMode = "paid"
			}
			return TranscriptionConfigStatus{
				Editable:               r.SettingsPath != "",
				Configured:             true,
				Available:              r.providerAvailable(p),
				Managed:                false,
				Provider:               providerKind,
				Name:                   p.Name,
				BaseURL:                p.BaseURL,
				Model:                  p.Model,
				Language:               p.Language,
				AudioPerMinute:         p.AudioPerMinute,
				CostMode:               costMode,
				Local:                  p.Local,
				Enabled:                true,
				KeyConfigured:          r.providerAvailable(p),
				OpenRouterKeyAvailable: orKey,
			}
		}
	}
	return def
}

// SaveTranscriptionConfig validates and persists managed audio transcription settings.
func (r *Registry) SaveTranscriptionConfig(c TranscriptionConfig) (TranscriptionConfigStatus, error) {
	if r == nil || r.SettingsPath == "" {
		return TranscriptionConfigStatus{}, memory.ErrUnavailable
	}
	c.Provider = strings.ToLower(strings.TrimSpace(c.Provider))
	if c.Provider == "" {
		c.Provider = "openrouter"
	}
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		c.Name = defaultTranscriptionName(c.Provider)
	}
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if c.BaseURL == "" {
		c.BaseURL = defaultTranscriptionURL(c.Provider)
	}
	c.Model = strings.TrimSpace(c.Model)
	if c.Model == "" {
		c.Model = defaultTranscriptionModel(c.Provider)
	}
	c.Language = strings.TrimSpace(c.Language)
	c.APIKey = strings.TrimSpace(c.APIKey)
	if c.Provider == "local" {
		c.Local = true
	}
	if c.Local && c.AudioPerMinute == 0 {
		c.CostMode = "free"
	} else if c.CostMode == "" {
		if c.AudioPerMinute == 0 {
			c.CostMode = "free"
		} else {
			c.CostMode = "paid"
		}
	}
	if !validTranscriptionConfig(c) {
		return TranscriptionConfigStatus{}, memory.ErrInvalid
	}

	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return TranscriptionConfigStatus{}, err
	}
	masterKey := openRouterMasterKey(settings)
	if isOpenRouterURL(c.BaseURL) && masterKey != "" {
		// Leave APIKey empty to inherit the live OpenRouter master key dynamically
		// so rotating the master key immediately updates transcription too.
		if c.APIKey == masterKey {
			c.APIKey = ""
		}
	} else if c.APIKey == "" {
		if settings.Transcription != nil && strings.TrimRight(settings.Transcription.BaseURL, "/") == c.BaseURL && settings.Transcription.APIKey != "" {
			c.APIKey = settings.Transcription.APIKey
		}
	}
	effectiveKey := c.APIKey
	if effectiveKey == "" && isOpenRouterURL(c.BaseURL) {
		effectiveKey = openRouterSharedKey(settings)
	}
	if c.Enabled && !c.Local && effectiveKey == "" {
		return TranscriptionConfigStatus{}, memory.ErrInvalid
	}
	saved := c
	settings.Transcription = &saved
	if err := r.writeSettings(settings); err != nil {
		return TranscriptionConfigStatus{}, err
	}
	return r.TranscriptionStatus(), nil
}

// DeleteTranscriptionConfig removes managed transcription settings.
func (r *Registry) DeleteTranscriptionConfig() (TranscriptionConfigStatus, error) {
	if r == nil || r.SettingsPath == "" {
		return TranscriptionConfigStatus{}, memory.ErrUnavailable
	}
	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	settings, err := r.readSettings()
	if err != nil {
		return TranscriptionConfigStatus{}, err
	}
	settings.Transcription = nil
	if err := r.writeSettings(settings); err != nil {
		return TranscriptionConfigStatus{}, err
	}
	return r.TranscriptionStatus(), nil
}

func sniffAudioFormat(name string, data []byte) string {
	// Prefer container magic bytes when present so misnamed uploads (e.g. .oga
	// or browser blobs) always send the true wire format.
	if len(data) >= 12 {
		if bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WAVE")) {
			return "wav"
		}
		if bytes.Equal(data[4:8], []byte("ftyp")) {
			return "m4a"
		}
	}
	if len(data) >= 4 {
		switch {
		case bytes.Equal(data[:4], []byte("OggS")):
			return "ogg"
		case bytes.Equal(data[:4], []byte("fLaC")):
			return "flac"
		case bytes.Equal(data[:4], []byte{0x1a, 0x45, 0xdf, 0xa3}):
			return "webm"
		case bytes.Equal(data[:3], []byte("ID3")):
			return "mp3"
		case data[0] == 0xff && (data[1]&0xe0) == 0xe0:
			// Distinguish ADTS AAC (layer bits == 00) from MPEG audio frames.
			if (data[1] & 0x06) == 0x00 {
				return "aac"
			}
			return "mp3"
		}
	}

	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.TrimSpace(name)), "."))
	switch ext {
	case "wav", "wave":
		return "wav"
	case "mp3", "mpeg", "mpga":
		return "mp3"
	case "ogg", "oga", "opus":
		return "ogg"
	case "webm":
		return "webm"
	case "m4a", "mp4":
		return "m4a"
	case "flac":
		return "flac"
	case "aac":
		return "aac"
	default:
		return "wav"
	}
}

func normalizedAudioFilename(name, format string) string {
	clean := strings.NewReplacer("\r", "", "\n", "").Replace(strings.TrimSpace(name))
	if clean == "" {
		return "audio." + format
	}
	base := strings.TrimSuffix(filepath.Base(clean), filepath.Ext(clean))
	if base == "" {
		base = "audio"
	}
	// Replace ambiguous extensions (.oga/.opus) with the canonical container ext.
	return base + "." + format
}

func transcodeAudioToWAV(ctx context.Context, data []byte, format string) ([]byte, error) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "pcas-asr-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	inPath := filepath.Join(dir, "input."+format)
	outPath := filepath.Join(dir, "output.wav")
	if err := os.WriteFile(inPath, data, 0600); err != nil {
		return nil, err
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, ffmpegPath, "-y", "-v", "error", "-i", inPath, "-ac", "1", "-ar", "16000", "-f", "wav", outPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg transcode failed: %s", strings.TrimSpace(string(out)))
	}
	wavData, err := os.ReadFile(outPath)
	if err != nil {
		return nil, err
	}
	if len(wavData) == 0 || len(wavData) > maxAudioBytes {
		return nil, fmt.Errorf("transcoded wav size invalid")
	}
	return wavData, nil
}

func (r *Registry) providerAPIKey(p Provider) string {
	if p.managed {
		if p.Local && p.apiKey == "local" {
			return ""
		}
		return p.apiKey
	}
	return os.Getenv(p.KeyEnv)
}

type transcriptionHintContextKey struct{}

// WithTranscriptionHint attaches compact recent conversation context / proper-noun
// hints to ctx so voice transcription providers (Whisper, Qwen-Audio, etc.)
// disambiguate domain terms and brand names (e.g. "AirAsia" vs "A2A").
func WithTranscriptionHint(ctx context.Context, hint string) context.Context {
	clean := normalizeTranscriptionHint(hint)
	if clean == "" {
		return ctx
	}
	return context.WithValue(ctx, transcriptionHintContextKey{}, clean)
}

func withoutTranscriptionHint(ctx context.Context) context.Context {
	return context.WithValue(ctx, transcriptionHintContextKey{}, "")
}

func transcriptionHintFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(transcriptionHintContextKey{}).(string)
	return normalizeTranscriptionHint(v)
}

func normalizeTranscriptionHint(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ""
	}
	joined := strings.Join(fields, " ")
	runes := []rune(joined)
	if len(runes) > 220 {
		return string(runes[:220])
	}
	return joined
}

func (r *Registry) submitTranscription(ctx context.Context, p Provider, data []byte, name, format string, allowEmpty bool) (text string, statusCode int, err error) {
	hint := transcriptionHintFromContext(ctx)
	if isOpenRouterURL(p.BaseURL) {
		return r.submitOpenRouterTranscription(ctx, p, data, format, hint, allowEmpty)
	}
	return r.submitMultipartTranscription(ctx, p, data, name, format, hint, allowEmpty)
}

func (r *Registry) submitOpenRouterTranscription(ctx context.Context, p Provider, data []byte, format, hint string, allowEmpty bool) (string, int, error) {
	payload := map[string]any{
		"model": p.Model,
		"input_audio": map[string]string{
			"data":   base64.StdEncoding.EncodeToString(data),
			"format": format,
		},
	}
	if lang := strings.TrimSpace(p.Language); lang != "" {
		payload["language"] = lang
	}
	if hint != "" {
		payload["prompt"] = hint
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.BaseURL, "/")+"/audio/transcriptions", bytes.NewReader(encoded))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key := r.providerAPIKey(p); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	r.applyOpenRouterHeaders(req, p.BaseURL)
	return r.executeTranscriptionRequest(req, allowEmpty)
}

func (r *Registry) submitMultipartTranscription(ctx context.Context, p Provider, data []byte, name, format, hint string, allowEmpty bool) (string, int, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", normalizedAudioFilename(name, format))
	if err != nil {
		return "", 0, err
	}
	if _, err := part.Write(data); err != nil {
		return "", 0, err
	}
	if err := form.WriteField("model", p.Model); err != nil {
		return "", 0, err
	}
	if lang := strings.TrimSpace(p.Language); lang != "" {
		if err := form.WriteField("language", lang); err != nil {
			return "", 0, err
		}
	}
	if hint != "" {
		if err := form.WriteField("prompt", hint); err != nil {
			return "", 0, err
		}
	}
	if err := form.Close(); err != nil {
		return "", 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.BaseURL, "/")+"/audio/transcriptions", &body)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	if key := r.providerAPIKey(p); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	return r.executeTranscriptionRequest(req, allowEmpty)
}

func (r *Registry) executeTranscriptionRequest(req *http.Request, allowEmpty bool) (string, int, error) {
	response, err := r.httpClient().Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return "", 0, context.DeadlineExceeded
		}
		if errors.Is(err, context.Canceled) {
			return "", 0, context.Canceled
		}
		return "", 0, fmt.Errorf("transcription provider unreachable")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(response.Body, 16<<10))
		if msg := parseProviderErrorMessage(errBody); msg != "" {
			upper := strings.ToUpper(msg)
			lower := strings.ToLower(msg)
			// Alibaba/DashScope Qwen-Audio returns HTTP 400 ASR_RESPONSE_HAVE_NO_WORDS
			// when audio contains only silence or non-speech noise.
			if response.StatusCode == http.StatusBadRequest && strings.Contains(upper, "ASR_RESPONSE_HAVE_NO_WORDS") {
				if allowEmpty {
					return "", response.StatusCode, nil
				}
				return "", response.StatusCode, errEmptyTranscription
			}
			if (response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusForbidden) &&
				(strings.Contains(lower, "zdr") || strings.Contains(lower, "guardrail") || strings.Contains(lower, "data policy")) {
				return "", response.StatusCode, errOpenRouterGuardrail
			}
		}
		return "", response.StatusCode, &ProviderError{HTTPStatus: response.StatusCode}
	}
	rawBytes, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		return "", response.StatusCode, fmt.Errorf("invalid transcription response")
	}
	var result struct {
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(rawBytes, &result); err != nil || result.Text == nil {
		return "", response.StatusCode, fmt.Errorf("invalid transcription response")
	}
	trimmed := strings.TrimSpace(*result.Text)
	if trimmed == "" && !allowEmpty {
		return "", response.StatusCode, errEmptyTranscription
	}
	return *result.Text, response.StatusCode, nil
}

func parseProviderErrorMessage(raw []byte) string {
	var envelope struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return ""
	}
	if envelope.Error.Message != "" {
		return envelope.Error.Message
	}
	return envelope.Message
}

func (r *Registry) Transcribe(ctx context.Context, file io.Reader, name string) (string, error) {
	text, _, err := r.TranscribeUsage(ctx, file, name)
	return text, err
}

func (r *Registry) TranscribeUsage(ctx context.Context, file io.Reader, name string) (text string, durationMS *int64, callErr error) {
	p, ok := r.Get(r.TranscriptionID())
	if !ok || !r.Available(p.ID) || !p.Transcription {
		return "", nil, memory.ErrUnavailable
	}
	started := time.Now()
	defer func() { ms := time.Since(started).Milliseconds(); durationMS = &ms; observeInvocation(ctx, ms) }()

	data, err := io.ReadAll(io.LimitReader(file, maxAudioBytes+1))
	if err != nil {
		return "", durationMS, err
	}
	if len(data) == 0 || len(data) > maxAudioBytes {
		return "", durationMS, memory.ErrInvalid
	}

	format := sniffAudioFormat(name, data)
	activeCtx := ctx
	text, status, err := r.submitTranscription(activeCtx, p, data, name, format, false)
	// If an upstream ASR endpoint rejects the optional prompt hint with 400/422,
	// immediately retry without the hint so compatibility never regresses.
	if err != nil && !errors.Is(err, errEmptyTranscription) && transcriptionHintFromContext(activeCtx) != "" && (status == http.StatusBadRequest || status == http.StatusUnprocessableEntity) {
		noHintCtx := withoutTranscriptionHint(activeCtx)
		if retryText, retryStatus, retryErr := r.submitTranscription(noHintCtx, p, data, name, format, false); retryErr == nil {
			return retryText, durationMS, nil
		} else {
			activeCtx = noHintCtx
			status = retryStatus
			err = retryErr
		}
	}
	// Some upstream ASR engines (e.g. Alibaba/DashScope behind OpenRouter) reject
	// WebM/OGG Opus blobs with 400/415/422. Automatically transcode to 16kHz mono
	// PCM WAV via ffmpeg and retry once when available.
	if err != nil && !errors.Is(err, errEmptyTranscription) && format != "wav" && (status == http.StatusBadRequest || status == http.StatusUnsupportedMediaType || status == http.StatusUnprocessableEntity) {
		if wavData, convErr := transcodeAudioToWAV(activeCtx, data, format); convErr == nil {
			if retryText, retryStatus, retryErr := r.submitTranscription(activeCtx, p, wavData, "audio.wav", "wav", false); retryErr == nil {
				return retryText, durationMS, nil
			} else if !errors.Is(retryErr, errEmptyTranscription) && transcriptionHintFromContext(activeCtx) != "" && (retryStatus == http.StatusBadRequest || retryStatus == http.StatusUnprocessableEntity) {
				if plainText, _, plainErr := r.submitTranscription(withoutTranscriptionHint(activeCtx), p, wavData, "audio.wav", "wav", false); plainErr == nil {
					return plainText, durationMS, nil
				} else {
					err = plainErr
				}
			} else {
				err = retryErr
			}
		}
	}
	if err != nil {
		var pe *ProviderError
		if errors.As(err, &pe) && pe.HTTPStatus > 0 {
			return "", durationMS, fmt.Errorf("transcription provider HTTP %d", pe.HTTPStatus)
		}
		return "", durationMS, err
	}
	return text, durationMS, nil
}

// buildProbeWAV synthesizes a tiny valid 0.5-second 16kHz mono 16-bit PCM WAV
// clip in memory (~16 KiB) for bounded transcription connectivity probes.
func buildProbeWAV() []byte {
	const (
		sampleRate = 16000
		numSamples = 8000 // 0.5s
		channels   = 1
		bitsPerSmp = 16
	)
	dataSize := numSamples * channels * (bitsPerSmp / 8)
	buf := bytes.NewBuffer(make([]byte, 0, 44+dataSize))
	buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(buf, binary.LittleEndian, uint16(channels))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate*channels*(bitsPerSmp/8)))
	_ = binary.Write(buf, binary.LittleEndian, uint16(channels*(bitsPerSmp/8)))
	_ = binary.Write(buf, binary.LittleEndian, uint16(bitsPerSmp))
	buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, uint32(dataSize))
	buf.Write(make([]byte, dataSize))
	return buf.Bytes()
}

// TestTranscription runs a bounded live connectivity probe against the active
// audio transcription provider using a synthetic 0.5s PCM WAV clip.
func (r *Registry) TestTranscription(ctx context.Context) (TranscriptionTestResult, error) {
	if r == nil {
		return TranscriptionTestResult{}, memory.ErrUnavailable
	}
	p, ok := r.Get(r.TranscriptionID())
	if !ok || !p.Transcription {
		return TranscriptionTestResult{Error: "尚未配置或启用语音识别服务"}, nil
	}
	proto := "openai_multipart"
	if isOpenRouterURL(p.BaseURL) {
		proto = "openrouter_json"
	}
	out := TranscriptionTestResult{
		Provider: p.Name,
		Model:    p.Model,
		Protocol: proto,
	}
	if !r.providerAvailable(p) {
		out.Error = "尚未配置可用的语音识别 API Key"
		return out, nil
	}
	testCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	start := time.Now()
	text, status, err := r.submitTranscription(testCtx, p, buildProbeWAV(), "probe.wav", "wav", true)
	out.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		switch {
		case errors.Is(err, errOpenRouterGuardrail):
			out.Error = "被 OpenRouter 隐私/ZDR 护栏拦截（HTTP 404），请前往 OpenRouter Guardrails 放行该模型，或改用支持 ZDR 的模型（如 qwen/qwen3-asr-1.7b）"
		case status == http.StatusPaymentRequired:
			out.Error = "账户余额不足（HTTP 402），请先为 OpenRouter 或供应商账户充值"
		default:
			out.Error = formatProviderTestError(err)
		}
		return out, nil
	}
	out.OK = true
	preview := strings.TrimSpace(text)
	if preview == "" {
		preview = "静音测试音频已正常识别（空文本）"
	} else if runes := []rune(preview); len(runes) > 80 {
		preview = string(runes[:80]) + "…"
	}
	out.TextPreview = preview
	return out, nil
}
