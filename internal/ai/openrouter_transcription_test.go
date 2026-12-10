package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestOpenRouterTranscriptionJSONProtocolAndFormatSniffing(t *testing.T) {
	var gotPath, gotAuth, gotReferer, gotTitle, gotORTitle, gotContentType string
	var gotBody map[string]any

	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		gotPath = req.URL.String()
		gotAuth = req.Header.Get("Authorization")
		gotReferer = req.Header.Get("HTTP-Referer")
		gotTitle = req.Header.Get("X-Title")
		gotORTitle = req.Header.Get("X-OpenRouter-Title")
		gotContentType = req.Header.Get("Content-Type")
		if err := json.NewDecoder(req.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		return jsonResponse(200, `{"text":"明天上午十点开项目复盘会","usage":{"seconds":12.5,"cost":0.00042}}`), nil
	})}

	r := &Registry{
		SettingsPath: filepath.Join(t.TempDir(), "model-api.json"),
		HTTP:         client,
	}
	if _, err := r.SaveOpenRouterConfig(OpenRouterConfig{
		BaseURL: DefaultOpenRouterBaseURL,
		APIKey:  "sk-or-v1-shared-secret",
		SiteURL: "https://pcas.example.test",
		AppName: "PCAS Test",
	}); err != nil {
		t.Fatalf("save openrouter config: %v", err)
	}
	st, err := r.SaveTranscriptionConfig(TranscriptionConfig{
		Provider:       "openrouter",
		Name:           "OpenRouter · Qwen-Audio-3.1-ASR Flash",
		BaseURL:        DefaultOpenRouterBaseURL,
		Model:          "qwen/qwen-audio-3.1-asr-flash",
		Language:       "zh",
		AudioPerMinute: 0.0015,
		CostMode:       "paid",
		Enabled:        true,
	})
	if err != nil {
		t.Fatalf("save transcription config: %v", err)
	}
	if !st.Configured || !st.Available || !st.KeyConfigured || !st.OpenRouterKeyAvailable {
		t.Fatalf("expected transcription ready via OpenRouter master key, got %+v", st)
	}
	if r.TranscriptionID() != managedTranscriptionID {
		t.Fatalf("TranscriptionID = %q, want %q", r.TranscriptionID(), managedTranscriptionID)
	}

	// Telegram sends .oga with OggS magic header; OpenRouter expects format "ogg".
	audioPayload := append([]byte("OggS"), []byte("fake-opus-voice-bytes")...)
	text, durationMS, err := r.TranscribeUsage(context.Background(), bytes.NewReader(audioPayload), "voice_123.oga")
	if err != nil {
		t.Fatalf("TranscribeUsage: %v", err)
	}
	if text != "明天上午十点开项目复盘会" || durationMS == nil {
		t.Fatalf("text = %q durationMS = %v", text, durationMS)
	}
	p, ok := r.Get(managedTranscriptionID)
	if !ok || math.Abs(p.AudioPerMinute-0.0015) > 1e-9 {
		t.Fatalf("expected AudioPerMinute = 0.0015 USD, got ok=%v price=%v", ok, p.AudioPerMinute)
	}
	if gotPath != "https://openrouter.ai/api/v1/audio/transcriptions" {
		t.Fatalf("url = %q", gotPath)
	}
	if gotAuth != "Bearer sk-or-v1-shared-secret" {
		t.Fatalf("auth = %q", gotAuth)
	}
	if gotReferer != "https://pcas.example.test" || gotTitle != "PCAS Test" || gotORTitle != "PCAS Test" {
		t.Fatalf("attribution headers mismatch: referer=%q x-title=%q x-or-title=%q", gotReferer, gotTitle, gotORTitle)
	}
	if !strings.HasPrefix(gotContentType, "application/json") {
		t.Fatalf("content-type = %q, want application/json", gotContentType)
	}
	if gotBody["model"] != "qwen/qwen-audio-3.1-asr-flash" || gotBody["language"] != "zh" {
		t.Fatalf("unexpected model/language in body: %+v", gotBody)
	}
	inputAudio, ok := gotBody["input_audio"].(map[string]any)
	if !ok {
		t.Fatalf("missing input_audio object: %+v", gotBody)
	}
	if inputAudio["format"] != "ogg" {
		t.Fatalf("input_audio.format = %v, want ogg", inputAudio["format"])
	}
	if inputAudio["data"] != base64.StdEncoding.EncodeToString(audioPayload) {
		t.Fatalf("input_audio.data did not match base64 payload")
	}
}

