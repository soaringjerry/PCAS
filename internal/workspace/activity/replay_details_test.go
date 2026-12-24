package activity

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestReplayToolReadsStayOnTheirOwnRoundAndDispatch(t *testing.T) {
	claim := memory.Ref{ID: memory.NewID(), Version: 3, Kind: memory.ClaimKind}
	source := memory.Ref{ID: memory.NewID(), Version: 1, Kind: memory.SourceKind}
	protected := memory.Ref{ID: memory.NewID(), Version: 1, Kind: memory.SourceKind}
	stale := claim
	stale.Version--
	in := ReplayInput{
		References: []ReplayReference{
			(ReplayReference{Kind: "claim", Privacy: "work", Alias: "M1", GraphKey: "claim:" + string(claim.ID), RecallRef: claim}).WithPreview("Review date"),
		},
		ToolReferences: []ReplayReference{
			(ReplayReference{Source: "tool", Kind: "source", Privacy: "public", GraphKey: "source:" + string(source.ID), RecallRef: source}).WithPreview("Meeting minutes"),
			(ReplayReference{Source: "tool", Kind: "source", Privacy: "private", GraphKey: "source:" + string(protected.ID), RecallRef: protected}).WithPreview("Restricted"),
		},
		ToolRefs: [][]memory.Ref{{source, source, protected}, {claim}, nil, {claim, source}, {}, {stale}, {source}},
		RequestMeta: []byte(`{"toolTraces":[
			{"round":1,"tool":"archivist_search_sources","count":2,"query":"Restricted query"},
			{"round":1,"tool":"archivist_search_sources","count":1},
			{"round":1,"tool":"self_read_diary","count":1},
			{"round":2,"tool":"consult_specialist","count":2},
			{"round":2,"tool":"archivist_search_sources","count":0},
			{"round":2,"tool":"archivist_search_memories","count":1},
			{"round":2,"tool":"archivist_search_sources","count":1,"error":"read_failed"}],
			"roundTranscripts":[{"round":1,"toolCalls":[
				{"tool":"archivist_search_sources","output":"Restricted output","outputBytes":15},
				{"tool":"archivist_search_sources","outputBytes":21}]},
				{"round":2},{"round":3}]}`),
	}
	compact := BuildReplayBundle(in)
	view := compact.WithGraphKeys()
	if len(view.MemoryDetails) != 2 || view.MemoryDetails[1].Source != "tool" || view.MemoryDetails[1].NodeID != "" ||
		view.MemoryDetails[1].GraphKey != in.ToolReferences[0].GraphKey || view.MemoryDetails[1].Preview != "Meeting minutes" ||
		len(view.Rounds) != 3 || len(view.Rounds[0].Tools) != 2 || len(view.Rounds[1].Tools) != 4 {
		t.Fatal(view.MemoryDetails, view.Rounds)
	}
	r1, r2 := view.Rounds[0].Tools, view.Rounds[1].Tools
	if !slices.Equal(r1[0].MemoryIDs, []string{"memory-2"}) || !slices.Equal(r1[1].MemoryIDs, []string{"memory-1"}) ||
		!slices.Equal(r2[0].MemoryIDs, []string{"memory-1", "memory-2"}) ||
		r2[1].MemoryIDs == nil || r2[2].MemoryIDs == nil || r2[3].MemoryIDs != nil {
		t.Fatal(r1, r2)
	}
	raw, err := json.Marshal(view)
	if err != nil || strings.Contains(string(raw), "Restricted") || strings.Contains(string(raw), string(protected.ID)) ||
		strings.Count(string(raw), `"memoryIds":[]`) != 2 {
		t.Fatal("unexpected online trace serialization", err)
	}
	r1[0].MemoryIDs[0] = "modified"
	if compact.WithGraphKeys().Rounds[0].Tools[0].MemoryIDs[0] != "memory-2" {
		t.Fatal("online view shared mutable storage")
	}
	raw, err = json.Marshal(compact)
	if err != nil || strings.Contains(string(raw), "memoryIds") || strings.Contains(string(raw), "Meeting minutes") ||
		strings.Contains(string(raw), string(source.ID)) || strings.Contains(string(raw), "Restricted") {
		t.Fatal("online details affected portable replay", err)
	}
	in.ToolRefs = in.ToolRefs[1:]
	if v := BuildReplayBundle(in).WithGraphKeys(); len(v.MemoryDetails) != 1 || v.Rounds[0].Tools[0].MemoryIDs != nil {
		t.Fatal("mismatched records must not shift bindings", v.MemoryDetails)
	}
}

