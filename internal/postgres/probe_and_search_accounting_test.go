package postgres

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestModelCallProbesAndSearchRecordEveryAttemptAndRespectDailyBudget(t *testing.T) {
	ctx, s, scope := t.Context(), testStore(t), owner()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/chat/completions":
			fmt.Fprint(w, `{"choices":[{"message":{"content":"OK"}}],"usage":{"prompt_tokens":8,"completion_tokens":2}}`)
		case "/embeddings":
			fmt.Fprint(w, `{"data":[{"index":0,"embedding":[0.1,0.2]}],"usage":{"prompt_tokens":4}}`)
		case "/audio/transcriptions":
			fmt.Fprint(w, `{"text":""}`)
		case "/api/alpha/decisions":
			fmt.Fprint(w, `{"answers":{"M1":{"choice":"keep","probabilities":{"drop":0.1,"keep":0.8,"open":0.1}}},"usage":{"input_tokens":5,"output_tokens":0,"cost":0.0001}}`)
		case "/search":
			fmt.Fprint(w, `{"results":[]}`)
		case "/busy":
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			t.Errorf("unexpected upstream path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	reg := &ai.Registry{HTTP: server.Client(), SettingsPath: filepath.Join(t.TempDir(), "settings.json"), Config: ai.Configuration{
		Transcription: "audio", Providers: []ai.Provider{
			{ID: "chat", Protocol: "openai", Model: "chat", BaseURL: server.URL, InputPerMillion: 1, OutputPerMillion: 2},
			{ID: "vector", Protocol: "openai", Model: "vector", BaseURL: server.URL, Embedding: true, InputPerMillion: 1},
			{ID: "audio", Protocol: "openai", Model: "audio", BaseURL: server.URL, Transcription: true, AudioPerMinute: 0.06},
		},
	}}
	if err := os.WriteFile(reg.SettingsPath, []byte(`{"decision":{"base_url":"`+server.URL+`","api_key":"test"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"search", "busy"} {
		if _, err := reg.UpsertSearchProvider(ai.SearchConfig{ID: id, Provider: "exa", Name: id, BaseURL: server.URL + "/" + id, APIKey: "test", Local: true, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	s.SetModels(reg)
	g := s.Gateway()
	for _, id := range []string{"chat", "vector"} {
		if out, err := g.ProbeProvider(ctx, scope.OwnerID, id); err != nil || !out.OK {
			t.Fatal(id, out, err)
		}
	}
	if out, err := g.ProbeTranscription(ctx, scope.OwnerID); err != nil || !out.OK {
		t.Fatal(out, err)
	}
	if out := g.ProbeDecision(ctx, scope.OwnerID); !out.OK {
		t.Fatal(out)
	}
	if _, err := g.ProbeWebSearch(ctx, scope.OwnerID, "search", "test"); err != nil {
		t.Fatal(err)
	}
	exec, root := memory.NewID(), memory.NewID()
	if _, err := g.CallWebSearch(ctx, scope.OwnerID, exec, root, "web_search", "test", 3); err != nil {
		t.Fatal(err)
	}
	var probes, searches, failed, priced int
	if err := s.Pool.QueryRow(ctx, `SELECT
 count(*) FILTER (WHERE u.purpose='probe' AND c.function_name='probe' AND c.outcome='returned'),
 count(*) FILTER (WHERE u.purpose='web_search' AND c.execution_id=$2 AND c.root_execution_id=$3
 AND c.actual_mode->>'operation'='web_search' AND u.input_tokens+u.output_tokens=0),
 count(*) FILTER (WHERE c.outcome='failed' AND c.provider_id='busy'),
 count(*) FILTER (WHERE u.cost>0)
 FROM model_calls c JOIN model_usage u ON u.owner_id=c.owner_id AND u.id=c.usage_id
 JOIN background_usage b ON b.owner_id=c.owner_id AND b.id=c.reservation_id
 WHERE c.owner_id=$1 AND c.accounting_state='settled' AND u.duration_ms IS NOT NULL
 AND b.reserved_cost=u.cost AND u.agent_id=c.provider_id`, scope.OwnerID, exec, root).Scan(&probes, &searches, &failed, &priced); err != nil || probes != 5 || searches != 2 || failed != 1 || priced != 4 {
		t.Fatal(probes, searches, failed, priced, err)
	}
	// A different owner has exactly zero headroom, even for an unpriced query.
	blocked := owner().OwnerID
	if err := s.ReserveModelCost(ctx, blocked, 1, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `UPDATE workspace_owners SET settings=jsonb_set(settings,'{dailyBudget}','1') WHERE owner_id=$1`, blocked); err != nil {
		t.Fatal(err)
	}
	if _, err := g.CallWebSearch(ctx, blocked, exec, root, "", "test", 3); !errors.Is(err, memory.ErrUnavailable) {
		t.Fatal(err)
	}
	if requests.Load() != 7 {
		t.Fatalf("got %d upstream requests, want 7", requests.Load())
	}
}