func TestStandardOpenAIMultipartTranscriptionAndManagedPrecedence(t *testing.T) {
	var gotModel, gotLang, gotFilename string
	var gotFileBytes []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/audio/transcriptions" {
			t.Errorf("path = %q", req.URL.Path)
		}
		if req.Header.Get("Authorization") != "Bearer sk-openai-asr" {
			t.Errorf("auth = %q", req.Header.Get("Authorization"))
		}
		if err := req.ParseMultipartForm(4 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
			w.WriteHeader(400)
			return
		}
		gotModel = req.FormValue("model")
		gotLang = req.FormValue("language")
		f, fh, err := req.FormFile("file")
		if err != nil {
			t.Errorf("form file: %v", err)
			w.WriteHeader(400)
			return
		}
		defer f.Close()
		gotFilename = fh.Filename
		gotFileBytes, _ = io.ReadAll(f)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"会议记录完成"}`)
	}))
	defer srv.Close()

	r := &Registry{
		SettingsPath: filepath.Join(t.TempDir(), "model-api.json"),
		HTTP:         srv.Client(),
		Config: Configuration{
			Transcription: "static-whisper",
			Providers: []Provider{{
				ID:             "static-whisper",
				Name:           "Static Whisper",
				Protocol:       "openai",
				BaseURL:        "https://static.invalid/v1",
				Model:          "whisper-static",
				Transcription:  true,
				AudioPerMinute: 0.006,
			}},
		},
	}
	if r.TranscriptionID() != "static-whisper" {
		t.Fatalf("expected static fallback, got %q", r.TranscriptionID())
	}

	if _, err := r.SaveTranscriptionConfig(TranscriptionConfig{
		Provider:       "local",
		Name:           "Local Whisper",
		BaseURL:        srv.URL + "/v1",
		APIKey:         "sk-openai-asr",
		Model:          "whisper-1",
		Language:       "zh",
		AudioPerMinute: 0.006,
		CostMode:       "paid",
		Local:          true,
		Enabled:        true,
	}); err != nil {
		t.Fatalf("save managed transcription: %v", err)
	}
	if r.TranscriptionID() != managedTranscriptionID {
		t.Fatalf("expected managed transcription precedence, got %q", r.TranscriptionID())
	}

	wav := buildProbeWAV()
	text, durationMS, err := r.TranscribeUsage(context.Background(), bytes.NewReader(wav), "memo.wav")
	if err != nil {
		t.Fatalf("TranscribeUsage multipart: %v", err)
	}
	if text != "会议记录完成" || durationMS == nil {
		t.Fatalf("text = %q durationMS = %v", text, durationMS)
	}
	// 30s at $0.006/min = $0.003
	p, ok := r.Get(managedTranscriptionID)
	if !ok || math.Abs((30.0/60.0)*p.AudioPerMinute-0.003) > 1e-9 {
		t.Fatalf("30s audio cost = %v, want 0.003", (30.0/60.0)*p.AudioPerMinute)
	}
	if gotModel != "whisper-1" || gotLang != "zh" || gotFilename != "memo.wav" || !bytes.Equal(gotFileBytes, wav) {
		t.Fatalf("multipart fields mismatch: model=%q lang=%q file=%q len=%d", gotModel, gotLang, gotFilename, len(gotFileBytes))
	}

	if _, err := r.DeleteTranscriptionConfig(); err != nil {
		t.Fatalf("delete managed transcription: %v", err)
	}
	if r.TranscriptionID() != "static-whisper" {
		t.Fatalf("expected fallback to static-whisper after delete, got %q", r.TranscriptionID())
	}
}

func TestTranscriptionConnectivityProbeAndRedaction(t *testing.T) {
	statusCode := 200
	respBody := `{"text":""}`
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body map[string]any
		_ = json.NewDecoder(req.Body).Decode(&body)
		audioObj, _ := body["input_audio"].(map[string]any)
		if audioObj["format"] != "wav" {
			t.Errorf("probe expected wav format, got %v", audioObj["format"])
		}
		raw, err := base64.StdEncoding.DecodeString(audioObj["data"].(string))
		if err != nil || len(raw) < 44 || string(raw[:4]) != "RIFF" {
			t.Errorf("probe did not send valid RIFF WAV payload")
		}
		return jsonResponse(statusCode, respBody), nil
	})}

	r := &Registry{SettingsPath: filepath.Join(t.TempDir(), "model-api.json"), HTTP: client}
	if res, err := r.TestTranscription(context.Background()); err != nil || res.OK || res.Error == "" {
		t.Fatalf("unconfigured probe should fail cleanly, got %+v err=%v", res, err)
	}

	if _, err := r.SaveTranscriptionConfig(TranscriptionConfig{
		Provider:       "openrouter",
		BaseURL:        DefaultOpenRouterBaseURL,
		APIKey:         "sk-or-v1-SUPER-SECRET-KEY",
		Model:          "qwen/qwen-audio-3.1-asr-flash",
		AudioPerMinute: 0.0015,
		CostMode:       "paid",
		Enabled:        true,
	}); err != nil {
		t.Fatalf("save: %v", err)
	}

	res, err := r.TestTranscription(context.Background())
	if err != nil || !res.OK || res.Protocol != "openrouter_json" || res.Model != "qwen/qwen-audio-3.1-asr-flash" {
		t.Fatalf("expected ok probe on empty silence text, got %+v err=%v", res, err)
	}

	statusCode = 401
	respBody = `{"error":{"message":"invalid key sk-or-v1-SUPER-SECRET-KEY"}}`
	res, err = r.TestTranscription(context.Background())
	if err != nil || res.OK || strings.Contains(res.Error, "SUPER-SECRET-KEY") {
		t.Fatalf("expected failed probe with secret redacted, got %+v err=%v", res, err)
	}
}

func TestOpenRouterChatCachingWebPluginAndExactCost(t *testing.T) {
	var seenBody map[string]any
	var seenHeaders http.Header

	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		seenHeaders = req.Header.Clone()
		_ = json.NewDecoder(req.Body).Decode(&seenBody)
		if strings.HasSuffix(req.URL.Path, "/messages") {
			return jsonResponse(200, `{"content":[{"type":"text","text":"anthropic-via-or"}],"usage":{"input_tokens":100,"output_tokens":50}}`), nil
		}
		return jsonResponse(200, `{"choices":[{"message":{"content":"cached-web-reply"}}],"usage":{"prompt_tokens":3000,"completion_tokens":100,"prompt_tokens_details":{"cached_tokens":2000,"cache_write_tokens":500},"cost":0.01234}}`), nil
	})}

	r := &Registry{
		SettingsPath: filepath.Join(t.TempDir(), "model-api.json"),
		HTTP:         client,
	}
	if _, err := r.SaveOpenRouterConfig(OpenRouterConfig{
		BaseURL: DefaultOpenRouterBaseURL,
		APIKey:  "sk-or-v1-chat-secret",
		AppName: "PCAS",
	}); err != nil {
		t.Fatalf("save openrouter: %v", err)
	}
	if _, err := r.SavePoolProvider(PoolProvider{
		ID:          "or-claude",
		Name:        "OpenRouter Claude",
		Protocol:    "openai",
		BaseURL:     DefaultOpenRouterBaseURL,
		Model:       "anthropic/claude-sonnet-4.6",
		Tier:        "reasoning",
		Search:      true,
		InputPrice:  3,
		OutputPrice: 15,
		CostMode:    "paid",
		Enabled:     true,
	}); err != nil {
		t.Fatalf("save pool provider: %v", err)
	}

	p, ok := r.Get("or-claude")
	if !ok {
		t.Fatal("missing or-claude provider")
	}
	system := strings.Repeat("S", 2500)
	prefix := strings.Repeat("P", 1400)
	prompt := prefix + "\n动态问题：今天东京天气如何？"
	out, err := r.generateProviderWithCache(context.Background(), p, system, prompt, nil, len(prefix), true)
	if err != nil {
		t.Fatalf("generateProviderWithCache: %v", err)
	}
	if out.Text != "cached-web-reply" {
		t.Fatalf("text = %q", out.Text)
	}
	if out.CachedInputTokens != 2000 || out.CacheWriteTokens != 500 {
		t.Fatalf("cache tokens = read:%d write:%d, want 2000/500", out.CachedInputTokens, out.CacheWriteTokens)
	}
	if math.Abs(out.Cost-0.01234) > 1e-9 {
		t.Fatalf("cost = %v, want exact OpenRouter usage.cost 0.01234", out.Cost)
	}
	if seenHeaders.Get("X-Title") != "PCAS" || seenHeaders.Get("HTTP-Referer") == "" {
		t.Fatalf("missing OpenRouter attribution headers: %+v", seenHeaders)
	}
	// Verify plugins: [{"id": "web"}] was attached for Search=true OpenRouter model.
	plugins, ok := seenBody["plugins"].([]any)
	if !ok || len(plugins) != 1 || plugins[0].(map[string]any)["id"] != "web" {
		t.Fatalf("expected OpenRouter web plugin, got %+v", seenBody["plugins"])
	}
	// Verify cache_control breakpoints were placed on system and user prefix parts.
	msgs, ok := seenBody["messages"].([]any)
	if !ok || len(msgs) != 2 {
		t.Fatalf("unexpected messages: %+v", seenBody["messages"])
	}
	sysParts, ok := msgs[0].(map[string]any)["content"].([]any)
	if !ok || len(sysParts) != 1 || sysParts[0].(map[string]any)["cache_control"] == nil {
		t.Fatalf("expected cache_control on system message, got %+v", msgs[0])
	}
	userParts, ok := msgs[1].(map[string]any)["content"].([]any)
	if !ok || len(userParts) != 2 || userParts[0].(map[string]any)["cache_control"] == nil {
		t.Fatalf("expected cache_control on user prefix split, got %+v", msgs[1])
	}

	// Verify Anthropic protocol targeting OpenRouter sends both x-api-key and Bearer headers.
	anth := Provider{
		ID:               "or-anthropic",
		Protocol:         "anthropic",
		BaseURL:          DefaultOpenRouterBaseURL,
		Model:            "anthropic/claude-sonnet-4.6",
		InputPerMillion:  3,
		OutputPerMillion: 15,
		managed:          true,
		apiKey:           "sk-or-v1-chat-secret",
	}
	if _, err := r.generateProviderWithCache(context.Background(), anth, "sys", "hi", nil, 0, false); err != nil {
		t.Fatalf("anthropic over openrouter: %v", err)
	}
	if seenHeaders.Get("x-api-key") != "sk-or-v1-chat-secret" || seenHeaders.Get("Authorization") != "Bearer sk-or-v1-chat-secret" {
		t.Fatalf("expected both x-api-key and Authorization headers for OpenRouter Anthropic endpoint, got %+v", seenHeaders)
	}
}

func TestOpenRouterSharedKeyStatusAndCatalogCaching(t *testing.T) {
	var catalogCalls atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/v1/key":
			if req.Header.Get("Authorization") != "Bearer sk-or-v1-master" {
				return jsonResponse(401, `{}`), nil
			}
			return jsonResponse(200, `{"data":{"label":"pcas-main","is_free_tier":false,"limit":50,"limit_remaining":42.75,"usage":7.25,"usage_daily":0.35}}`), nil
		case "/api/v1/audio/transcriptions/models":
			catalogCalls.Add(1)
			return jsonResponse(200, `{"data":[
				{"id":"openai/whisper-large-v3","name":"OpenAI Whisper","pricing":{"prompt":"0.000002","completion":"0.000004"}},
				{"id":"qwen/qwen-audio-3.1-asr-flash","name":"Qwen Audio 3.1 ASR Flash","description":"Fast multilingual ASR","pricing":{"prompt":"0.00000015","completion":"0.00000047"}}
			]}`), nil
		case "/api/v1/embeddings/models":
			return jsonResponse(200, `{"data":[
				{"id":"nvidia/nemotron-3.5-embed-8b:free","name":"Nemotron Free","pricing":{"prompt":"0","completion":"0"}},
				{"id":"qwen/qwen3-embedding-8b","name":"Qwen3 Embedding 8B","pricing":{"prompt":"0.00000001","completion":"0"}}
			]}`), nil
		case "/api/v1/models":
			return jsonResponse(200, `{"data":[
				{"id":"anthropic/claude-sonnet-4.6","name":"Claude Sonnet 4.6","context_length":200000,"architecture":{"input_modalities":["text","image"]},"pricing":{"prompt":"0.000003","completion":"0.000015"}},
				{"id":"deepseek/deepseek-r1:free","name":"DeepSeek R1 Free","context_length":128000,"architecture":{"input_modalities":["text"]},"supported_parameters":["reasoning"],"pricing":{"prompt":"0","completion":"0"}}
			]}`), nil
		default:
			return jsonResponse(404, `{}`), nil
		}
	})}

	r := &Registry{SettingsPath: filepath.Join(t.TempDir(), "model-api.json"), HTTP: client}
	if _, err := r.SaveOpenRouterConfig(OpenRouterConfig{
		BaseURL: DefaultOpenRouterBaseURL,
		APIKey:  "sk-or-v1-master",
	}); err != nil {
		t.Fatalf("save openrouter: %v", err)
	}
	// Save a :free embedding model with $0 price and blank api_key (inherits OpenRouter master key).
	if err := r.SaveConnection("embedding", Connection{
		BaseURL:    DefaultOpenRouterBaseURL,
		Model:      "nvidia/nemotron-3.5-embed-8b:free",
		InputPrice: 0,
	}); err != nil {
		t.Fatalf("save free openrouter embedding: %v", err)
	}
	if _, err := r.SaveTranscriptionConfig(TranscriptionConfig{
		Provider:       "openrouter",
		BaseURL:        DefaultOpenRouterBaseURL,
		Model:          "qwen/qwen-audio-3.1-asr-flash",
		AudioPerMinute: 0.0015,
		CostMode:       "paid",
		Enabled:        true,
	}); err != nil {
		t.Fatalf("save transcription: %v", err)
	}

	st := r.OpenRouterStatus(context.Background(), true)
	if !st.Configured || !st.KeyChecked || !st.KeyValid || st.KeyLabel != "pcas-main" {
		t.Fatalf("unexpected openrouter status: %+v", st)
	}
	if st.LimitUSD == nil || *st.LimitUSD != 50 || st.LimitRemainingUSD == nil || *st.LimitRemainingUSD != 42.75 {
		t.Fatalf("unexpected credit limits: %+v", st)
	}
	if !st.EmbeddingUsingOpenRouter || st.EmbeddingModel != "nvidia/nemotron-3.5-embed-8b:free" {
		t.Fatalf("expected embedding bound to OpenRouter: %+v", st)
	}
	if !st.TranscriptionUsingOpenRouter || st.TranscriptionModel != "qwen/qwen-audio-3.1-asr-flash" {
		t.Fatalf("expected transcription bound to OpenRouter: %+v", st)
	}

	// Transcription catalog ranks qwen/qwen-audio-3.1-asr-flash #1 and caches subsequent requests.
	trCat, err := r.OpenRouterCatalog(context.Background(), "transcription", "", 20)
	if err != nil {
		t.Fatalf("transcription catalog: %v", err)
	}
	if trCat.Cached || len(trCat.Items) != 2 || trCat.Items[0].ID != "qwen/qwen-audio-3.1-asr-flash" || !trCat.Items[0].Recommended {
		t.Fatalf("unexpected transcription catalog: %+v", trCat)
	}
	trCatCached, err := r.OpenRouterCatalog(context.Background(), "transcription", "qwen", 20)
	if err != nil || !trCatCached.Cached || len(trCatCached.Items) != 1 || catalogCalls.Load() != 1 {
		t.Fatalf("expected cached catalog hit, calls=%d res=%+v err=%v", catalogCalls.Load(), trCatCached, err)
	}

	// Embedding catalog ranks qwen/qwen3-embedding-8b #1 and detects :free item.
	embCat, err := r.OpenRouterCatalog(context.Background(), "embedding", "", 20)
	if err != nil || len(embCat.Items) != 2 || embCat.Items[0].ID != "qwen/qwen3-embedding-8b" {
		t.Fatalf("unexpected embedding catalog: %+v err=%v", embCat, err)
	}
	if !embCat.Items[1].Free || embCat.Items[1].InputUSDPer1M != 0 {
		t.Fatalf("expected free embedding pricing: %+v", embCat.Items[1])
	}

	// Chat catalog parses USD/1M pricing, vision, and reasoning flags.
	chatCat, err := r.OpenRouterCatalog(context.Background(), "chat", "", 20)
	if err != nil || len(chatCat.Items) != 2 {
		t.Fatalf("unexpected chat catalog: %+v err=%v", chatCat, err)
	}
	foundClaude := false
	for _, it := range chatCat.Items {
		if it.ID == "anthropic/claude-sonnet-4.6" {
			foundClaude = true
			if math.Abs(it.InputUSDPer1M-3) > 1e-6 || math.Abs(it.OutputUSDPer1M-15) > 1e-6 || !it.Vision {
				t.Fatalf("unexpected claude item: %+v", it)
			}
		}
	}
	if !foundClaude {
		t.Fatalf("claude missing from chat catalog: %+v", chatCat.Items)
	}
}

func TestPricingUSDCanonicalAndLegacyCNYCompatibility(t *testing.T) {
	// Legacy CNY keys still decode for smooth upgrades from older model-api.json / models.json.
	var p Provider
	if err := json.Unmarshal([]byte(`{"id":"legacy","protocol":"openai","model":"m","input_cny_per_million":1.5,"output_cny_per_million":6,"audio_cny_per_minute":0.02}`), &p); err != nil {
		t.Fatalf("unmarshal legacy provider: %v", err)
	}
	if p.InputPerMillion != 1.5 || p.OutputPerMillion != 6 || p.AudioPerMinute != 0.02 {
		t.Fatalf("legacy provider prices not decoded: %+v", p)
	}
	encoded, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal provider: %v", err)
	}
	if !strings.Contains(string(encoded), `"input_usd_per_million":1.5`) || strings.Contains(string(encoded), "cny") {
		t.Fatalf("expected canonical USD JSON output, got %s", encoded)
	}

	// USD takes precedence when both USD and legacy CNY keys appear, and unknown keys fail.
	var c Connection
	if err := json.Unmarshal([]byte(`{"base_url":"https://api.openai.com/v1","model":"gpt-5","input_usd_per_million":0.5,"input_cny_per_million":99,"output_usd_per_million":2}`), &c); err != nil {
		t.Fatalf("unmarshal connection: %v", err)
	}
	if c.InputPrice != 0.5 || c.OutputPrice != 2 {
		t.Fatalf("USD precedence failed: %+v", c)
	}
	if err := json.Unmarshal([]byte(`{"base_url":"https://api.openai.com/v1","model":"gpt-5","unknown_field":1}`), &c); err == nil {
		t.Fatal("expected unknown field error on Connection")
	}

	var pp PoolProvider
	if err := json.Unmarshal([]byte(`{"id":"p","protocol":"openai","model":"m","input_cny_per_million":0.3,"output_cny_per_million":1.2}`), &pp); err != nil {
		t.Fatalf("unmarshal legacy pool provider: %v", err)
	}
	if pp.InputPrice != 0.3 || pp.OutputPrice != 1.2 {
		t.Fatalf("legacy pool provider prices not decoded: %+v", pp)
	}

	var tc TranscriptionConfig
	if err := json.Unmarshal([]byte(`{"provider":"openrouter","base_url":"https://openrouter.ai/api/v1","model":"qwen/qwen-audio-3.1-asr-flash","audio_cny_per_minute":0.0015,"enabled":true}`), &tc); err != nil {
		t.Fatalf("unmarshal legacy transcription config: %v", err)
	}
	if tc.AudioPerMinute != 0.0015 {
		t.Fatalf("legacy transcription price not decoded: %+v", tc)
	}
}

func TestOpenRouterMasterKeyRotationUpdatesChildrenAndASRSilenceAndZDRDiagnostics(t *testing.T) {
	var lastAuth string
	statusCode := 200
	respBody := `{"text":"ok"}`

	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		lastAuth = req.Header.Get("Authorization")
		return jsonResponse(statusCode, respBody), nil
	})}

	r := &Registry{SettingsPath: filepath.Join(t.TempDir(), "model-api.json"), HTTP: client}
	if _, err := r.SaveOpenRouterConfig(OpenRouterConfig{
		BaseURL: DefaultOpenRouterBaseURL,
		APIKey:  "sk-or-v1-old-key",
	}); err != nil {
		t.Fatalf("save old master key: %v", err)
	}
	if _, err := r.SaveTranscriptionConfig(TranscriptionConfig{
		Provider:       "openrouter",
		BaseURL:        DefaultOpenRouterBaseURL,
		Model:          "qwen/qwen-audio-3.1-asr-flash",
		AudioPerMinute: 0.0015,
		Enabled:        true,
	}); err != nil {
		t.Fatalf("save transcription: %v", err)
	}
	if _, err := r.SavePoolProvider(PoolProvider{
		ID:          "or-gpt",
		Name:        "OpenRouter GPT",
		Protocol:    "openai",
		BaseURL:     DefaultOpenRouterBaseURL,
		Model:       "openai/gpt-4o-mini",
		Tier:        "fast",
		InputPrice:  0.15,
		OutputPrice: 0.6,
		Enabled:     true,
	}); err != nil {
		t.Fatalf("save pool provider: %v", err)
	}
	if err := r.SaveConnection("embedding", Connection{
		BaseURL:    DefaultOpenRouterBaseURL,
		Model:      "qwen/qwen3-embedding-8b",
		InputPrice: 0.01,
	}); err != nil {
		t.Fatalf("save embedding: %v", err)
	}

	// Rotate master key to a new workspace key; children must immediately use the new key.
	if _, err := r.SaveOpenRouterConfig(OpenRouterConfig{
		BaseURL: DefaultOpenRouterBaseURL,
		APIKey:  "sk-or-v1-new-workspace-key",
	}); err != nil {
		t.Fatalf("rotate master key: %v", err)
	}

	// Verify pool + embedding + transcription all resolve the rotated key dynamically.
	for _, id := range []string{managedTranscriptionID, "or-gpt", "openai-embedding"} {
		p, ok := r.Get(id)
		if !ok || p.apiKey != "sk-or-v1-new-workspace-key" {
			t.Fatalf("provider %s apiKey not rotated dynamically: ok=%v", id, ok)
		}
	}

	// Alibaba Qwen-Audio returns HTTP 400 ASR_RESPONSE_HAVE_NO_WORDS on silent probe WAV:
	// connectivity test must report OK:true and use the rotated key.
	statusCode = 400
	respBody = `{"error":{"message":"HTTP 400: ASR_RESPONSE_HAVE_NO_WORDS","code":400}}`
	res, err := r.TestTranscription(context.Background())
	if err != nil || !res.OK {
		t.Fatalf("expected OK probe on ASR_RESPONSE_HAVE_NO_WORDS, got %+v err=%v", res, err)
	}
	if lastAuth != "Bearer sk-or-v1-new-workspace-key" {
		t.Fatalf("expected rotated auth header, got %q", lastAuth)
	}
	// Real transcription call on silence returns empty transcription error cleanly.
	if _, _, err := r.TranscribeUsage(context.Background(), bytes.NewReader(buildProbeWAV()), "silence.wav"); !errors.Is(err, errEmptyTranscription) {
		t.Fatalf("expected errEmptyTranscription, got %v", err)
	}

	// OpenRouter ZDR/Guardrail 404 surfaces actionable Chinese guidance without leaking secrets.
	statusCode = 404
	respBody = `{"error":{"message":"ZDR violation (guardrail): 1 endpoint excluded; sk-or-v1-new-workspace-key","code":404}}`
	res, err = r.TestTranscription(context.Background())
	if err != nil || res.OK || !strings.Contains(res.Error, "ZDR") || strings.Contains(res.Error, "sk-or-v1") {
		t.Fatalf("expected safe ZDR diagnostic, got %+v err=%v", res, err)
	}
}

func TestTranscriptionContextHintSentAndGracefullyFallsBackOnHTTP400(t *testing.T) {
	var seenPrompts []string
	var calls atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body map[string]any
		_ = json.NewDecoder(req.Body).Decode(&body)
		p, _ := body["prompt"].(string)
		seenPrompts = append(seenPrompts, p)
		n := calls.Add(1)
		if n == 1 && p != "" {
			// Simulate an upstream rejecting the optional prompt field with HTTP 400.
			return jsonResponse(400, `{"error":{"message":"unknown parameter: prompt"}}`), nil
		}
		return jsonResponse(200, `{"text":"我坐过 AirAsia 去过哪里？"}`), nil
	})}

	r := &Registry{
		SettingsPath: filepath.Join(t.TempDir(), "model-api.json"),
		HTTP:         client,
	}
	if _, err := r.SaveOpenRouterConfig(OpenRouterConfig{
		BaseURL: DefaultOpenRouterBaseURL,
		APIKey:  "sk-or-v1-hint-test",
	}); err != nil {
		t.Fatalf("save openrouter: %v", err)
	}
	if _, err := r.SaveTranscriptionConfig(TranscriptionConfig{
		Provider:       "openrouter",
		BaseURL:        DefaultOpenRouterBaseURL,
		Model:          "qwen/qwen-audio-3.1-asr-flash",
		AudioPerMinute: 0.0015,
		CostMode:       "paid",
		Enabled:        true,
	}); err != nil {
		t.Fatalf("save transcription: %v", err)
	}

	ctx := WithTranscriptionHint(context.Background(), "最近对话：我的AirAsia会员号是多少？")
	text, _, err := r.TranscribeUsage(ctx, bytes.NewReader(buildProbeWAV()), "voice.wav")
	if err != nil {
		t.Fatalf("TranscribeUsage with hint fallback: %v", err)
	}
	if text != "我坐过 AirAsia 去过哪里？" {
		t.Fatalf("unexpected text: %q", text)
	}
	if len(seenPrompts) != 2 || !strings.Contains(seenPrompts[0], "AirAsia") || seenPrompts[1] != "" {
		t.Fatalf("expected first attempt with hint and fallback without hint, got %#v", seenPrompts)
	}
}
