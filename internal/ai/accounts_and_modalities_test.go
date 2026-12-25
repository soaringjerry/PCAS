package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func newTestSettingsRegistry(t *testing.T, codex *Codex) *Registry {
	t.Helper()
	return &Registry{
		SettingsPath: filepath.Join(t.TempDir(), "model-api.json"),
		HTTP:         &http.Client{},
		Codex:        codex,
	}
}

func TestAccountsInheritCredentialsAndRotateAcrossModalities(t *testing.T) {
	r := newTestSettingsRegistry(t, nil)

	// Add a Tier-3 Google Gemini account once.
	accounts, err := r.SaveAccount(ProviderAccount{
		ID:      "google-gemini",
		Name:    "Google Gemini",
		Kind:    "gemini",
		APIKey:  "gem-key-v1",
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("SaveAccount gemini: %v", err)
	}
	if !accounts.Editable || len(accounts.Accounts) < 2 {
		t.Fatalf("unexpected accounts: %+v", accounts)
	}

	// Add both a 3072d Gemini multimodal embedding model and a Gemini chat model under the same account.
	status, err := r.SavePoolProvider(PoolProvider{
		ID:         "gemini-embed-2",
		AccountID:  "google-gemini",
		Modality:   ModalityEmbedding,
		Name:       "Gemini Embedding 2",
		Model:      "gemini-embedding-2-preview",
		InputPrice: 0.15,
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("SavePoolProvider gemini embedding: %v", err)
	}
	if len(status.Providers) != 0 {
		t.Fatalf("chat Providers must exclude embedding models, got %d", len(status.Providers))
	}
	status, err = r.SavePoolProvider(PoolProvider{
		ID:          "gemini-flash",
		AccountID:   "google-gemini",
		Modality:    ModalityChat,
		Name:        "Gemini 2.5 Flash",
		Model:       "gemini-2.5-flash",
		Tier:        "fast",
		Vision:      true,
		InputPrice:  0.15,
		OutputPrice: 0.6,
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("SavePoolProvider gemini chat: %v", err)
	}

	embedP, ok := r.Get("gemini-embed-2")
	if !ok || !embedP.Embedding || embedP.Protocol != "gemini" || embedP.BaseURL != DefaultGeminiBaseURL || embedP.apiKey != "gem-key-v1" {
		t.Fatalf("unexpected resolved gemini embedding provider: %+v (ok=%v)", embedP, ok)
	}
	chatP, ok := r.Get("gemini-flash")
	if !ok || chatP.Embedding || chatP.Protocol != "openai" || chatP.BaseURL != DefaultGeminiBaseURL+"/openai" || chatP.apiKey != "gem-key-v1" {
		t.Fatalf("unexpected resolved gemini chat provider: %+v (ok=%v)", chatP, ok)
	}

	// Rotating the Tier-3 key propagates immediately to both attached models.
	if _, err := r.SaveAccount(ProviderAccount{
		ID:      "google-gemini",
		Name:    "Google Gemini",
		Kind:    "gemini",
		APIKey:  "gem-key-v2",
		Enabled: true,
	}); err != nil {
		t.Fatalf("rotate account key: %v", err)
	}
	embedP, _ = r.Get("gemini-embed-2")
	chatP, _ = r.Get("gemini-flash")
	if embedP.apiKey != "gem-key-v2" || chatP.apiKey != "gem-key-v2" {
		t.Fatalf("key rotation did not propagate: embed=%q chat=%q", embedP.apiKey, chatP.apiKey)
	}

	// Deleting without cascade rejects with ErrConflict and lists dependent models.
	_, deps, err := r.DeleteAccount("google-gemini", false)
	if !errors.Is(err, memory.ErrConflict) || len(deps) != 2 {
		t.Fatalf("expected ErrConflict with 2 dependent models, got err=%v deps=%v", err, deps)
	}
	// Pin embedding and chat, then cascade delete must clear routing pins too.
	if _, err := r.SaveRoutingPolicy(RoutingPolicy{
		SecretaryProvider: "gemini-flash",
		EmbeddingProvider: "gemini-embed-2",
	}); err != nil {
		t.Fatalf("SaveRoutingPolicy: %v", err)
	}
	if got := r.EmbeddingID(); got != "gemini-embed-2" {
		t.Fatalf("EmbeddingID = %q, want gemini-embed-2", got)
	}
	_, removed, err := r.DeleteAccount("google-gemini", true)
	if err != nil || len(removed) != 2 {
		t.Fatalf("cascade delete failed: err=%v removed=%v", err, removed)
	}
	pol := r.RoutingPolicy()
	if pol.SecretaryProvider != "auto" || pol.EmbeddingProvider != "" {
		t.Fatalf("cascade delete did not clear routing pins: %+v", pol)
	}
}

func TestMultipleCodexModelsCoexistUnderBuiltInSubscriptionAccount(t *testing.T) {
	r := newTestSettingsRegistry(t, &Codex{})

	if _, err := r.SavePoolProvider(PoolProvider{
		ID:        "codex-main",
		AccountID: AccountCodex,
		Modality:  ModalityChat,
		Name:      "Codex 主力",
		Model:     "gpt-6.1-sol",
		Tier:      "balanced",
		Vision:    true,
		Enabled:   true,
	}); err != nil {
		t.Fatalf("SavePoolProvider codex-main: %v", err)
	}
	status, err := r.SavePoolProvider(PoolProvider{
		ID:        "codex-mini",
		AccountID: AccountCodex,
		Modality:  ModalityChat,
		Name:      "Codex 轻量后台",
		Model:     "gpt-5.4-mini",
		Tier:      "fast",
		Vision:    true,
		Enabled:   true,
	})
	if err != nil {
		t.Fatalf("SavePoolProvider codex-mini: %v", err)
	}
	if len(status.Providers) != 2 {
		t.Fatalf("want 2 codex chat models, got %d", len(status.Providers))
	}
	for _, id := range []string{"codex-main", "codex-mini"} {
		p, ok := r.Get(id)
		if !ok || p.Protocol != "codex" || !r.Available(id) {
			t.Fatalf("codex model %s should be available with protocol=codex: ok=%v p=%+v", id, ok, p)
		}
	}
	var codexAcc *AccountView
	for i := range status.Accounts {
		if status.Accounts[i].ID == AccountCodex {
			codexAcc = &status.Accounts[i]
			break
		}
	}
	if codexAcc == nil || codexAcc.ModelsCount != 2 {
		t.Fatalf("expected codex account with models_count=2, got %+v", codexAcc)
	}
}

func TestMultimodalTier1RoutingSlotsOverrideLegacyDefaults(t *testing.T) {
	r := newTestSettingsRegistry(t, nil)

	if _, err := r.SaveAccount(ProviderAccount{
		ID:      AccountOpenRouter,
		Name:    "OpenRouter",
		Kind:    AccountOpenRouter,
		BaseURL: DefaultOpenRouterBaseURL,
		APIKey:  "sk-or-test-key",
		Enabled: true,
	}); err != nil {
		t.Fatalf("SaveAccount openrouter: %v", err)
	}
	if _, err := r.SavePoolProvider(PoolProvider{
		ID:             "or-qwen-asr",
		AccountID:      AccountOpenRouter,
		Modality:       ModalityTranscription,
		Name:           "Qwen ASR",
		Model:          "qwen/qwen-audio-3.1-asr-flash",
		AudioPerMinute: 0.0015,
		Language:       "zh",
		Enabled:        true,
	}); err != nil {
		t.Fatalf("SavePoolProvider asr: %v", err)
	}
	if _, err := r.SavePoolProvider(PoolProvider{
		ID:         "or-jev-custom",
		AccountID:  AccountOpenRouter,
		Modality:   ModalityDecision,
		Name:       "JEV 1.14",
		Model:      "typesafe/jev-1.14",
		InputPrice: 0.042,
		Enabled:    true,
	}); err != nil {
		t.Fatalf("SavePoolProvider decision: %v", err)
	}
	if _, err := r.SavePoolProvider(PoolProvider{
		ID:          "or-vision",
		AccountID:   AccountOpenRouter,
		Modality:    ModalityChat,
		Name:        "Vision Model",
		Model:       "openai/gpt-4o-mini",
		Tier:        "fast",
		Vision:      true,
		InputPrice:  0.15,
		OutputPrice: 0.6,
		Enabled:     true,
	}); err != nil {
		t.Fatalf("SavePoolProvider vision: %v", err)
	}

	status, err := r.SaveRoutingPolicy(RoutingPolicy{
		TranscriptionProvider: "or-qwen-asr",
		DecisionProvider:      "or-jev-custom",
		VisionProvider:        "or-vision",
	})
	if err != nil {
		t.Fatalf("SaveRoutingPolicy: %v", err)
	}
	if got := r.TranscriptionID(); got != "or-qwen-asr" {
		t.Fatalf("TranscriptionID = %q, want or-qwen-asr", got)
	}
	if p, ok := r.DecisionProvider(); !ok || p.ID != "or-jev-custom" || p.Protocol != DecisionProtocol {
		t.Fatalf("DecisionProvider = (%+v, %v), want or-jev-custom", p, ok)
	}
	if p, ok := r.VisionProvider(); !ok || p.ID != "or-vision" {
		t.Fatalf("VisionProvider = (%+v, %v), want or-vision", p, ok)
	}
	if status.ActiveSlots.TranscriptionProvider != "or-qwen-asr" || status.ActiveSlots.DecisionProvider != "or-jev-custom" || status.ActiveSlots.VisionProvider != "or-vision" {
		t.Fatalf("unexpected ActiveSlots: %+v", status.ActiveSlots)
	}

	// Turning decision slot off disables DecisionProvider cleanly.
	if _, err := r.SaveRoutingPolicy(RoutingPolicy{DecisionProvider: "off"}); err != nil {
		t.Fatalf("SaveRoutingPolicy decision=off: %v", err)
	}
	if p, ok := r.DecisionProvider(); ok {
		t.Fatalf("DecisionProvider should be disabled when set to off, got %+v", p)
	}
}

func TestDiscoverOpenAICompatModelsClassifiesModalities(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "qwen3-32b", "owned_by": "local"},
				{"id": "bge-m3-embed", "owned_by": "local"},
				{"id": "faster-whisper-large-v3", "owned_by": "local"},
			},
		})
	}))
	defer srv.Close()

	r := newTestSettingsRegistry(t, nil)
	if _, err := r.SaveAccount(ProviderAccount{
		ID:      "local-box",
		Name:    "Local Server",
		Kind:    "local",
		BaseURL: srv.URL + "/v1",
		Local:   true,
		Enabled: true,
	}); err != nil {
		t.Fatalf("SaveAccount local: %v", err)
	}
	res, err := r.DiscoverAccountModels(context.Background(), "local-box", "", "", 50)
	if err != nil {
		t.Fatalf("DiscoverAccountModels: %v", err)
	}
	if res.Source != "live" || len(res.Models) != 3 {
		t.Fatalf("unexpected discovery result: %+v", res)
	}
	byID := map[string]string{}
	for _, m := range res.Models {
		byID[m.ID] = m.Modality
	}
	if byID["qwen3-32b"] != ModalityChat || byID["bge-m3-embed"] != ModalityEmbedding || byID["faster-whisper-large-v3"] != ModalityTranscription {
		t.Fatalf("wrong modality classification: %+v", byID)
	}
}

