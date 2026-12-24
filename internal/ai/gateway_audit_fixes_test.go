package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOpenRouterTranscriptionCapturesUsageCostAndPreserves429(t *testing.T) {
	t.Run("captures-exact-usage-cost", func(t *testing.T) {
		r := &Registry{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return jsonResponse(200, `{"text":"测试语音","usage":{"seconds":12.5,"prompt_tokens":120,"completion_tokens":8,"cost":0.00042}}`), nil
		})}}
		p := Provider{
			ID: "transcription-api", Protocol: "openai", BaseURL: DefaultOpenRouterBaseURL,
			Model: "qwen/qwen-audio-3.1-asr-flash", Transcription: true, AudioPerMinute: 0.0015,
			managed: true, apiKey: "sk-or-test",
		}
		res, err := r.TranscribeProviderUsage(context.Background(), p, bytes.NewReader(SyntheticProbeWAV()), "voice.wav", false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Text != "测试语音" || res.InputTokens != 120 || res.OutputTokens != 8 || math.Abs(res.Cost-0.00042) > 1e-12 || res.CostEstimated {
			t.Fatalf("expected exact OpenRouter transcription usage, got %+v", res)
		}
	})

	t.Run("preserves-429-provider-error-and-retry-after", func(t *testing.T) {
		r := &Registry{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Content-Type": []string{"application/json"}, "Retry-After": []string{"7"}},
				Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"rate limited"}}`)),
			}, nil
		})}}
		p := Provider{
			ID: "transcription-api", Protocol: "openai", BaseURL: DefaultOpenRouterBaseURL,
			Model: "qwen/qwen-audio-3.1-asr-flash", Transcription: true, AudioPerMinute: 0.0015,
			managed: true, apiKey: "sk-or-test",
		}
		_, err := r.TranscribeProviderUsage(context.Background(), p, bytes.NewReader(SyntheticProbeWAV()), "voice.wav", false)
		if !IsRateLimited(err) {
			t.Fatalf("expected IsRateLimited(err)=true, got %v", err)
		}
		if d := RetryAfterDuration(err); d != 7*time.Second {
			t.Fatalf("expected RetryAfter=7s, got %v", d)
		}
	})
}

func TestOpenRouterEmbeddingCapturesUsageCost(t *testing.T) {
	r := &Registry{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return jsonResponse(200, `{"data":[{"index":0,"embedding":[0.1,0.2,0.3]}],"usage":{"prompt_tokens":50,"total_tokens":50,"cost":0.00077}}`), nil
	})}}
	p := Provider{
		ID: "openai-embedding", Protocol: "openai", BaseURL: DefaultOpenRouterBaseURL,
		Model: "qwen/qwen3-embedding-8b", Embedding: true, InputPerMillion: 0.01,
		managed: true, apiKey: "sk-or-test",
	}
	vecs, usage, err := r.EmbedProviderUsage(context.Background(), p, []string{"hello world"})
	if err != nil || len(vecs) != 1 {
		t.Fatalf("EmbedProviderUsage failed: vecs=%d err=%v", len(vecs), err)
	}
	if math.Abs(usage.Cost-0.00077) > 1e-12 || usage.CostEstimated {
		t.Fatalf("expected exact OpenRouter embedding cost 0.00077 (CostEstimated=false), got %+v", usage)
	}
}

func TestOpenRouterStreamingAndToolLoopsCaptureUsageCostAcrossProtocols(t *testing.T) {
	t.Run("anthropic-streaming", func(t *testing.T) {
		sse := strings.Join([]string{
			`event: message_start`,
			`data: {"type":"message_start","message":{"usage":{"input_tokens":100,"output_tokens":0}}}`,
			``,
			`event: content_block_start`,
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`,
			``,
			`event: message_delta`,
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":10,"cost":0.01234}}`,
			``,
			`event: message_stop`,
			`data: {"type":"message_stop"}`,
			``,
		}, "\n")
		r := &Registry{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sse)),
			}, nil
		})}}
		p := Provider{ID: "or-claude", Protocol: "anthropic", BaseURL: DefaultOpenRouterBaseURL, Model: "anthropic/claude-sonnet-4", InputPerMillion: 3, OutputPerMillion: 15, MaxOutput: 1024, managed: true, apiKey: "k"}
		got, err := r.GenerateProvider(context.Background(), p, "sys", "hi", GenerationMode{OnTextDelta: func(TextDelta) {}})
		if err != nil {
			t.Fatalf("err=%v", err)
		}
		if math.Abs(got.Cost-0.01234) > 1e-12 || got.CostEstimated {
			t.Fatalf("expected OpenRouter anthropic stream cost 0.01234, got %+v", got)
		}
	})

	t.Run("responses-tool-loop", func(t *testing.T) {
		round := 0
		r := &Registry{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			round++
			if round == 1 {
				return jsonResponse(200, `{"output":[{"type":"function_call","call_id":"c1","name":"lookup","arguments":"{}"}],"usage":{"input_tokens":100,"output_tokens":20,"cost":0.002}}`), nil
			}
			return jsonResponse(200, `{"output":[{"type":"message","content":[{"type":"output_text","text":"done"}]}],"usage":{"input_tokens":150,"output_tokens":30,"cost":0.0035}}`), nil
		})}}
		p := Provider{ID: "or-resp", Protocol: "responses", BaseURL: DefaultOpenRouterBaseURL, Model: "openai/gpt-5", InputPerMillion: 1, OutputPerMillion: 4, MaxOutput: 1024, managed: true, apiKey: "k"}
		got, err := r.GenerateProvider(context.Background(), p, "sys", "hi", GenerationMode{
			Tools: []ToolDef{{Name: "lookup", Description: "lookup"}},
			Execute: func(context.Context, ToolCall) (string, ToolTrace) {
				return `{"ok":true}`, ToolTrace{Tool: "lookup", Count: 1}
			},
		})
		if err != nil || got.Text != "done" {
			t.Fatalf("got=%+v err=%v", got, err)
		}
		if math.Abs(got.Cost-0.0055) > 1e-12 || got.CostEstimated {
			t.Fatalf("expected summed OpenRouter responses tool cost 0.0055, got %+v", got)
		}
	})

	t.Run("anthropic-tool-loop", func(t *testing.T) {
		round := 0
		r := &Registry{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			round++
			if round == 1 {
				return jsonResponse(200, `{"stop_reason":"tool_use","content":[{"type":"tool_use","id":"t1","name":"lookup","input":{}}],"usage":{"input_tokens":100,"output_tokens":20,"cost":0.004}}`), nil
			}
			return jsonResponse(200, `{"stop_reason":"end_turn","content":[{"type":"text","text":"final"}],"usage":{"input_tokens":120,"output_tokens":25,"cost":0.006}}`), nil
		})}}
		p := Provider{ID: "or-anth", Protocol: "anthropic", BaseURL: DefaultOpenRouterBaseURL, Model: "anthropic/claude-sonnet-4", InputPerMillion: 3, OutputPerMillion: 15, MaxOutput: 1024, managed: true, apiKey: "k"}
		got, err := r.GenerateProvider(context.Background(), p, "sys", "hi", GenerationMode{
			Tools: []ToolDef{{Name: "lookup", Description: "lookup"}},
			Execute: func(context.Context, ToolCall) (string, ToolTrace) {
				return `{"ok":true}`, ToolTrace{Tool: "lookup", Count: 1}
			},
		})
		if err != nil || got.Text != "final" {
			t.Fatalf("got=%+v err=%v", got, err)
		}
		if math.Abs(got.Cost-0.010) > 1e-12 || got.CostEstimated {
			t.Fatalf("expected summed OpenRouter anthropic tool cost 0.010, got %+v", got)
		}
	})

	t.Run("openai-tool-loop-partial-missing-cost-preserves-fallback-round", func(t *testing.T) {
		round := 0
		r := &Registry{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			round++
			if round == 1 {
				return jsonResponse(200, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"lookup","arguments":"{}"}}]}}],"usage":{"prompt_tokens":100,"completion_tokens":20,"cost":0.005}}`), nil
			}
			// Round 2 omits usage.cost; its estimated cost must be added rather than dropped.
			return jsonResponse(200, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":1000,"completion_tokens":500}}`), nil
		})}}
		p := Provider{ID: "or-chat", Protocol: "openai", BaseURL: DefaultOpenRouterBaseURL, Model: "openai/gpt-4o-mini", InputPerMillion: 1, OutputPerMillion: 2, MaxOutput: 1024, managed: true, apiKey: "k"}
		got, err := r.GenerateProvider(context.Background(), p, "sys", "hi", GenerationMode{
			Tools: []ToolDef{{Name: "lookup", Description: "lookup"}},
			Execute: func(context.Context, ToolCall) (string, ToolTrace) {
				return `{"ok":true}`, ToolTrace{Tool: "lookup", Count: 1}
			},
		})
		if err != nil || got.Text != "ok" {
			t.Fatalf("got=%+v err=%v", got, err)
		}
		want := 0.005 + (1000*1.0+500*2.0)/1e6 // 0.005 + 0.002 = 0.007
		if math.Abs(got.Cost-want) > 1e-12 || !got.CostEstimated {
			t.Fatalf("expected hybrid cost %.6f (CostEstimated=true), got %+v", want, got)
		}
	})
}

