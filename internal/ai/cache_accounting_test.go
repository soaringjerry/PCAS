package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func almostEqual(a, b, eps float64) bool {
	return math.Abs(a-b) <= eps
}

func TestProviderParsesCachedTokensAndComputesSavings(t *testing.T) {
	t.Setenv("PCAS_TEST_CACHE_KEY", "test-cache-key")

	tests := []struct {
		name               string
		protocol           string
		system             string
		responseBody       string
		wantInput          int
		wantCached         int
		wantCacheWrite     int
		wantCost           float64
		wantSavings        float64
		wantAnthropicCache bool
	}{
		{
			name:         "openai chat completions prompt_tokens_details",
			protocol:     "openai",
			system:       "short system",
			responseBody: `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":10000,"completion_tokens":1000,"prompt_tokens_details":{"cached_tokens":8000}}}`,
			wantInput:    10000,
			wantCached:   8000,
			// uncached 2000 * 10/1e6 = 0.02; cached 8000 * 10*0.25/1e6 = 0.02; output 1000 * 20/1e6 = 0.02 => 0.06
			// gross input 0.10 - net input 0.04 = 0.06 savings
			wantCost:    0.06,
			wantSavings: 0.06,
		},
		{
			name:         "openai responses input_tokens_details",
			protocol:     "responses",
			system:       "short system",
			responseBody: `{"output":[{"content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":10000,"output_tokens":1000,"input_tokens_details":{"cached_tokens":6000}}}`,
			wantInput:    10000,
			wantCached:   6000,
			// uncached 4000 * 10/1e6 = 0.04; cached 6000 * 10*0.25/1e6 = 0.015; output 0.02 => 0.075
			// gross input 0.10 - net input 0.055 = 0.045 savings
			wantCost:    0.075,
			wantSavings: 0.045,
		},
		{
			name:               "anthropic separate cache read and write tokens with ephemeral header",
			protocol:           "anthropic",
			system:             strings.Repeat("A", 2400),
			responseBody:       `{"content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":1000,"cache_read_input_tokens":8000,"cache_creation_input_tokens":1000,"output_tokens":500}}`,
			wantInput:          10000,
			wantCached:         8000,
			wantCacheWrite:     1000,
			wantAnthropicCache: true,
			// uncached 1000*10/1e6=0.01; cached 8000*10*0.1/1e6=0.008; write 1000*10*1.25/1e6=0.0125 => inputCost=0.0305
			// grossInput = 10000*10/1e6=0.10 => savings = 0.0695
			// output 500*20/1e6=0.01 => total cost = 0.0405
			wantCost:    0.0405,
			wantSavings: 0.0695,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var sawCacheControl bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
				}
				if tc.protocol == "anthropic" {
					if arr, ok := body["system"].([]any); ok && len(arr) > 0 {
						if blk, ok := arr[0].(map[string]any); ok {
							if _, has := blk["cache_control"]; has {
								sawCacheControl = true
							}
						}
					}
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, tc.responseBody)
			}))
			defer srv.Close()

			reg := &Registry{
				HTTP: srv.Client(),
				Config: Configuration{
					Providers: []Provider{{
						ID:               "cache-test",
						Protocol:         tc.protocol,
						BaseURL:          srv.URL + "/v1",
						Model:            "test-model",
						KeyEnv:           "PCAS_TEST_CACHE_KEY",
						MaxOutput:        2048,
						InputPerMillion:  10,
						OutputPerMillion: 20,
					}},
				},
			}
			got, err := reg.Generate(context.Background(), "cache-test", tc.system, "user prompt")
			if err != nil {
				t.Fatalf("generate error: %v", err)
			}
			if got.InputTokens != tc.wantInput || got.CachedInputTokens != tc.wantCached || got.CacheWriteTokens != tc.wantCacheWrite {
				t.Fatalf("tokens mismatch: got in=%d cached=%d write=%d, want in=%d cached=%d write=%d",
					got.InputTokens, got.CachedInputTokens, got.CacheWriteTokens, tc.wantInput, tc.wantCached, tc.wantCacheWrite)
			}
			if !almostEqual(got.Cost, tc.wantCost, 1e-9) {
				t.Fatalf("cost mismatch: got %.9f want %.9f", got.Cost, tc.wantCost)
			}
			if !almostEqual(got.CacheSavings, tc.wantSavings, 1e-9) {
				t.Fatalf("savings mismatch: got %.9f want %.9f", got.CacheSavings, tc.wantSavings)
			}
			if sawCacheControl != tc.wantAnthropicCache {
				t.Fatalf("anthropic cache_control mismatch: got %v want %v", sawCacheControl, tc.wantAnthropicCache)
			}
		})
	}
}

