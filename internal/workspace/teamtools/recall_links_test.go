package teamtools

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestArchivistRecordsOnlyFirstAdmittedDiscoveries(t *testing.T) {
	a := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 3}
	b := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 2}
	c := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 5}
	entry := func(r memory.Ref) workspace.Memory {
		return workspace.Memory{ID: string(r.ID), Version: r.Version, Text: "sample"}
	}
	key := func(refs ...memory.Ref) string {
		var ids []string
		for _, ref := range refs {
			ids = append(ids, string(ref.ID))
		}
		return "__ids__:" + strings.Join(ids, ",")
	}
	vector := memory.RecallLink{To: a, Via: "vector"}
	hop := memory.RecallLink{From: a, To: b, Via: "hop"}
	links := []memory.RecallLink{vector, hop}
	store := &fakeToolsStore{groupMem: map[string][]workspace.Memory{}}
	first := memory.RecallResult{Memories: []memory.Ref{a, b}, Links: links}
	recall := func(_ context.Context, _ memory.Scope, req memory.RecallRequest) (memory.RecallResult, error) {
		if req.Team == nil || !req.Team.TraceLinks {
			t.Fatal("missing trace request")
		}
		if req.Query == "follow" {
			return memory.RecallResult{Memories: []memory.Ref{b, c}, Links: []memory.RecallLink{
				{To: b, Via: "vector"}, {From: b, To: c, Via: "hop"},
			}}, nil
		}
		return first, nil
	}
	session := NewSession(SessionConfig{Deps: Dependencies{Store: store, Recall: recall}})
	check := func(tool, args string, want []memory.RecallLink) {
		t.Helper()
		out, tr := session.Execute(t.Context(), ai.ToolCall{Name: tool, Arguments: json.RawMessage(args)})
		if tr.Error != "" || !slices.Equal(tr.MemoryLinks, want) {
			t.Fatal(args, tr)
		}
		raw, err := json.Marshal(tr)
		if err != nil {
			t.Fatal(err)
		}
		for _, fragment := range []string{"memoryLinks", "toolLinks", string(a.ID), string(b.ID), string(c.ID)} {
			if strings.Contains(string(raw)+out, fragment) {
				t.Fatal("private link metadata became visible")
			}
		}
	}
	const search = "archivist_search_memories"
	const query = `{"query":"missing"}`
	// Authorization may reorder the hits. It must not reverse the actual hop.
	store.groupMem[key(a, b)] = []workspace.Memory{entry(b), entry(a)}
	check(search, query, links)
	check(search, `{"query":"missing","limit":1}`, nil)
	store.groupMem[key(c)] = []workspace.Memory{entry(c)}
	check("archivist_deep_research", `{"queries":["missing","follow"],"include_sources":false}`,
		[]memory.RecallLink{vector, hop, {From: b, To: c, Via: "hop"}})
	// A lexical hit already present before the hybrid query is not a new vector hit.
	store.memories = []workspace.Memory{entry(a)}
	store.groupMem[key(b)] = []workspace.Memory{entry(b)}
	check(search, `{"query":"sample"}`, []memory.RecallLink{hop})
	// An absent or changed endpoint, even if read by an earlier dispatch,
	// does not qualify. Ambiguous first discoveries have no path.
	stale := a
	stale.Version++
	store.groupMem[key(a, b)] = []workspace.Memory{entry(b), entry(stale)}
	check(search, query, nil)
	store.groupMem[key(a, b)] = []workspace.Memory{entry(a), entry(b)}
	first.Links = []memory.RecallLink{vector, hop, {To: b, Via: "vector"}}
	check(search, query, []memory.RecallLink{vector})
	first.Links = []memory.RecallLink{{From: b, To: a, Via: "hop"}}
	check(search, query, nil)
}
