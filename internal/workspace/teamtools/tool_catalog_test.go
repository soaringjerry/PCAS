package teamtools

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/modelcall"
)

func TestTeamToolsPreserveOrderAcrossCapabilityChanges(t *testing.T) {
	cfg := SessionConfig{AllowWebSearch: true, AllowConsult: true, Deps: Dependencies{
		Store: struct {
			Store
			GraphInvestigator
		}{},
		WebSearch: func(context.Context, string, int) ([]ai.SearchHit, error) { return nil, nil },
		Gateway:   &modelcall.Gateway{},
	}}
	all := strings.Fields(`
		archivist_read_persona archivist_read_evidence archivist_search_memories
		archivist_browse_group archivist_search_sources archivist_scan_sources
		archivist_investigate_graph scout_check_gmail butler_check_schedule
		butler_check_context shopkeeper_inspect scout_web_search scout_fetch_webpage
		archivist_deep_research consult_specialist scout_check_x`)
	check := func(excluded ...string) {
		t.Helper()
		var got, want []string
		for _, name := range all {
			if !slices.Contains(excluded, name) {
				want = append(want, name)
			}
		}
		for _, tool := range NewSession(cfg).Tools() {
			got = append(got, tool.Name)
		}
		if !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	check()
	cfg.Deps.HasWeb = func() bool { return false }
	check("scout_web_search")
	cfg.Deps.HasWeb = nil
	cfg.AllowWebSearch, cfg.AllowConsult = false, false
	check("scout_web_search", "scout_fetch_webpage", "archivist_deep_research", "consult_specialist")
	cfg.AllowWebSearch, cfg.AllowConsult = true, true
	cfg.Deps = Dependencies{Store: &fakeToolsStore{}}
	check("archivist_investigate_graph", "scout_web_search", "archivist_deep_research", "consult_specialist")
}

func TestToolParametersAreIsolatedBetweenCalls(t *testing.T) {
	session := NewSession(SessionConfig{Deps: Dependencies{Store: &fakeToolsStore{}}})
	first := session.Tools()
	before, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range first {
		params := tool.Parameters
		params["required"].([]string)[0] = "changed"
		props := params["properties"].(map[string]any)
		props["reason"].(map[string]any)["type"] = "changed"
		if tool.Name == "scout_check_x" {
			props["mode"].(map[string]any)["enum"].([]any)[0] = "changed"
		}
	}
	after, err := json.Marshal(session.Tools())
	if err != nil || string(before) != string(after) {
		t.Fatalf("tool schema changed across calls: %v", err)
	}
}
