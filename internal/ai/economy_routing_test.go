package ai

import "testing"

func TestRoutineRoutingRespectsPinsAndFallsBackByPrice(t *testing.T) {
	main := Provider{ID: "chatgpt", Protocol: "codex", CostMode: "subscription", Model: "gpt-6.1-sol", InputPerMillion: 9, OutputPerMillion: 36}
	cheap := Provider{ID: "api", Protocol: "openai", Tier: "balanced", Model: "gpt-6.1-sol", InputPerMillion: 1, OutputPerMillion: 2}
	expensive := Provider{ID: "pro", Protocol: "openai", Tier: "balanced", Model: "gemini-4-neon", InputPerMillion: 3, OutputPerMillion: 15}
	flash := Provider{ID: "flash", Protocol: "openai", Model: "gemini-flash", InputPerMillion: 0.1, OutputPerMillion: 0.3}
	r := &Registry{Codex: &Codex{}, Config: Configuration{Providers: []Provider{main, cheap, expensive, flash}}}
	for _, role := range []string{"organize", "alias_scan", "alias_confirm", "extraction", "date_tidy", "topic_project", "compare"} {
		req := SelectionRequest{Role: role, StickyProviderID: main.ID}
		if got := r.SelectProvider(req); got.ProviderID != flash.ID || got.StickyUsed || got.Role != "background" {
			t.Errorf("%s: %+v", role, got)
		}
		req.ManualProviderID = main.ID
		if got := r.SelectProvider(req); got.ProviderID != main.ID {
			t.Errorf("manual: %+v", got)
		}
	}
	req := SelectionRequest{Role: "archivist", PreferredTier: "fast", StickyProviderID: main.ID}
	r.Config.Providers[3].Disabled = true
	// With no fast model available, zero-marginal-cost subscription beats paid balanced APIs.
	if got := r.SelectProvider(req); got.ProviderID != main.ID || !got.FallbackUsed {
		t.Fatal(got)
	}
	// Among paid balanced APIs alone, the cheaper API wins.
	r.Config.Providers = []Provider{expensive, cheap}
	if got := r.SelectProvider(req); got.ProviderID != cheap.ID || !got.FallbackUsed {
		t.Fatal(got)
	}
	r.Config.Providers = []Provider{main}
	if got := r.SelectProvider(req); got.ProviderID != main.ID || !got.FallbackUsed {
		t.Fatal(got)
	}
}

func TestSubscriptionBackgroundPinCooldownAndEmptyModelSIWC(t *testing.T) {
	sub := Provider{ID: "chatgpt", Protocol: "codex", Model: "gpt-6.1-sol", InputPerMillion: 9, OutputPerMillion: 36}
	siwcEmpty := Provider{ID: "chatgpt-direct", Protocol: "siwc", Model: ""}
	paidOAI := Provider{ID: "openai-api", Protocol: "openai", Tier: "balanced", Model: "gpt-6.1-sol", InputPerMillion: 1, OutputPerMillion: 4}
	paidGemini := Provider{ID: "gemini-4-neon", Protocol: "openai", Tier: "balanced", Model: "gemini-4-neon", InputPerMillion: 3, OutputPerMillion: 15}
	local := Provider{ID: "local-qwen", Protocol: "openai", Local: true, Tier: "local", Model: "qwen", CostMode: "free"}

	reg := &Registry{Codex: &Codex{}, Config: Configuration{Providers: []Provider{sub, siwcEmpty, paidOAI, paidGemini}}}
	policyAuto := RoutingPolicy{AutoEnabled: true, BackgroundProvider: "chatgpt", PreferLocalBackground: true}

	// 1. Pinned subscription wins over paid APIs even when auto_enabled=true.
	for _, role := range []string{"extraction", "compare", "alias_scan", "organize", "dream_review"} {
		got := reg.selectFromSnapshot(policyAuto, reg.Config.Providers, SelectionRequest{Role: role})
		if got.ProviderID != "chatgpt" || got.Role != "background" {
			t.Fatalf("%s: expected chatgpt background, got %+v", role, got)
		}
	}

	// 2. When pinned subscription cools down and only paid cloud APIs remain,
	// keep chatgpt so the gateway defers instead of spilling onto paid APIs or broken empty-model siwc.
	reg.RecordRateLimit(t.Context(), sub, &ProviderError{HTTPStatus: 429})
	for _, auto := range []bool{false, true} {
		pol := RoutingPolicy{AutoEnabled: auto, BackgroundProvider: "chatgpt", PreferLocalBackground: true}
		got := reg.selectFromSnapshot(pol, reg.Config.Providers, SelectionRequest{Role: "extraction"})
		if got.ProviderID != "chatgpt" {
			t.Fatalf("auto=%v during cooldown: expected chatgpt deferral, got %+v", auto, got)
		}
	}

	// 3. When a local model is healthy and auto_enabled=true, routine background prefers local.
	withLocal := append(append([]Provider(nil), reg.Config.Providers...), local)
	if got := reg.selectFromSnapshot(policyAuto, withLocal, SelectionRequest{Role: "extraction"}); got.ProviderID != "local-qwen" {
		t.Fatalf("expected local fallback during subscription cooldown, got %+v", got)
	}
}

