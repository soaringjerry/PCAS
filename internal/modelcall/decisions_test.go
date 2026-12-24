package modelcall

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
)

func TestDecisionBatchRanksOnlyReviewedLabelsAndAccountsExactUsage(t *testing.T) {
	calls := 0
	r := &ai.Registry{SettingsPath: filepath.Join(t.TempDir(), "model-api.json")}
	_, err := r.SaveOpenRouterConfig(ai.OpenRouterConfig{APIKey: "key", AppName: "PCAS Test"})
	if err != nil {
		t.Fatal(err)
	}
	r.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != "POST" || req.URL.String() != "https://openrouter.ai/api/alpha/decisions" || req.Header.Get("Authorization") != "Bearer key" || req.Header.Get("X-OpenRouter-Title") != "PCAS Test" {
			t.Fatal("unexpected destination or credentials")
		}
		var body struct {
			Model, State string
			Questions    map[string]struct {
				Type, Instructions string
				Criteria           map[string]string
			}
			ResponseFormat any `json:"response_format"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Model != "typesafe/jev-1.14" || !strings.HasPrefix(body.State, "query [M88]\nM1 |") || len(body.Questions) != 8 || body.ResponseFormat != nil {
			t.Fatal(body, err)
		}
		for _, id := range []string{"M1", "S1", "M2", "S2", "M3", "S3", "M4", "M5"} {
			q := body.Questions[id]
			if q.Type != "choice" || len(q.Criteria) != 5 || !strings.Contains(q.Instructions, id) {
				t.Fatal(id, q)
			}
			for _, label := range []string{"keep", "open", "low_rel", "outdated", "dup"} {
				if _, ok := q.Criteria[label]; !ok {
					t.Fatal(id, label)
				}
			}
		}
		return jsonResponse(200, `{"model":"typesafe/jev-1.14-20261014","answers":{
			"M1":{"choice":"open","probabilities":{"drop":0.02,"open":0.65}},
			"S1":{"choice":"open","probabilities":{"drop":0.10,"open":0.88}},
			"M2":{"choice":"drop","probabilities":{"drop":0.50}},
			"S2":{"choice":"open","probabilities":{"drop":0.05,"open":0.93}},
			"M3":{"choice":"drop","probabilities":{"drop":0.6}},
			"S3":{"choice":"keep","probabilities":{"drop":0.10}},
			"M4":{"choice":"keep","probabilities":{"drop":0.8}},
			"M5":{"choice":"keep","probabilities":{"drop":0.7}},
			"M88":{"choice":"open","probabilities":{"drop":0,"open":1}}
		},"usage":{"input_tokens":493,"output_tokens":75,"cost":0.000123456}}`), nil
	})}
	p, _ := r.DecisionProvider()
	result, _, err := probeGateway(r).decide(t.Context(), p, `{"query":"query [M88]","candidates":["M1 | ref [M99]","S1 | a","M2 | b","S2 | c","M3 | d","S3 | e","M4 | f","M5 | g"]}`)
	if err != nil || calls != 1 || result.DurationMS == nil || result.InputTokens != 493 || result.OutputTokens != 75 || result.Cost != 0.000123456 || result.CostEstimated || result.InputEstimated || result.OutputEstimated {
		t.Fatal(calls, result, err)
	}
	var labels struct {
		Keep, Open []string
		Reason     string `json:"_reason"`
	}
	if json.Unmarshal([]byte(result.Text), &labels) != nil || labels.Reason == "" || !slices.Equal(labels.Keep, []string{"M1", "S2", "S1", "S3", "M2", "M5"}) || !slices.Equal(labels.Open, []string{"S2", "S1"}) {
		t.Fatal(result.Text)
	}
}

func TestDecisionProbeAndBatchReuseConnectionAndRespectZeroTokens(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body ai.DecisionRequest
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || req.URL.Path != "/api/alpha/decisions" {
			t.Error(req.URL, err)
		}
		if len(body.Questions) == 1 {
			var probe struct{ Type string }
			if json.Unmarshal(body.Questions["probe"], &probe) != nil || probe.Type != "noul" {
				t.Error(body)
			}
			io.WriteString(w, `{"answers":{"probe":{"type":"noul"}},"usage":{"input_tokens":10,"output_tokens":0}}`)
			return
		}
		if len(body.Questions) != 2 || body.Questions["S2"] == nil || body.Questions["M1"] == nil {
			t.Error(body)
		}
		io.WriteString(w, `{"answers":{"M1":{"choice":"drop","probabilities":{"drop":1}},"S2":{"choice":"drop","probabilities":{"drop":0.99}}},"usage":{"input_tokens":493,"output_tokens":0,"cost":0}}`)
	}))
	defer srv.Close()
	p := ai.Provider{ID: "reader", Protocol: ai.DecisionProtocol, BaseURL: srv.URL + "/api/v1", Model: ai.DefaultDecisionModel, InputPerMillion: 0.042}
	r := &ai.Registry{HTTP: srv.Client(), Config: ai.Configuration{Providers: []ai.Provider{p}}}
	journal := &directFixture{}
	if probe, err := probeGateway(r).WithDirectCalls(r, journal).ProbeProvider(t.Context(), "owner", p.ID); err != nil || !probe.OK {
		t.Fatal(probe, err)
	}
	if journal.begun.Instructions.Name() != "decision-probe" {
		t.Errorf("unexpected probe instructions: %q", journal.begun.Instructions.Name())
	}
	reused := false
	ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused }})
	out, _, err := probeGateway(r).decide(ctx, p, "query\nM1 | a\n[S2 source] [S2 duplicate]\nM3x wrong")
	if err != nil || !reused || out.OutputTokens != 0 || out.OutputEstimated || math.Abs(out.Cost-0.000020706) > 1e-15 || !out.CostEstimated || !strings.Contains(out.Text, `"keep":[],"open":[]`) {
		t.Fatal(out, err, reused)
	}
}

func TestIncompleteDecisionsKeepUsageAndFailReview(t *testing.T) {
	r := &ai.Registry{HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(200, `{"answers":{},"usage":{"input_tokens":15,"output_tokens":2,"cost":0.00001}}`), nil
	})}}
	out, _, err := probeGateway(r).decide(t.Context(), ai.Provider{Protocol: ai.DecisionProtocol, BaseURL: ai.DefaultOpenRouterBaseURL}, "M1 | a")
	if err == nil || out.Text != "" || out.InputTokens != 15 || out.Cost != 0.00001 {
		t.Fatal(out, err)
	}
}
