package contextbuilder

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestJEVReviewsBoundedMaskedSummariesFromBothRankings(t *testing.T) {
	const uuid = "0f8fad5b-d9cb-469f-a165-70867728950e"
	at := time.Date(2026, 12, 3, 23, 30, 0, 0, time.UTC)
	var claims []Claim
	sent := map[string]workspace.Memory{}
	for i := 4; i <= 39; i++ {
		id := fmt.Sprintf("M%d", i)
		claims = append(claims, Claim{Label: id, Ref: memory.Ref{ID: uuid, Version: 1, Kind: memory.ClaimKind}})
		sent[id] = workspace.Memory{ExpressedAt: at.Format(time.RFC3339), Trust: "stated", Text: "金额\n" + uuid + strings.Repeat("字", 200)}
	}
	excerpts := []memory.RecallExcerpt{{Ref: source(uuid), Connector: "gmail", Title: "账单\n" + uuid, Text: "未展开的原文", ExpressedAt: &at}}
	trace := NewJEVTrace("核对\n"+uuid, claims, sent, excerpts, time.FixedZone("UTC+8", 8*3600))
	if len(trace.Candidates) != 32 || trace.Candidates[0].ID != "M4" || trace.Candidates[1].ID != "S1" {
		t.Fatalf("unexpected review order: %+v", trace.Candidates)
	}
	for _, c := range trace.Candidates {
		if !strings.HasPrefix(c.Line, c.ID+" | 2026-12-04 | ") || utf8.RuneCountInString(c.Line) > 90 || strings.ContainsAny(c.Line, "\n\r") {
			t.Fatal(c)
		}
	}
	trace.Decide(`{"keep":["M4","M4","M1","S1","M5","M6","M7","M8","M9"],"open":["S3","M9","M4","M4","S1","M5"],"reason":"` + uuid + strings.Repeat("合", 100) + `"}`)
	if !slices.Equal(trace.Keep, []string{"M4", "S1", "M5", "M6", "M7", "M8"}) || !slices.Equal(trace.Open, []string{"M4", "S1"}) || len(trace.Dropped) != 26 || trace.Dropped[0] != "M9" || utf8.RuneCountInString(trace.Reason) != 80 {
		t.Fatal(trace)
	}
	record, err := json.Marshal(trace)
	if err != nil || !strings.Contains(string(record), `"_reason":`) || strings.Contains(trace.Prompt(), "_reason") {
		t.Fatal(err, string(record))
	}
	for _, data := range []string{string(record), trace.Prompt()} {
		if !json.Valid([]byte(data)) || strings.Contains(data, uuid) || strings.Contains(data, "未展开的原文") {
			t.Fatal(data)
		}
	}
}

func TestJEVSeparatesAnEmptySelectionFromAnInvalidReply(t *testing.T) {
	for _, raw := range []string{`{}`, `{"keep":null,"open":[],"reason":"x"}`, `{"keep":["S1"],"open":["S1"]}`, `{"keep":[],"open":[],"reason":"x","extra":0}`, `{"keep":[],"open":[],"reason":"x"}{}`} {
		trace := NewJEVTrace("问题", nil, nil, []memory.RecallExcerpt{{Title: "票据"}}, time.UTC)
		trace.Decide(raw)
		if trace.Fallback == "" || len(trace.Open)+len(trace.Keep)+len(trace.Dropped) != 0 {
			t.Fatal(raw, trace)
		}
	}
	trace := NewJEVTrace("问题", nil, nil, []memory.RecallExcerpt{{Title: "票据"}}, time.UTC)
	trace.Decide(`{"keep":[],"open":[],"reason":"无关"}`)
	if trace.Fallback != "" || len(trace.Open) != 0 || !slices.Equal(trace.Dropped, []string{"S1"}) {
		t.Fatal(trace)
	}
}

func TestBudgetEvidencePreservesAnchorsAndPermissionProofs(t *testing.T) {
	long := strings.Repeat("账", 900)
	window := memory.ConversationResult{ProofRefs: []memory.Ref{source("proof")}, Messages: []memory.ConversationMessage{
		{Text: long}, {Text: "条款" + long, Anchor: true}, {Text: "邻居"},
	}}
	groups := []EvidenceGroup{{Label: "M1", Window: window}, {Label: "M2", Window: window}}
	got := BudgetEvidence(groups, 1400)
	if len(got) != 2 || groups[0].Window.Messages[1].Text != "条款"+long {
		t.Fatal("lost a window or mutated the source")
	}
	for _, group := range got {
		w := group.Window
		if len(w.Messages) != 1 || !w.Messages[0].Anchor || !strings.HasPrefix(w.Messages[0].Text, "条款") || utf8.RuneCountInString(w.Messages[0].Text) != 700 || len(w.Gaps) == 0 || !slices.Equal(w.ProofRefs, window.ProofRefs) {
			t.Fatal(w)
		}
	}
}

func TestFencedReviewKeepsValidOpenRequestsAndRejectsExtraFields(t *testing.T) {
	for _, extra := range []string{"", `,"other":true`} {
		trace := NewJEVTrace("q", nil, nil, []memory.RecallExcerpt{{Title: "receipt"}}, time.UTC)
		trace.Decide("```json\n" + `{"keep":[],"open":["S3","S1","S1"],"reason":"check"` + extra + "}\n```")
		if extra != "" {
			if trace.Fallback != "invalid_output" {
				t.Fatal(trace)
			}
		} else if !slices.Equal(trace.Keep, []string{"S1"}) || !slices.Equal(trace.Open, trace.Keep) || len(trace.Dropped) != 0 {
			t.Fatal(trace)
		}
	}
}

func TestDecisionReasonSurvivesEvidenceValidation(t *testing.T) {
	trace := JEVTrace{Candidates: []JEVCandidate{{ID: "M1"}}}
	labels := `{"keep":["M1"],"open":["M1"],"_reason":"check"}`
	local := trace
	trace.Decide(labels)
	local.DecideLocal(labels)
	if trace.Fallback != "" || trace.Reason != "check" || !slices.Equal(trace.Open, []string{"M1"}) || local.Fallback != "invalid_output" {
		t.Fatal(trace, local)
	}
}

func TestJEVUsesPermanentShortPointerIDsWhenPresent(t *testing.T) {
	at := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	claims := []Claim{{Label: "M1024", Ref: memory.Ref{ID: "c1", Version: 1, Kind: memory.ClaimKind}}}
	sent := map[string]workspace.Memory{
		"M1024": {ID: "c1", ShortID: 1024, ExpressedAt: at.Format(time.RFC3339), Trust: "confirmed", Text: "永久编号记忆"},
	}
	excerpts := []memory.RecallExcerpt{{Ref: source("s1"), ShortID: 4821, Connector: "gmail", Title: "航班确认单", Text: "正文", ExpressedAt: &at}}
	trace := NewJEVTrace("航班", claims, sent, excerpts, time.UTC)
	if len(trace.Candidates) != 2 || trace.Candidates[0].ID != "M1024" || trace.Candidates[1].ID != "S4821" {
		t.Fatalf("expected permanent pointer IDs M1024/S4821, got %+v", trace.Candidates)
	}
	trace.Decide(`{"keep":["M1024","S4821"],"open":["S4821"],"reason":"确认航班"}`)
	if trace.Fallback != "" || !slices.Equal(trace.Keep, []string{"M1024", "S4821"}) || !slices.Equal(trace.Open, []string{"S4821"}) {
		t.Fatalf("unexpected JEV decision: %+v", trace)
	}
}
