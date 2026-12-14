package ai

import "testing"

func TestRoutineRoutingRespectsPinsAndFallsBackByPrice(t *testing.T) {
	main := Provider{ID: "chatgpt", Protocol: "codex", CostMode: "free", Model: "gpt-6.1-sol"}
	cheap := Provider{ID: "api", Protocol: "openai", Tier: "balanced", InputPerMillion: 1, OutputPerMillion: 2}
	flash := Provider{ID: "flash", Protocol: "openai", Model: "gemini-flash", InputPerMillion: 0.1, OutputPerMillion: 0.3}
	r := &Registry{Codex: &Codex{}, Config: Configuration{Providers: []Provider{main, cheap, flash}}}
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
	r.Config.Providers[2].Disabled = true
	if got := r.SelectProvider(req); got.ProviderID != cheap.ID || !got.FallbackUsed {
		t.Fatal(got)
	}
	r.Config.Providers = []Provider{main}
	if got := r.SelectProvider(req); got.ProviderID != main.ID || !got.FallbackUsed {
		t.Fatal(got)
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
