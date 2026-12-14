package extraction

import (
	"context"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

type emailEvidence struct {
	*sourceStore
	decisions []Decision
	relations []RelationHint
}

func (s *emailEvidence) Remember(_ context.Context, d Decision, _ memory.SourceResult, _ string, _ bool) (memory.ID, error) {
	s.decisions = append(s.decisions, d)
	return "m", nil
}
func (s *emailEvidence) SaveRelations(_ context.Context, _ memory.Ref, rels []RelationHint) error {
	s.relations = rels
	return nil
}

func TestHistoricalEmailKeepsStatementsRelationshipsAndFutureDatesWithoutProposals(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	sent := now.AddDate(-1, 0, 0)
	const fact = "Alice works at GoDaddy"
	const renewal = "Domain renewal due 2027-01-15"
	src := source("gmail", fact+". "+renewal+". Send slides by 2025-12-30.", &memory.SourceContext{Role: "email"})
	src.Source.ExpressedAt, src.Source.RecordedAt = &sent, now
	store := &emailEvidence{sourceStore: newSourceStore()}
	result := Result{Source: src, Location: time.UTC, MentionText: src.Source.Text, Output: Output{
		Items: []Item{
			{Kind: "task", Text: "Send slides", Quote: "Send slides", When: &When{From: "2025-12-30", To: "2025-12-30", Precision: "day", Quote: "2025-12-30"}},
			{Kind: "idea", Text: "Prepare slides", Quote: "Send slides"},
			{Kind: "memory", Nature: "fact", Text: fact, Quote: fact, Subject: "Alice", People: []string{"Alice"}, Organizations: []string{"GoDaddy"}},
			{Kind: "memory", Nature: "fact", Text: "Domain renewal", Quote: "Domain renewal"},
			{Kind: "task", Text: renewal, Quote: renewal, When: &When{From: "2027-01-15", To: "2027-01-15", Precision: "day", Quote: "2027-01-15"}},
		},
		Relations: []RelationHint{{From: "Alice", To: "GoDaddy", Relation: "works_at", Quote: fact}},
		Signals:   []Signal{{IdeaID: "old"}},
	}}
	if err := ApplySource(t.Context(), store, memory.Ref{}, result, now); err != nil {
		t.Fatal(err)
	}
	if len(store.created) != 0 || len(store.candidates) != 3 || store.signals != 0 || len(store.decisions) != 3 || len(store.relations) != 1 || len(store.decisions[0].Mentions) != 2 {
		t.Fatalf("unexpected extraction: %+v %+v", store, store.sourceStore)
	}
	for _, candidate := range store.candidates {
		if candidate.Kind != "memory" || candidate.State != "accepted" {
			t.Fatalf("open proposal: %+v", candidate)
		}
	}
	deadline := store.decisions[2]
	if store.decisions[1].Item.MemoryLayer != "reference" || deadline.EventFrom == nil || deadline.EventFrom.Format("2006-01-02") != "2027-01-15" {
		t.Fatalf("missing reference or expiry: %+v", store.decisions)
	}
}

func TestEmailProposalCutoffUsesIngestionTimeAndOnlyAppliesToEmail(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		connector string
		age       time.Duration
		want      Action
	}{
		{"gmail", 30 * 24 * time.Hour, Capture},
		{"gmail", 30*24*time.Hour + time.Second, Skip},
		{"gmail-attachment", 31 * 24 * time.Hour, Skip},
		{"email-import", 31 * 24 * time.Hour, Skip},
		{"capture", 31 * 24 * time.Hour, Capture},
	} {
		src := source(tc.connector, plain.Text, nil)
		sent := now.Add(-tc.age)
		src.Source.ExpressedAt, src.Source.RecordedAt = &sent, now
		if got := Decide(plain, Facts{Source: src, Reference: now.AddDate(1, 0, 0)}); got.Action != tc.want {
			t.Errorf("%+v: %+v", tc, got)
		}
	}
}
