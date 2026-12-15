package graphintel

import (
	"fmt"
	"testing"
	"time"
)

func trialDeadline() DetectiveDataset {
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	ds := DetectiveDataset{
		Now: now,
		Nodes: []TopologyNode{
			{EntityID: "area", Kind: "area"},
			{EntityID: "project", Kind: "project"},
			{EntityID: "org", Kind: "organization"},
			{EntityID: "self", Kind: "person", IsOwnerSelf: true},
		},
		ActivityByEntity: map[string][]EntityActivityPoint{},
		Deadlines: []DeadlineHint{{
			EntityIDs: []string{"area", "project", "org"}, ClaimID: "trial", SourceID: "mail",
			Title: "Domain renewal 2026-12-12", At: now.AddDate(0, 0, 2),
		}},
	}
	for _, n := range ds.Nodes {
		ds.ActivityByEntity[n.EntityID] = []EntityActivityPoint{
			{ClaimID: "trial", SourceID: "mail", Text: "Original invoice", At: now.AddDate(0, 0, -10)},
			{ClaimID: "details", SourceID: "mail", Text: "Billing details", At: now.AddDate(0, 0, -9)},
			{ClaimID: "subject", Text: "Domain policy", At: now.AddDate(0, 0, -8)},
		}
	}
	return ds
}

func TestDeadlineSelectsOneSpecificPairAndAnchorsEvidence(t *testing.T) {
	ds := trialDeadline()
	for i := 0; i < 7; i++ {
		ds.ActivityByEntity["org"] = append(ds.ActivityByEntity["org"], EntityActivityPoint{
			ClaimID: fmt.Sprint(i), Text: fmt.Sprintf("Unrelated credits %d", i/2), At: ds.Now.Add(-time.Duration(i) * time.Hour),
		})
	}
	got := MineCandidates(ds)
	if len(got) != 1 || got[0].EntityID != "org" || got[0].SecondaryEntityID != "project" {
		t.Fatalf("expected one organization/project alert, got %+v", got)
	}
	ev := got[0].Evidence
	if len(ev) != 5 || ev[0].ClaimID != "trial" || ev[1].ClaimID != "details" || ev[2].ClaimID != "subject" || ev[3].ClaimID != "0" || ev[4].ClaimID != "2" {
		t.Fatalf("wrong evidence order or duplicate excerpts: %+v", ev)
	}
	ds.Deadlines[0].At = ds.Deadlines[0].At.AddDate(0, 0, 1)
	ds.Deadlines[0].Title = "Domain renewal 2026-12-13"
	if next := MineCandidates(ds); len(next) != 1 || next[0].DedupeKey != got[0].DedupeKey {
		t.Fatalf("one-day shift changed identity: %+v", next)
	}
}

func TestDeadlinePrefersFocusedEntityAndExcludesOwnerAndAreas(t *testing.T) {
	ds := trialDeadline()
	ds.Nodes = append(ds.Nodes, TopologyNode{EntityID: "person", Kind: "person"})
	ds.ActivityByEntity["person"] = ds.ActivityByEntity["org"][:2]
	ds.Deadlines[0].EntityIDs = []string{"self", "org", "person", "project", "area"}
	got := MineCandidates(ds)
	if len(got) != 1 || got[0].EntityID != "person" || got[0].SecondaryEntityID != "org" {
		t.Fatalf("wrong focused pair %+v", got)
	}
	ds.Deadlines = nil
	ds.Edges = []TopologyEdge{
		{Source: "entity:area", Target: "entity:org", ValidTo: "2026-12-12", Label: "Domain 2026-12-12"},
		{Source: "entity:area", Target: "entity:self", ValidTo: "2026-12-11"},
	}
	got = MineCandidates(ds)
	if len(got) != 1 || got[0].EntityID != "org" || got[0].SecondaryEntityID != "" {
		t.Fatalf("wrong edge endpoints %+v", got)
	}
	ds.Edges[0].Label, ds.Edges[0].ValidTo = "Domain 2026-12-13", "2026-12-13"
	if next := MineCandidates(ds); len(next) != 1 || next[0].DedupeKey != got[0].DedupeKey {
		t.Fatalf("label date changed identity %+v", next)
	}
}

func TestDetectiveSuppressesReviewedEvidenceAndKeepsHighestScoringCandidate(t *testing.T) {
	ds := trialDeadline()
	ds.ActivityByEntity["org"] = append(ds.ActivityByEntity["org"],
		EntityActivityPoint{ClaimID: "four", SourceID: "other"}, EntityActivityPoint{ClaimID: "five"})
	ds.ActivityByEntity["project"] = ds.ActivityByEntity["org"]
	ds.Deadlines = append(ds.Deadlines, DeadlineHint{EntityIDs: []string{"project"}, At: ds.Now.AddDate(0, 0, 6), Title: "Other"})
	got := MineCandidates(ds)
	if len(got) != 1 || got[0].EntityID != "org" {
		t.Fatalf("expected higher scoring candidate only, got %+v", got)
	}
	ds.Deadlines = ds.Deadlines[:1]
	for _, state := range []string{"confirmed", "dismissed"} {
		ds.ExistingInsights = []ExistingInsightSummary{{
			Kind: InsightSilenceCliff, State: state,
			Evidence: []InsightSource{{ClaimID: "details"}, {SourceID: "other"}, {ClaimID: "subject"}, {ClaimID: "six"}, {ClaimID: "seven"}},
		}}
		if got := MineCandidates(ds); len(got) != 0 {
			t.Fatalf("%s card re-mined at 60%% overlap: %+v", state, got)
		}
		h := &ds.ExistingInsights[0]
		h.Evidence[2].ClaimID = "different"
		if len(MineCandidates(ds)) != 1 {
			t.Fatal("40% overlap suppressed a distinct event")
		}
		h.EntityID, h.Evidence = "org", h.Evidence[:4]
		if len(MineCandidates(ds)) != 0 {
			t.Fatal("same entity with 50% overlap was re-mined")
		}
		h.Evidence = []InsightSource{{ClaimID: "trial"}}
		if len(MineCandidates(ds)) != 0 {
			t.Fatal("triggering claim was re-mined")
		}
		h.Evidence = nil
		h.SecondaryEntityID = "project"
		if len(MineCandidates(ds)) != 0 {
			t.Fatal("reviewed expiry pair was re-mined")
		}
		h.Kind = InsightSayDoGap
		if len(MineCandidates(ds)) != 1 {
			t.Fatal("another kind suppressed an expiry")
		}
	}
}

func TestEvidenceOverlapDoesNotCountOneSourceOrReferenceTwice(t *testing.T) {
	a := []InsightSource{{ClaimID: "a", SourceID: "mail"}, {ClaimID: "b", SourceID: "mail"}, {}}
	for _, b := range [][]InsightSource{
		{{ClaimID: "a", SourceID: "mail"}, {ClaimID: "other"}, {}},
		{{SourceID: "mail"}, {SourceID: "mail"}, {}},
		{{ClaimID: "mail"}, {SourceID: "a"}, {}},
	} {
		if duplicateEvidence(a, b) || duplicateEvidence(b, a) {
			t.Fatalf("inflated overlap with %+v", b)
		}
	}
}
