package postgres

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestDayActivityAndBudgetBreakdownNeverDoubleCountHeldCalls(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), context.Background()
	workspaceCommand(t, s, scope, workspace.Command{Type: "updateSettings", Patch: kernel.JSON(map[string]string{"timezone": "Australia/Sydney"})})

	loc, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().In(loc).Format(time.DateOnly)

	// 1. Settled pay-per-use API call (embedding): 0.004
	apiRes, apiUsage, apiCall := memory.NewID(), memory.NewID(), memory.NewID()
	if _, err := s.Pool.Exec(ctx, `INSERT INTO background_usage(owner_id,id,reserved_cost,stage) VALUES($1,$2,0.004,'source.embed')`, string(scope.OwnerID), string(apiRes)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO model_usage(owner_id,id,purpose,agent_id,model,input_tokens,output_tokens,cost) VALUES($1,$2,'embedding','openai-embedding','text-embedding-3-small',20000,0,0.004)`, string(scope.OwnerID), string(apiUsage)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO model_calls(owner_id,id,execution_id,root_execution_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,input_manifest,outcome,reservation_id,usage_id,accounting_state,started_at,finished_at)
		VALUES($1,$2,$2,$2,1,5,'embedding','source.embed','openai-embedding','text-embedding-3-small','{}'::jsonb,'returned',$3,$4,'settled',clock_timestamp(),clock_timestamp())`, string(scope.OwnerID), string(apiCall), string(apiRes), string(apiUsage)); err != nil {
		t.Fatal(err)
	}

	// 2. Settled subscription call (chatgpt): 0.009 + 0.002 cache savings
	subRes, subUsage, subCall := memory.NewID(), memory.NewID(), memory.NewID()
	if _, err := s.Pool.Exec(ctx, `INSERT INTO background_usage(owner_id,id,reserved_cost,stage) VALUES($1,$2,0.009,'source.extract')`, string(scope.OwnerID), string(subRes)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO model_usage(owner_id,id,purpose,agent_id,model,input_tokens,cached_input_tokens,output_tokens,cost,cost_estimated,cache_savings) VALUES($1,$2,'extraction','chatgpt','gpt-6.1-sol',1000,500,100,0.009,true,0.002)`, string(scope.OwnerID), string(subUsage)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO model_calls(owner_id,id,execution_id,root_execution_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,input_manifest,outcome,reservation_id,usage_id,accounting_state,started_at,finished_at)
		VALUES($1,$2,$2,$2,1,5,'extraction','source.extract','chatgpt','gpt-6.1-sol','{}'::jsonb,'returned',$3,$4,'settled',clock_timestamp(),clock_timestamp())`, string(scope.OwnerID), string(subCall), string(subRes), string(subUsage)); err != nil {
		t.Fatal(err)
	}

	// 3. Unknown/held call that has BOTH a usage_id (0.005 estimate) AND a held reservation (0.025).
	// Regression check: must appear ONLY in heldReservations, NEVER double-counted in settled.
	heldRes, heldUsage, heldCall := memory.NewID(), memory.NewID(), memory.NewID()
	if _, err := s.Pool.Exec(ctx, `INSERT INTO background_usage(owner_id,id,reserved_cost,stage) VALUES($1,$2,0.025,'source.extract')`, string(scope.OwnerID), string(heldRes)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO model_usage(owner_id,id,purpose,agent_id,model,input_tokens,output_tokens,cost,input_estimated,cost_estimated) VALUES($1,$2,'extraction','chatgpt','gpt-6.1-sol',5000,0,0.005,true,true)`, string(scope.OwnerID), string(heldUsage)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO model_calls(owner_id,id,execution_id,root_execution_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,input_manifest,outcome,error_code,reservation_id,usage_id,accounting_state,started_at,finished_at)
		VALUES($1,$2,$2,$2,1,5,'extraction','source.extract','chatgpt','gpt-6.1-sol','{}'::jsonb,'unknown','provider_outcome_unknown',$3,$4,'held',clock_timestamp(),clock_timestamp())`, string(scope.OwnerID), string(heldCall), string(heldRes), string(heldUsage)); err != nil {
		t.Fatal(err)
	}

	// 4. Rate-limited rejected call: settled at 0 with NULL usage_id (must NOT count as unknownCost).
	rlCall := memory.NewID()
	if _, err := s.Pool.Exec(ctx, `INSERT INTO model_calls(owner_id,id,execution_id,root_execution_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,input_manifest,outcome,error_code,accounting_state,started_at,finished_at)
		VALUES($1,$2,$2,$2,1,5,'extraction','source.extract','chatgpt','gpt-6.1-sol','{}'::jsonb,'failed','provider_rate_limited','settled',clock_timestamp(),clock_timestamp())`, string(scope.OwnerID), string(rlCall)); err != nil {
		t.Fatal(err)
	}

	day := readDayActivity(t, s, scope, today, 0, 0)
	if math.Abs(day.Cost.Settled-0.013) > 1e-9 {
		t.Fatalf("DayActivity.Cost.Settled double-counted held call: got %.6f want 0.013", day.Cost.Settled)
	}
	if math.Abs(day.Cost.HeldReservations-0.025) > 1e-9 {
		t.Fatalf("DayActivity.Cost.HeldReservations mismatch: got %.6f want 0.025", day.Cost.HeldReservations)
	}
	if day.Cost.UnknownCostInvocations != 1 {
		t.Fatalf("expected exactly 1 unknown-cost invocation (held call), got %d", day.Cost.UnknownCostInvocations)
	}

	state, err := s.Snapshot(ctx, scope)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(state.BudgetUsage-0.038) > 1e-9 {
		t.Fatalf("WorkspaceState.BudgetUsage mismatch: got %.6f want 0.038", state.BudgetUsage)
	}
	if state.BudgetBreakdown == nil {
		t.Fatal("WorkspaceState.BudgetBreakdown is nil")
	}
	b := state.BudgetBreakdown
	if math.Abs(b.Total-0.038) > 1e-9 || math.Abs(b.Settled-0.013) > 1e-9 || math.Abs(b.Held-0.025) > 1e-9 ||
		math.Abs(b.APISettled-0.004) > 1e-9 || math.Abs(b.SubscriptionEst-0.009) > 1e-9 || math.Abs(b.CacheSavings-0.002) > 1e-9 {
		t.Fatalf("unexpected BudgetBreakdown: %+v", b)
	}
}

