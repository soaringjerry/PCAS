package postgres

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
)

func TestBackgroundWriteTxDisablesJITAndBoundedTimeouts(t *testing.T) {
	s, scope := testStore(t), owner()
	ctx := context.Background()

	var jit, lockTimeout, stmtTimeout string
	err := kernel.BackgroundWriteTx(ctx, s.Pool, scope.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SHOW jit").Scan(&jit); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SHOW lock_timeout").Scan(&lockTimeout); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SHOW statement_timeout").Scan(&stmtTimeout)
	})
	if err != nil {
		t.Fatalf("BackgroundWriteTx failed: %v", err)
	}
	if jit != "off" {
		t.Fatalf("expected jit=off inside BackgroundWriteTx, got %q", jit)
	}
	if lockTimeout != "100ms" {
		t.Fatalf("expected lock_timeout=100ms, got %q", lockTimeout)
	}
	if stmtTimeout != "1500ms" {
		t.Fatalf("expected statement_timeout=1500ms, got %q", stmtTimeout)
	}
}

func TestScheduleStatusIndependentTransactionsAndTransientYieldSummary(t *testing.T) {
	s, scope := testStore(t), owner()
	ctx := context.Background()
	secretaryModel(t, s, func(w http.ResponseWriter, r *http.Request) { statusFakeReply(t, w, r) })
	statusTestMemories(t, s, scope, 3)

	// ScheduleStatus succeeds across its split bounded transactions and queues a handover job.
	n, err := s.ScheduleStatus(ctx, time.Now())
	if err != nil {
		t.Fatalf("ScheduleStatus failed: %v", err)
	}
	if n < 1 {
		t.Fatalf("expected ScheduleStatus to enqueue at least one handover job, got %d", n)
	}

	// Second call while handover job is already pending short-circuits the handover hash cleanly.
	if _, err := s.ScheduleStatus(ctx, time.Now()); err != nil {
		t.Fatalf("second ScheduleStatus failed: %v", err)
	}

	// Transient schedule_background_write_busy stage events count as deferrals, not hard failures, in DayActivity summary.
	if _, err := s.Pool.Exec(ctx, `INSERT INTO background_stage_events(owner_id,stage,outcome,reason,count) VALUES($1,'memory.compare','failure','schedule_background_write_busy',1)`, string(scope.OwnerID)); err != nil {
		t.Fatal(err)
	}
	raw, err := s.DayActivity(ctx, scope, time.Now().UTC().Format(time.DateOnly), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Summary struct {
			Failures  int `json:"failures"`
			Deferrals int `json:"deferrals"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Summary.Failures != 0 || parsed.Summary.Deferrals < 1 {
		t.Fatalf("expected schedule_background_write_busy to count as deferral rather than failure, got %+v", parsed.Summary)
	}
}
