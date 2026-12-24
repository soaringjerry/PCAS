package activity

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestToolLinksRequireLocalVersionedReadsAndOnlineProjection(t *testing.T) {
	a := memory.Ref{ID: memory.NewID(), Version: 2, Kind: memory.ClaimKind}
	b := memory.Ref{ID: memory.NewID(), Version: 3, Kind: memory.ClaimKind}
	vec := memory.RecallLink{Via: "vector", To: a}
	hop := memory.RecallLink{Via: "hop", From: a, To: b}
	in := ReplayInput{
		References:     []ReplayReference{{Source: "reference", Kind: "claim", Privacy: "work", GraphKey: "claim:" + string(b.ID), RecallRef: b}},
		ToolReferences: []ReplayReference{{Source: "tool", Kind: "claim", Privacy: "work", GraphKey: "claim:" + string(a.ID), RecallRef: a}},
		RequestMeta: []byte(`{"toolTraces":[
			{"round":1,"tool":"archivist_search_memories","count":2},
			{"round":1,"tool":"archivist_search_memories","count":1},
			{"round":2,"tool":"archivist_deep_research","count":2},
			{"round":2,"tool":"scout_check_gmail","count":2},
			{"round":2,"tool":"archivist_search_memories","count":2,"error":"failed"}
		]}`),
		ToolRefs:  [][]memory.Ref{{a, b}, {b}, {b, a}, {b, a}, {a, b}},
		ToolLinks: [][]memory.RecallLink{{vec, hop}, {vec, hop}, {hop}, {hop}, {hop}},
	}
	compact := BuildReplayBundle(in)
	view := compact.WithGraphKeys()
	r1, r2 := view.Rounds[0].Tools, view.Rounds[1].Tools
	expected := []ReplayToolMemoryLink{{Via: "vector", To: "memory-2"}, {Via: "hop", From: "memory-2", To: "memory-1"}}
	if !slices.Equal(r1[0].MemoryLinks, expected) || len(r1[1].MemoryLinks) != 0 ||
		!slices.Equal(r2[0].MemoryLinks, expected[1:]) || len(r2[1].MemoryLinks)+len(r2[2].MemoryLinks) != 0 {
		t.Fatal(r1, r2)
	}
	raw, err := json.Marshal(view.Rounds)
	if err != nil || strings.Count(string(raw), `"memoryLinks"`) != 2 || strings.Contains(string(raw), string(a.ID)) || strings.Contains(string(raw), string(b.ID)) {
		t.Fatal("online links included non-local data", err)
	}
	r1[0].MemoryLinks[0].To = "changed"
	portable, err := json.Marshal(compact)
	if err != nil || strings.Contains(string(portable), "memoryLinks") ||
		!slices.Equal(compact.WithGraphKeys().Rounds[0].Tools[0].MemoryLinks, expected) {
		t.Fatal("portable bundle shared or exported link data", err)
	}
	noLinks := func() {
		t.Helper()
		if tool := BuildReplayBundle(in).WithGraphKeys().Rounds[0].Tools[0]; len(tool.MemoryLinks) != 0 {
			t.Fatal("accepted an unverified link", tool)
		}
	}
	in.ToolReferences[0].Privacy = "vault"
	noLinks()
	in.ToolReferences[0].Privacy = "work"
	bad := a
	bad.Version++
	in.ToolRefs[0] = []memory.Ref{bad, b}
	noLinks()
	in.ToolRefs[0] = []memory.Ref{a, b}
	in.ToolLinks[0] = []memory.RecallLink{hop, hop}
	noLinks()
	in.ToolLinks[0] = []memory.RecallLink{hop, {From: b, To: a, Via: "hop"}}
	noLinks()
	in.ToolLinks = [][]memory.RecallLink{{vec, hop}}
	noLinks()
	in.ToolLinks = nil
	noLinks()
	in.ToolRefs = [][]memory.Ref{{a, b}}
	in.ToolLinks = [][]memory.RecallLink{{vec, hop}}
	in.RequestMeta = []byte(`{"toolTraces":[{"tool":"archivist_search_memories","count":2}]}`)
	noLinks()
	in.RequestMeta = []byte(`{"toolTraces":[{"tool":"archivist_search_memories","round":1,"count":2}],
		"roundTranscripts":[{"round":1,"toolCalls":[{"tool":"archivist_search_memories"},{"tool":"archivist_search_memories"}]}]}`)
	noLinks()
}
