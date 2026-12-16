package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMultiTurnToolLoopOpenAIPreservesReasoningAndRunsParallelBatch(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	callNum := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(400)
			return
		}
		mu.Lock()
		bodies = append(bodies, body)
		callNum++
		cur := callNum
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if cur == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"finish_reason": "tool_calls",
					"message": map[string]any{
						"role":              "assistant",
						"content":           "我先让司卷翻看原始邮件、让驿使查下 Gmail，稍等～",
						"reasoning_content": "Need both the original order email and fresh Gmail updates.",
						"tool_calls": []map[string]any{
							{
								"id":                "call_1",
								"type":              "function",
								"thought_signature": "sig_gemini_1",
								"function": map[string]any{
									"name":      "archivist_read_evidence",
									"arguments": `{"ref":"M1"}`,
								},
							},
							{
								"id":                "call_2",
								"type":              "function",
								"thought_signature": "sig_gemini_2",
								"function": map[string]any{
									"name":      "scout_check_gmail",
									"arguments": `{"query":"order","sync_now":true}`,
								},
							},
						},
					},
				}},
				"usage": map[string]any{"prompt_tokens": 100, "completion_tokens": 40},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"finish_reason": "stop",
				"message": map[string]any{
					"role":    "assistant",
					"content": `{"reply":"查到了，你的新订单昨天已由 DHL 发出。"}`,
				},
			}},
			"usage": map[string]any{"prompt_tokens": 180, "completion_tokens": 25},
		})
	}))
	defer srv.Close()

	reg := &Registry{
		HTTP: srv.Client(),
		Config: Configuration{
			Providers: []Provider{{
				ID:       "gemini",
				Protocol: "openai",
				BaseURL:  srv.URL,
				Model:    "gemini-2.5-pro",
				CostMode: "free",
			}},
		},
	}

	var inflight atomic.Int32
	var maxConcurrent atomic.Int32
	var progressMu sync.Mutex
	var progressEvents []ToolProgress

	mode := GenerationMode{
		Tools: []ToolDef{
			{Name: "archivist_read_evidence", Description: "read evidence"},
			{Name: "scout_check_gmail", Description: "check gmail"},
		},
		MaxRounds: 5,
		Execute: func(_ context.Context, call ToolCall) (string, ToolTrace) {
			cur := inflight.Add(1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(40 * time.Millisecond)
			inflight.Add(-1)
			if call.Name == "archivist_read_evidence" {
				return `{"body":"Item: widget accessory"}`, ToolTrace{Role: "archivist", Tool: call.Name, Summary: "翻看 1 份原文", Count: 1}
			}
			return `{"messages":1}`, ToolTrace{Role: "scout", Tool: call.Name, Summary: "实时拉取 Gmail 新入库 1 封", Count: 1}
		},
		OnProgress: func(p ToolProgress) {
			progressMu.Lock()
			progressEvents = append(progressEvents, p)
			progressMu.Unlock()
		},
	}

	p, _ := reg.Get("gemini")
	res, err := reg.GenerateProvider(context.Background(), p, "sys", "查下我的新订单", mode)
	if err != nil {
		t.Fatalf("GenerateProvider failed: %v", err)
	}
	if !strings.Contains(res.Text, "DHL") {
		t.Fatalf("unexpected final text: %q", res.Text)
	}
	if len(res.ToolTraces) != 2 || res.ToolTraces[0].Tool != "archivist_read_evidence" || res.ToolTraces[1].Tool != "scout_check_gmail" {
		t.Fatalf("expected deterministic ordered traces, got %+v", res.ToolTraces)
	}
	if maxConcurrent.Load() < 2 {
		t.Fatalf("expected parallel execution within round, maxConcurrent=%d", maxConcurrent.Load())
	}
	if len(progressEvents) != 2 || progressEvents[0].Phase != "calling" || !strings.Contains(progressEvents[0].Preamble, "司卷") || progressEvents[1].Phase != "done" {
		t.Fatalf("unexpected progress events: %+v", progressEvents)
	}
	if res.InputTokens != 280 || res.OutputTokens != 65 {
		t.Fatalf("expected summed usage tokens 280/65, got %d/%d", res.InputTokens, res.OutputTokens)
	}
	// Verify round 2 echoed reasoning_content and thought_signature verbatim.
	rawSecond, _ := json.Marshal(bodies[1])
	if !strings.Contains(string(rawSecond), "sig_gemini_1") || !strings.Contains(string(rawSecond), "Need both the original order email") {
		t.Fatalf("round 2 dropped reasoning_content or thought_signature: %s", string(rawSecond))
	}
}

