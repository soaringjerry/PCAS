package ai

import (
	"path/filepath"
	"testing"
)

func TestMultiModelPoolAndAutoRouting(t *testing.T) {
	settingsPath := filepath.Join(t.TempDir(), "model-settings.json")
	reg := &Registry{
		SettingsPath: settingsPath,
		Config:       Configuration{},
	}

	// Add 3 diverse providers: local free Ollama, cloud fast DeepSeek, cloud reasoning model.
	for _, p := range []PoolProvider{
		{
			ID: "ollama-local", Name: "Ollama Qwen", Protocol: "openai", BaseURL: "http://127.0.0.1:11434/v1",
			Model: "qwen2.5:14b", Tier: "local", Local: true, Uncensored: true, CostMode: "free", Enabled: true,
		},
		{
			ID: "deepseek-fast", Name: "DeepSeek Chat", Protocol: "openai", BaseURL: "https://api.deepseek.com/v1",
			APIKey: "sk-test-fast", Model: "deepseek-chat", Tier: "fast", InputPrice: 1, OutputPrice: 2, CostMode: "paid", Enabled: true,
		},
		{
			ID: "cloud-reason", Name: "Reasoning Pro", Protocol: "openai", BaseURL: "https://api.example.com/v1",
			APIKey: "sk-test-pro", Model: "gpt-pro-reason", Tier: "reasoning", InputPrice: 20, OutputPrice: 60, CostMode: "paid", Enabled: true,
		},
	} {
		if _, err := reg.SavePoolProvider(p); err != nil {
			t.Fatalf("SavePoolProvider(%s) failed: %v", p.ID, err)
		}
	}

	status, err := reg.SaveRoutingPolicy(RoutingPolicy{
		AutoEnabled:           true,
		BudgetDowngradePct:    80,
		PreferLocalBackground: true,
	})
	if err != nil {
		t.Fatalf("SaveRoutingPolicy failed: %v", err)
	}
	if len(status.Providers) != 3 || !status.Routing.AutoEnabled {
		t.Fatalf("unexpected pool status: %+v", status)
	}

	// Background extraction prefers local free model -> ollama-local.
	bg := reg.SelectProvider(SelectionRequest{Role: "background"})
	if bg.ProviderID != "ollama-local" {
		t.Fatalf("expected background -> ollama-local, got %+v", bg)
	}
	if reg.ExtractionID() != "ollama-local" {
		t.Fatalf("expected ExtractionID to route to ollama-local when AutoEnabled, got %s", reg.ExtractionID())
	}

	// Deputy work prefers reasoning tier -> cloud-reason.
	dep := reg.SelectProvider(SelectionRequest{Role: "deputy"})
	if dep.ProviderID != "cloud-reason" {
		t.Fatalf("expected deputy -> cloud-reason, got %+v", dep)
	}

	// When daily budget hits 85% (>= 80%), even deputy automatically downgrades to free local model!
	depLowBudget := reg.SelectProvider(SelectionRequest{Role: "deputy", BudgetUtilization: 0.85})
	if depLowBudget.ProviderID != "ollama-local" {
		t.Fatalf("expected budget-downgraded deputy -> ollama-local, got %+v", depLowBudget)
	}

	// Private / uncensored routes to ollama-local.
	priv := reg.SelectProvider(SelectionRequest{Role: "private", RequireUncensored: true})
	if priv.ProviderID != "ollama-local" {
		t.Fatalf("expected private uncensored -> ollama-local, got %+v", priv)
	}

	// Delete custom provider cleanly.
	afterDel, err := reg.DeletePoolProvider("deepseek-fast")
	if err != nil || len(afterDel.Providers) != 2 {
		t.Fatalf("DeletePoolProvider failed: err=%v len=%d", err, len(afterDel.Providers))
	}
}

func TestRouterNormalizesRolesValidatesPinsAndBlocksCloudSSRF(t *testing.T) {
	reg := &Registry{
		SettingsPath: filepath.Join(t.TempDir(), "model-settings.json"),
		Config:       Configuration{},
	}

	// Non-local provider pointing to cloud metadata or loopback must be rejected.
	if _, err := reg.SavePoolProvider(PoolProvider{
		ID: "ssrf-meta", Name: "Evil Meta", Protocol: "openai",
		BaseURL: "http://169.254.169.254/latest/meta-data",
		APIKey:  "sk-x", Model: "gpt-fake", Tier: "fast", Local: false, Enabled: true,
	}); err == nil {
		t.Fatalf("expected non-local cloud metadata BaseURL to be rejected")
	}

	// Local provider on loopback is explicitly allowed.
	if _, err := reg.SavePoolProvider(PoolProvider{
		ID: "local-ollama", Name: "Local Ollama", Protocol: "openai",
		BaseURL: "http://127.0.0.1:11434/v1",
		Model:   "qwen2.5:7b", Tier: "local", Local: true, Enabled: true,
	}); err != nil {
		t.Fatalf("expected local loopback provider to succeed, got %v", err)
	}

	// Pinning a nonexistent provider ID must fail validation.
	if _, err := reg.SaveRoutingPolicy(RoutingPolicy{
		AutoEnabled:       true,
		SecretaryProvider: "does-not-exist",
	}); err == nil {
		t.Fatalf("expected nonexistent pinned provider to be rejected")
	}

	// Background stage names ("organize", "ontology", "extraction") normalize to background role.
	for _, stage := range []string{"organize", "ontology", "extraction"} {
		dec := reg.SelectProvider(SelectionRequest{Role: stage})
		if dec.ProviderID != "local-ollama" {
			t.Fatalf("expected stage %q to normalize to background -> local-ollama, got %+v", stage, dec)
		}
	}
}
