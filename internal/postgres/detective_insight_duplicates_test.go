package postgres

import (
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

func TestDetectiveRefreshesActiveCardAndHonorsFeedbackDuringScan(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	org := b3Entity(t, s, scope, "organization", "Voice Lab")
	project := b3Entity(t, s, scope, "project", "Recorder")
	item := graphintel.VerifiedInsight{
		Title: "Trial", Confidence: 0.9,
		Candidate: graphintel.DetectiveCandidate{
			Kind: graphintel.InsightSilenceCliff, EntityID: string(project), DedupeKey: "legacy",
			Metrics:  map[string]any{"expiryDate": "2026-12-12"},
			Evidence: []graphintel.InsightSource{{ClaimID: "a"}, {SourceID: "b"}, {ClaimID: "c"}},
		},
	}
	save := func(want int) {
		t.Helper()
		n, linked, err := s.SaveDetectiveInsights(ctx, scope.OwnerID, []graphintel.VerifiedInsight{item})
		if err != nil || n != want || linked != 0 {
			t.Fatalf("save = (%d, %d, %v), want (%d, 0, nil)", n, linked, err, want)
		}
	}
	save(1)
	initial, err := s.ListInsights(ctx, scope, "active")
	if err != nil || len(initial) != 1 {
		t.Fatalf("initial list = %+v, %v", initial, err)
	}
	id := initial[0].ID
	item.Candidate.DedupeKey = "expiry:org:a"
	item.Candidate.EntityID, item.Candidate.SecondaryEntityID = string(org), string(project)
	item.Candidate.Evidence[2].ClaimID = "d"
	save(1)
	item.Candidate.DedupeKey = "expiry:org:x"
	item.Candidate.Metrics["expiryDate"] = "2026-12-15"
	item.Candidate.Evidence = []graphintel.InsightSource{{ClaimID: "x"}, {SourceID: "y"}}
	save(1)
	ds, err := s.LoadDetectiveDataset(ctx, scope.OwnerID, time.Now())
	if err != nil || len(ds.ExistingInsights) != 1 {
		t.Fatalf("history = %+v, %v", ds.ExistingInsights, err)
	}
	h := ds.ExistingInsights[0]
	if h.ID != id || h.EntityID != string(org) || h.SecondaryEntityID != string(project) || h.ExpiryDate != "2026-12-15" || h.Evidence[0].ClaimID != "x" {
		t.Fatalf("wrong refreshed row %+v", h)
	}
	item.Title = "Delayed scan"
	item.Candidate.SecondaryEntityID = ""
	item.Candidate.DedupeKey = "other"
	for _, action := range []string{"confirm", "dismiss"} {
		got, err := s.SubmitInsightFeedback(ctx, scope, id, action, "")
		if err != nil || got.ID != id || got.Title != "Trial" {
			t.Fatalf("feedback = %+v, %v", got, err)
		}
		save(0)
	}
}

func TestDetectiveListsSpecificRecentLegacyCardAndKeepsHistory(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	area := b3Entity(t, s, scope, "area", "Business")
	org := b3Entity(t, s, scope, "organization", "Voice Lab")
	_, err := s.Pool.Exec(ctx, `
INSERT INTO memory_patterns(owner_id, id, kind, title, entity_id, state, dedupe_key, evidence_refs, updated_at)
SELECT $1, gen_random_uuid(), 'silence_cliff', title, entity, state, title,
       '[{"claimId":"a"},{"sourceId":"b"}]'::jsonb, now() - age
FROM (VALUES ('broad', $2::uuid, 'active', interval '0 days'),
             ('old', $3::uuid, 'active', interval '2 days'),
             ('specific', $3::uuid, 'active', interval '1 day'),
             ('recent', $3::uuid, 'resolved', interval '13 days'),
             ('past', $3::uuid, 'resolved', interval '15 days')) v(title,entity,state,age)`, scope.OwnerID, area, org)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"active", "confirmed"} {
		list, err := s.ListInsights(ctx, scope, state)
		if err != nil || len(list) != 1 || list[0].Title != "specific" {
			t.Fatalf("%s list = %+v, %v", state, list, err)
		}
		if state == "active" {
			for _, verdict := range []string{"dismiss", "confirm"} {
				_, err := s.SubmitInsightFeedback(ctx, scope, list[0].ID, verdict, "")
				if err != nil {
					t.Fatal(err)
				}
				if active, err := s.ListInsights(ctx, scope, "active"); err != nil || len(active) != 0 {
					t.Fatalf("duplicate reappeared after %s: %+v, %v", verdict, active, err)
				}
			}
			if _, err := s.Pool.Exec(ctx, "UPDATE memory_patterns SET state = 'confirmed' WHERE owner_id=$1 AND state='active'", scope.OwnerID); err != nil {
				t.Fatal(err)
			}
		}
	}
	ds, err := s.LoadDetectiveDataset(ctx, scope.OwnerID, time.Now())
	if err != nil || len(ds.ExistingInsights) != 4 || !ds.DismissedKeys["past"] || ds.KindFeedback[graphintel.InsightSilenceCliff].Confirmed != 3 {
		t.Fatalf("history = %+v, feedback = %+v, %v", ds.ExistingInsights, ds.KindFeedback, err)
	}
}

func TestConcurrentDetectiveScansWithDifferentKeysShareOneCard(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	start, results := make(chan struct{}), make(chan error, 2)
	for _, key := range []string{"manual", "scheduled"} {
		go func() {
			item := graphintel.VerifiedInsight{
				Title: key, Confidence: 0.8,
				Candidate: graphintel.DetectiveCandidate{
					Kind: graphintel.InsightSayDoGap, DedupeKey: key, Metrics: map[string]any{},
					Evidence: []graphintel.InsightSource{{ClaimID: "a"}, {SourceID: "b"}},
				},
			}
			<-start
			_, _, err := s.SaveDetectiveInsights(ctx, scope.OwnerID, []graphintel.VerifiedInsight{item})
			results <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	var count int
	if err := s.Pool.QueryRow(ctx, "SELECT count(*) FROM memory_patterns WHERE owner_id=$1", scope.OwnerID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("concurrent scans saved %d rows, want one, err=%v", count, err)
	}
}