func TestMultiTurnToolLoopResponsesPreservesReasoningItems(t *testing.T) {
	var secondReq string
	callNum := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := json.Marshal(r.URL.Path)
		_ = raw
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		callNum++
		if callNum == 2 {
			b, _ := json.Marshal(body)
			secondReq = string(b)
		}
		w.Header().Set("Content-Type", "application/json")
		if callNum == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"output": []map[string]any{
					{"type": "reasoning", "id": "rs_123", "encrypted_content": "enc_xyz"},
					{"type": "function_call", "call_id": "fc_1", "name": "archivist_search_sources", "arguments": `{"query":"widget"}`},
				},
				"usage": map[string]any{"input_tokens": 50, "output_tokens": 20},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"output": []map[string]any{
				{"type": "message", "content": []map[string]any{{"type": "output_text", "text": "已找到相关订单邮件。"}}},
			},
			"usage": map[string]any{"input_tokens": 90, "output_tokens": 15},
		})
	}))
	defer srv.Close()

	reg := &Registry{
		HTTP: srv.Client(),
		Config: Configuration{
			Providers: []Provider{{
				ID:       "resp",
				Protocol: "responses",
				BaseURL:  srv.URL,
				Model:    "gpt-5",
				CostMode: "free",
			}},
		},
	}
	p, _ := reg.Get("resp")
	res, err := reg.GenerateProvider(context.Background(), p, "sys", "找邮件", GenerationMode{
		Tools: []ToolDef{{Name: "archivist_search_sources", Description: "search sources"}},
		Execute: func(_ context.Context, call ToolCall) (string, ToolTrace) {
			return `{"hits":1}`, ToolTrace{Role: "archivist", Tool: call.Name, Summary: "全文搜到 1 份", Count: 1}
		},
	})
	if err != nil {
		t.Fatalf("responses tool loop failed: %v", err)
	}
	if res.Text != "已找到相关订单邮件。" || len(res.ToolTraces) != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if !strings.Contains(secondReq, "enc_xyz") || !strings.Contains(secondReq, "function_call_output") {
		t.Fatalf("responses round 2 did not preserve reasoning item or output: %s", secondReq)
	}
}

func TestMultiTurnToolLoopAnthropicPreservesThinkingAndCacheControl(t *testing.T) {
	var secondReq string
	callNum := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		callNum++
		if callNum == 2 {
			b, _ := json.Marshal(body)
			secondReq = string(b)
		}
		w.Header().Set("Content-Type", "application/json")
		if callNum == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"stop_reason": "tool_use",
				"content": []map[string]any{
					{"type": "thinking", "thinking": "Check schedule first.", "signature": "sig_claude_1"},
					{"type": "text", "text": "我让度支查一下你这周日程"},
					{"type": "tool_use", "id": "tu_1", "name": "butler_check_schedule", "input": map[string]any{"from": "2026-12-10"}},
				},
				"usage": map[string]any{"input_tokens": 60, "output_tokens": 25},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"stop_reason": "end_turn",
			"content": []map[string]any{
				{"type": "text", "text": "这周日程已核对完毕。"},
			},
			"usage": map[string]any{"input_tokens": 110, "output_tokens": 20},
		})
	}))
	defer srv.Close()

	reg := &Registry{
		HTTP: srv.Client(),
		Config: Configuration{
			Providers: []Provider{{
				ID:       "claude",
				Protocol: "anthropic",
				BaseURL:  srv.URL,
				Model:    "claude-sonnet-4-5",
				CostMode: "free",
			}},
		},
	}
	p, _ := reg.Get("claude")
	staticPrefix := strings.Repeat("stable-context-block ", 60)
	res, err := reg.GenerateProvider(context.Background(), p, "sys", staticPrefix+"\ndynamic-part", GenerationMode{
		CachePrefixBytes: len(staticPrefix),
		Tools:            []ToolDef{{Name: "butler_check_schedule", Description: "schedule"}},
		Execute: func(_ context.Context, call ToolCall) (string, ToolTrace) {
			return `{"conflicts":0}`, ToolTrace{Role: "butler", Tool: call.Name, Summary: "核对日程无冲突"}
		},
	})
	if err != nil {
		t.Fatalf("anthropic tool loop failed: %v", err)
	}
	if res.Text != "这周日程已核对完毕。" || len(res.ToolTraces) != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if !strings.Contains(secondReq, "sig_claude_1") || !strings.Contains(secondReq, "cache_control") || !strings.Contains(secondReq, "tool_result") {
		t.Fatalf("anthropic round 2 missing thinking signature, cache_control, or tool_result: %s", secondReq)
	}
}

