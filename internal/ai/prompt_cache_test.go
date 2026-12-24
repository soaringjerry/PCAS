package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestPromptCacheKeyUsesOwnerAndExactSystemBytes(t *testing.T) {
	const owner = "12345678-1234-1234-1234-123456789012"
	const system = "system text\n"
	key := PromptCacheKey(owner, system)
	if key != "pcas:v1:5d36043c60317200fd3c6683" || len(key) != 32 || strings.Contains(key, owner) {
		t.Fatalf("unexpected cache key %q", key)
	}
	// A shared-prefix self-check supplies the same bytes under a different name.
	if PromptCacheKey(owner, strings.Clone(system)) != key {
		t.Fatal("identical system text must share a key")
	}
	if PromptCacheKey("other", system) == key || PromptCacheKey(owner, strings.TrimSpace(system)) == key {
		t.Fatal("different owners or system bytes must not share a key")
	}
	for _, blank := range []string{"", " \t\n"} {
		if PromptCacheKey(blank, system) != "" || PromptCacheKey(owner, blank) != "" {
			t.Fatal("blank owner or system must disable routing")
		}
	}
}

func TestOfficialOpenAIURLMatchesHostOnly(t *testing.T) {
	for raw, want := range map[string]bool{
		"":                                       true,
		"  ":                                     true,
		"https://API.OpenAI.com/v1":              true,
		" https://region.api.openai.com:443/v1 ": true,
		"https://openrouter.ai/api/v1":           false,
		"http://localhost:11434":                 false,
		"https://api.openai.com.example.org":     false,
		"https://fakeapi.openai.com":             false,
		"https://api.openai.com@other.example":   false,
		"https://%zz":                            false,
	} {
		if isOfficialOpenAIURL(raw) != want {
			t.Errorf("unexpected routing for %q", raw)
		}
	}
}

func TestSystemCacheThresholdIncludesToolCatalog(t *testing.T) {
	defs := []ToolDef{{Name: "lookup", Description: strings.Repeat("词", 500)}}
	data, err := json.Marshal(defs)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		size  int
		tools []ToolDef
		want  bool
	}{
		{2047, nil, false}, {2048, nil, true},
		{2047 - len(data), defs, false}, {2048 - len(data), defs, true},
		{0, append(defs, defs...), false},
	} {
		if shouldCacheSystemBlock(strings.Repeat("s", tc.size), tc.tools) != tc.want {
			t.Errorf("system bytes %d, tools %d, want cache %v", tc.size, len(tc.tools), tc.want)
		}
	}
}

// Capture serialized requests including each continuation and tool fallback.
func cacheRequests(t *testing.T, p Provider, system, prompt string, mode GenerationMode, replies ...string) []map[string]any {
	t.Helper()
	var requests []map[string]any
	path := map[string]string{"openai": "/chat/completions", "responses": "/responses", "anthropic": "/messages"}[p.Protocol]
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		if !strings.HasSuffix(req.URL.Path, path) || len(requests) >= len(replies) {
			t.Fatalf("unexpected request %d to %s", len(requests)+1, req.URL)
		}
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		cap := 3
		if mode.StaticPrefixBytes > 0 {
			cap = 4
		}
		if n := bytes.Count(raw, []byte(`"cache_control":`)); n > cap {
			t.Fatalf("request %d has %d cache breakpoints", len(requests)+1, n)
		}
		reply := replies[len(requests)]
		requests = append(requests, body)
		if reply == "" {
			return jsonResponse(http.StatusUnprocessableEntity, "{}"), nil
		}
		return jsonResponse(http.StatusOK, reply), nil
	})}
	reg := &Registry{HTTP: client, SettingsPath: t.TempDir() + "/settings.json"}
	out, err := reg.GenerateProvider(t.Context(), p, system, prompt, mode)
	if err != nil || out.Text != "done" || len(requests) != len(replies) {
		t.Fatalf("got %d requests, reply %q, err %v", len(requests), out.Text, err)
	}
	return requests
}

const chatDone = `{"choices":[{"message":{"content":"done"}}]}`

func cacheToolMode() GenerationMode {
	return GenerationMode{
		CacheKey: "opaque",
		Tools:    []ToolDef{{Name: "lookup", Description: strings.Repeat("x", 2048)}},
		Execute: func(_ context.Context, call ToolCall) (string, ToolTrace) {
			return "result-" + call.ID, ToolTrace{Count: 1}
		},
	}
}