func TestReplayLegacyEvidenceReadRequiresExactIncludedAlias(t *testing.T) {
	in := ReplayInput{
		References: []ReplayReference{
			{Kind: "claim", Source: "reference", Privacy: "work", Alias: "M1"},
			{Kind: "source", Source: "reference", Privacy: "work", Alias: "S1"},
			{Kind: "claim", Source: "candidate", Privacy: "work", Alias: "M2"},
		},
		PromptJSON:        []byte(`{"jev":{"open":["M1"],"keep":["M1","S1"],"dropped":["M2"]}}`),
		candidateSegments: map[string]string{"M1": "vector-1"},
		RequestMeta: []byte(`{"toolTraces":[
			{"tool":"archivist_read_evidence","count":1,"query":"M1"},
			{"tool":"archivist_read_evidence","count":1,"query":"M2"},
			{"tool":"archivist_read_evidence","count":1,"query":"S1"},
			{"tool":"archivist_read_evidence","count":0,"query":"M1"},
			{"tool":"archivist_read_evidence","count":1,"query":"M1 and S1"},
			{"tool":"archivist_search_memories","count":1,"query":"M1"},
			{"tool":"archivist_read_evidence","count":1,"query":"M1","error":"denied"}]}`),
	}
	view := BuildReplayBundle(in).WithGraphKeys()
	for i, tool := range view.Rounds[0].Tools {
		if i == 0 && !slices.Equal(tool.MemoryIDs, []string{"memory-1"}) || i > 0 && tool.MemoryIDs != nil {
			t.Fatal(i, tool, view.MemoryDetails)
		}
	}
	in.ToolRefs = [][]memory.Ref{}
	if BuildReplayBundle(in).WithGraphKeys().Rounds[0].Tools[0].MemoryIDs != nil {
		t.Fatal("a mismatched receipt fell back to a legacy alias")
	}
}

func TestOnlineReplayKeepsAllMemoriesOutsideTheAnimationBudget(t *testing.T) {
	in := ReplayInput{
		PromptJSON:        []byte(`{"jev":{"open":["M16"],"dropped":["M64","M65","S7"],"_reason":"confidential shared rationale"}}`),
		candidateSegments: map[string]string{"M16": "vector-2"},
	}
	var parent memory.Ref
	for i := 1; i <= 64; i++ {
		r := memory.Ref{ID: memory.NewID(), Version: 1, Kind: memory.ClaimKind}
		item := ReplayReference{Kind: "claim", Alias: fmt.Sprintf("M%d", i), Privacy: "work", GraphKey: "claim:" + string(r.ID), RecallRef: r}
		if i == 64 {
			item.Source = "candidate"
		}
		text := fmt.Sprintf("Review %d %s %s", i, r.ID, strings.Repeat("计划", 90))
		in.References = append(in.References, item.WithPreview(text))
		if i%2 == 1 {
			parent = r
			in.RecallLinks = append(in.RecallLinks, memory.RecallLink{Via: "vector", To: r})
		} else {
			in.RecallLinks = append(in.RecallLinks, memory.RecallLink{Via: "hop", From: parent, To: r})
		}
	}
	for _, protected := range []ReplayReference{
		{Kind: "claim", Privacy: "private", Alias: "M65"},
		{Kind: "claim", Privacy: "vault"},
		{Kind: "claim", Origin: "system_self"},
	} {
		in.References = append(in.References, protected.WithPreview("confidential memory"))
	}
	in.MissingReference("reference", "")
	bundle := BuildReplayBundle(in)
	view := bundle.WithGraphKeys()
	if len(bundle.Nodes) > replayNodeLimit || len(view.Nodes) != len(bundle.Nodes) ||
		len(view.MemoryDetails) != 66 || len(bundle.MemoryDetails) != 0 || bundle.Coverage.Omitted["nodes"] != 54 {
		t.Fatal(len(bundle.Nodes), len(view.MemoryDetails), bundle.Coverage)
	}
	for i, item := range view.MemoryDetails[:64] {
		if item.ID != fmt.Sprintf("memory-%d", i+1) || item.Status != "visible" || (item.NodeID != "") != (i < 10) ||
			utf8.RuneCountInString(item.Preview) != 120 || len(item.Preview) <= len(item.Label) {
			t.Fatal(item)
		}
		if i < 10 && (item.GraphKey != "" || view.Nodes[i+1].GraphKey != in.References[i].GraphKey) ||
			i >= 10 && item.GraphKey != in.References[i].GraphKey {
			t.Fatal("expected exactly one live key per visible item", item)
		}
		if i%2 == 0 && (item.Via != "vector" || item.ParentID != "") ||
			i%2 == 1 && (item.Via != "hop" || item.ParentID != view.MemoryDetails[i-1].ID) {
			t.Fatal("expected local parent reference", item)
		}
	}
	open, drop := view.MemoryDetails[15], view.MemoryDetails[63]
	if open.Decision != "open" || open.SegmentID != "vector-2" || drop.Source != "candidate" || drop.Decision != "dropped" ||
		drop.SegmentID != "" || view.MemoryDetails[64].Status != "unavailable" || view.MemoryDetails[65].Status != "unlinked" ||
		view.MemoryDetails[65].Alias != "S7" || view.MemoryDetails[65].Preview != "" {
		t.Fatal(open, drop, view.MemoryDetails[64:])
	}
	raw, err := json.Marshal(view.MemoryDetails)
	if err != nil || strings.Contains(string(raw), "confidential") || strings.Count(string(raw), string(parent.ID)) != 1 ||
		strings.Contains(string(raw), "M65") || strings.Count(string(raw), `"graphKey":`) != 54 {
		t.Fatal("unsafe detail projection", err)
	}
	portable, err := json.Marshal(bundle)
	if err != nil || strings.Contains(string(portable), "memoryDetails") || strings.Contains(string(portable), "graphKey") ||
		strings.Contains(string(portable), string(parent.ID)) || strings.Contains(string(portable), "Review 62") ||
		strings.Contains(string(portable), strings.Repeat("计划", 20)) {
		t.Fatal("portable bundle was changed", err)
	}
}