func TestMultiTurnToolLoopStopsDuplicateCallStagnation(t *testing.T) {
	calls := 0
	var finalHadTools bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		calls++
		w.Header().Set("Content-Type", "application/json")
		if _, hasTools := body["tools"]; !hasTools {
			finalHadTools = false
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"finish_reason": "stop",
					"message":       map[string]any{"role": "assistant", "content": "已收尾作答。"},
				}},
			})
			return
		}
		finalHadTools = true
		// Keep requesting the exact same tool call repeatedly to trigger stagnation guard.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"finish_reason": "tool_calls",
				"message": map[string]any{
					"role": "assistant",
					"tool_calls": []map[string]any{{
						"id":       "dup",
						"type":     "function",
						"function": map[string]any{"name": "archivist_search_memories", "arguments": `{"query":"same"}`},
					}},
				},
			}},
		})
	}))
	defer srv.Close()

	execCount := 0
	reg := &Registry{
		HTTP: srv.Client(),
		Config: Configuration{
			Providers: []Provider{{
				ID:       "oai",
				Protocol: "openai",
				BaseURL:  srv.URL,
				Model:    "gpt-test",
				CostMode: "free",
			}},
		},
	}
	p, _ := reg.Get("oai")
	res, err := reg.GenerateProvider(context.Background(), p, "sys", "查一下", GenerationMode{
		MaxRounds: 10,
		Tools:     []ToolDef{{Name: "archivist_search_memories", Description: "search"}},
		Execute: func(_ context.Context, call ToolCall) (string, ToolTrace) {
			execCount++
			return `{"hits":0}`, ToolTrace{Role: "archivist", Tool: call.Name, Summary: "未命中"}
		},
	})
	if err != nil {
		t.Fatalf("stagnation wrapup failed: %v", err)
	}
	if res.Text != "已收尾作答。" {
		t.Fatalf("unexpected final text: %q", res.Text)
	}
	if execCount != 1 {
		t.Fatalf("expected duplicate tool call to be suppressed after first run, executed %d times", execCount)
	}
	if calls >= 6 {
		t.Fatalf("expected stagnation breaker to stop loop well before MaxRounds=10, got %d model calls", calls)
	}
	if finalHadTools {
		t.Fatalf("expected finalization call to omit tools")
	}
}

func TestMultiTurnToolLoopFallsBackOnRoundZeroUnsupportedHTTP400(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		calls++
		w.Header().Set("Content-Type", "application/json")
		if _, hasTools := body["tools"]; hasTools {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"tools not supported by this model"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"finish_reason": "stop",
				"message":       map[string]any{"role": "assistant", "content": "已降级普通回答。"},
			}},
		})
	}))
	defer srv.Close()

	reg := &Registry{
		HTTP: srv.Client(),
		Config: Configuration{
			Providers: []Provider{{
				ID:       "legacy",
				Protocol: "openai",
				BaseURL:  srv.URL,
				Model:    "legacy-chat",
				CostMode: "free",
			}},
		},
	}
	p, _ := reg.Get("legacy")
	res, err := reg.GenerateProvider(context.Background(), p, "sys", "你好", GenerationMode{
		Tools: []ToolDef{{Name: "archivist_read_evidence", Description: "read"}},
		Execute: func(_ context.Context, call ToolCall) (string, ToolTrace) {
			return `{}`, ToolTrace{Tool: call.Name}
		},
	})
	if err != nil {
		t.Fatalf("expected HTTP 400 fallback to succeed, got %v", err)
	}
	if res.Text != "已降级普通回答。" || calls != 2 {
		t.Fatalf("unexpected fallback result: text=%q calls=%d", res.Text, calls)
	}
}