func TestCacheAccountingClampsExtremeAndMalformedValues(t *testing.T) {
	p := Provider{Protocol: "openai", InputPerMillion: 10, OutputPerMillion: 20}
	cases := []struct {
		name string
		in   Result
	}{
		{name: "negative tokens", in: Result{Text: "ok", InputTokens: -50, CachedInputTokens: -10, CacheWriteTokens: -5, OutputTokens: -1}},
		{name: "cached exceeds input", in: Result{Text: "ok", InputTokens: 100, CachedInputTokens: 9999, OutputTokens: 10}},
		{name: "cache write exceeds remainder", in: Result{Text: "ok", InputTokens: 100, CachedInputTokens: 80, CacheWriteTokens: 500, OutputTokens: 10}},
		{name: "anthropic cache write only cannot go negative savings", in: Result{Text: "ok", InputTokens: 1000, CachedInputTokens: 0, CacheWriteTokens: 1000, OutputTokens: 10}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prof := p
			if strings.Contains(tc.name, "anthropic") {
				prof.Protocol = "anthropic"
			}
			out := prof.account(tc.in, "fallback input", nil)
			if out.InputTokens < 0 || out.OutputTokens < 0 || out.CachedInputTokens < 0 || out.CacheWriteTokens < 0 {
				t.Fatalf("negative token counter leaked: %+v", out)
			}
			if out.CachedInputTokens > out.InputTokens {
				t.Fatalf("cached (%d) > input (%d)", out.CachedInputTokens, out.InputTokens)
			}
			if out.CachedInputTokens+out.CacheWriteTokens > out.InputTokens {
				t.Fatalf("cached+write (%d) > input (%d)", out.CachedInputTokens+out.CacheWriteTokens, out.InputTokens)
			}
			if out.Cost < 0 || out.CacheSavings < 0 || math.IsNaN(out.Cost) || math.IsNaN(out.CacheSavings) {
				t.Fatalf("invalid cost/savings: %+v", out)
			}
		})
	}

	free := Provider{Protocol: "openai", CostMode: "free"}
	freeOut := free.account(Result{Text: "ok", InputTokens: 5000, CachedInputTokens: 4000, OutputTokens: 100}, "x", nil)
	if freeOut.Cost != 0 || freeOut.CacheSavings != 0 {
		t.Fatalf("free provider should have 0 cost and 0 savings, got %+v", freeOut)
	}

	// Guard against split-division float64 drift (0.0001 + 0.00004 = 0.00014000000000000001 != 0.00014).
	exact := Provider{Protocol: "openai", InputPerMillion: 1, OutputPerMillion: 2}
	exactOut := exact.account(Result{Text: "ok", InputTokens: 100, OutputTokens: 20}, "x", nil)
	if exactOut.Cost != 0.00014 {
		t.Fatalf("exact cost drift: got %.20f want %.20f", exactOut.Cost, 0.00014)
	}
}

func TestAnthropicUserPrefixCacheControlSplit(t *testing.T) {
	t.Setenv("PCAS_TEST_CACHE_KEY", "test-cache-key")
	prefix := strings.Repeat("固定前缀内容", 400) // > 1024 bytes
	tail := "\n这句话：今天新闻"
	var sawBlocks []any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode: %v", err)
		}
		msgs, _ := body["messages"].([]any)
		if len(msgs) > 0 {
			if m, ok := msgs[0].(map[string]any); ok {
				sawBlocks, _ = m["content"].([]any)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":50,"cache_read_input_tokens":2000,"output_tokens":10}}`)
	}))
	defer srv.Close()

	p := Provider{
		ID:               "anth-prefix",
		Protocol:         "anthropic",
		BaseURL:          srv.URL + "/v1",
		Model:            "claude-test",
		KeyEnv:           "PCAS_TEST_CACHE_KEY",
		MaxOutput:        1024,
		InputPerMillion:  10,
		OutputPerMillion: 20,
	}
	reg := &Registry{HTTP: srv.Client(), Config: Configuration{Providers: []Provider{p}}}
	_, err := reg.GenerateProvider(context.Background(), p, "sys", prefix+tail, GenerationMode{CachePrefixBytes: len(prefix)})
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if len(sawBlocks) != 2 {
		t.Fatalf("expected 2 content blocks for Anthropic prefix split, got %d: %#v", len(sawBlocks), sawBlocks)
	}
	first, _ := sawBlocks[0].(map[string]any)
	second, _ := sawBlocks[1].(map[string]any)
	if first["text"] != prefix || first["cache_control"] == nil || second["text"] != tail || second["cache_control"] != nil {
		t.Fatalf("unexpected Anthropic content blocks: %#v", sawBlocks)
	}
}
