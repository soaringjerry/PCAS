package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenAIChatStreamingPreservesToolCallExtrasAndEmitsDeltas(t *testing.T) {
	roundNum := 0
	var round2Messages []map[string]any
	sawWithoutStreamOpts := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["stream"] != true {
			t.Fatalf("expected stream=true when OnTextDelta is set, got %v", body["stream"])
		}
		// Simulate a strict proxy rejecting stream_options on the very first call.
		if _, hasOpts := body["stream_options"]; hasOpts && !sawWithoutStreamOpts {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":"invalid_argument","message":"unknown field stream_options"}}`))
			return
		}
		sawWithoutStreamOpts = true

		w.Header().Set("Content-Type", "text/event-stream")
		if roundNum == 0 {
			roundNum++
			chunks := []string{
				`{"choices":[{"delta":{"role":"assistant","content":"先核对"}}]}`,
				`{"choices":[{"delta":{"content":"档案…"}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup_","arguments":"{\"q\":"},"extra_content":{"google":{"thought_signature":"sig-abc"}}}]}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"item","arguments":"\"synthetic\"}"}}]},"finish_reason":"tool_calls"}]}`,
				`{"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":60}}}`,
				`[DONE]`,
			}
			for _, c := range chunks {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", c)
			}
			return
		}

		rawMsgs, _ := json.Marshal(body["messages"])
		_ = json.Unmarshal(rawMsgs, &round2Messages)
		chunks := []string{
			`{"choices":[{"delta":{"role":"assistant","content":"{\"reply\":\"核对"}}]}`,
			`{"choices":[{"delta":{"content":"完成！\"}"}},"finish_reason":"stop"]}`,
		}
		// Valid JSON chunks for round 2:
		_ = chunks
		for _, c := range []string{
			`{"choices":[{"delta":{"role":"assistant","content":"{\"reply\":\"核对"}}]}`,
			`{"choices":[{"delta":{"content":"完成！\"}"}},{"finish_reason":"stop"}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":150,"completion_tokens":15,"prompt_tokens_details":{"cached_tokens":120}}}`,
			`[DONE]`,
		} {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", c)
		}
	}))
	defer srv.Close()

	prov := Provider{
		ID:               "test-openai",
		Name:             "Test OpenAI",
		Protocol:         "openai",
		BaseURL:          srv.URL,
		Model:            "synthetic-model",
		MaxOutput:        1024,
		InputPerMillion:  1.0,
		OutputPerMillion: 2.0,
		managed:          true,
		apiKey:           "synthetic-key",
	}
	reg := &Registry{HTTP: srv.Client(), Config: Configuration{Providers: []Provider{prov}}}
	p, _ := reg.Get("test-openai")

	var deltas []TextDelta
	res, err := reg.GenerateProvider(context.Background(), p, "sys", "user", GenerationMode{
		Tools: []ToolDef{{Name: "lookup_item", Description: "lookup"}},
		Execute: func(_ context.Context, call ToolCall) (string, ToolTrace) {
			if call.Name != "lookup_item" || string(call.Arguments) != `{"q":"synthetic"}` {
				t.Fatalf("unexpected tool call: %+v", call)
			}
			return `{"ok":true}`, ToolTrace{Tool: call.Name, Count: 1}
		},
		OnTextDelta: func(d TextDelta) {
			deltas = append(deltas, d)
		},
	})
	if err != nil {
		t.Fatalf("GenerateProvider failed: %v", err)
	}
	if res.Text != `{"reply":"核对完成！"}` {
		t.Fatalf("unexpected final text: %q", res.Text)
	}
	if res.InputTokens != 250 || res.OutputTokens != 35 || res.CachedInputTokens != 180 {
		t.Fatalf("unexpected token accounting: %+v", res)
	}
	// Verify Gemini extra_content thought_signature survived verbatim into round 2 assistant message.
	rawAssistant, _ := json.Marshal(round2Messages)
	if !strings.Contains(string(rawAssistant), `"thought_signature":"sig-abc"`) {
		t.Fatalf("expected extra_content thought_signature preserved in round 2 history, got %s", string(rawAssistant))
	}
	// Verify both round 0 and round 1 reset+delta events were emitted.
	var r0, r1 strings.Builder
	resets := 0
	for _, d := range deltas {
		if d.Reset {
			resets++
		}
		if d.Round == 0 {
			r0.WriteString(d.Delta)
		} else if d.Round == 1 {
			r1.WriteString(d.Delta)
		}
	}
	if resets != 2 || r0.String() != "先核对档案…" || r1.String() != `{"reply":"核对完成！"}` {
		t.Fatalf("unexpected deltas: resets=%d r0=%q r1=%q", resets, r0.String(), r1.String())
	}
}