func TestEmptyProviderResponseReportsFinishReason(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"finish_reason": "content_filter",
				"message":       map[string]any{"role": "assistant", "content": ""},
			}},
		})
	}))
	defer srv.Close()

	reg := &Registry{
		HTTP: srv.Client(),
		Config: Configuration{
			Providers: []Provider{{
				ID:       "filtered",
				Protocol: "openai",
				BaseURL:  srv.URL,
				Model:    "filter-test",
				CostMode: "free",
			}},
		},
	}
	p, _ := reg.Get("filtered")
	_, err := reg.GenerateProvider(context.Background(), p, "sys", "test", GenerationMode{})
	if err == nil || !strings.Contains(err.Error(), "finish_reason=content_filter") {
		t.Fatalf("expected finish_reason=content_filter diagnostic, got %v", err)
	}
}

func TestToolLoopStopsAfterTwoZeroHitStagnantRounds(t *testing.T) {
	var roundNum atomic.Int32
	var toolsOfferedOnRound3 atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		cur := roundNum.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if cur <= 2 {
			// Two consecutive distinct search queries that both return 0 hits.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"finish_reason": "tool_calls",
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{{
							"id":   "call_zero_" + string(rune('0'+cur)),
							"type": "function",
							"function": map[string]any{
								"name":      "archivist_search_memories",
								"arguments": `{"query":"A2A_` + string(rune('0'+cur)) + `"}`,
							},
						}},
					},
				}},
			})
			return
		}
		if _, hasTools := body["tools"]; hasTools {
			toolsOfferedOnRound3.Store(true)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"finish_reason": "stop",
				"message":       map[string]any{"role": "assistant", "content": `{"reply":"未找到 A2A，您刚才是不是指 AirAsia？"}`},
			}},
		})
	}))
	defer srv.Close()

	reg := &Registry{
		HTTP: srv.Client(),
		Config: Configuration{
			Providers: []Provider{{
				ID:       "gemini",
				Protocol: "openai",
				BaseURL:  srv.URL,
				Model:    "gemini-test",
				CostMode: "free",
			}},
		},
	}
	p, _ := reg.Get("gemini")
	res, err := reg.GenerateProvider(context.Background(), p, "sys", "我坐过A2A去哪里？", GenerationMode{
		Tools:     []ToolDef{{Name: "archivist_search_memories", Description: "search"}},
		MaxRounds: 6,
		Execute: func(_ context.Context, call ToolCall) (string, ToolTrace) {
			return `{"count":0,"items":[]}`, ToolTrace{Role: "archivist", Tool: call.Name, Summary: "检出 0 条相关记忆", Count: 0}
		},
	})
	if err != nil {
		t.Fatalf("GenerateProvider: %v", err)
	}
	if toolsOfferedOnRound3.Load() {
		t.Fatalf("expected stagnation breaker to stop offering tools after 2 zero-hit rounds")
	}
	if roundNum.Load() != 3 || len(res.ToolTraces) != 2 {
		t.Fatalf("expected 3 HTTP turns and 2 tool traces, got turns=%d traces=%d", roundNum.Load(), len(res.ToolTraces))
	}
}

