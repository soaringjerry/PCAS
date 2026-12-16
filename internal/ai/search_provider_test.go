package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestSearchConfigPersistenceKeyPreservationAndSSRFBoundary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "model-api.json")
	r := &Registry{SettingsPath: path}

	// Rejects private/loopback URL for cloud provider.
	if _, err := r.SaveSearchConfig(SearchConfig{
		Provider: "tavily",
		BaseURL:  "http://127.0.0.1:8080/search",
		APIKey:   "tvly-secret",
		Enabled:  true,
	}); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("expected SSRF rejection for cloud loopback URL, got %v", err)
	}

	// Rejects enabled cloud search without API key.
	if _, err := r.SaveSearchConfig(SearchConfig{
		Provider: "tavily",
		BaseURL:  "https://api.tavily.com/search",
		Enabled:  true,
	}); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("expected error when enabling cloud search without API key, got %v", err)
	}

	// Saves cloud search config with 0600 permissions and redacts secret in status.
	st, err := r.SaveSearchConfig(SearchConfig{
		Provider: "bocha",
		BaseURL:  "https://api.bochaai.com/v1/web-search",
		APIKey:   "bocha-secret-123",
		Enabled:  true,
	})
	if err != nil || !st.Enabled || !st.KeyConfigured || st.Provider != "bocha" {
		t.Fatalf("unexpected saved status: %+v err=%v", st, err)
	}
	encoded, _ := json.Marshal(st)
	if strings.Contains(string(encoded), "bocha-secret-123") || strings.Contains(string(encoded), "api_key") {
		t.Fatalf("search status leaked credential: %s", encoded)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("settings file mode must be 0600, got %v err=%v", info, err)
	}

	// Updating with blank API key on same provider+URL preserves secret.
	st2, err := r.SaveSearchConfig(SearchConfig{
		Provider: "bocha",
		Name:     "博查主力",
		BaseURL:  "https://api.bochaai.com/v1/web-search",
		Enabled:  true,
	})
	if err != nil || !st2.KeyConfigured || st2.Name != "博查主力" {
		t.Fatalf("blank key did not preserve existing search secret: %+v err=%v", st2, err)
	}

	// Default URL/Name auto-fill for Parallel Search.
	stParallel, err := r.SaveSearchConfig(SearchConfig{
		Provider: "parallel",
		APIKey:   "parallel-secret-xyz",
		Enabled:  true,
	})
	if err != nil || stParallel.Name != "Parallel Search" || stParallel.BaseURL != "https://api.parallel.ai/v1/search" || !stParallel.KeyConfigured {
		t.Fatalf("unexpected Parallel default status: %+v err=%v", stParallel, err)
	}

	// Local SearXNG allows loopback URL and no API key.
	stLocal, err := r.SaveSearchConfig(SearchConfig{
		Provider: "searxng",
		BaseURL:  "http://127.0.0.1:8080/search",
		Enabled:  true,
	})
	if err != nil || !stLocal.Local || !stLocal.Enabled || !stLocal.KeyConfigured {
		t.Fatalf("local SearXNG should be accepted without API key: %+v err=%v", stLocal, err)
	}
}

