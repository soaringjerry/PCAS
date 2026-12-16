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
			targets, err := reg.SearchTargets("")
			if err != nil || len(targets) != 1 {
				t.Fatal(err)
			}
			hits, err := reg.WebSearchProvider(t.Context(), targets[0], "PCAS test", 3)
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