func TestToolLoopCapsCumulativeToolBytes(t *testing.T) {
	var roundNum atomic.Int32
	var toolsOfferedOnRound3 atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		cur := roundNum.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if cur <= 2 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"finish_reason": "tool_calls",
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{{
							"id":   "call_big_" + string(rune('0'+cur)),
							"type": "function",
							"function": map[string]any{
								"name":      "archivist_search_sources",
								"arguments": `{"query":"q` + string(rune('0'+cur)) + `"}`,
							},
						}},
					},
				}},
			})
			return
		}
		if _, hasTools := body["tools"]; hasTools {
			toolsOfferedOnRound3.Store(true)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"finish_reason": "stop",
				"message":       map[string]any{"role": "assistant", "content": `{"reply":"已按预算上限直接汇总答复。"}`},
			}},
		})
	}))
	defer srv.Close()

	reg := &Registry{
		HTTP: srv.Client(),
		Config: Configuration{
			Providers: []Provider{{
				ID:       "gemini",
				Protocol: "openai",
				BaseURL:  srv.URL,
				Model:    "gemini-test",
				CostMode: "free",
			}},
		},
	}
	p, _ := reg.Get("gemini")
	bigPayload := `{"body":"` + strings.Repeat("x", MaxCumulativeToolBytes/2+500) + `"}`
	_, err := reg.GenerateProvider(context.Background(), p, "sys", "查档案", GenerationMode{
		Tools:     []ToolDef{{Name: "archivist_search_sources", Description: "search sources"}},
		MaxRounds: 6,
		Execute: func(_ context.Context, call ToolCall) (string, ToolTrace) {
			return bigPayload, ToolTrace{Role: "archivist", Tool: call.Name, Summary: "搜到 2 份原文", Count: 2}
		},
	})
	if err != nil {
		t.Fatalf("GenerateProvider: %v", err)
	}
	if toolsOfferedOnRound3.Load() {
		t.Fatalf("expected cumulative tool byte cap to stop offering tools on round 3")
	}
}

