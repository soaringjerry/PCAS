package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
)

func TestModelSettingsOwnerAndSecretBoundary(t *testing.T) {
	models := &ai.Registry{SettingsPath: filepath.Join(t.TempDir(), "api.json")}
	for _, tc := range []struct {
		method, path, body string
		owner              bool
		want               int
	}{
		{"POST", "/v1/models/openai/text", `{"base_url":"https://example.invalid/v1","model":"gpt-6.1-sol","api_key":"SECRET_VALUE","input_usd_per_million":1,"output_usd_per_million":4}`, false, 403},
		{"GET", "/v1/models/openai", "", false, 403},
		{"POST", "/v1/models/openai/text", `{"base_url":"https://example.invalid/v1","model":"gpt-6.1-sol","api_key":"SECRET_VALUE","input_usd_per_million":1,"output_usd_per_million":4}`, true, 200},
		{"GET", "/v1/models/openai", "", true, 200},
		{"GET", "/v1/models", "", true, 200},
		{"POST", "/v1/models/openai/unknown", `{}`, true, 400},
		{"POST", "/v1/models/openai/text", `{"base_url":"https://user:pass@example.invalid/v1","model":"test","api_key":"SECRET_VALUE","input_usd_per_million":1}`, true, 400},
		{"GET", "/v1/models/openrouter", "", false, 403},
		{"PUT", "/v1/models/openrouter", `{"base_url":"https://openrouter.ai/api/v1","api_key":"SECRET_VALUE","app_name":"PCAS"}`, false, 403},
		{"PUT", "/v1/models/openrouter", `{"base_url":"https://openrouter.ai/api/v1","api_key":"SECRET_VALUE","app_name":"PCAS"}`, true, 200},
		{"GET", "/v1/models/openrouter", "", true, 200},
		{"GET", "/v1/models/openrouter/catalog?kind=transcription", "", false, 403},
		{"GET", "/v1/models/openrouter/catalog?kind=unknown", "", true, 400},
		{"DELETE", "/v1/models/openrouter", "", false, 403},
		{"GET", "/v1/models/decision", "", false, 403},
		{"PUT", "/v1/models/decision", `{"enabled":false}`, false, 403},
		{"POST", "/v1/models/decision/test", `{}`, false, 403},
		{"GET", "/v1/models/decision", "", true, 200},
		{"PUT", "/v1/models/decision", `{"api_key":"SECRET_VALUE_OVERRIDE","enabled":true}`, true, 200},
		{"GET", "/v1/models/decision", "", true, 200},
		{"PUT", "/v1/models/decision", `{"base_url":"https://user:pass@example.invalid/v1"}`, true, 400},
		{"PUT", "/v1/models/decision", `{"base_url":"http://169.254.169.254"}`, true, 400},
		{"PUT", "/v1/models/decision", `{"input_usd_per_million":-1}`, true, 400},
		{"PUT", "/v1/models/decision", `{"enabled":false}`, true, 200},
		{"POST", "/v1/models/decision/test", `{}`, true, 200},
		{"GET", "/v1/models/transcription", "", false, 403},
		{"PUT", "/v1/models/transcription", `{"provider":"openrouter","base_url":"https://openrouter.ai/api/v1","api_key":"SECRET_VALUE","model":"qwen/qwen-audio-3.1-asr-flash","audio_usd_per_minute":0.0015,"enabled":true}`, false, 403},
		{"PUT", "/v1/models/transcription", `{"provider":"openrouter","base_url":"https://openrouter.ai/api/v1","api_key":"SECRET_VALUE","model":"qwen/qwen-audio-3.1-asr-flash","audio_usd_per_minute":0.0015,"enabled":true}`, true, 200},
		{"GET", "/v1/models/transcription", "", true, 200},
		{"POST", "/v1/models/transcription/test", `{}`, false, 403},
		{"DELETE", "/v1/models/transcription", "", false, 403},
		{"DELETE", "/v1/models/transcription", "", true, 200},
		{"DELETE", "/v1/models/openrouter", "", true, 200},
		{"POST", "/v1/models/embeddings/rebuild", `{}`, false, 403},
		{"GET", "/v1/models/search", "", false, 403},
		{"PUT", "/v1/models/search", `{"provider":"tavily","base_url":"https://api.tavily.com/search","api_key":"SECRET_VALUE","enabled":true}`, false, 403},
		{"PUT", "/v1/models/search", `{"provider":"tavily","base_url":"https://api.tavily.com/search","api_key":"SECRET_VALUE","enabled":true}`, true, 200},
		{"GET", "/v1/models/search", "", true, 200},
		{"POST", "/v1/models/search/test", `{"query":"test"}`, false, 403},
		{"POST", "/v1/models/search/providers", `{"provider":"parallel","base_url":"https://api.parallel.ai/v1/search","api_key":"SECRET_VALUE","enabled":true}`, false, 403},
		{"POST", "/v1/models/search/providers", `{"provider":"parallel","base_url":"https://api.parallel.ai/v1/search","api_key":"SECRET_VALUE","enabled":true}`, true, 200},
		{"POST", "/v1/models/search/providers/parallel/test", `{"query":"test"}`, false, 403},
		{"DELETE", "/v1/models/search/providers/parallel", "", false, 403},
		{"DELETE", "/v1/models/search/providers/parallel", "", true, 200},
		{"DELETE", "/v1/models/search/providers/nonexistent", "", true, 404},
		{"POST", "/v1/models/pool/openai-api/test", `{}`, false, 403},
		{"POST", "/v1/models/pool/nonexistent-model/test", `{}`, true, 404},
	} {
		handler := New(&sourceStub{}, nil, scopedAuth{memory.Scope{OwnerID: memory.NewID(), PrincipalID: "test", IsOwner: tc.owner}}, func(context.Context) error { return nil }, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Models: models})
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer test")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "SECRET_VALUE") || strings.Contains(w.Body.String(), "api_key") {
			t.Fatal("credential returned to client")
		}
	}
}

