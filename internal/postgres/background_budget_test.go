package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/interpretation/comparison"
	"github.com/soaringjerry/PCAS/internal/worker"
)

func TestBackgroundBudgetDefersOnlyPaidJobsAndDoesNotSpendAttempts(t *testing.T) {
	ctx, s, scope := t.Context(), testStore(t), owner()
	ref := b1Source(t, s, scope, "Budget", "Synthetic content", "manual")
	j := leaseStage(t, s, scope, ref, comparison.Stage+":2:budget")
	t.Setenv("PCAS_DAILY_BACKGROUND_BUDGET_USD", "2")
	reserve := func(cost float64, job *worker.Job) string {
		t.Helper()
		id, err := s.ReserveModelCostID(ctx, scope.OwnerID, cost, job)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	reserve(1, nil)
	id := reserve(2, &j)
	if err := s.SettleModelCost(ctx, scope.OwnerID, id, 1.5); err != nil {
		t.Fatal(err)
	}
	reserve(0.5, &j)
	reserve(0, &j)
	reserve(1, nil)
	err := s.ReserveModelCost(ctx, scope.OwnerID, 0.01, &j)
	var delayed *worker.JobError
	if !errors.As(err, &delayed) || delayed.Code != "budget_deferred" || !delayed.NoAttempt || !delayed.Until.After(time.Now()) {
		t.Fatal(err)
	}
	if err := s.Defer(ctx, j, delayed.Code, delayed.Until, delayed.NoAttempt); err != nil {
		t.Fatal(err)
	}
	var attempts int
	var total float64
	if err := s.Pool.QueryRow(ctx, `SELECT attempts,(SELECT sum(reserved_cost) FROM background_usage WHERE owner_id=$1)
 FROM memory_jobs WHERE owner_id=$1 AND id=$2 AND state='queued' AND available_at>now()`, scope.OwnerID, j.ID).Scan(&attempts, &total); err != nil || attempts != 0 || total != 4 {
		t.Fatal(attempts, total, err)
	}
}

func TestMaintenanceCannotReserveLastFifthOfDailyBudget(t *testing.T) {
	ctx, s, scope := t.Context(), testStore(t), owner()
	ref := b1Source(t, s, scope, "Budget", "Synthetic content", "manual")
	job := leaseStage(t, s, scope, ref, "memory.entity_candidates:1:batch")
	t.Setenv("PCAS_DAILY_BACKGROUND_BUDGET_USD", "")
	if err := s.ReserveModelCost(ctx, scope.OwnerID, 0, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `UPDATE workspace_owners SET settings=jsonb_set(settings,'{dailyBudget}','10') WHERE owner_id=$1`, scope.OwnerID); err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveModelCost(ctx, scope.OwnerID, 8, &job); err != nil {
		t.Fatal(err)
	}
	var wait *worker.JobError
	if err := s.ReserveModelCost(ctx, scope.OwnerID, 0.01, &job); !errors.As(err, &wait) || wait.Code != "budget_deferred" || !wait.NoAttempt {
		t.Fatal(err)
	}
	if err := s.ReserveModelCost(ctx, scope.OwnerID, 2, nil); err != nil {
		t.Fatal(err)
	}
}