func TestToolLoopCapturesSanitizedReasonAndStripsReasonFromDedupKey(t *testing.T) {
	// Builtin web_search schema always requires reason alongside query.
	wsDef := WebSearchToolDef("search", "query", "reason")
	reqFields, _ := wsDef.Parameters["required"].([]string)
	hasReasonReq := false
	for _, f := range reqFields {
		if f == "reason" {
			hasReasonReq = true
		}
	}
	if !hasReasonReq {
		t.Fatalf("expected web_search tool schema to require reason, got %+v", wsDef.Parameters)
	}

	// Dedup key must ignore reason wording and key order so rephrasing reason cannot bypass duplicate protection.
	k1 := normalizeToolCallKey("archivist_search_memories", json.RawMessage(`{"query":"AirAsia","limit":10,"reason":"首次检索"}`))
	k2 := normalizeToolCallKey("archivist_search_memories", json.RawMessage(`{"reason":"换个理由再搜一次","limit":10,"query":"AirAsia"}`))
	k3 := normalizeToolCallKey("archivist_search_memories", json.RawMessage(`{"query":"AirAsia","limit":10}`))
	if k1 != k2 || k1 != k3 {
		t.Fatalf("expected identical dedup keys ignoring reason, got k1=%q k2=%q k3=%q", k1, k2, k3)
	}

	var roundNum atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := roundNum.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch cur {
		case 1:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"finish_reason": "tool_calls",
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{
							{
								"id":   "c1",
								"type": "function",
								"function": map[string]any{
									"name":      "archivist_search_memories",
									"arguments": `{"query":"AirAsia","reason":"核对用户历史亚航记录 550e8400-e29b-41d4-a716-446655440000"}`,
								},
							},
							{
								"id":   "c2",
								"type": "function",
								"function": map[string]any{
									"name":      "butler_check_context",
									"arguments": `{}`,
								},
							},
						},
					},
				}},
			})
		case 2:
			// Repeat same archivist_search_memories query with a different reason wording -> must be deduped!
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"finish_reason": "tool_calls",
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{{
							"id":   "c3",
							"type": "function",
							"function": map[string]any{
								"name":      "archivist_search_memories",
								"arguments": `{"query":"AirAsia","reason":"换个理由再查一遍"}`,
							},
						}},
					},
				}},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"finish_reason": "stop",
					"message":       map[string]any{"role": "assistant", "content": "已整理完毕。"},
				}},
			})
		}
	}))
	defer srv.Close()

	reg := &Registry{
		HTTP: srv.Client(),
		Config: Configuration{
			Providers: []Provider{{
				ID:       "oai",
				Protocol: "openai",
				BaseURL:  srv.URL,
				Model:    "gpt-test",
				CostMode: "free",
			}},
		},
	}
	var searchExecCount atomic.Int32
	var contextExecCount atomic.Int32
	var callingReasons []string
	var progMu sync.Mutex

	p, _ := reg.Get("oai")
	res, err := reg.GenerateProvider(context.Background(), p, "sys", "查亚航", GenerationMode{
		MaxRounds: 5,
		Tools: []ToolDef{
			{Name: "archivist_search_memories", Description: "search"},
			{Name: "butler_check_context", Description: "context"},
		},
		Execute: func(_ context.Context, call ToolCall) (string, ToolTrace) {
			if call.Name == "archivist_search_memories" {
				searchExecCount.Add(1)
				return `{"count":1}`, ToolTrace{Role: "archivist", Tool: call.Name, Summary: "检出 1 条", Count: 1}
			}
			contextExecCount.Add(1)
			return `{"signals":0}`, ToolTrace{Role: "butler", Tool: call.Name, Summary: "查看现场"}
		},
		OnProgress: func(ev ToolProgress) {
			if ev.Phase == "calling" {
				progMu.Lock()
				for _, c := range ev.Calls {
					callingReasons = append(callingReasons, c.Reason)
				}
				progMu.Unlock()
			}
		},
	})
	if err != nil {
		t.Fatalf("GenerateProvider failed: %v", err)
	}
	if searchExecCount.Load() != 1 {
		t.Fatalf("expected duplicate search with different reason to execute once, got %d", searchExecCount.Load())
	}
	if contextExecCount.Load() != 1 {
		t.Fatalf("expected omitted reason to remain soft-enforced (not blocked), got contextExecCount=%d", contextExecCount.Load())
	}
	if len(res.ToolTraces) != 3 {
		t.Fatalf("expected 3 tool traces (2 executed + 1 dup skipped), got %+v", res.ToolTraces)
	}
	if !strings.Contains(res.ToolTraces[0].Reason, "核对用户历史亚航记录") || strings.Contains(res.ToolTraces[0].Reason, "550e8400") {
		t.Fatalf("expected sanitized reason without raw UUID, got %q", res.ToolTraces[0].Reason)
	}
	if res.ToolTraces[1].Reason != "" {
		t.Fatalf("expected empty reason when omitted, got %q", res.ToolTraces[1].Reason)
	}
	if res.ToolTraces[2].Summary != "跳过重复查询" || res.ToolTraces[2].Reason != "换个理由再查一遍" {
		t.Fatalf("expected duplicate trace to preserve reason note, got %+v", res.ToolTraces[2])
	}
	if len(callingReasons) < 1 || !strings.Contains(callingReasons[0], "核对用户历史亚航记录") {
		t.Fatalf("expected calling progress to include reason, got %+v", callingReasons)
	}
}

func TestToolLoopUsesSuppliedNotices(t *testing.T) {
	directives := ToolDirectives{DuplicateNotice: "duplicate", EmptySearchNotice: "\nempty", NearLimitNotice: "\nlimit"}
	payload := strings.Repeat("x", MaxCumulativeToolBytes)
	rt := (&Registry{}).newToolLoopRuntime(GenerationMode{
		ToolDirectives: directives,
		Execute: func(_ context.Context, call ToolCall) (string, ToolTrace) {
			if call.Name == "large" {
				return payload, ToolTrace{Count: 1}
			}
			return "[]", ToolTrace{}
		},
	})
	for round, tc := range []struct{ tool, want string }{
		{"search", "[]" + directives.EmptySearchNotice},
		{"search", directives.DuplicateNotice},
		{"large", payload + directives.NearLimitNotice},
	} {
		got := rt.executeBatch(t.Context(), round, "", []ToolCall{{Name: tc.tool}})
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("incorrect tool response for round %d", round)
		}
	}
}