func TestParseCodexModelsPayloadFiltersHiddenAndNormalizesFields(t *testing.T) {
	raw := json.RawMessage(`{"data":[{"slug":"gpt-6.1-sol","displayName":"GPT-6.1 Sol","isDefault":true},{"slug":"gpt-5.4-mini","displayName":"GPT-5.4 Mini"},{"slug":"internal-hidden","hidden":true}]}`)
	got := parseCodexModelsPayload(raw)
	if len(got) != 2 {
		t.Fatalf("want 2 visible models, got %d: %+v", len(got), got)
	}
	if got[0].ID != "gpt-6.1-sol" || !got[0].Recommended || got[1].ID != "gpt-5.4-mini" || got[1].Tier != "fast" {
		t.Fatalf("unexpected parsed codex models: %+v", got)
	}
}

func TestLegacyPoolAndEmbeddingSynthesizeTier3AccountsAndManageViaPool(t *testing.T) {
	r := newTestSettingsRegistry(t, &Codex{})
	// Include a static unconfigured openai-api placeholder like production config/models.json.
	r.Config.Providers = []Provider{
		{ID: "chatgpt", Name: "ChatGPT 订阅", Protocol: "codex", Model: "gpt-6.1-sol"},
		{ID: "openai-api", Name: "OpenAI 兼容 API", Protocol: "openai", BaseURL: "https://api.openai.com/v1", Model: "gpt-6.1-sol", KeyEnv: "UNSET_TEST_KEY_FOR_LEGACY"},
	}

	// Simulate pre-3-tier settings: legacy Gemini pool item + legacy OpenAI embedding + OpenRouter + legacy ASR.
	if err := r.writeSettings(connectionFile{
		OpenRouter: &OpenRouterConfig{
			BaseURL: DefaultOpenRouterBaseURL,
			APIKey:  "sk-or-legacy-key",
		},
		Embedding: &Connection{
			BaseURL:    "https://api.openai.com/v1",
			APIKey:     "sk-openai-legacy",
			Model:      "text-embedding-3-small",
			InputPrice: 0.02,
		},
		Transcription: &TranscriptionConfig{
			Provider:       "openrouter",
			Name:           "OpenRouter ASR",
			BaseURL:        DefaultOpenRouterBaseURL,
			Model:          "qwen/qwen-audio-3.1-asr-flash",
			AudioPerMinute: 0.0015,
			Enabled:        true,
		},
		Pool: []PoolProvider{
			{
				ID:          "gemini-4-neon",
				Name:        "Google Gemini",
				Protocol:    "openai",
				BaseURL:     "https://generativelanguage.googleapis.com/v1beta/openai",
				APIKey:      "gem-legacy-key",
				Model:       "gemini-4-neon",
				Tier:        "balanced",
				Vision:      true,
				InputPrice:  0.25,
				OutputPrice: 1.0,
				Enabled:     true,
			},
		},
	}); err != nil {
		t.Fatalf("seed legacy settings: %v", err)
	}

	pool := r.PoolStatus()
	accByID := map[string]AccountView{}
	for _, a := range pool.Accounts {
		accByID[a.ID] = a
	}
	if gem, ok := accByID["gemini"]; !ok || !gem.Available || !gem.Managed || gem.ModelsCount != 1 {
		t.Fatalf("expected synthesized gemini Tier-3 account with 1 model, got %+v (ok=%v)", gem, ok)
	}
	if oai, ok := accByID["openai"]; !ok || !oai.Available || !oai.Managed || oai.ModelsCount != 1 {
		t.Fatalf("expected synthesized openai Tier-3 account with 1 model (ignoring unconfigured static openai-api), got %+v (ok=%v)", oai, ok)
	}

	catByID := map[string]PoolProviderView{}
	for _, m := range pool.Catalog {
		catByID[m.ID] = m
	}
	if catByID["gemini-4-neon"].AccountID != "gemini" || !catByID["gemini-4-neon"].Managed {
		t.Fatalf("gemini-4-neon should link to synthesized gemini account: %+v", catByID["gemini-4-neon"])
	}
	if catByID["openai-embedding"].AccountID != "openai" || !catByID["openai-embedding"].Managed {
		t.Fatalf("openai-embedding should link to synthesized openai account and be managed: %+v", catByID["openai-embedding"])
	}
	if !catByID["transcription-api"].Managed || !catByID["openrouter-decision"].Managed {
		t.Fatalf("legacy ASR & decision should be editable in Tier 2: asr=%+v dec=%+v", catByID["transcription-api"], catByID["openrouter-decision"])
	}

	// Adding a second model under synthesized gemini inherits gem-legacy-key without retyping
	// and promotes gemini into explicit settings.Accounts.
	if _, err := r.SavePoolProvider(PoolProvider{
		ID:         "gemini-embed-2",
		AccountID:  "gemini",
		Modality:   ModalityEmbedding,
		Name:       "Gemini Embedding 2",
		Model:      "gemini-embedding-2-preview",
		InputPrice: 0.15,
		Enabled:    true,
	}); err != nil {
		t.Fatalf("SavePoolProvider under synthesized gemini: %v", err)
	}
	gemEmbed, ok := r.Get("gemini-embed-2")
	if !ok || gemEmbed.apiKey != "gem-legacy-key" || gemEmbed.Protocol != "gemini" || gemEmbed.BaseURL != DefaultGeminiBaseURL {
		t.Fatalf("new model did not inherit synthesized gemini key/url: %+v (ok=%v)", gemEmbed, ok)
	}

	// Rotating the synthesized OpenAI account key updates settings.Embedding too.
	if _, err := r.SaveAccount(ProviderAccount{
		ID:      "openai",
		Name:    "OpenAI 官方",
		Kind:    "openai_compat",
		BaseURL: "https://api.openai.com/v1",
		APIKey:  "sk-openai-v2",
		Enabled: true,
	}); err != nil {
		t.Fatalf("rotate synthesized openai key: %v", err)
	}
	embP, _ := r.Get("openai-embedding")
	if embP.apiKey != "sk-openai-v2" {
		t.Fatalf("expected rotated key on openai-embedding, got %q", embP.apiKey)
	}

	// Edit legacy ASR & Decision entries directly via SavePoolProvider.
	if _, err := r.SavePoolProvider(PoolProvider{
		ID:             managedTranscriptionID,
		AccountID:      AccountOpenRouter,
		Modality:       ModalityTranscription,
		Name:           "Qwen ASR Updated",
		Model:          "qwen/qwen3-asr-1.7b",
		Language:       "zh",
		AudioPerMinute: 0.002,
		Enabled:        true,
	}); err != nil {
		t.Fatalf("SavePoolProvider legacy transcription-api: %v", err)
	}
	if tr := r.TranscriptionStatus(); tr.Model != "qwen/qwen3-asr-1.7b" || tr.Language != "zh" {
		t.Fatalf("unexpected updated transcription status: %+v", tr)
	}
	if _, err := r.SavePoolProvider(PoolProvider{
		ID:         decisionID,
		AccountID:  AccountOpenRouter,
		Modality:   ModalityDecision,
		Name:       "OpenRouter Decisions",
		Model:      "perplexity/pplx-decider-v1.3:free",
		InputPrice: 0,
		CostMode:   "free",
		Enabled:    true,
	}); err != nil {
		t.Fatalf("SavePoolProvider legacy openrouter-decision: %v", err)
	}
	if dec, err := r.DecisionStatus(); err != nil || dec.Model != "perplexity/pplx-decider-v1.3:free" || !dec.Available {
		t.Fatalf("unexpected updated decision status: %+v err=%v", dec, err)
	}

	// Deleting openai without cascade returns ErrConflict listing openai-embedding; cascade clears it.
	if _, deps, err := r.DeleteAccount("openai", false); !errors.Is(err, memory.ErrConflict) || len(deps) != 1 || deps[0] != "openai-embedding" {
		t.Fatalf("expected ErrConflict for openai-embedding, got err=%v deps=%v", err, deps)
	}
	if _, removed, err := r.DeleteAccount("openai", true); err != nil || len(removed) != 1 {
		t.Fatalf("cascade delete openai failed: err=%v removed=%v", err, removed)
	}
	if _, ok := r.Get("openai-embedding"); ok {
		t.Fatalf("openai-embedding should be cleared after cascade delete")
	}

	// Deleting openrouter-decision via DeletePoolProvider disables it cleanly.
	if _, err := r.DeletePoolProvider(decisionID); err != nil {
		t.Fatalf("DeletePoolProvider openrouter-decision: %v", err)
	}
	if _, ok := r.DecisionProvider(); ok {
		t.Fatalf("DecisionProvider should be disabled after deleting openrouter-decision")
	}
}

