package contextbuilder

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestJEVDropReasonsStayWithRejectedAliasesAndOutOfReaderInput(t *testing.T) {
	trace := JEVTrace{Query: "sample", Candidates: []JEVCandidate{
		{ID: "M1", Line: "M1 | latest"}, {ID: "S1", Line: "S1 | old"}, {ID: "M2", Line: "M2 | related"},
		{ID: "S2", Line: "S2 | unrelated"}, {ID: "M3", Line: "M3 | duplicate"},
	}}
	before := trace.Prompt()
	trace.DecideLocal(`{"keep":["M1","M2"],"open":["M2"],"reason":"summary","drop":["M1:dup","S1:outdated:日期冲突","S2:low_rel","M3:dup","M88:low_rel"]}`)
	if trace.Fallback != "" || trace.Prompt() != before || !slices.Equal(trace.Dropped, []string{"S1", "S2", "M3"}) ||
		!slices.Equal(trace.DropReasons, []string{"S1:outdated:日期冲突", "S2:low_rel", "M3:dup"}) {
		t.Fatal(trace)
	}
	raw, err := json.Marshal(trace)
	if err != nil {
		t.Fatal(err)
	}
	var saved JEVTrace
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ id, code, note string }{
		{"S1", "outdated", "日期冲突"}, {"S2", "low_relevance", ""}, {"M3", "duplicate", ""},
		{"M1", "", ""}, {"M2", "", ""}, {"M88", "", ""},
	} {
		if code, note := saved.DropReason(tc.id); code != tc.code || note != tc.note || utf8.RuneCountInString(note) > 10 {
			t.Fatal(tc.id, code, note)
		}
	}
}

func TestJEVUntrustedDropHintsCannotChangeTheSelectionOrQuoteCandidateText(t *testing.T) {
	trace := JEVTrace{Candidates: []JEVCandidate{{ID: "S1"}, {ID: "M1"}}}
	for _, tc := range []struct{ extra, code string }{
		{"", "jev_filtered"},
		{`,"drop":null`, "jev_filtered"},
		{`,"drop":{"S1":"outdated"}`, "jev_filtered"},
		{`,"drop":[1]`, "jev_filtered"},
		{`,"drop":["S1:unknown"]`, "jev_filtered"},
		{`,"drop":["S1:low_rel","S1:dup"]`, "jev_filtered"},
		{`,"drop":["S1:dup:日期冲突"]`, "duplicate"},
		{`,"drop":["S1:outdated:附加不可公开的长篇原话"]`, "outdated"},
		{`,"drop":["S1:outdated:私有数据"]`, "outdated"},
		{`,"drop":["S1:low_rel:私有数据"]`, "low_relevance"},
	} {
		trace.Decide(`{"keep":["M1"],"open":[],"reason":"summary"` + tc.extra + `}`)
		code, note := trace.DropReason("S1")
		if trace.Fallback != "" || !slices.Equal(trace.Keep, []string{"M1"}) || !slices.Equal(trace.Dropped, []string{"S1"}) ||
			code != tc.code || note != "" || strings.Count(strings.Join(trace.DropReasons, ""), ":") > 1 {
			t.Fatal(tc.extra, trace)
		}
	}
	// A failed or skipped review has no negative evidence, including on reuse.
	trace.Decide("invalid")
	if code, note := trace.DropReason("S1"); code != "" || note != "" || trace.Fallback == "" || len(trace.Dropped)+len(trace.DropReasons) != 0 {
		t.Fatal(trace)
	}
	trace.Dropped, trace.DropReasons = []string{"S1"}, []string{"S1:dup"}
	if code, _ := trace.DropReason("S1"); code != "" || trace.CompactDropReasons() != nil {
		t.Fatal(trace)
	}
}
