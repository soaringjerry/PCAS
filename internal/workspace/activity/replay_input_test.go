package activity

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestReplayRequiresActualBodyForAnOpenedLegacyPointer(t *testing.T) {
	ref := memory.Ref{ID: memory.NewID(), Kind: memory.SourceKind, Version: 1}
	line := "S2 | today | note | review"
	trace := contextbuilder.JEVTrace{Candidates: []contextbuilder.JEVCandidate{{ID: "S2", Line: line}}, Keep: []string{"S2"}, Open: []string{"S2"}}
	raw, err := json.Marshal(map[string]any{"jev": trace})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ suffix, want string }{
		{"", "summary"}, {"\n[S2] ", "summary"}, {"\n[S1] unrelated", "summary"}, {"\n[S2] verified text", "source"},
	} {
		call := cacheSample("相关原话\n" + line + tc.suffix)
		report := BuildCacheXRay(CacheXRayInput{Current: call, Baseline: &call})
		in := ReplayInput{CacheXRay: &report, PromptJSON: raw, References: []ReplayReference{{Kind: "source", Privacy: "work", Alias: "S2", RecallRef: ref}}}
		in.LocateCandidates(call, &trace)
		row := BuildReplayBundle(in).WithGraphKeys().MemoryDetails[0]
		if row.InputSegmentID != "sources-0" || row.InputForm != tc.want {
			t.Fatal(tc, row)
		}
	}
}

func TestReplayVerifiesExactWrittenSpansAndVisibleAnchors(t *testing.T) {
	claim := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 2}
	source := memory.Ref{ID: memory.NewID(), Kind: memory.SourceKind, Version: 1}
	line1, line2 := "[M1 / trust=confirmed] rule", "[S1] source"
	c := cacheSample("对助手的要求\n" + line1 + "\n相关原话\n" + line2 + "\n")
	r := BuildCacheXRay(CacheXRayInput{Current: c, Baseline: &c})
	mark := func(slot int, form, line string) memory.InputMark {
		at := strings.Index(c.ModelInput, line)
		return memory.InputMark{Slot: slot, Form: form, Start: at, End: at + len(line), Digest: memory.InputDigest(line)}
	}
	first, second := mark(1, "other", line1), mark(2, "source", line2)
	second.AnchorFor = 1
	in := ReplayInput{CacheXRay: &r, References: []ReplayReference{
		{Kind: "claim", Privacy: "public", RecallRef: claim},
		{Kind: "source", Privacy: "work", RecallRef: source},
	}}
	project := func() []ReplayMemoryDetail {
		in.LocateInputMarks(c, []memory.Ref{claim, source}, []memory.InputMark{first, second})
		return BuildReplayBundle(in).WithGraphKeys().MemoryDetails
	}
	if rows := project(); rows[0].InputForm != "source" || rows[0].InputSegmentID != "sources-1" || rows[1].InputForm != "source" {
		t.Fatal(rows)
	}
	in.References[1].Privacy = "private"
	if rows := project(); len(rows) != 1 || rows[0].InputForm != "other" || rows[0].InputSegmentID != "rules-0" {
		t.Fatal("protected source attributed to an open claim", rows)
	}
	c.ModelInput = strings.Replace(c.ModelInput, "rule", "fake", 1)
	if rows := project(); rows[0].InputSegmentID != "" || rows[0].InputForm != "" {
		t.Fatal("changed prompt retained a binding", rows)
	}
}

func TestReplayReviewPathsRespectVerdictsPrivacyAndOldRecords(t *testing.T) {
	in := ReplayInput{PromptJSON: []byte(`{"jev":{"keep":["M1"]}}`), References: []ReplayReference{
		{Kind: "claim", Privacy: "work", ReviewPath: "history", Alias: "M1"},
		{Kind: "claim", Privacy: "work", ReviewPath: "workspace"},
		{Kind: "claim", Privacy: "work", ReviewPath: "unexpected raw text"},
		{Kind: "claim", Privacy: "private", ReviewPath: "history"},
		{Kind: "entity", Privacy: "work", Source: "plan"},
		{Kind: "claim", Privacy: "work", ReviewPath: "proof", Unavailable: true},
		{Kind: "source", Privacy: "work"},
		{Kind: "source", Privacy: "public", ReviewPath: "fallback"},
	}}
	b := BuildReplayBundle(in)
	counts := map[string]int{}
	for _, item := range b.WithGraphKeys().MemoryDetails {
		counts[item.ReviewPath]++
		if item.InputSegmentID != "" || item.Decision != "" && item.ReviewPath != "" {
			t.Fatal(item)
		}
	}
	if counts["workspace"] != 1 || counts["plan"] != 1 || counts[""] != 5 || len(counts) != 3 {
		t.Fatal(counts)
	}
	raw, err := json.Marshal(b)
	if err != nil || strings.Contains(string(raw), "reviewPath") {
		t.Fatal("portable replay included review provenance", err)
	}
}

func TestReplayFallbackSummaryDoesNotCreateAnotherCandidate(t *testing.T) {
	ref := memory.Ref{Kind: memory.ClaimKind, ID: memory.NewID(), Version: 1}
	line := "M1 | today | note | review"
	c := cacheSample("补充记忆：\n" + line + "\n")
	report := BuildCacheXRay(CacheXRayInput{Current: c, Baseline: &c})
	at := strings.Index(c.ModelInput, line)
	in := ReplayInput{CacheXRay: &report, PromptJSON: []byte(`{"jev":{"fallback":"timeout","candidates":[{"id":"M1","line":"M1 | today | note | review"}]}}`),
		References: []ReplayReference{{Kind: "claim", Privacy: "work", RecallRef: ref, ReviewPath: "fallback"}}}
	in.LocateInputMarks(c, []memory.Ref{ref}, []memory.InputMark{{Slot: 1, Form: "summary", Start: at, End: at + len(line), Digest: memory.InputDigest(line)}})
	items := BuildReplayBundle(in).WithGraphKeys().MemoryDetails
	if len(items) != 1 || items[0].Alias != "M1" || items[0].ReviewPath != "fallback" || items[0].Decision != "" || items[0].InputForm != "summary" {
		t.Fatal(items)
	}
}