func TestRateLimitedDeferralPausesSiblingLLMJobsWithoutBlockingIndexing(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), context.Background()

	// Create 3 active sources so Claim can lease their jobs cleanly.
	var srcIDs []memory.ID
	for i := 0; i < 3; i++ {
		ref := b1Source(t, s, scope, "rate-limit-test", "synthetic body for rate limit deferral", "manual")
		srcIDs = append(srcIDs, ref.ID)
	}
	// Clear auto-enqueued chunk jobs so this test isolates exact LLM vs index stages.
	if _, err := s.Pool.Exec(ctx, `DELETE FROM memory_jobs WHERE owner_id=$1`, string(scope.OwnerID)); err != nil {
		t.Fatal(err)
	}
	// Enqueue 3 extraction jobs, 1 compare job, plus 2 indexing jobs (embed + tokenize).
	enqueue := func(record memory.ID, stage string) {
		if _, err := s.Pool.Exec(ctx, `INSERT INTO memory_jobs(id,owner_id,record_id,record_version,stage) VALUES($1,$2,$3,1,$4)`, string(memory.NewID()), string(scope.OwnerID), string(record), stage); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range srcIDs {
		enqueue(id, "source.extract")
	}
	enqueue(srcIDs[0], "memory.compare:2:test-group")
	enqueue(srcIDs[0], "source.embed")
	enqueue(srcIDs[0], "source.tokenize")

	// Claim one extraction job and defer it with provider_rate_limited (NoAttempt=true).
	job, err := s.Claim(ctx, 5*time.Minute)
	if err != nil || job == nil {
		t.Fatalf("claim failed: job=%v err=%v", job, err)
	}
	until := time.Now().Add(15 * time.Minute).UTC().Truncate(time.Second)
	if err := s.Defer(ctx, *job, "provider_rate_limited", until, true); err != nil {
		t.Fatal(err)
	}

	// Verify: deferred job kept attempts=0, sibling LLM jobs moved to >= until, indexing jobs stayed ready!
	rows, err := s.Pool.Query(ctx, `SELECT id::text, stage, attempts, available_at FROM memory_jobs WHERE owner_id=$1`, string(scope.OwnerID))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	llmPaused, indexReady := 0, 0
	for rows.Next() {
		var id, stage string
		var attempts int
		var avail time.Time
		if err := rows.Scan(&id, &stage, &attempts, &avail); err != nil {
			t.Fatal(err)
		}
		if attempts != 0 {
			t.Fatalf("rate-limit deferral burned attempt on %s: attempts=%d", stage, attempts)
		}
		if stage == "source.embed" || stage == "source.tokenize" {
			if avail.After(time.Now().Add(time.Minute)) {
				t.Fatalf("indexing stage %s was incorrectly delayed to %v", stage, avail)
			}
			indexReady++
		} else {
			if id == string(job.ID) && !avail.Equal(until) {
				t.Fatal("trigger moved", avail)
			}
			if avail.Before(until) || avail.After(until.Add(2*time.Minute)) {
				t.Fatalf("LLM stage %s was not paused until %v (available_at=%v)", stage, until, avail)
			}
			llmPaused++
		}
	}
	if llmPaused != 4 || indexReady != 2 {
		t.Fatalf("unexpected job counts: llmPaused=%d indexReady=%d", llmPaused, indexReady)
	}
}
