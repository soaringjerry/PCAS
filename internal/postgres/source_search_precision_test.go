package postgres

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

func TestScanSourcesOmitsSingleBytePatternsIncludingQuotedAndOperatorValues(t *testing.T) {
	got := buildSourceSearchPatterns(`x A 7 "z" subject:x from:9 example EXAMPLE 10 50%`)
	if !slices.Equal(got, []string{"%example%", "%10%", `%50\%%`}) {
		t.Fatal(got)
	}
}

func TestTeamToolsScanSourcesRejectsWeakMatchesAndRespectsXScope(t *testing.T) {
	s, scope := testStore(t), owner()
	ctx := t.Context()
	store := s.TeamToolsStore()
	agent := workspace.Agent{ID: "secretary"}
	marker, _ := teamtools.NormalizeSourceSearchQuery("X likes", "")
	for _, row := range []struct{ connector, title string }{
		{"x", "X " + marker + " order"}, {"gmail", "X " + marker + " ad"}, {"gmail", "example.com ad"}, {"x", "extra text"},
	} {
		_, err := s.IngestConnectorRecord(ctx, scope, row.connector, connectors.Record{ID: row.title, Version: "1", Title: row.title, Text: row.title, MediaType: "text/plain"})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"archivist_scan_sources", "archivist_search_sources"} {
		session := teamtools.NewSession(teamtools.SessionConfig{Scope: scope, Agent: agent, Deps: teamtools.Dependencies{Store: store}})
		out, tr := session.Execute(ctx, ai.ToolCall{Name: tool, Arguments: json.RawMessage(`{"query":"X likes"}`)})
		if tr.Error != "" || tr.Count != 1 {
			t.Fatal(tr, out)
		}
	}
	for query, want := range map[string]int{"X": 0, "a 7": 0, "x order": 1, "ad order": 1, "": 4} {
		scan, err := store.ScanSourcesForAgent(ctx, scope, agent, nil, query, "", "", "", 20)
		if err != nil || scan.TotalMatched != want || len(scan.Items) != want {
			t.Error(query, scan, err)
		}
		hits, err := store.SearchSourcesForAgent(ctx, scope, agent, nil, query, "", 20)
		if err != nil || len(hits) != want {
			t.Error(query, hits, err)
		}
	}
}
