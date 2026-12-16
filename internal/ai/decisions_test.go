package ai

import (
	"path/filepath"
	"testing"
)

func TestDecisionEndpointResolvesOnConfiguredOrigin(t *testing.T) {
	for base, want := range map[string]string{
		DefaultOpenRouterBaseURL:                 "https://openrouter.ai/api/alpha/decisions",
		"https://edge.example:8888":              "https://edge.example:8888/api/alpha/decisions",
		"https://edge.example/proxy/api/v1/":     "https://edge.example/api/alpha/decisions",
		"https://edge.example/custom/decisions/": "https://edge.example/custom/decisions",
	} {
		got, err := decisionEndpoint(base)
		if err != nil || got != want {
			t.Errorf("%s: %s %v", base, got, err)
		}
	}
}

func TestDecisionDefaultsFollowSharedKeyAndRespectOptOut(t *testing.T) {
	r := &Registry{SettingsPath: filepath.Join(t.TempDir(), "model-api.json")}
	if _, ok := r.DecisionProvider(); ok {
		t.Fatal("enabled without a key")
	}
	save := func(key string) OpenRouterStatus {
		t.Helper()
		s, err := r.SaveOpenRouterConfig(OpenRouterConfig{APIKey: key})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	status := save("first")
	p, ok := r.Get("openrouter-decision")
	if !ok || !status.DecisionUsingOpenRouter || status.DecisionModel != "typesafe/jev-1.14" || p.Model != status.DecisionModel || p.Protocol != "openrouter_decisions" || p.InputPerMillion != 0.042 || p.apiKey != "first" || !r.Available(p.ID) || p.Reserve("candidate") <= 0 {
		t.Fatal("missing automatic reader", status)
	}
	if len(r.PoolStatus().Providers) != 0 {
		t.Fatal("decision model leaked into text routing")
	}
	save("second")
	next, _ := r.DecisionProvider()
	if p.apiKey != "first" || next.apiKey != "second" {
		t.Fatal("rotation changed the selected snapshot or failed to update the key")
	}
	off := false
	if _, err := r.SaveDecisionSettings(DecisionSettings{Enabled: &off}, false); err != nil {
		t.Fatal(err)
	}
	if s := save("third"); s.DecisionUsingOpenRouter || r.Available("openrouter-decision") {
		t.Fatal("rotation reactivated an opted-out reader")
	}
	s, err := r.SaveDecisionSettings(DecisionSettings{APIKey: "override", Model: "perplexity/pplx-decider-v1.3:free", InputUSDPer1M: 3}, false)
	if err != nil || !s.Available || s.UsingSharedKey || s.InputUSDPer1M != 0 {
		t.Fatal(s, err)
	}
	if _, err = r.DeleteOpenRouterConfig(); err != nil {
		t.Fatal(err)
	}
	free, ok := r.DecisionProvider()
	if !ok || free.apiKey != "override" || free.Reserve("candidate") != 0 {
		t.Fatal("override or free pricing lost")
	}
}
