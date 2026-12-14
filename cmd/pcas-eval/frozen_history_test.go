package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/cmd/pcas-eval/bench"
	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
)

// The provider returns no claims, so every excerpt must come from the
// uploaded sessions. Vector lookup and JEV still run through real storage.
type historyProvider struct{}

func (historyProvider) RoundTrip(r *http.Request) (*http.Response, error) {
	var req struct {
		Input    []string
		Messages []struct{ Content string }
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return nil, err
	}
	resp := map[string]any{"usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 5}}
	if len(req.Input) > 0 {
		var rows []any
		for i := range req.Input {
			rows = append(rows, map[string]any{"index": i, "embedding": []float32{1, 0}})
		}
		resp["data"] = rows
	} else {
		var input struct{ Candidates []string }
		if len(req.Messages) != 2 {
			return nil, fmt.Errorf("expected chat messages")
		}
		if err := json.Unmarshal([]byte(req.Messages[1].Content), &input); err != nil {
			return nil, err
		}
		output := `{"items":[],"signals":[]}`
		if len(input.Candidates) > 0 {
			output = `{"keep":["S1"],"open":["S1"],"reason":"direct match"}`
		}
		resp["choices"] = []any{map[string]any{"message": map[string]string{"content": output}}}
	}
	data, err := json.Marshal(resp)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(data)))}, err
}

func TestFrozenHistoriesKeepDatesAndSeparateOwnersAcrossWorkers(t *testing.T) {
	dsn := os.Getenv("PCAS_BENCH_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a local PostgreSQL role with CREATEDB and pgvector")
	}
	cfg, _, err := benchmarkAdmin(dsn)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	admin, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(context.Background())
	name := "pcas_eval_" + strings.ReplaceAll(string(memory.NewID()), "-", "")
	ident := pgx.Identifier{name}.Sanitize()
	if _, err = admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec(context.Background(), "DROP DATABASE "+ident); err != nil {
			t.Error(err)
		}
	}()
	u, _ := url.Parse(dsn)
	u.Path = "/" + name
	dsn = u.String()
	qs, err := bench.Read(strings.NewReader(`[
 {"question_id":"1","question_type":"single-session-user","question":"Which fruit?","answer":"unseen","question_date":"2023-05-10","haystack_dates":["2023/05/09 (Tue) 02:13"],"haystack_sessions":[[{"role":"user","content":"fruit apple"}]]},
 {"question_id":"2","question_type":"single-session-user","question":"Which fruit?","answer":"unseen","question_date":"2023-05-10","haystack_dates":["2023/05/09 (Tue) 02:13"],"haystack_sessions":[[{"role":"user","content":"fruit orange"}]]}
 ]`))
	if err != nil {
		t.Fatal(err)
	}
	models := &ai.Registry{HTTP: &http.Client{Transport: historyProvider{}}, Config: ai.Configuration{Extraction: benchmarkAgent, Embedding: benchmarkVector, Providers: []ai.Provider{
		{ID: benchmarkAgent, Model: "history", Name: "reader", BaseURL: "https://example.invalid/v1", Protocol: "openai", CostMode: "free", MaxOutput: 512},
		{ID: benchmarkVector, Model: "vector", Name: "vector", BaseURL: "https://example.invalid/v1", Protocol: "openai", Embedding: true, CostMode: "free"},
	}}}
	if err := prepareBenchmark(ctx, dsn, qs, models); err != nil {
		t.Fatal(err)
	}
	snap, copies, closeCopies, err := openBenchmark(ctx, dsn, qs, 2, models)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCopies()
	if len(snap.Owners) != 2 {
		t.Fatal("missing owner isolation")
	}
	for range 2 {
		d := <-copies
		copies <- d
		var at time.Time
		if err := d.pool.QueryRow(ctx, `SELECT v.expressed_at FROM record_versions v JOIN sources s ON (s.owner_id,s.id)=(v.owner_id,v.record_id) WHERE s.owner_id=$1`, string(snap.Owners[qs[0].History])).Scan(&at); err != nil || at.UTC().Format(time.RFC3339) != "2023-05-09T02:13:00Z" {
			t.Fatal(at, err)
		}
	}
	var run bench.Run
	if err := run.Build(ctx, qs, bench.Arms, []string{"answer"}, 2, benchmarkRecall(snap, copies, 1)); err != nil {
		t.Fatal(err)
	}
	for _, c := range run.Cells {
		want, other := "apple", "orange"
		if c.Question == "2" {
			want, other = other, want
		}
		if strings.Contains(c.PromptText, other) || strings.Contains(c.PromptText, "unseen") || strings.Contains(c.PromptText, want) != (c.Arm != bench.Structured) || c.Reviewed != (c.Arm == bench.Sieve) {
			t.Fatalf("unexpected evidence for %s / %s", c.Question, c.Arm)
		}
	}
}
