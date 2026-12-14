package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace/butler"
)

type patrolResult struct{}

func (patrolResult) GenerateForJob(_ context.Context, _ worker.Job, _ string, _ prompts.Definition, _ string, in json.RawMessage, _ []memory.Ref) (json.RawMessage, string, error) {
	return in, `{"relevant":true,"rationale":"Check the vendor account","draftBody":"","expiresOrDueAt":""}`, nil
}

func TestButlerPatrolDiscoversNewWorkspaceOwners(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	p := butler.Patrol{Store: s, Now: time.Now}
	if n, err := p.ScheduleAll(ctx); err != nil || n != 0 {
		t.Fatalf("empty workspace list queued %d jobs, err = %v", n, err)
	}
	at := time.Now().Add(-time.Hour)
	notice := connectors.Record{ID: "gmail:notice", Title: "Domain renewal", Text: "Renewal due soon", MediaType: "message/rfc822", ExpressedAt: &at, Role: "email"}
	for range 2 {
		if _, err := s.IngestConnectorRecord(ctx, owner(), "gmail", notice); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := p.ScheduleAll(ctx); err != nil || n != 2 {
		t.Fatalf("two owners queued %d jobs, err = %v", n, err)
	}
}

func TestButlerPatrolDeduplicatesSourceAndCommitsTaskWithAlert(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	sc := owner()
	at := time.Now().Add(-time.Hour)
	src, err := s.IngestConnectorRecord(ctx, sc, "gmail", connectors.Record{ID: "gmail:notice", Title: "GoDaddy domain renewal", Text: "Please review your renewal", MediaType: "message/rfc822", ExpressedAt: &at, Branch: "owner@example.org", Role: "email", Mail: &connectors.MailHeaders{From: "no-reply@example.org"}})
	if err != nil {
		t.Fatal(err)
	}
	p := butler.Patrol{Store: s, Now: time.Now, Generator: patrolResult{}}
	for _, want := range []int{1, 0} {
		n, err := p.Schedule(ctx, sc)
		if err != nil || n != want {
			t.Fatal(n, err)
		}
	}
	j := worker.Job{OwnerID: sc.OwnerID, Record: src.Ref, LeaseToken: memory.NewID()}
	if err = s.Pool.QueryRow(ctx, `UPDATE memory_jobs SET state='leased',lease_token=$2,lease_until=now()+interval '1 minute' WHERE owner_id=$1 AND stage LIKE 'memory.butler:%' RETURNING id::text,stage`, string(sc.OwnerID), string(j.LeaseToken)).Scan(&j.ID, &j.Stage); err != nil {
		t.Fatal(err)
	}
	if err = p.Process(ctx, j); err != nil {
		t.Fatal(err)
	}
	pending, err := s.PendingButler(ctx, sc)
	if err != nil || len(pending) != 1 || pending[0].Kind != butler.Bill {
		t.Fatal(pending, err)
	}
	key := pending[0].Key()
	r := butler.Review{Store: s}
	if _, err = r.Act(ctx, owner(), key, "td", ""); !errors.Is(err, memory.ErrConflict) {
		t.Fatal(err)
	}
	if _, err = r.Act(ctx, sc, key, "td", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Act(ctx, sc, key, "td", ""); !errors.Is(err, memory.ErrConflict) {
		t.Fatal(err)
	}
	var n int
	if err = s.Pool.QueryRow(ctx, `SELECT count(*) FROM work_items WHERE owner_id=$1 AND kind='task' AND document->'sources'->0->>'sourceId'=$2`, string(sc.OwnerID), string(src.ID)).Scan(&n); err != nil || n != 1 {
		t.Fatal(err, n)
	}
}