func TestGeminiMultimodalTokenEstimateAvoidsByteInflation(t *testing.T) {
	imgTokens := EstimateMultimodalTokens(EmbeddingInput{Modality: "image", MIMEType: "image/png", Data: make([]byte, 2<<20)})
	if imgTokens != 258 {
		t.Fatalf("expected 258 tokens for 2MB image, got %d", imgTokens)
	}
	audTokens := EstimateMultimodalTokens(EmbeddingInput{Modality: "audio", MIMEType: "audio/wav", Data: make([]byte, 160000)})
	if audTokens != 320 {
		t.Fatalf("expected 320 tokens for ~10s audio, got %d", audTokens)
	}
}

func TestSearchTargetPricingAndSSRFValidation(t *testing.T) {
	cloud := SearchTarget{config: SearchConfig{Provider: "brave", Local: false}}
	if cloud.QueryPrice() <= 0 {
		t.Fatalf("expected non-zero default cloud search price, got %v", cloud.QueryPrice())
	}
	local := SearchTarget{config: SearchConfig{Provider: "exa", Local: true}}
	if local.QueryPrice() != 0 {
		t.Fatalf("expected zero default local search price, got %v", local.QueryPrice())
	}
	custom := SearchTarget{config: SearchConfig{Provider: "exa", Local: true, QueryPriceUSD: 0.007}}
	if custom.QueryPrice() != 0.007 {
		t.Fatalf("expected explicit query price 0.007, got %v", custom.QueryPrice())
	}
	for _, blocked := range []string{"localhost", "foo.local", "box.lan", "169.254.169.254", "10.0.0.1"} {
		if !isBlockedCloudEndpoint(blocked) {
			t.Errorf("expected cloud endpoint %q blocked", blocked)
		}
	}
	// validConnection must reject cloud metadata IP 169.254.169.254 while allowing local Ollama on 127.0.0.1.
	if validConnection(Connection{BaseURL: "http://169.254.169.254/latest", Model: "m", InputPrice: 1}, "text") {
		t.Error("expected metadata IP rejected by validConnection")
	}
	if !validConnection(Connection{BaseURL: "http://127.0.0.1:11434/v1", Model: "m", InputPrice: 1}, "text") {
		t.Error("expected loopback Ollama endpoint allowed by validConnection")
	}
	// Verify JSON marshaling of SearchConfig includes query_usd.
	var decoded SearchConfig
	raw := fmt.Sprintf(`{"provider":"brave","base_url":"https://api.search.brave.com/res/v1/web/search","query_usd":0.003,"enabled":true}`)
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil || decoded.QueryPriceUSD != 0.003 {
		t.Fatalf("unexpected SearchConfig decode: %+v err=%v", decoded, err)
	}
	if !errors.Is(&ProviderError{HTTPStatus: 429}, &ProviderError{HTTPStatus: 429}) && !IsRateLimited(&ProviderError{HTTPStatus: 429}) {
		t.Fatal("rate limit helper broken")
	}
}
