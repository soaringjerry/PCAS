package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// Jobs for imported history are given their lower priority when they are
// queued, so a claim finds the next job at the head of the queue: something
// said now is taken before the import's backlog, without examining it all.
func TestImportedHistoryJobsAreQueuedBehindFreshOnes(t *testing.T) {
	s, scope := b4Store(t), owner()
	ctx := context.Background()
	b4SmallChunks(t, 1)
	conversations := b4Conversations(t, "window", 40)
	id, archive := b4ImportFile(t, s, scope, "window.zip", b4Zip(t, b4Export(conversations), false), map[string]string{"organize": "now"})
	b4Complete(t, s, scope, id, archive)
	var fresh, history int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE priority<10),count(*) FILTER (WHERE priority>=10) FROM memory_jobs WHERE owner_id=$1 AND state='queued'`, string(scope.OwnerID)).Scan(&fresh, &history); err != nil {
		t.Fatal(err)
	}
	if fresh != 0 || history < 40 {
		t.Fatalf("queued import jobs: %d ahead of fresh input, %d behind it", fresh, history)
	}
	st := workspaceCommand(t, s, scope, workspace.Command{Type: "addTask", Title: "刚说的事"})
	_ = st
	var said string
	if err := s.Pool.QueryRow(ctx, `SELECT j.record_id::text FROM memory_jobs j WHERE j.owner_id=$1 AND j.state='queued' AND j.priority<10 ORDER BY j.created_at DESC LIMIT 1`, string(scope.OwnerID)).Scan(&said); err != nil {
		t.Fatal("something said now queued no job ahead of the import", err)
	}
	job, err := s.Claim(ctx, time.Minute)
	if err != nil || job == nil {
		t.Fatal("claim", err)
	}
	if string(job.Record.ID) != said {
		t.Fatalf("claimed %s (%s) before what was just said", job.Record.ID, job.Stage)
	}
	// The windowed claim and the whole-queue claim agree on what comes next.
	var windowed, whole string
	pick := func(query string) string {
		tx, err := s.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var jobID, a, b, d, e, f string
		var v, n int
		if err := tx.QueryRow(ctx, query, 60.0, "11111111-1111-4111-8111-111111111111", 5).Scan(&jobID, &a, &b, &v, &d, &n, &e, &f); err != nil {
			t.Fatal(err)
		}
		return jobID
	}
	windowed, whole = pick(claimWindowed), pick(claimWhole)
	if windowed != whole {
		t.Fatalf("windowed claim took %s, whole-queue claim %s", windowed, whole)
	}
}

func TestClaimPreferredGroupsStageFamilyWithinPriorityBand(t *testing.T) {
	s, scope := testStore(t), owner()
	ctx := context.Background()

	// Seed three active records with jobs in two priority bands:
	// - Priority 5 (band 5): memory.organize:a (oldest), memory.graph_weave:b, memory.organize:c
	// - Priority 2 (higher priority): source.chunk
	enqueue := func(stage string, priority int, age time.Duration) memory.ID {
		t.Helper()
		recID := memory.NewID()
		tx, err := s.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO memory_records(owner_id,id,kind,version,memory_origin) VALUES($1,$2,'source',1,'owner')`, string(scope.OwnerID), string(recID)); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO record_versions(owner_id,record_id,version) VALUES($1,$2,1)`, string(scope.OwnerID), string(recID)); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
		if err := kernel.Enqueue(ctx, tx, scope.OwnerID, recID, 1, stage); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if _, err := tx.Exec(ctx, `UPDATE memory_jobs SET priority=$1,available_at=$2,created_at=$2 WHERE owner_id=$3 AND record_id=$4 AND stage=$5`,
			priority, at, string(scope.OwnerID), string(recID), stage); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		return recID
	}

	enqueue("memory.graph_weave:1", 5, 30*time.Second)
	enqueue("memory.organize:1", 5, 20*time.Second)
	enqueue("memory.graph_weave:2", 5, 10*time.Second)

	// Preferring memory.organize in priority band 5 picks memory.organize:1 ahead
	// of the older memory.graph_weave:1 inside the same priority band.
	first, err := s.ClaimPreferred(ctx, time.Minute, "memory.organize", 5)
	if err != nil || first == nil {
		t.Fatalf("ClaimPreferred(memory.organize, 5) = %v, %v", first, err)
	}
	if first.Stage != "memory.organize:1" || first.Priority != 5 {
		t.Fatalf("expected memory.organize:1 at priority 5, got stage=%q priority=%d", first.Stage, first.Priority)
	}

	// A strictly higher priority job (priority 2) still beats affinity in band 5.
	enqueue("source.chunk", 2, 1*time.Second)
	second, err := s.ClaimPreferred(ctx, time.Minute, "memory.graph_weave", 5)
	if err != nil || second == nil {
		t.Fatalf("ClaimPreferred with higher-priority job = %v, %v", second, err)
	}
	if second.Stage != "source.chunk" || second.Priority != 2 {
		t.Fatalf("expected higher-priority source.chunk (2) to beat band-5 affinity, got stage=%q priority=%d", second.Stage, second.Priority)
	}

	// Once band 2 is drained, band 5 affinity resumes for memory.graph_weave.
	third, err := s.ClaimPreferred(ctx, time.Minute, "memory.graph_weave", 5)
	if err != nil || third == nil {
		t.Fatalf("ClaimPreferred(memory.graph_weave, 5) = %v, %v", third, err)
	}
	if third.Stage != "memory.graph_weave:1" || third.Priority != 5 {
		t.Fatalf("expected memory.graph_weave:1, got stage=%q priority=%d", third.Stage, third.Priority)
	}
}