func TestRoutineEconomyYieldsToExplicitRoutingAndLocalPreference(t *testing.T) {
	pool := []Provider{{ID: "paid", Protocol: "openai", Tier: "balanced"}, {ID: "local", Protocol: "openai", Local: true, Tier: "local", CostMode: "free"}, {ID: "cheap", Protocol: "openai", Tier: "fast"}}
	r := &Registry{}
	for _, tc := range []struct {
		provider, tier, pin string
		local               bool
		want                string
	}{
		{"paid", "fast", "cheap", true, "paid"},
		{"", "balanced", "cheap", true, "paid"},
		{"", "", "paid", true, "paid"},
		{"", "", "", true, "local"},
		{"", "", "", false, "cheap"},
	} {
		result := r.selectFromSnapshot(RoutingPolicy{BackgroundProvider: tc.pin, PreferLocalBackground: tc.local}, pool, SelectionRequest{Role: "compare", ManualProviderID: tc.provider, PreferredTier: tc.tier, StickyProviderID: "cheap"})
		if result.ProviderID != tc.want {
			t.Errorf("%+v: %+v", tc, result)
		}
	}
}

func TestAutomaticRoutineWorkBypassesGeneralBackgroundPin(t *testing.T) {
	reg := &Registry{}
	pool := []Provider{
		{ID: "specialist", Protocol: "openai", Model: "pro", InputPerMillion: 15},
		{ID: "fast", Protocol: "openai", Model: "gemini-4-neon", InputPerMillion: 1},
		{ID: "local", Protocol: "openai", Local: true},
	}
	policy := RoutingPolicy{AutoEnabled: true, BackgroundProvider: "specialist"}
	for _, role := range []string{"organize", "compare", "alias_scan", "alias_confirm", "extraction", "date_tidy", "topic_project"} {
		for _, local := range []bool{false, true} {
			policy.PreferLocalBackground = local
			want := "fast"
			if local {
				want = "local"
			}
			if got := reg.selectFromSnapshot(policy, pool, SelectionRequest{Role: role, StickyProviderID: "specialist"}); got.ProviderID != want {
				t.Errorf("%s local=%v: %+v", role, local, got)
			}
		}
	}
	for _, req := range []SelectionRequest{{Role: "auditor"}, {Role: "extraction", ManualProviderID: "specialist"}, {Role: "compare", PreferredTier: "reasoning"}} {
		if got := reg.selectFromSnapshot(policy, pool, req); got.ProviderID != "specialist" {
			t.Error(req, got)
		}
	}
}
