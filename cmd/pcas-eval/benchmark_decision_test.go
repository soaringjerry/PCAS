package main

import (
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
)

func TestBenchmarkDecisionReadersUseDedicatedCredentialsAndPricing(t *testing.T) {
	for _, model := range []string{"typesafe/jev-1.14", "typesafe/jev-1.13", "perplexity/pplx-decider-v1.3:free", "perplexity/pplx-decider-v1.2", "google/gemini-decision-1", "openai/gpt-6-luna-decisions", "liquid/d1-ultra", "liquid/d1.3-ultra", "liquid/d1.2", "microsoft/microsoft-decision-1.1"} {
		p, ok := benchmarkDecisionProvider(model, nil)
		if !ok || p.ID == benchmarkAgent || p.KeyEnv != "OPENROUTER_API_KEY" || p.Protocol != ai.DecisionProtocol || p.Model != model || (p.InputPerMillion == 0) != (model == "perplexity/pplx-decider-v1.3:free") {
			t.Fatal(model, p)
		}
	}
	if _, ok := benchmarkDecisionProvider("gpt-4o-mini", nil); ok {
		t.Fatal("chat model routed to decisions")
	}
}
