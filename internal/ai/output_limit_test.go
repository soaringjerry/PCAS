package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestManagedOutputLimitsLeaveReservationUnchanged(t *testing.T) {
	var settings connectionFile
	if err := json.Unmarshal([]byte(`{"text":{"model":"text"},"embedding":{"model":"vector"},"pool":[{"id":"custom","max_output_tokens":777},{"id":"big","max_output_tokens":70000},{"id":"default"}]}`), &settings); err != nil {
		t.Fatal(err)
	}
	for _, p := range (&Registry{}).providersFromSettings(settings) {
		want := map[string]int{"openai-api": 16384, "openai-embedding": 4096, "custom": 777, "big": 65536, "default": 16384}
		if p.MaxOutput != want[p.ID] {
			t.Fatal(p.ID, p.MaxOutput)
		}
		if p.MaxOutput >= 4096 {
			p.OutputPerMillion = 1
			if p.Reserve("sample") != 0.001024 {
				t.Fatal("changed reservation", p.MaxOutput)
			}
		}
	}
}

func TestEmptyTruncationRetriesOnceWithoutToolsAndAccountsBothAttempts(t *testing.T) {
	for _, tc := range []struct{ protocol, key, empty, success string }{
		{"openai", "max_completion_tokens", `"choices":[{"finish_reason":"length","message":{"content":" "}}]`, `"choices":[{"message":{"content":"done"}}]`},
		{"responses", "max_output_tokens", `"incomplete_details":{"reason":"max_output_tokens"}`, `"output":[{"content":[{"type":"output_text","text":"done"}]}]`},
		{"anthropic", "max_tokens", `"stop_reason":"max_tokens"`, `"content":[{"type":"text","text":"done"}]`},
	} {
		for _, tools := range []bool{true, false} {
			for _, success := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/tools=%t/success=%t", tc.protocol, tools, success), func(t *testing.T) {
					var count atomic.Int32
					limit := 4096
					if tools {
						limit = 16384
					}
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						var body map[string]any
						if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
							t.Error(err)
						}
						n := count.Add(1)
						want := limit
						if n > 1 {
							want = limit * 2
							if !tools {
								want = 16384
							}
						}
						hasTools := body["tools"] != nil
						disabled := toolChoiceDisabled(body["tool_choice"])
						wantHasTools := tools
						wantDisabled := tools && n == 2
						if n > 2 || body[tc.key] != float64(want) || hasTools != wantHasTools || disabled != wantDisabled {
							t.Errorf("attempt %d invalid budget or tools: key=%v hasTools=%t disabled=%t", n, body[tc.key], hasTools, disabled)
						}
						reply := tc.empty
						if n == 2 && success {
							reply = tc.success
						}
						fmt.Fprintf(w, `{%s,"usage":{"input_tokens":7,"output_tokens":11}}`, reply)
					}))
					defer server.Close()
					p := Provider{ID: "fixture", Protocol: tc.protocol, Model: "fixture", BaseURL: server.URL, MaxOutput: limit, InputPerMillion: 1, OutputPerMillion: 2}
					reg := &Registry{HTTP: server.Client()}
					mode := GenerationMode{}
					if tools {
						mode.Tools = []ToolDef{{Name: "lookup"}}
						mode.Execute = func(context.Context, ToolCall) (string, ToolTrace) {
							t.Error("unexpected tool execution")
							return "", ToolTrace{}
						}
					}
					got, err := reg.GenerateProvider(t.Context(), p, "system", "input", mode)
					if count.Load() != 2 || got.InputTokens != 14 || got.OutputTokens != 22 || math.Abs(got.Cost-0.000058) > 1e-10 {
						t.Fatal(count.Load(), got, err)
					}
					if success && (err != nil || got.Text != "done") || !success && (err == nil || !strings.Contains(err.Error(), "output token limit exhausted before visible text")) {
						t.Fatal(got.Text, err)
					}
				})
			}
		}
	}
}

func TestProviderHTTPErrorExposesOnlyBoundedScrubbedMetadata(t *testing.T) {
	secret := "sk-proj-" + strings.Repeat("x", 28)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		fmt.Fprintf(w, `{"error":{"code":"invalid_argument","message":"bad key %s user@example.org %s","private":"ignored"}}`, secret, strings.Repeat("界", 220))
	}))
	defer server.Close()
	reg := &Registry{HTTP: server.Client()}
	_, err := reg.GenerateProvider(t.Context(), Provider{ID: "fixture", Protocol: "openai", BaseURL: server.URL}, "system", "input")
	var upstream *ProviderError
	if !errors.As(err, &upstream) || upstream.HTTPStatus != 400 || upstream.Code != "invalid_argument" || len([]rune(upstream.Message)) != 160 || !strings.Contains(err.Error(), "[REDACTED] [EMAIL]") || strings.Contains(err.Error(), "ignored") {
		t.Fatal("unsafe or missing upstream detail")
	}
}

func TestProviderCancellationHidesTransportDetailsButKeepsReason(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		err := &ProviderError{OutcomeUnknown: true, Cause: fmt.Errorf("private transport data: %w", cause)}
		if !strings.Contains(err.Error(), cause.Error()) || strings.Contains(err.Error(), "private") {
			t.Fatal("transport diagnosis should expose only the cancellation")
		}
	}
}
