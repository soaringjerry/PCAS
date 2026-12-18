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
	for _, stage := range []string{"organize", "ontology", "extraction", "archivist", "scout", "butler", "auditor"} {
		dec := reg.SelectProvider(SelectionRequest{Role: stage})
		if dec.ProviderID != "local-ollama" {
			t.Fatalf("expected stage %q to normalize to background -> local-ollama, got %+v", stage, dec)
		}
	}
}

func TestRouterPreferredTierAndPromptCacheStickiness(t *testing.T) {
	reg := &Registry{
		SettingsPath: filepath.Join(t.TempDir(), "model-settings.json"),
		Config:       Configuration{},
	}

	for _, p := range []PoolProvider{
		{
			ID: "local-free", Name: "Local Qwen", Protocol: "openai", BaseURL: "http://127.0.0.1:11434/v1",
			Model: "qwen2.5:14b", Tier: "local", Local: true, CostMode: "free", Enabled: true,
		},
		{
			ID: "fast-a", Name: "Fast Cheap", Protocol: "openai", BaseURL: "https://api.fast-a.example/v1",
			APIKey: "sk-fa", Model: "gpt-4o-mini", Tier: "fast", InputPrice: 1, OutputPrice: 2, CostMode: "paid", Enabled: true,
		},
		{
			ID: "balanced-a", Name: "Balanced A", Protocol: "openai", BaseURL: "https://api.bal-a.example/v1",
			APIKey: "sk-ba", Model: "claude-sonnet-4", Tier: "balanced", InputPrice: 10, OutputPrice: 30, CostMode: "paid", Enabled: true,
		},
		{
			ID: "balanced-b", Name: "Balanced B", Protocol: "openai", BaseURL: "https://api.bal-b.example/v1",
			APIKey: "sk-bb", Model: "gpt-4.1", Tier: "balanced", InputPrice: 12, OutputPrice: 36, CostMode: "paid", Enabled: true,
		},
		{
			ID: "reason-pro", Name: "Reason Pro", Protocol: "openai", BaseURL: "https://api.reason.example/v1",
			APIKey: "sk-rp", Model: "o3-pro", Tier: "reasoning", InputPrice: 40, OutputPrice: 120, CostMode: "paid", Enabled: true,
		},
	} {
		if _, err := reg.SavePoolProvider(p); err != nil {
			t.Fatalf("SavePoolProvider(%s) failed: %v", p.ID, err)
		}
	}

	if _, err := reg.SaveRoutingPolicy(RoutingPolicy{
		AutoEnabled:           true,
		BudgetDowngradePct:    80,
		PreferLocalBackground: true,
	}); err != nil {
		t.Fatalf("SaveRoutingPolicy failed: %v", err)
	}

	// 1. Explicit PreferredTier picks exact tier even for a background role.
	dec := reg.SelectProvider(SelectionRequest{Role: "archivist", RoleKey: "archivist", PreferredTier: "reasoning"})
	if dec.ProviderID != "reason-pro" || dec.Tier != "reasoning" || dec.StickyUsed {
		t.Fatalf("expected reasoning tier -> reason-pro, got %+v", dec)
	}

	// 2. Cache stickiness: balanced-b is slightly pricier than balanced-a,
	//    but because this role already has a hot prompt cache on balanced-b,
	//    stickiness keeps it on balanced-b so prefix caching stays warm.
	sticky := reg.SelectProvider(SelectionRequest{
		Role:             "secretary",
		RoleKey:          "secretary",
		PreferredTier:    "balanced",
		StickyProviderID: "balanced-b",
	})
	if sticky.ProviderID != "balanced-b" || !sticky.StickyUsed {
		t.Fatalf("expected cache stickiness to keep balanced-b, got %+v", sticky)
	}

	// 3. Changing PreferredTier cleanly breaks stickiness and switches to the new tier.
	upgraded := reg.SelectProvider(SelectionRequest{
		Role:             "shop:11111111-1111-1111-1111-111111111111",
		RoleKey:          "shop:11111111-1111-1111-1111-111111111111",
		PreferredTier:    "reasoning",
		StickyProviderID: "balanced-b",
	})
	if upgraded.ProviderID != "reason-pro" || upgraded.StickyUsed {
		t.Fatalf("expected tier upgrade to break stickiness -> reason-pro, got %+v", upgraded)
	}

	// 4. Budget redline ALWAYS overrides both PreferredTier and StickyProviderID.
	downgraded := reg.SelectProvider(SelectionRequest{
		Role:              "deputy",
		RoleKey:           "deputy",
		PreferredTier:     "reasoning",
		StickyProviderID:  "reason-pro",
		BudgetUtilization: 0.90,
	})
	if downgraded.ProviderID != "local-free" || downgraded.StickyUsed {
		t.Fatalf("expected budget redline downgrade to local-free, got %+v", downgraded)
	}

	// 5. Manual role provider pin wins over tier & stickiness.
	pinned := reg.SelectProvider(SelectionRequest{
		Role:             "secretary",
		RoleKey:          "secretary",
		ManualProviderID: "fast-a",
		PreferredTier:    "reasoning",
		StickyProviderID: "balanced-b",
	})
	if pinned.ProviderID != "fast-a" || pinned.StickyUsed {
		t.Fatalf("expected manual role pin fast-a, got %+v", pinned)
	}
}

