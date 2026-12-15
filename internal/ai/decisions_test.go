package ai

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

	"github.com/soaringjerry/PCAS/internal/prompts"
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

func TestDecisionBatchRanksOnlyReviewedLabelsAndAccountsExactUsage(t *testing.T) {
	calls := 0
	r := &Registry{SettingsPath: filepath.Join(t.TempDir(), "model-api.json")}
	_, err := r.SaveOpenRouterConfig(OpenRouterConfig{APIKey: "key", AppName: "PCAS Test"})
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
				Type     string
				Criteria map[string]string
			}
			ResponseFormat any `json:"response_format"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Model != "typesafe/jev-1.14" || !strings.HasPrefix(body.State, "query [M88]\nM1 |") || len(body.Questions) != 8 || body.ResponseFormat != nil {
			t.Fatal(body, err)
		}
		for _, id := range []string{"M1", "S1", "M2", "S2", "M3", "S3", "M4", "M5"} {
			q := body.Questions[id]
			if q.Type != "choice" || len(q.Criteria) != 3 {
				t.Fatal(id, q)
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
	result, err := r.GenerateProvider(t.Context(), p, "", `{"query":"query [M88]","candidates":["M1 | ref [M99]","S1 | a","M2 | b","S2 | c","M3 | d","S3 | e","M4 | f","M5 | g"]}`, GenerationMode{Schema: prompts.MustSchema("jev-sieve").Bytes()})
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
		var body decisionRequest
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
	p := Provider{ID: "reader", Protocol: DecisionProtocol, BaseURL: srv.URL + "/api/v1", Model: DefaultDecisionModel, InputPerMillion: 0.042}
	r := &Registry{HTTP: srv.Client(), Config: Configuration{Providers: []Provider{p}}}
	if probe, err := r.TestProvider(t.Context(), p.ID); err != nil || !probe.OK {
		t.Fatal(probe, err)
	}
	reused := false
	ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused }})
	out, err := r.Generate(ctx, p.ID, "", "query\nM1 | a\n[S2 source] [S2 duplicate]\nM3x wrong")
	if err != nil || !reused || out.OutputTokens != 0 || out.OutputEstimated || math.Abs(out.Cost-0.000020706) > 1e-15 || !out.CostEstimated || !strings.Contains(out.Text, `"keep":[],"open":[]`) {
		t.Fatal(out, err, reused)
	}
}

func TestIncompleteDecisionsKeepUsageAndFailReview(t *testing.T) {
	r := &Registry{HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(200, `{"answers":{},"usage":{"input_tokens":15,"output_tokens":2,"cost":0.00001}}`), nil
	})}}
	out, err := r.GenerateProvider(t.Context(), Provider{Protocol: DecisionProtocol, BaseURL: DefaultOpenRouterBaseURL}, "", "M1 | a")
	if err == nil || out.Text != "" || out.InputTokens != 15 || out.Cost != 0.00001 {
		t.Fatal(out, err)
	}
}