func TestStandaloneTier2ModelAutoRegistersIntoTier3Accounts(t *testing.T) {
	r := newTestSettingsRegistry(t, nil)

	// User adds a brand-new standalone DeepSeek model in Tier 2 without adding DeepSeek in Tier 3 first.
	status, err := r.SavePoolProvider(PoolProvider{
		ID:          "deepseek-r1",
		Name:        "DeepSeek R1",
		Protocol:    "openai",
		BaseURL:     "https://api.deepseek.com/v1",
		APIKey:      "sk-ds-auto-promoted",
		Model:       "deepseek-reasoner",
		Tier:        "reasoning",
		InputPrice:  0.28,
		OutputPrice: 1.1,
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("SavePoolProvider standalone deepseek: %v", err)
	}
	var dsAcc *AccountView
	for i := range status.Accounts {
		if status.Accounts[i].ID == "deepseek" {
			dsAcc = &status.Accounts[i]
			break
		}
	}
	if dsAcc == nil || !dsAcc.Available || dsAcc.ModelsCount != 1 {
		t.Fatalf("expected auto-registered deepseek Tier-3 account with 1 model, got %+v", dsAcc)
	}
	if len(status.Providers) != 1 || status.Providers[0].AccountID != "deepseek" {
		t.Fatalf("expected model linked to deepseek account, got %+v", status.Providers)
	}

	// User can immediately add a second DeepSeek model referencing account_id="deepseek" without retyping the key.
	if _, err := r.SavePoolProvider(PoolProvider{
		ID:          "deepseek-chat",
		AccountID:   "deepseek",
		Modality:    ModalityChat,
		Name:        "DeepSeek Chat",
		Model:       "deepseek-chat",
		Tier:        "balanced",
		InputPrice:  0.14,
		OutputPrice: 0.28,
		Enabled:     true,
	}); err != nil {
		t.Fatalf("SavePoolProvider second model under auto-promoted deepseek: %v", err)
	}
	p2, ok := r.Get("deepseek-chat")
	if !ok || p2.apiKey != "sk-ds-auto-promoted" {
		t.Fatalf("second model did not inherit auto-promoted key: ok=%v p=%+v", ok, p2)
	}

	// Removing one model keeps the Tier-3 DeepSeek account intact.
	if _, err := r.DeletePoolProvider("deepseek-r1"); err != nil {
		t.Fatalf("DeletePoolProvider deepseek-r1: %v", err)
	}
	accs := r.AccountsStatus()
	found := false
	for _, a := range accs.Accounts {
		if a.ID == "deepseek" && a.ModelsCount == 1 && a.Available {
			found = true
		}
	}
	if !found {
		t.Fatalf("deepseek Tier-3 account should remain with 1 model after deleting deepseek-r1: %+v", accs.Accounts)
	}
}

func TestEditBuiltInChatGPTAndSIWCModelsDirectlyViaPool(t *testing.T) {
	r := newTestSettingsRegistry(t, &Codex{})
	r.Config.Providers = []Provider{
		{ID: "chatgpt", Name: "ChatGPT 订阅", Protocol: "codex", Model: "gpt-6.1-sol", InputPerMillion: 9, OutputPerMillion: 36, Vision: true, Search: true, CostMode: "subscription"},
		{ID: "chatgpt-direct", Name: "ChatGPT · 套餐授权", Protocol: "siwc", Model: "gpt-6.1-sol", Vision: true, CostMode: "subscription"},
	}

	// Edit built-in Codex slot in-place from gpt-6.1-sol to gpt-6.3-astra.
	status, err := r.SavePoolProvider(PoolProvider{
		ID:      "chatgpt",
		Name:    "ChatGPT 订阅",
		Model:   "gpt-6.3-astra",
		Tier:    "reasoning",
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("SavePoolProvider built-in chatgpt: %v", err)
	}
	codexP, ok := r.Get("chatgpt")
	if !ok || codexP.Model != "gpt-6.3-astra" || codexP.Protocol != "codex" || codexP.InputPerMillion != 9 || codexP.OutputPerMillion != 36 {
		t.Fatalf("unexpected edited built-in chatgpt provider: ok=%v p=%+v", ok, codexP)
	}
	foundBuiltIn := false
	for _, m := range status.Catalog {
		if m.ID == "chatgpt" && m.Model == "gpt-6.3-astra" && m.BuiltIn && m.AccountID == AccountCodex {
			foundBuiltIn = true
		}
	}
	if !foundBuiltIn {
		t.Fatalf("expected chatgpt catalog entry with model=gpt-6.3-astra and built_in=true: %+v", status.Catalog)
	}

	// Edit built-in SIWC slot in-place from gpt-6.1-sol to gpt-6.3-astra (even when r.ChatGPT is nil in unit test, check with pool override).
	// When r.ChatGPT is nil, resolveAccount(siwc) returns false so verify behavior with a non-nil siwc check via settings.
	r.Config.Providers[1].Protocol = "siwc"
	if _, err := r.SavePoolProvider(PoolProvider{
		ID:      "chatgpt-direct",
		Name:    "ChatGPT · 套餐授权",
		Model:   "gpt-6.3-astra",
		Enabled: true,
	}); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("expected ErrInvalid when siwc manager is disabled, got %v", err)
	}
}

func TestSetProviderEnabledAndSecretaryIDSkipDisabledBuiltIn(t *testing.T) {
	r := newTestSettingsRegistry(t, &Codex{})
	r.Config.Providers = []Provider{
		{ID: "chatgpt", Name: "ChatGPT 订阅", Protocol: "codex", Model: "gpt-6.1-sol", InputPerMillion: 9, OutputPerMillion: 36, Vision: true, Search: true, CostMode: "subscription"},
	}
	r.Config.Extraction = "chatgpt"
	if _, err := r.SavePoolProvider(PoolProvider{
		ID:          "gemini-4-neon",
		Name:        "Google Gemini",
		Protocol:    "openai",
		BaseURL:     "https://generativelanguage.googleapis.com/v1beta/openai",
		APIKey:      "gem-fake-key",
		Model:       "gemini-4-neon",
		InputPrice:  3,
		OutputPrice: 15,
		Enabled:     true,
	}); err != nil {
		t.Fatalf("SavePoolProvider gemini: %v", err)
	}
	if _, err := r.SaveRoutingPolicy(RoutingPolicy{
		AutoEnabled:           true,
		BudgetDowngradePct:    80,
		PreferLocalBackground: true,
		SecretaryProvider:     "gemini-4-neon",
	}); err != nil {
		t.Fatalf("SaveRoutingPolicy: %v", err)
	}
	if got := r.SecretaryID(); got != "gemini-4-neon" {
		t.Fatalf("SecretaryID = %q, want gemini-4-neon", got)
	}

	// Disabling built-in chatgpt via Tier-2 switch must remove it from routing & ExtractionID.
	if err := r.SetProviderEnabled("chatgpt", false); err != nil {
		t.Fatalf("SetProviderEnabled false: %v", err)
	}
	if r.Available("chatgpt") {
		t.Fatalf("disabled chatgpt should not report Available")
	}
	if got := r.ExtractionID(); got != "gemini-4-neon" {
		t.Fatalf("ExtractionID after disabling chatgpt = %q, want gemini-4-neon", got)
	}
	if got := r.SecretaryID(); got != "gemini-4-neon" {
		t.Fatalf("SecretaryID after disabling chatgpt = %q, want gemini-4-neon", got)
	}
	// Re-enabling built-in chatgpt restores availability.
	if err := r.SetProviderEnabled("chatgpt", true); err != nil {
		t.Fatalf("SetProviderEnabled true: %v", err)
	}
	if !r.Available("chatgpt") {
		t.Fatalf("re-enabled chatgpt should report Available")
	}
}

func TestVisionAlignsWithBackgroundAndAutoSpecialistFallbacks(t *testing.T) {
	r := newTestSettingsRegistry(t, nil)
	if _, err := r.SavePoolProvider(PoolProvider{
		ID:          "front-chat",
		Name:        "Front Chat",
		Protocol:    "openai",
		BaseURL:     "https://api.example.test/v1",
		APIKey:      "key-1",
		Model:       "gpt-6.3-astra",
		Vision:      true,
		InputPrice:  3,
		OutputPrice: 15,
		Enabled:     true,
	}); err != nil {
		t.Fatalf("SavePoolProvider front-chat: %v", err)
	}
	if _, err := r.SavePoolProvider(PoolProvider{
		ID:          "bg-vision",
		Name:        "BG Vision",
		Protocol:    "openai",
		BaseURL:     "https://api.example.test/v1",
		APIKey:      "key-2",
		Model:       "gemini-4-neon",
		Vision:      true,
		InputPrice:  1,
		OutputPrice: 4,
		Enabled:     true,
	}); err != nil {
		t.Fatalf("SavePoolProvider bg-vision: %v", err)
	}
	if _, err := r.SavePoolProvider(PoolProvider{
		ID:             "custom-asr",
		Modality:       ModalityTranscription,
		Name:           "Custom ASR",
		Protocol:       "openai",
		BaseURL:        "https://api.example.test/v1",
		APIKey:         "key-3",
		Model:          "qwen-asr",
		AudioPerMinute: 0.002,
		Enabled:        true,
	}); err != nil {
		t.Fatalf("SavePoolProvider custom-asr: %v", err)
	}
	if _, err := r.SavePoolProvider(PoolProvider{
		ID:         "custom-dec",
		Modality:   ModalityDecision,
		Name:       "Custom Decision",
		Protocol:   DecisionProtocol,
		BaseURL:    "https://api.example.test/v1",
		APIKey:     "key-4",
		Model:      "typesafe/jev-1.16",
		InputPrice: 0.04,
		Enabled:    true,
	}); err != nil {
		t.Fatalf("SavePoolProvider custom-dec: %v", err)
	}
	status, err := r.SaveRoutingPolicy(RoutingPolicy{
		AutoEnabled:        true,
		SecretaryProvider:  "front-chat",
		BackgroundProvider: "bg-vision",
		VisionProvider:     "",
	})
	if err != nil {
		t.Fatalf("SaveRoutingPolicy: %v", err)
	}
	vp, ok := r.VisionProvider()
	if !ok || vp.ID != "bg-vision" {
		t.Fatalf("VisionProvider = (%+v, %v), want bg-vision", vp, ok)
	}
	if status.ActiveSlots.VisionProvider != "bg-vision" {
		t.Fatalf("ActiveSlots.VisionProvider = %q, want bg-vision (must match VisionProvider)", status.ActiveSlots.VisionProvider)
	}
	if got := r.TranscriptionID(); got != "custom-asr" || status.ActiveSlots.TranscriptionProvider != "custom-asr" {
		t.Fatalf("auto transcription fallback mismatch: id=%q slot=%q", got, status.ActiveSlots.TranscriptionProvider)
	}
	if dp, ok := r.DecisionProvider(); !ok || dp.ID != "custom-dec" || status.ActiveSlots.DecisionProvider != "custom-dec" {
		t.Fatalf("auto decision fallback mismatch: dp=(%+v,%v) slot=%q", dp, ok, status.ActiveSlots.DecisionProvider)
	}
}