func TestResponsesAndAnthropicSSEStreamingWithTools(t *testing.T) {
	t.Run("responses", func(t *testing.T) {
		round := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			if round == 0 {
				round++
				_, _ = fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"output\":[{\"type\":\"function_call\",\"call_id\":\"fc_1\",\"name\":\"check_doc\",\"arguments\":\"{}\"}],\"usage\":{\"input_tokens\":40,\"output_tokens\":10}}}\n\n")
				return
			}
			_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"{\\\"reply\\\":\\\"好\"}\n\n")
			_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"的\\\"}\"}\n\n")
			_, _ = fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"output\":[{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"{\\\"reply\\\":\\\"好的\\\"}\"}]}],\"usage\":{\"input_tokens\":50,\"output_tokens\":12,\"input_tokens_details\":{\"cached_tokens\":30}}}}\n\n")
		}))
		defer srv.Close()

		prov := Provider{ID: "resp-p", Protocol: "responses", BaseURL: srv.URL, Model: "m", MaxOutput: 512, managed: true, apiKey: "k"}
		reg := &Registry{HTTP: srv.Client(), Config: Configuration{Providers: []Provider{prov}}}
		p, _ := reg.Get("resp-p")
		var pieces []string
		res, err := reg.GenerateProvider(context.Background(), p, "sys", "prompt", GenerationMode{
			Tools: []ToolDef{{Name: "check_doc"}},
			Execute: func(context.Context, ToolCall) (string, ToolTrace) {
				return `{"status":"ok"}`, ToolTrace{Tool: "check_doc", Count: 1}
			},
			OnTextDelta: func(d TextDelta) {
				if d.Delta != "" {
					pieces = append(pieces, d.Delta)
				}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Text != `{"reply":"好的"}` || strings.Join(pieces, "") != `{"reply":"好的"}` || res.CachedInputTokens != 30 {
			t.Fatalf("unexpected responses stream result: res=%+v pieces=%v", res, pieces)
		}
	})

	t.Run("anthropic", func(t *testing.T) {
		round := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			if round == 0 {
				round++
				events := []string{
					`event: message_start` + "\n" + `data: {"type":"message_start","message":{"usage":{"input_tokens":20,"cache_read_input_tokens":80,"output_tokens":1}}}`,
					`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
					`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hmm"}}`,
					`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig1"}}`,
					`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu_1","name":"check_doc"}}`,
					`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"a\":"}}`,
					`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"1}"}}`,
					`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":15}}`,
					`event: message_stop` + "\n" + `data: {"type":"message_stop"}`,
				}
				for _, e := range events {
					_, _ = fmt.Fprintf(w, "%s\n\n", e)
				}
				return
			}
			events := []string{
				`event: message_start` + "\n" + `data: {"type":"message_start","message":{"usage":{"input_tokens":30,"cache_read_input_tokens":90,"output_tokens":1}}}`,
				`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"{\"reply\":\"完"}}`,
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"成\"}"}}`,
				`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":10}}`,
				`event: message_stop` + "\n" + `data: {"type":"message_stop"}`,
			}
			for _, e := range events {
				_, _ = fmt.Fprintf(w, "%s\n\n", e)
			}
		}))
		defer srv.Close()

		prov := Provider{ID: "anth-p", Protocol: "anthropic", BaseURL: srv.URL, Model: "claude-synthetic", MaxOutput: 512, managed: true, apiKey: "k"}
		reg := &Registry{HTTP: srv.Client(), Config: Configuration{Providers: []Provider{prov}}}
		p, _ := reg.Get("anth-p")
		var pieces []string
		res, err := reg.GenerateProvider(context.Background(), p, "sys", "prompt", GenerationMode{
			Tools: []ToolDef{{Name: "check_doc"}},
			Execute: func(_ context.Context, call ToolCall) (string, ToolTrace) {
				if string(call.Arguments) != `{"a":1}` {
					t.Fatalf("unexpected anthropic tool args: %s", string(call.Arguments))
				}
				return `{"ok":true}`, ToolTrace{Tool: "check_doc", Count: 1}
			},
			OnTextDelta: func(d TextDelta) {
				if d.Delta != "" {
					pieces = append(pieces, d.Delta)
				}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Text != `{"reply":"完成"}` || strings.Join(pieces, "") != `{"reply":"完成"}` || res.CachedInputTokens != 170 || res.InputTokens != 220 {
			t.Fatalf("unexpected anthropic stream result: res=%+v pieces=%v", res, pieces)
		}
	})
}