func TestVendorFamilyUsesModelBeforeCompatibleTransport(t *testing.T) {
	for _, tc := range []struct {
		p    Provider
		want string
	}{
		{Provider{Local: true, Model: "claude"}, "local"},
		{Provider{Protocol: "anthropic"}, "anthropic"},
		{Provider{Protocol: "openai", Model: "Anthropic/Claude-3-haiku"}, "anthropic"},
		{Provider{Protocol: "responses"}, "openai"},
		{Provider{Protocol: "codex"}, "openai"},
		{Provider{Model: "o1"}, "openai"},
		{Provider{Model: "o3-pro"}, "openai"},
		{Provider{Model: "o4-mini"}, "openai"},
		{Provider{Model: "GPT-5"}, "openai"},
		{Provider{Protocol: "openai", Model: "google/gemini-flash"}, "google"},
		{Provider{Protocol: "openai", BaseURL: "https://api.deepseek.com/v1"}, "deepseek"},
		{Provider{Protocol: "openai", Model: "qwen3"}, "qwen"},
		{Provider{Model: "x-ai/grok-4"}, "xai"},
		{Provider{BaseURL: "https://Models.Example.:8443/api"}, "models.example"},
		{Provider{Protocol: " Custom "}, "custom"},
	} {
		if got := VendorFamily(tc.p); got != tc.want {
			t.Errorf("%+v: got %q, want %q", tc.p, got, tc.want)
		}
	}
}

func TestAuditorPrefersHealthyFastDifferentVendorAfterLocalAndManualConstraints(t *testing.T) {
	r := &Registry{SettingsPath: filepath.Join(t.TempDir(), "settings.json")}
	pool := []Provider{
		{ID: "draft", Protocol: "openai", Model: "gpt-5"},
		{ID: "same", Protocol: "responses", Model: "gpt-mini"},
		{ID: "slow", Protocol: "anthropic", Model: "claude-opus"},
		{ID: "cheap", Protocol: "openai", Model: "gemini-flash", InputPerMillion: 1},
		{ID: "pricey", Protocol: "anthropic", Model: "claude-haiku", InputPerMillion: 10},
	}
	req := SelectionRequest{Role: "auditor", RoleKey: "auditor", ExcludeVendor: "openai", ExcludeProviderID: "draft", StickyProviderID: "pricey"}
	check := func(pool []Provider, want string) {
		t.Helper()
		if got := r.selectFromSnapshot(RoutingPolicy{}, pool, req); got.ProviderID != want {
			t.Fatalf("got %+v, want %q", got, want)
		}
	}
	check(pool, "cheap")
	check(pool[:2], "same")
	check(pool[:1], "draft")
	req.PreferredTier = "reasoning"
	check(pool, "slow")
	req.ManualProviderID = "draft"
	check(pool, "draft")
	req.RequireLocal = true
	check(pool, "")
	check(append(pool, Provider{ID: "lan", Protocol: "openai", BaseURL: "http://127.0.0.1:11434/v1"}), "lan")
}
