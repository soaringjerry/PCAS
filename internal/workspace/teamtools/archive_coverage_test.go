package teamtools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type archiveStore struct {
	*fakeToolsStore
	scanErr error
}

func (f *archiveStore) ScanSourcesForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, query, connector, from, to string, limit int) (SourceScanResult, error) {
	if f.scanErr != nil {
		return SourceScanResult{}, f.scanErr
	}
	return f.fakeToolsStore.ScanSourcesForAgent(ctx, scope, agent, thing, query, connector, from, to, limit)
}

func TestOnlySuccessfulUnrestrictedZeroHitResearchCoversLaterQueries(t *testing.T) {
	for _, tc := range []struct {
		name, args           string
		failed, hit, covered bool
	}{
		{"complete", `{"queries":["GoDaddy","订单"]}`, false, false, true},
		{"only memories", `{"queries":["GoDaddy"],"include_sources":false}`, false, false, false},
		{"retired", `{"queries":["GoDaddy"],"include_retired":true}`, false, false, false},
		{"group", `{"queries":["GoDaddy"],"group":"G1"}`, false, false, false},
		{"failed", `{"queries":["GoDaddy"]}`, true, false, false},
		{"hit", `{"queries":["GoDaddy"]}`, false, true, false},
		{"beyond term limit", `{"queries":["a b c d e f g h GoDaddy"]}`, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &archiveStore{fakeToolsStore: &fakeToolsStore{}}
			if tc.failed {
				store.scanErr = memory.ErrForbidden
			}
			if tc.hit {
				store.searchSrc = []SourceDetail{{ID: "src", Title: "GoDaddy"}}
			}
			s := NewSession(SessionConfig{Deps: Dependencies{Store: store}})
			s.Execute(t.Context(), ai.ToolCall{Name: "archivist_deep_research", Arguments: json.RawMessage(tc.args)})
			if s.archiveAlreadyEmpty("godaddy") != tc.covered || s.archiveAlreadyEmpty("订单 OR GODADDY") != tc.covered ||
				s.archiveAlreadyEmpty("GoDaddy 987") || s.archiveAlreadyEmpty("Go") || s.archiveAlreadyEmpty("") {
				t.Fatal("unexpected search coverage")
			}
		})
	}
}

func TestRepeatedArchiveSearchesSkipStorageButNewTermsAndSessionsStillSearch(t *testing.T) {
	store := &fakeToolsStore{}
	cfg := SessionConfig{Deps: Dependencies{Store: store}}
	s := NewSession(cfg)
	s.Execute(t.Context(), ai.ToolCall{Name: "archivist_deep_research", Arguments: json.RawMessage(`{"queries":["GoDaddy","配件"]}`)})
	// A subsequent storage read would now find this record.
	store.searchSrc = []SourceDetail{{ID: "src", Title: "配件 godaddy 987"}}
	store.memories = []workspace.Memory{{ID: "mem", Text: "配件 godaddy 987"}}
	for _, tool := range []string{"archivist_search_sources", "archivist_scan_sources"} {
		call := ai.ToolCall{Name: tool, Arguments: json.RawMessage(`{"query":"配件 godaddy","reason":"再核对"}`)}
		if _, tr := s.Execute(t.Context(), call); tr.Error != "" || tr.Count != 0 || tr.Reason != "再核对" {
			t.Fatalf("repeat: %+v", tr)
		}
		if _, tr := NewSession(cfg).Execute(t.Context(), call); tr.Count != 1 {
			t.Fatalf("new session: %+v", tr)
		}
		call.Arguments = json.RawMessage(`{"query":"godaddy 987"}`)
		if _, tr := s.Execute(t.Context(), call); tr.Count != 1 {
			t.Fatalf("fresh keyword: %+v", tr)
		}
	}
}

func TestOnlyCompleteSemanticMissesCoverIdenticalMemoryQueries(t *testing.T) {
	calls := map[string]int{}
	store := &fakeToolsStore{groupMem: map[string][]workspace.Memory{"__ids__:hit": {{ID: "hit", Text: "semantic hit"}}}}
	deps := Dependencies{Store: store, Recall: func(_ context.Context, _ memory.Scope, req memory.RecallRequest) (memory.RecallResult, error) {
		calls[req.Query]++
		result := memory.RecallResult{Coverage: memory.Coverage{Complete: req.Query != "partial"}}
		if req.Query == "three" || req.Query == "one" {
			result.Memories = []memory.Ref{{ID: "hit"}}
		}
		return result, nil
	}}
	s := NewSession(SessionConfig{Deps: deps})
	s.collectDeepResearchArchive(t.Context(), []string{"one two", "partial", "three"}, "", true, false)
	for _, q := range []string{"one two", "one", "three", "partial"} {
		args, _ := json.Marshal(map[string]string{"query": q})
		_, tr := s.Execute(t.Context(), ai.ToolCall{Name: "archivist_search_memories", Arguments: args})
		if (q == "one" || q == "three") && tr.Count != 1 {
			t.Fatal(q, tr)
		}
	}
	if calls["one two"] != 1 || calls["partial"] != 2 || calls["three"] != 1 || calls["one"] != 1 {
		t.Fatal(calls)
	}
	s.invalidateArchive()
	if s.memoryAlreadyEmpty("one two", 10) || s.archiveAlreadyEmpty("one") {
		t.Fatal("stale cache")
	}
}

func TestToolReadsPreserveSparseReviewedAliases(t *testing.T) {
	cfg := SessionConfig{Sent: map[string]workspace.Memory{"M2": {ID: "retained"}}, Sources: map[string]workspace.DeskSourceItem{"S2": {SourceID: "original"}}}
	s := NewSession(cfg)
	m := s.registerMemory(workspace.Memory{ID: "new"})
	src := s.registerSource(SourceDetail{ID: "extra"})
	if m != "M3" || src != "S3" || cfg.Sent["M2"].ID != "retained" || cfg.Sources["S2"].SourceID != "original" {
		t.Fatal(cfg.Sent, cfg.Sources)
	}
}
