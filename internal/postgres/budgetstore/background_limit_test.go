package budgetstore

import (
	"math"
	"testing"
)

func TestBackgroundLimitProtectsInteractiveAllowance(t *testing.T) {
	const key = "PCAS_DAILY_BACKGROUND_BUDGET_USD"
	for _, raw := range []string{"", "0", "-3", "bad", "NaN", "+Inf", "1e999"} {
		t.Setenv(key, raw)
		if !math.IsInf(backgroundLimit("source.extract", 10), 1) {
			t.Fatal(raw)
		}
		for _, stage := range []string{"memory.organize", "memory.compare", "memory.entity_candidates", "memory.project_handover", "memory.graph_weave", "memory.graph_detective"} {
			if got := backgroundLimit(stage, 10); got != 8 {
				t.Errorf("%s: %v", stage, got)
			}
		}
	}
	t.Setenv(key, " 2.50 ")
	if backgroundLimit("source.extract", 10) != 2.5 || backgroundLimit("memory.compare", 10) != 2.5 || backgroundLimit("memory.compare", 1) != 0.8 {
		t.Fatal("tighter limit must win")
	}
}