func TestWebSearchProtocolsAndNormalization(t *testing.T) {
	cases := []struct {
		provider   string
		wantMethod string
		wantHeader string
		wantHdrVal string
		response   string
		wantTitle  string
		wantURL    string
	}{
		{
			provider:   "tavily",
			wantMethod: http.MethodPost,
			response:   `{"results":[{"title":"Tavily Hit","url":"https://example.test/t","content":"tavily snippet"}]}`,
			wantTitle:  "Tavily Hit",
			wantURL:    "https://example.test/t",
		},
		{
			provider:   "parallel",
			wantMethod: http.MethodPost,
			wantHeader: "x-api-key",
			wantHdrVal: "test-key",
			response:   `{"search_id":"search_123","results":[{"title":"Parallel Hit","url":"https://example.test/p","publish_date":"2026-01-01","excerpts":["first dense excerpt","second excerpt"]}]}`,
			wantTitle:  "Parallel Hit",
			wantURL:    "https://example.test/p",
		},
		{
			provider:   "brave",
			wantMethod: http.MethodGet,
			wantHeader: "X-Subscription-Token",
			wantHdrVal: "test-key",
			response:   `{"web":{"results":[{"title":"Brave Hit","url":"https://example.test/b","description":"brave desc"}]}}`,
			wantTitle:  "Brave Hit",
			wantURL:    "https://example.test/b",
		},
		{
			provider:   "serper",
			wantMethod: http.MethodPost,
			wantHeader: "X-API-KEY",
			wantHdrVal: "test-key",
			response:   `{"organic":[{"title":"Serper Hit","link":"https://example.test/s","snippet":"serper snip"}]}`,
			wantTitle:  "Serper Hit",
			wantURL:    "https://example.test/s",
		},
		{
			provider:   "bocha",
			wantMethod: http.MethodPost,
			wantHeader: "Authorization",
			wantHdrVal: "Bearer test-key",
			response:   `{"data":{"webPages":{"value":[{"name":"Bocha Hit","url":"https://example.test/bc","summary":"bocha sum"}]}}}`,
			wantTitle:  "Bocha Hit",
			wantURL:    "https://example.test/bc",
		},
		{
			provider:   "exa",
			wantMethod: http.MethodPost,
			wantHeader: "x-api-key",
			wantHdrVal: "test-key",
			response:   `{"results":[{"title":"Exa Hit","url":"https://example.test/e","text":"exa text"}]}`,
			wantTitle:  "Exa Hit",
			wantURL:    "https://example.test/e",
		},
		{
			provider:   "jina",
			wantMethod: http.MethodGet,
			wantHeader: "Authorization",
			wantHdrVal: "Bearer test-key",
			response:   `{"data":[{"title":"Jina Hit","url":"https://example.test/j","description":"jina desc"}]}`,
			wantTitle:  "Jina Hit",
			wantURL:    "https://example.test/j",
		},
		{
			provider:   "searxng",
			wantMethod: http.MethodGet,
			response:   `{"results":[{"title":"SearXNG Hit","url":"https://example.test/x","content":"searx content"}]}`,
			wantTitle:  "SearXNG Hit",
			wantURL:    "https://example.test/x",
		},
	}

	for _, tc := range cases {
		t.Run(tc.provider, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != tc.wantMethod {
					t.Errorf("method=%s want %s", r.Method, tc.wantMethod)
				}
				if tc.wantHeader != "" && r.Header.Get(tc.wantHeader) != tc.wantHdrVal {
					t.Errorf("header %s=%q want %q", tc.wantHeader, r.Header.Get(tc.wantHeader), tc.wantHdrVal)
				}
				if tc.provider == "parallel" {
					var reqBody struct {
						Objective        string   `json:"objective"`
						SearchQueries    []string `json:"search_queries"`
						AdvancedSettings struct {
							MaxResults int `json:"max_results"`
						} `json:"advanced_settings"`
					}
					if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
						t.Errorf("decode parallel request: %v", err)
					} else if reqBody.Objective != "PCAS test" || len(reqBody.SearchQueries) != 1 || reqBody.SearchQueries[0] != "PCAS test" || reqBody.AdvancedSettings.MaxResults != 3 {
						t.Errorf("unexpected parallel payload: %+v", reqBody)
					}
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, tc.response)
			}))
			defer srv.Close()

			path := filepath.Join(t.TempDir(), "model-api.json")
			reg := &Registry{SettingsPath: path, HTTP: srv.Client()}
			if _, err := reg.SaveSearchConfig(SearchConfig{
				Provider: tc.provider,
				BaseURL:  srv.URL + "/search",
				APIKey:   "test-key",
				Local:    true,
				Enabled:  true,
			}); err != nil {
				t.Fatal(err)
			}
			hits, err := reg.WebSearch(context.Background(), "PCAS test", 3)
			if err != nil || len(hits) != 1 || hits[0].Title != tc.wantTitle || hits[0].URL != tc.wantURL {
				t.Fatalf("unexpected hits=%+v err=%v", hits, err)
			}
			if tc.provider == "parallel" && hits[0].Snippet != "first dense excerpt\nsecond excerpt" {
				t.Fatalf("unexpected parallel excerpts join: %q", hits[0].Snippet)
			}
		})
	}
}

