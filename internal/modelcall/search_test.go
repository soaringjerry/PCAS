package modelcall

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
)

type searchJournal struct{ count atomic.Int32 }

func (j *searchJournal) Begin(_ context.Context, r DirectRequest) (DirectCall, error) {
	if r.Operation != "web_search" || (r.Function != "probe" && (r.ExecutionID != "exec" || r.RootExecutionID != "root")) {
		return DirectCall{}, memory.ErrInvalid
	}
	return DirectCall{InvocationID: memory.NewID()}, nil
}
func (j *searchJournal) Finish(_ context.Context, _ DirectRequest, _ DirectCall, usage ai.Result, _ error) error {
	if usage.DurationMS == nil {
		return memory.ErrInvalid
	}
	j.count.Add(1)
	return nil
}

func TestMultiSearchProvidersParallelDedupFallbackAndDelete(t *testing.T) {
	var hitsA, hitsB, hitsC int
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitsA++
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"results":[{"title":"Shared News","url":"https://news.test/1/","highlights":["Exa highlight A"]},{"title":"Exa Only","url":"https://news.test/exa","text":"Exa text"}]}`)
	}))
	defer srvA.Close()

	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitsB++
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"results":[{"title":"Shared News Dup","url":"https://news.test/1","excerpts":["Parallel dup"]},{"title":"Parallel Only","url":"https://news.test/par","excerpts":["Parallel exclusive"]}]}`)
	}))
	defer srvB.Close()

	srvFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srvFail.Close()

	srvC := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitsC++
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"results":[{"title":"Fallback Tavily","url":"https://news.test/fb","content":"Fallback snippet"}]}`)
	}))
	defer srvC.Close()

	path := filepath.Join(t.TempDir(), "model-api.json")
	reg := &ai.Registry{SettingsPath: path, HTTP: srvA.Client()}

	// Add 2 concurrent enabled providers (Exa + Parallel).
	st, err := reg.UpsertSearchProvider(ai.SearchConfig{Provider: "exa", Name: "Exa", BaseURL: srvA.URL, APIKey: "k1", Local: true, Enabled: true})
	if err != nil || len(st.Providers) != 1 || st.ActiveCount != 1 {
		t.Fatalf("upsert exa failed: %+v err=%v", st, err)
	}
	st, err = reg.UpsertSearchProvider(ai.SearchConfig{Provider: "parallel", Name: "Parallel", BaseURL: srvB.URL, APIKey: "k2", Local: true, Enabled: true})
	if err != nil || len(st.Providers) != 2 || st.ActiveCount != 2 {
		t.Fatalf("upsert parallel failed: %+v err=%v", st, err)
	}

	// Parallel fan-out merges & deduplicates by normalized URL.
	journal := &searchJournal{}
	gw := probeGateway(reg).WithDirectCalls(reg, journal)
	hits, err := gw.CallWebSearch(context.Background(), "owner", "exec", "root", "web_search", "today news", 5)
	if err != nil {
		t.Fatalf("multi WebSearch error: %v", err)
	}
	if hitsA != 1 || hitsB != 1 || len(hits) != 3 {
		t.Fatalf("expected fanout hitsA=1 hitsB=1 len=3, got hitsA=%d hitsB=%d hits=%+v", hitsA, hitsB, hits)
	}
	if hits[0].Source != "Exa" || hits[0].Snippet != "Exa highlight A" || hits[2].Source != "Parallel" {
		t.Fatalf("unexpected merged hits attribution/snippets: %+v", hits)
	}

	// Per-provider test targets only one saved ID.
	pHits, err := gw.ProbeWebSearch(context.Background(), "owner", st.Providers[1].ID, "check")
	if err != nil || len(pHits) != 2 || pHits[0].Source != "Parallel" {
		t.Fatalf("ProbeWebSearch failed: hits=%+v err=%v", pHits, err)
	}

	// Delete both, then add 2 failing top providers + 1 healthy fallback (#3) to verify fallback chain.
	for _, item := range st.Providers {
		if _, err := reg.DeleteSearchProvider(item.ID); err != nil {
			t.Fatalf("DeleteSearchProvider(%s): %v", item.ID, err)
		}
	}
	if reg.HasExternalWebSearch() {
		t.Fatal("expected HasExternalWebSearch=false after deleting all providers")
	}
	_, _ = reg.UpsertSearchProvider(ai.SearchConfig{Provider: "exa", Name: "Fail1", BaseURL: srvFail.URL, APIKey: "k", Local: true, Enabled: true})
	_, _ = reg.UpsertSearchProvider(ai.SearchConfig{Provider: "parallel", Name: "Fail2", BaseURL: srvFail.URL, APIKey: "k", Local: true, Enabled: true})
	_, _ = reg.UpsertSearchProvider(ai.SearchConfig{Provider: "tavily", Name: "BackupTavily", BaseURL: srvC.URL, APIKey: "k", Local: true, Enabled: true})

	fbHits, err := gw.CallWebSearch(context.Background(), "owner", "exec", "root", "web_search", "fallback query", 3)
	if err != nil || hitsC != 1 || len(fbHits) != 1 || fbHits[0].Source != "BackupTavily" {
		t.Fatalf("fallback search failed: hitsC=%d hits=%+v err=%v", hitsC, fbHits, err)
	}
	if journal.count.Load() != 6 {
		t.Fatalf("expected two providers, one probe and three fallback attempts, got %d", journal.count.Load())
	}
}

func TestGenerateProviderExecutesExternalWebSearchToolAcrossProtocols(t *testing.T) {
	searchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"results":[{"title":"Breaking News 2026","url":"https://example.test/news","highlights":["Live headline from Exa"]}]}`)
	}))
	defer searchSrv.Close()

	generate := func(reg *ai.Registry, provider ai.Provider, prompt string) (*PaidResult, error) {
		reg.Config.Providers = []ai.Provider{provider}
		req := baseGatewayReq(provider.ID, "secretary")
		req.ModelInput, req.Search = prompt, true
		return probeGateway(reg).Call(t.Context(), req)
	}
	setupReg := func(t *testing.T, client *http.Client) *ai.Registry {
		t.Helper()
		reg := &ai.Registry{SettingsPath: filepath.Join(t.TempDir(), "model-api.json"), HTTP: client}
		if _, err := reg.UpsertSearchProvider(ai.SearchConfig{
			Provider: "exa",
			Name:     "Exa",
			BaseURL:  searchSrv.URL,
			APIKey:   "exa-key",
			Local:    true,
			Enabled:  true,
		}); err != nil {
			t.Fatal(err)
		}
		return reg
	}

	t.Run("openai-chat-gemini-tool-loop", func(t *testing.T) {
		round := 0
		llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			round++
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.Header().Set("Content-Type", "application/json")
			if round == 1 {
				if body["tools"] == nil {
					t.Errorf("expected tools on round 1")
				}
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"tc_1","type":"function","extra_content":{"google":{"thought_signature":"sig-abc-123"}},"function":{"name":"web_search","arguments":"{\"query\":\"today news 2026\"}"}}]}}],"usage":{"prompt_tokens":100,"completion_tokens":20}}`)
				return
			}
			raw, _ := json.Marshal(body["messages"])
			if !strings.Contains(string(raw), "Live headline from Exa") {
				t.Errorf("expected search snippet in round 2 messages, got %s", raw)
			}
			if !strings.Contains(string(raw), "sig-abc-123") {
				t.Errorf("expected Gemini extra_content thought_signature preserved in round 2 messages, got %s", raw)
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"Today's headline: Live headline from Exa"}}],"usage":{"prompt_tokens":220,"completion_tokens":35}}`)
		}))
		defer llmSrv.Close()

		reg := setupReg(t, llmSrv.Client())
		// Even when a Gemini-style provider sets Search:true on an OpenAI-compat endpoint,
		// configured external web search tool loop must run.
		gemini := ai.Provider{ID: "gemini-4-neon", Protocol: "openai", BaseURL: llmSrv.URL, Model: "gemini-4-neon", Search: true, InputPerMillion: 1, OutputPerMillion: 4}
		got, err := generate(reg, gemini, "search today news")
		if err != nil {
			t.Fatalf("GenerateProvider failed: %v", err)
		}
		if round != 2 || !strings.Contains(got.Output, "Live headline from Exa") {
			t.Fatalf("unexpected tool loop result: round=%d got=%+v", round, got)
		}
		if len(got.Searches) != 1 || got.Searches[0] != "today news 2026" {
			t.Fatalf("expected Searches recorded, got %+v", got.Searches)
		}
		if got.InputTokens != 320 || got.OutputTokens != 55 {
			t.Fatalf("expected summed tokens across rounds (320/55), got %d/%d", got.InputTokens, got.OutputTokens)
		}
	})

	t.Run("anthropic-tool-loop", func(t *testing.T) {
		round := 0
		llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			round++
			w.Header().Set("Content-Type", "application/json")
			if round == 1 {
				fmt.Fprint(w, `{"content":[{"type":"tool_use","id":"toolu_1","name":"web_search","input":{"query":"anthropic live query"}}],"usage":{"input_tokens":80,"output_tokens":15}}`)
				return
			}
			fmt.Fprint(w, `{"content":[{"type":"text","text":"Claude grounded answer"}],"usage":{"input_tokens":150,"output_tokens":25}}`)
		}))
		defer llmSrv.Close()

		reg := setupReg(t, llmSrv.Client())
		claude := ai.Provider{ID: "claude", Protocol: "anthropic", BaseURL: llmSrv.URL, Model: "claude-sonnet-4-5", InputPerMillion: 21, OutputPerMillion: 105}
		if err := reg.CheckGeneration(claude, ai.GenerationMode{Search: true}); err != nil {
			t.Fatalf("CheckGeneration should allow search via external provider: %v", err)
		}
		got, err := generate(reg, claude, "latest news")
		if err != nil || round != 2 || got.Output != "Claude grounded answer" || len(got.Searches) != 1 {
			t.Fatalf("unexpected anthropic search loop: round=%d got=%+v err=%v", round, got, err)
		}
	})

	t.Run("openai-tool-unsupported-400-graceful-fallback", func(t *testing.T) {
		calls := 0
		llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["tools"] != nil {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"error":"tools not supported"}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"choices":[{"message":{"content":"Fallback plain answer"}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
		}))
		defer llmSrv.Close()

		reg := setupReg(t, llmSrv.Client())
		p := ai.Provider{ID: "legacy-proxy", Protocol: "openai", BaseURL: llmSrv.URL, Model: "legacy-chat"}
		got, err := generate(reg, p, "hello")
		if err != nil || calls != 2 || got.Output != "Fallback plain answer" {
			t.Fatalf("expected graceful fallback on HTTP 400 tools rejection: calls=%d got=%+v err=%v", calls, got, err)
		}
	})
}
