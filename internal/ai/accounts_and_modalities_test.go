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
