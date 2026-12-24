package ai

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestDualCacheMarkersAndEffectiveRoundUsage(t *testing.T) {
	prefix := strings.Repeat("p", 1200)
	history := "one二"
	mode := cacheToolMode()
	mode.StaticPrefixBytes = len(prefix)
	mode.CachePrefixBytes = len(prefix + history)
	mode.HistoryPrefixBytes = mode.CachePrefixBytes
	mode.HistoryTurnOffsets = []int{3, len(history)}
	for _, p := range []Provider{
		{Protocol: "anthropic", Model: "claude", BaseURL: "https://example.org"},
		{Protocol: "openai", Model: "anthropic/claude", BaseURL: DefaultOpenRouterBaseURL},
		{Protocol: "openai", Model: "google/gemini-4-neon", BaseURL: DefaultOpenRouterBaseURL},
		{Protocol: "responses", Model: "gpt", BaseURL: "https://api.openai.com/v1"},
	} {
		t.Run(p.Model, func(t *testing.T) {
			round := 0
			var hash string
			r := &Registry{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				raw, _ := io.ReadAll(req.Body)
				var body map[string]any
				if json.Unmarshal(raw, &body) != nil {
					t.Fatal("invalid request")
				}
				tools, _ := body["tools"].([]any)
				hash, _ = toolFingerprint(tools)
				markers := strings.Count(string(raw), `"cache_control":`)
				round++
				if p.Protocol == "responses" {
					if markers != 0 || body["prompt_cache_key"] != "opaque" {
						t.Fatal(markers)
					}
					return jsonResponse(200, `{"output":[{"content":[{"type":"output_text","text":"done"}]}],"usage":{"input_tokens":10,"output_tokens":2,"input_tokens_details":{"cached_tokens":5}}}`), nil
				}
				msgs := body["messages"].([]any)
				if p.Protocol == "openai" {
					msgs = msgs[1:]
				}
				parts := msgs[0].(map[string]any)["content"].([]any)
				if parts[0].(map[string]any)["text"] != prefix || parts[0].(map[string]any)["cache_control"] == nil {
					t.Fatal("unstable prefix")
				}
				if strings.HasPrefix(p.Model, "google/") {
					if markers != 1 || len(parts) != 2 {
						t.Fatal(markers, len(parts))
					}
				} else if markers != 2+round || len(parts) != 4 || parts[1].(map[string]any)["text"] != "one" || parts[2].(map[string]any)["text"] != "二" || parts[2].(map[string]any)["cache_control"] == nil {
					t.Fatal(markers, len(parts))
				}
				if p.Protocol == "anthropic" {
					if round == 1 {
						return jsonResponse(200, `{"content":[{"type":"tool_use","id":"a","name":"lookup","input":{}}],"usage":{"input_tokens":3,"cache_read_input_tokens":5,"cache_creation_input_tokens":2,"output_tokens":2}}`), nil
					}
					return jsonResponse(200, `{"content":[{"type":"text","text":"done"}]}`), nil
				}
				if round == 1 {
					return jsonResponse(200, `{"choices":[{"message":{"tool_calls":[{"id":"a","function":{"name":"lookup","arguments":"{}"}}]}}],"usage":{"prompt_tokens":10,"completion_tokens":2,"prompt_tokens_details":{"cached_tokens":5},"cost":0.25}}`), nil
				}
				return jsonResponse(200, chatDone), nil
			})}}
			prompt := prefix + history + "tail"
			out, err := r.GenerateProvider(t.Context(), p, "sys", prompt, mode)
			if err != nil || len(out.RoundUsages) != round || round == 0 {
				t.Fatal(err, round)
			}
			u := out.RoundUsages[0]
			meta := r.CacheMetadata(t.Context(), p, "sys", prompt, mode)
			if u.ToolsHash != hash || meta["toolsHash"] != hash || !u.ToolsOffered || u.InputTokens != 10 || u.CachedInputTokens != 5 || u.OutputTokens != 2 || u.MovingBreakpoint {
				t.Fatal(u)
			}
			if p.Protocol == "openai" && u.CostUSD != 0.25 {
				t.Fatal(u)
			}
			if p.Protocol != "responses" && (round != 2 || out.RoundUsages[1].MovingBreakpoint == strings.HasPrefix(p.Model, "google/")) {
				t.Fatal(out.RoundUsages)
			}
		})
	}
}

func TestShortStaticBoundaryFallsBackToSystemOnlyForGemini(t *testing.T) {
	mode := GenerationMode{StaticPrefixBytes: 3, HistoryPrefixBytes: 6, CachePrefixBytes: 6}
	for _, p := range []Provider{
		{Protocol: "anthropic"},
		{Protocol: "openai", BaseURL: DefaultOpenRouterBaseURL, Model: "google/gemini-4-neon"},
	} {
		sys, user, moving := p.cacheContents("system", "abcdeftail", nil, mode, nil)
		body, _ := json.Marshal([]any{sys, user})
		markers := strings.Count(string(body), `"cache_control":`)
		if p.Protocol == "anthropic" {
			if markers != 3 || !moving {
				t.Fatal(string(body))
			}
		} else if markers != 1 || moving || user != "abcdeftail" {
			t.Fatal(string(body))
		}
	}
}