func TestDecisionSettingsProbeShowsVersionAndProbabilitiesWithoutSecrets(t *testing.T) {
	models := &ai.Registry{SettingsPath: filepath.Join(t.TempDir(), "api.json")}
	models.HTTP = &http.Client{Transport: gmailTransport(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer decision-secret" || r.URL.Path != "/api/alpha/decisions" {
			t.Fatal("wrong probe credential or path")
		}
		io.WriteString(w, `{"model":"typesafe/jev-1.14-20261014","answers":{"M1":{"type":"choice","choice":"open","probabilities":{"drop":0,"keep":0.02,"open":0.98,"decision-secret":0}}},"private":"decision-secret"}`)
	})}
	handler := New(&sourceStub{}, nil, scopedAuth{memory.Scope{OwnerID: memory.NewID(), PrincipalID: "owner", IsOwner: true}}, func(context.Context) error { return nil }, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Models: models})
	call := func(method, path, body string, out any) {
		t.Helper()
		req := httptest.NewRequest(method, "/v1/models/"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != 200 || strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "api_key") || json.Unmarshal(w.Body.Bytes(), out) != nil {
			t.Fatalf("%s %s returned an invalid or unsafe response (%d)", method, path, w.Code)
		}
	}
	var hub ai.OpenRouterStatus
	call("PUT", "openrouter", `{"api_key":"shared-secret"}`, &hub)
	if !hub.DecisionUsingOpenRouter || hub.DecisionModel != "typesafe/jev-1.14" {
		t.Fatal(hub)
	}
	var status ai.DecisionStatus
	call("GET", "decision", "", &status)
	if !status.Enabled || !status.Available || !status.UsingSharedKey || status.InputUSDPer1M != 0.042 {
		t.Fatal(status)
	}
	call("PUT", "decision", `{"api_key":"decision-secret","enabled":true}`, &status)
	if status.UsingSharedKey || !status.Available {
		t.Fatal(status)
	}
	call("PUT", "decision", `{"enabled":true,"keep_key":true}`, &status)
	var result ai.DecisionTestResult
	call("POST", "decision/test", "{}", &result)
	if !result.OK || result.LatencyMS < 0 || result.Model != "typesafe/jev-1.14-20261014" || result.Choice != "open" || result.Probabilities["open"] != 0.98 || len(result.Probabilities) != 3 {
		t.Fatal(result)
	}
	call("PUT", "decision", `{"enabled":false,"api_key":""}`, &status)
	if status.Enabled || status.Available || !status.UsingSharedKey {
		t.Fatal(status)
	}
	call("GET", "openrouter", "", &hub)
	if hub.DecisionUsingOpenRouter {
		t.Fatal(hub)
	}
}

type deniedProbeJournal struct {
	standaloneJournal
	requests []modelcall.DirectRequest
}

func (j *deniedProbeJournal) Begin(_ context.Context, r modelcall.DirectRequest) (modelcall.DirectCall, error) {
	j.requests = append(j.requests, r)
	return modelcall.DirectCall{}, memory.ErrUnavailable
}

func TestModelSettingsProbesUseOwnerGatewayBeforeNetwork(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unreserved request to %s", r.URL.Path)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer upstream.Close()
	reg := &ai.Registry{SettingsPath: filepath.Join(t.TempDir(), "settings.json"), HTTP: upstream.Client(), Config: ai.Configuration{Transcription: "audio", Providers: []ai.Provider{
		{ID: "text", Model: "chat", Protocol: "openai", BaseURL: upstream.URL},
		{ID: "audio", Model: "asr", Protocol: "openai", BaseURL: upstream.URL, Transcription: true},
	}}}
	if err := os.WriteFile(reg.SettingsPath, []byte(`{"decision":{"base_url":"`+upstream.URL+`","api_key":"test"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	status, err := reg.UpsertSearchProvider(ai.SearchConfig{Provider: "exa", BaseURL: upstream.URL, Local: true, Enabled: true, APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	journal := &deniedProbeJournal{}
	gateway := modelcall.New(reg, nil, nil, nil).WithDirectCalls(reg, journal)
	scope := memory.Scope{OwnerID: memory.NewID(), PrincipalID: "owner", IsOwner: true}
	handler := New(&sourceStub{}, nil, scopedAuth{scope}, nil, slog.Default(), Options{Models: reg, Gateway: gateway})
	for _, tc := range []struct{ path, operation string }{
		{"pool/text/test", "text_generation"},
		{"decision/test", "decision"},
		{"transcription/test", "transcription"},
		{"search/test", "web_search"},
		{"search/providers/" + status.Providers[0].ID + "/test", "web_search"},
	} {
		journal.requests = nil
		req := httptest.NewRequest(http.MethodPost, "/v1/models/"+tc.path, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer test")
		req.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(httptest.NewRecorder(), req)
		if len(journal.requests) != 1 {
			t.Fatalf("%s attempted %d reservations", tc.path, len(journal.requests))
		}
		got := journal.requests[0]
		if got.Operation != tc.operation || got.OwnerID != scope.OwnerID || got.Function != "probe" {
			t.Fatal(tc.path, got.Operation, got.OwnerID, got.Function)
		}
	}
}