func TestSearchCapableHTTPProviderSupportsSearchMode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"Perplexity live answer"}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
	}))
	defer srv.Close()

	reg := &Registry{HTTP: srv.Client()}
	perplexity := Provider{ID: "perplexity-sonar", Protocol: "openai", BaseURL: srv.URL, Model: "sonar", Search: true, InputPerMillion: 7, OutputPerMillion: 7}
	got, err := reg.GenerateProvider(context.Background(), perplexity, "sys", "latest news", GenerationMode{Search: true})
	if err != nil || got.Text != "Perplexity live answer" {
		t.Fatalf("search-capable provider failed GenerationMode{Search:true}: %+v err=%v", got, err)
	}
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
	reg := &Registry{SettingsPath: path, HTTP: srvA.Client()}

	// Add 2 concurrent enabled providers (Exa + Parallel).
	st, err := reg.UpsertSearchProvider(SearchConfig{Provider: "exa", Name: "Exa", BaseURL: srvA.URL, APIKey: "k1", Local: true, Enabled: true})
	if err != nil || len(st.Providers) != 1 || st.ActiveCount != 1 {
		t.Fatalf("upsert exa failed: %+v err=%v", st, err)
	}
	st, err = reg.UpsertSearchProvider(SearchConfig{Provider: "parallel", Name: "Parallel", BaseURL: srvB.URL, APIKey: "k2", Local: true, Enabled: true})
	if err != nil || len(st.Providers) != 2 || st.ActiveCount != 2 {
		t.Fatalf("upsert parallel failed: %+v err=%v", st, err)
	}

	// Parallel fan-out merges & deduplicates by normalized URL.
	hits, err := reg.WebSearch(context.Background(), "today news", 5)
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
	pHits, pName, _, err := reg.TestSearchProvider(context.Background(), st.Providers[1].ID, "check", 3)
	if err != nil || pName != "Parallel" || len(pHits) != 2 {
		t.Fatalf("TestSearchProvider failed: name=%q hits=%+v err=%v", pName, pHits, err)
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
	_, _ = reg.UpsertSearchProvider(SearchConfig{Provider: "exa", Name: "Fail1", BaseURL: srvFail.URL, APIKey: "k", Local: true, Enabled: true})
	_, _ = reg.UpsertSearchProvider(SearchConfig{Provider: "parallel", Name: "Fail2", BaseURL: srvFail.URL, APIKey: "k", Local: true, Enabled: true})
	_, _ = reg.UpsertSearchProvider(SearchConfig{Provider: "tavily", Name: "BackupTavily", BaseURL: srvC.URL, APIKey: "k", Local: true, Enabled: true})

	fbHits, err := reg.WebSearch(context.Background(), "fallback query", 3)
	if err != nil || hitsC != 1 || len(fbHits) != 1 || fbHits[0].Source != "BackupTavily" {
		t.Fatalf("fallback search failed: hitsC=%d hits=%+v err=%v", hitsC, fbHits, err)
	}
}

func TestGenerateProviderExecutesExternalWebSearchToolAcrossProtocols(t *testing.T) {
	searchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"results":[{"title":"Breaking News 2026","url":"https://example.test/news","highlights":["Live headline from Exa"]}]}`)
	}))
	defer searchSrv.Close()

	setupReg := func(t *testing.T, client *http.Client) *Registry {
		t.Helper()
		reg := &Registry{SettingsPath: filepath.Join(t.TempDir(), "model-api.json"), HTTP: client}
		if _, err := reg.UpsertSearchProvider(SearchConfig{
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
		gemini := Provider{ID: "gemini-4-neon", Protocol: "openai", BaseURL: llmSrv.URL, Model: "gemini-4-neon", Search: true, InputPerMillion: 1, OutputPerMillion: 4}
		got, err := reg.GenerateProvider(context.Background(), gemini, "sys", "search today news", GenerationMode{Search: true})
		if err != nil {
			t.Fatalf("GenerateProvider failed: %v", err)
		}
		if round != 2 || !strings.Contains(got.Text, "Live headline from Exa") {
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
		claude := Provider{ID: "claude", Protocol: "anthropic", BaseURL: llmSrv.URL, Model: "claude-sonnet-4-5", InputPerMillion: 21, OutputPerMillion: 105}
		if err := reg.CheckGeneration(claude, GenerationMode{Search: true}); err != nil {
			t.Fatalf("CheckGeneration should allow search via external provider: %v", err)
		}
		got, err := reg.GenerateProvider(context.Background(), claude, "sys", "latest news", GenerationMode{Search: true})
		if err != nil || round != 2 || got.Text != "Claude grounded answer" || len(got.Searches) != 1 {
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
		p := Provider{ID: "legacy-proxy", Protocol: "openai", BaseURL: llmSrv.URL, Model: "legacy-chat"}
		got, err := reg.GenerateProvider(context.Background(), p, "sys", "hello", GenerationMode{Search: true})
		if err != nil || calls != 2 || got.Text != "Fallback plain answer" {
			t.Fatalf("expected graceful fallback on HTTP 400 tools rejection: calls=%d got=%+v err=%v", calls, got, err)
		}
	})
}

func TestSearchBlocksMetadataEvenForLocalProviders(t *testing.T) {
	for _, host := range []string{"0.1.2.3", "169.254.1.2", "metadata.google.internal", "100.64.2.1", "224.0.0.1", "[64:ff9b::7f00:1]", "[fe80::1]", "[fd00:ec2::254]"} {
		for _, local := range []bool{false, true} {
			if validSearchConfig(SearchConfig{Provider: "custom", BaseURL: "http://" + host, Local: local}) {
				t.Fatalf("allowed %s local=%v", host, local)
			}
		}
	}
}

func TestSearchGuardAppliesWithRegistryClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/private", http.StatusTemporaryRedirect)
			return
		}
		t.Error("unexpected request", r.URL.Path)
	}))
	defer srv.Close()
	reg := Registry{HTTP: srv.Client()}
	for _, cfg := range []SearchConfig{{Provider: "custom", BaseURL: srv.URL}, {Provider: "custom", BaseURL: srv.URL + "/redirect", Local: true}} {
		if _, err := reg.runWebSearch(t.Context(), cfg, "test", 1); err == nil {
			t.Fatal("expected blocked request")
		}
	}
}
