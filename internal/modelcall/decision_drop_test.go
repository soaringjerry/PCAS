package modelcall

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
)

func TestDecisionDropLabelsPreserveSelectionRankingAndCap(t *testing.T) {
	var resp ai.DecisionResponse
	if err := json.Unmarshal([]byte(`{"answers":{
		"M1":{"choice":"outdated","probabilities":{"low_rel":0.1,"dup":0.1,"outdated":0.48}},
		"M2":{"choice":"dup","probabilities":{"low_rel":0.05,"dup":0.7,"outdated":0.05}},
		"M3":{"choice":"low_rel","probabilities":{"low_rel":0.9,"dup":0,"outdated":0}},
		"M4":{"choice":"open","probabilities":{"low_rel":0.02,"dup":0.01,"outdated":0.01,"open":0.96}},
		"M5":{"choice":"keep","probabilities":{"low_rel":0.01,"dup":0.04,"outdated":0.1}},
		"M6":{"choice":"dup","probabilities":{"low_rel":0.1,"dup":0.4,"outdated":0}},
		"M7":{"choice":"keep","probabilities":{"drop":0.3}},
		"M8":{"choice":"keep","probabilities":{"drop":0.4}},
		"M9":{"choice":"keep","probabilities":{"drop":0.45}},
		"S1":{"choice":"keep","probabilities":{"drop":0.9}},
		"S2":{"choice":"drop","probabilities":{"drop":0.9}}
	}}`), &resp); err != nil {
		t.Fatal(err)
	}
	raw, err := rankDecisions(resp, []string{"M1", "M2", "M3", "M4", "M5", "M6", "M7", "M8", "M9", "S1", "S2"})
	if err != nil {
		t.Fatal(err)
	}
	var result struct{ Keep, Open, Drop []string }
	if json.Unmarshal([]byte(raw), &result) != nil ||
		!slices.Equal(result.Keep, []string{"M4", "M5", "M7", "M8", "M9", "M6"}) ||
		!slices.Equal(result.Open, []string{"M4"}) ||
		!slices.Equal(result.Drop, []string{"M1:outdated", "M2:dup", "M3:low_rel"}) {
		t.Fatal(raw)
	}
}

func TestDecisionRejectsIncompleteOrMixedRejectionProbabilities(t *testing.T) {
	for _, a := range []ai.DecisionAnswer{
		{Choice: "outdated", Probabilities: map[string]float64{"low_rel": 0.1, "dup": 0.2}},
		{Choice: "dup", Probabilities: map[string]float64{"drop": 0.5, "dup": 0.5}},
		{Choice: "other", Probabilities: map[string]float64{"low_rel": 0.1, "dup": 0.2, "outdated": 0.1}},
		{Choice: "dup", Probabilities: map[string]float64{"low_rel": 0.7, "dup": 0.7, "outdated": 0.1}},
	} {
		if _, err := rankDecisions(ai.DecisionResponse{Answers: map[string]ai.DecisionAnswer{"M1": a}}, []string{"M1"}); err == nil {
			t.Fatal(a)
		}
	}
}

func TestDecisionProbeAggregatesRejectionReasonsForSettings(t *testing.T) {
	reg := &ai.Registry{SettingsPath: t.TempDir() + "/settings.json", HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(200, `{"answers":{"M1":{"choice":"dup","probabilities":{"low_rel":0.125,"dup":0.5,"outdated":0.125,"keep":0.125,"open":0.125}}},"usage":{"input_tokens":20,"output_tokens":0}}`), nil
	})}}
	if _, err := reg.SaveOpenRouterConfig(ai.OpenRouterConfig{APIKey: "test"}); err != nil {
		t.Fatal(err)
	}
	result := probeGateway(reg).WithDirectCalls(reg, &directFixture{}).ProbeDecision(t.Context(), "owner")
	if !result.OK || result.Choice != "drop" || len(result.Probabilities) != 3 || result.Probabilities["drop"] != 0.75 {
		t.Fatal(result)
	}
}