func TestPromptCacheKeyOnlySentToOfficialOpenAI(t *testing.T) {
	for _, protocol := range []string{"openai", "responses"} {
		call := `{"choices":[{"message":{"tool_calls":[{"id":"a","function":{"name":"lookup","arguments":"{}"}}]}}]}`
		done := chatDone
		if protocol == "responses" {
			call = `{"output":[{"type":"function_call","call_id":"a","name":"lookup","arguments":"{}"}]}`
			done = `{"output":[{"content":[{"type":"output_text","text":"done"}]}]}`
		}
		for _, tc := range []struct {
			base, key string
			want      bool
		}{
			{"https://api.openai.com/v1", "opaque", true},
			{"https://east.API.OPENAI.com/v1", "opaque", true},
			{"https://api.openai.com/v1", "", false},
			{DefaultOpenRouterBaseURL, "opaque", false},
			{"http://localhost:11434/v1", "opaque", false},
			{"https://api.openai.com.example/v1", "opaque", false},
		} {
			t.Run(protocol+"/"+tc.base+"/"+tc.key, func(t *testing.T) {
				p := Provider{Protocol: protocol, Model: "openai/gpt", BaseURL: tc.base}
				mode := cacheToolMode()
				mode.CacheKey = tc.key
				requests := cacheRequests(t, p, "sys", "hi", GenerationMode{CacheKey: tc.key}, done)
				requests = append(requests, cacheRequests(t, p, "sys", strings.Repeat("p", 1024), mode, call, done)...)
				requests = append(requests, cacheRequests(t, p, "sys", "hi", mode, "", done)...)
				for i, body := range requests {
					key, ok := body["prompt_cache_key"]
					if ok != tc.want || (ok && key != tc.key) {
						t.Errorf("request %d: key %v, present %v, want present %v", i, key, ok, tc.want)
					}
					raw, _ := json.Marshal(body)
					if bytes.Contains(raw, []byte(`"cache_control"`)) {
						t.Errorf("unexpected explicit breakpoint on request %d", i)
					}
				}
			})
		}
	}
}

func TestToolCacheBreakpointFollowsLastResultAcrossRounds(t *testing.T) {
	for _, p := range []Provider{
		{Protocol: "anthropic", Model: "claude", BaseURL: "https://api.anthropic.com/v1"},
		{Protocol: "openai", Model: "anthropic/claude-sonnet", BaseURL: DefaultOpenRouterBaseURL},
		{Protocol: "openai", Model: "google/gemini-pro", BaseURL: DefaultOpenRouterBaseURL},
	} {
		t.Run(p.Model, func(t *testing.T) {
			anthropic := p.Protocol == "anthropic"
			batch := `{"choices":[{"message":{"tool_calls":[
				{"id":"%[1]da","function":{"name":"lookup","arguments":"{\"i\":\"%[1]da\"}"}},
				{"id":"%[1]db","function":{"name":"lookup","arguments":"{\"i\":\"%[1]db\"}"}}]}}]}`
			done := chatDone
			if anthropic {
				batch = `{"content":[
					{"type":"tool_use","id":"%[1]da","name":"lookup","input":{"i":"%[1]da"}},
					{"type":"tool_use","id":"%[1]db","name":"lookup","input":{"i":"%[1]db"}}]}`
				done = `{"content":[{"type":"text","text":"done"}]}`
			}
			replies := []string{fmt.Sprintf(batch, 1), fmt.Sprintf(batch, 2), done}
			mode := cacheToolMode()
			prefix := strings.Repeat("前", 400)
			mode.CachePrefixBytes = len(prefix)
			requests := cacheRequests(t, p, "short", prefix+"tail", mode, replies...)
			ephemeral := map[string]any{"type": "ephemeral"}
			cached := func(text string) any {
				return map[string]any{"type": "text", "text": text, "cache_control": ephemeral}
			}
			for round, body := range requests {
				if _, ok := body["prompt_cache_key"]; ok {
					t.Fatalf("round %d: unexpected OpenAI key", round)
				}
				messages := body["messages"].([]any)
				system := body["system"]
				if !anthropic {
					system = messages[0].(map[string]any)["content"]
					messages = messages[1:]
				}
				user := messages[0].(map[string]any)["content"]
				wantSystem := any([]any{cached("short")})
				if p.Model == "google/gemini-pro" {
					wantSystem = "short"
				}
				if !reflect.DeepEqual(system, wantSystem) || !reflect.DeepEqual(user, []any{cached(prefix), map[string]any{"type": "text", "text": "tail"}}) {
					t.Fatalf("round %d: lost system or user prefix breakpoint", round)
				}
				var results []any
				for _, raw := range messages[1:] {
					msg := raw.(map[string]any)
					switch msg["role"] {
					case "user":
						results = append(results, msg["content"].([]any)...)
					case "tool":
						results = append(results, msg)
					}
				}
				if len(results) != 2*round {
					t.Fatalf("round %d: got %d tool results", round, len(results))
				}
				for i, raw := range results {
					id := fmt.Sprintf("%d%c", i/2+1, 'a'+i%2)
					text := "result-" + id
					last := i == len(results)-1
					want := map[string]any{"role": "tool", "name": "lookup", "tool_call_id": id, "content": text}
					if anthropic {
						want = map[string]any{"type": "tool_result", "tool_use_id": id, "content": text}
						if last {
							want["cache_control"] = ephemeral
						}
					} else if last && p.Model != "google/gemini-pro" {
						want["content"] = []any{cached(text)}
					}
					if !reflect.DeepEqual(raw, want) {
						t.Errorf("round %d: got %+v, want %+v", round, raw, want)
					}
				}
			}

			// Each batch adds two nine-byte outputs. Only the second one
			// brings system + user + cumulative tool text to exactly 1024.
			mode.Tools[0].Description = ""
			mode.CachePrefixBytes = 0
			small := cacheRequests(t, p, "short", strings.Repeat("p", 1024-5-4*len("result-1a")), mode, replies...)
			for i, want := range []int{0, 0, 1} {
				if p.Model == "google/gemini-pro" {
					want = 1
				}
				raw, _ := json.Marshal(small[i])
				if n := bytes.Count(raw, []byte(`"cache_control":`)); n != want {
					t.Errorf("request %d: got %d breakpoints at cumulative size threshold", i+1, n)
				}
			}
		})
	}
}
