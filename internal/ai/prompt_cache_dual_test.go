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
		{Protocol: "openai", BaseURL: DefaultOpenRouterBaseURL, Model: "gemini-2.5-flash"},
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

func TestOpenRouterSendsSessionIDHeaderForStickyCacheRouting(t *testing.T) {
	var gotHeader string
	r := &Registry{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		gotHeader = req.Header.Get("x-session-id")
		return jsonResponse(200, chatDone), nil
	})}}
	p := Provider{Protocol: "openai", BaseURL: DefaultOpenRouterBaseURL, Model: "anthropic/claude-sonnet"}
	if _, err := r.GenerateProvider(t.Context(), p, "sys", "hi", GenerationMode{CacheKey: "pcas:v1:abc123"}); err != nil {
		t.Fatal(err)
	}
	if gotHeader != "pcas:v1:abc123" {
		t.Fatalf("expected x-session-id header, got %q", gotHeader)
	}
}

func TestAnthropicPassiveToolsSkipsThrowawayUserBreakpointsAndRecordsToolsHash(t *testing.T) {
	prefix := strings.Repeat("p", 1200)
	var rawBody string
	r := &Registry{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		rawBody = string(raw)
		return jsonResponse(200, `{"content":[{"type":"text","text":"done"}],"usage":{"input_tokens":50,"cache_read_input_tokens":2000,"output_tokens":10}}`), nil
	})}}
	p := Provider{Protocol: "anthropic", BaseURL: "https://api.anthropic.com/v1", Model: "claude-sonnet"}
	mode := GenerationMode{
		Tools:              []ToolDef{{Name: "lookup", Description: "find"}},
		StaticPrefixBytes:  len(prefix),
		CachePrefixBytes:   len(prefix) + 4,
		HistoryPrefixBytes: len(prefix) + 4,
	}
	if _, err := r.GenerateProvider(t.Context(), p, "sys", prefix+"histtail", mode); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(rawBody, `"cache_control":`); n != 1 {
		t.Fatalf("passive anthropic selfcheck should only mark system (BP1), got %d markers in %s", n, rawBody)
	}
	meta := r.CacheMetadata(t.Context(), p, "sys", prefix+"histtail", mode)
	if meta["toolCount"] != 1 || meta["toolsHash"] == "" {
		t.Fatalf("expected passive tools hash in metadata, got %+v", meta)
	}
}

func TestAnthropicOptInOneHourTTLAppliesOnlyToInteractiveStaticLayers(t *testing.T) {
	t.Setenv("PCAS_ANTHROPIC_CACHE_TTL", "1h")
	prefix := strings.Repeat("p", 1200)
	history := "one二"
	p := Provider{Protocol: "anthropic", Model: "claude-sonnet", BaseURL: "https://api.anthropic.com/v1"}
	mode := GenerationMode{
		StaticPrefixBytes:  len(prefix),
		CachePrefixBytes:   len(prefix + history),
		HistoryPrefixBytes: len(prefix + history),
		HistoryTurnOffsets: []int{3, len(history)},
		LongTTL:            true,
	}
	sys, user, _ := p.cacheContents("sys", prefix+history+"tail", nil, mode, nil)
	sysBlocks := sys.([]any)
	userBlocks := user.([]any)
	sysCC := sysBlocks[0].(map[string]any)["cache_control"].(map[string]string)
	staticCC := userBlocks[0].(map[string]any)["cache_control"].(map[string]string)
	histCC := userBlocks[2].(map[string]any)["cache_control"].(map[string]string)
	if sysCC["ttl"] != "1h" || staticCC["ttl"] != "1h" || histCC["ttl"] != "" {
		t.Fatalf("unexpected ttl placement: sys=%v static=%v hist=%v", sysCC, staticCC, histCC)
	}
	// Background / non-LongTTL calls keep default 5m ephemeral TTL.
	mode.LongTTL = false
	sys2, user2, _ := p.cacheContents("sys", prefix+history+"tail", nil, mode, nil)
	if sys2.([]any)[0].(map[string]any)["cache_control"].(map[string]string)["ttl"] != "" ||
		user2.([]any)[0].(map[string]any)["cache_control"].(map[string]string)["ttl"] != "" {
		t.Fatal("non-LongTTL call unexpectedly received 1h TTL")
	}
}

func TestOpenAIGPT5Sends24hRetentionAndFallsBackOn400(t *testing.T) {
	attempts := 0
	var seenRetentions []any
	r := &Registry{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		seenRetentions = append(seenRetentions, body["prompt_cache_retention"])
		attempts++
		if attempts == 1 {
			return jsonResponse(http.StatusBadRequest, `{"error":{"code":"invalid_parameter","message":"prompt_cache_retention is not supported on this model"}}`), nil
		}
		return jsonResponse(http.StatusOK, `{"output":[{"content":[{"type":"output_text","text":"done"}]}],"usage":{"input_tokens":100,"output_tokens":10,"input_tokens_details":{"cached_tokens":80}}}`), nil
	})}}
	p := Provider{Protocol: "responses", BaseURL: "https://api.openai.com/v1", Model: "gpt-5.2"}
	res, err := r.GenerateProvider(t.Context(), p, "sys", "hello", GenerationMode{CacheKey: "opaque"})
	if err != nil || res.Text != "done" || res.CachedInputTokens != 80 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if attempts != 2 || seenRetentions[0] != "24h" || seenRetentions[1] != nil {
		t.Fatalf("unexpected retention attempts: %v", seenRetentions)
	}
}

func TestDirectGeminiSplitsUserContentIntoPlainTextParts(t *testing.T) {
	prefix := strings.Repeat("p", 1200)
	history := "one二"
	var sawBody map[string]any
	r := &Registry{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		if strings.Contains(string(raw), "cache_control") {
			t.Fatalf("direct Gemini must not emit cache_control: %s", string(raw))
		}
		_ = json.Unmarshal(raw, &sawBody)
		return jsonResponse(200, chatDone), nil
	})}}
	p := Provider{Protocol: "openai", BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", Model: "gemini-2.5-pro"}
	mode := GenerationMode{
		StaticPrefixBytes:  len(prefix),
		CachePrefixBytes:   len(prefix + history),
		HistoryPrefixBytes: len(prefix + history),
		HistoryTurnOffsets: []int{3, len(history)},
	}
	if _, err := r.GenerateProvider(t.Context(), p, "sys", prefix+history+"tail", mode); err != nil {
		t.Fatal(err)
	}
	msgs := sawBody["messages"].([]any)
	parts := msgs[1].(map[string]any)["content"].([]any)
	if len(parts) != 4 || parts[0].(map[string]any)["text"] != prefix || parts[1].(map[string]any)["text"] != "one" || parts[2].(map[string]any)["text"] != "二" || parts[3].(map[string]any)["text"] != "tail" {
		t.Fatalf("unexpected Gemini plain parts: %#v", parts)
	}
}

func TestDeepSeekPromptCacheHitTokensAccounting(t *testing.T) {
	r := &Registry{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return jsonResponse(200, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":2000,"completion_tokens":50,"prompt_cache_hit_tokens":1500}}`), nil
	})}}
	p := Provider{Protocol: "openai", BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-chat", InputPerMillion: 1, OutputPerMillion: 2}
	res, err := r.GenerateProvider(t.Context(), p, "sys", "hello")
	if err != nil || res.CachedInputTokens != 1500 || res.CacheSavings <= 0 {
		t.Fatalf("expected DeepSeek cache hit accounting, got %+v err=%v", res, err)
	}
}