func TestOnlineOverflowKeysUseTheSameVisibilityChecksAsCompactNodes(t *testing.T) {
	id := string(memory.NewID())
	key := "place:" + id
	in := ReplayInput{}
	for range 10 {
		in.References = append(in.References, ReplayReference{Kind: "entity", Privacy: "work", Label: "First"})
	}
	in.References = append(in.References,
		ReplayReference{Kind: "entity", Privacy: "public", GraphKey: key},
		ReplayReference{Kind: "entity", Privacy: "work", GraphKey: key, Unavailable: true},
		ReplayReference{Kind: "entity", Privacy: "private", GraphKey: key},
		ReplayReference{Kind: "entity", Privacy: "vault", GraphKey: key},
		ReplayReference{Kind: "entity", Privacy: "public", Origin: "system_self", GraphKey: key},
		ReplayReference{Kind: "entity", GraphKey: key},
		ReplayReference{Kind: "source", Privacy: "work", GraphKey: key},
		ReplayReference{Kind: "source", Privacy: "work", GraphKey: "source:malformed"},
	)
	online := BuildReplayBundle(in).WithGraphKeys()
	keys := 0
	for _, item := range online.MemoryDetails {
		if item.GraphKey != "" {
			keys++
			if item.Status != "visible" || item.NodeID != "" || item.Kind != "entity" || item.GraphKey != key {
				t.Fatal(item)
			}
		}
	}
	if keys != 1 {
		t.Fatal(online.MemoryDetails)
	}
}

func TestOnlineReplayDoesNotGuessMissingCandidateIdentities(t *testing.T) {
	prefix := string(memory.NewID())[:22]
	text := strings.Repeat("记", 98) + prefix
	in := ReplayInput{
		References: []ReplayReference{(ReplayReference{Kind: "source", Privacy: "work"}).WithPreview(text)},
		PromptJSON: []byte(`{"jev":{"candidates":[{"id":"S1","line":"S1 | confidential source"},{"id":"S1","line":"S1 | duplicate"}],"fallback":"timeout","keep":["S1"]}}`),
	}
	online := BuildReplayBundle(in).WithGraphKeys()
	if len(online.MemoryDetails) != 2 || strings.Contains(online.MemoryDetails[0].Preview, prefix) ||
		online.MemoryDetails[1] != (ReplayMemoryDetail{ID: "memory-2", Source: "candidate", Status: "unlinked", Alias: "S1"}) {
		t.Fatal(online.MemoryDetails)
	}
	in.References[0].Privacy = "vault"
	if rows := BuildReplayBundle(in).WithGraphKeys().MemoryDetails; len(rows) != 0 {
		t.Fatal("unclassified candidate inventory crossed privacy boundary", rows)
	}
}
