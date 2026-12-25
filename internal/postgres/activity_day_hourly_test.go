package postgres

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type dayActivityHourlyRow struct {
	Hour         int     `json:"hour"`
	Kind         string  `json:"kind"`
	Function     string  `json:"function"`
	Count        int     `json:"count"`
	Cost         float64 `json:"cost"`
	CacheSavings float64 `json:"cacheSavings"`
	Failures     int     `json:"failures"`
	Deferrals    int     `json:"deferrals"`
}

type dayActivityHourlyResponse struct {
	Date       string                 `json:"date"`
	Timezone   string                 `json:"timezone"`
	DayStart   string                 `json:"dayStart"`
	DayHours   int                    `json:"dayHours"`
	Hour       *int                   `json:"hour"`
	EventCount int                    `json:"eventCount"`
	Events     []json.RawMessage      `json:"events"`
	Hourly     []dayActivityHourlyRow `json:"hourly"`
}

func TestDayActivityHourlyAggregationHourFilterDSTAndOwnerIsolation(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), context.Background()

	// Use America/New_York on 2026-11-01 (a 25-hour fall-back DST day) to prove
	// elapsed-hour bucketing handles 25-hour local days cleanly.
	workspaceCommand(t, s, scope, workspace.Command{
		Type:  "updateSettings",
		Patch: kernel.JSON(map[string]string{"timezone": "America/New_York"}),
	})
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	dayStart := time.Date(2026, 11, 1, 0, 0, 0, 0, loc)
	h0 := dayStart.Add(20 * time.Minute)
	h24 := dayStart.Add(24*time.Hour + 15*time.Minute) // 23:15 EST on the 25h day (elapsed hour 24!)

	// Seed stage events (summing evidence.count), model usage, and a different owner's row.
	if _, err := s.Pool.Exec(ctx,
		`INSERT INTO background_stage_events(owner_id,stage,outcome,reason,count,at) VALUES
		 ($1,'memory.compare','deferred','compare_hourly_limit',4,$2),
		 ($1,'memory.compare','failure','schedule_background_write_busy',2,$2),
		 ($1,'source.extract','failure','model_call_failed',1,$3)`,
		string(scope.OwnerID), h0, h24); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx,
		`INSERT INTO model_usage(owner_id,id,at,purpose,agent_id,model,input_tokens,output_tokens,cost,cache_savings) VALUES
		 ($1,gen_random_uuid(),$2,'compare','model','gpt',1000,100,0.03,0.01),
		 ($1,gen_random_uuid(),$3,'extraction','model','gpt',500,50,0.02,0.005)`,
		string(scope.OwnerID), h0, h24); err != nil {
		t.Fatal(err)
	}
	otherOwner := owner()
	if _, err := s.Pool.Exec(ctx,
		`INSERT INTO background_stage_events(owner_id,stage,outcome,reason,count,at) VALUES($1,'memory.compare','success','',9,$2)`,
		string(otherOwner.OwnerID), h0); err != nil {
		t.Fatal(err)
	}

	// 1. Whole-day query with limit=1 must STILL return complete hourly buckets across the 25-hour DST day.
	raw, err := s.DayActivity(ctx, scope, "2026-11-01", 1, 0)
	if err != nil {
		t.Fatalf("DayActivity: %v", err)
	}
	var full dayActivityHourlyResponse
	if err := json.Unmarshal(raw, &full); err != nil {
		t.Fatal(err)
	}
	if full.DayHours != 25 || full.EventCount != 5 || len(full.Events) != 1 {
		t.Fatalf("expected 25h DST day with 5 events (1 paged), got dayHours=%d count=%d len=%d", full.DayHours, full.EventCount, len(full.Events))
	}
	var gotH0CompareStage, gotH0CompareUsage, gotH24ExtractStage bool
	for _, r := range full.Hourly {
		if r.Hour == 0 && r.Kind == "stage" && r.Function == "memory.compare" {
			gotH0CompareStage = r.Count == 6 && r.Deferrals == 2 && r.Failures == 0
		}
		if r.Hour == 0 && r.Kind == "usage" && r.Function == "compare" {
			gotH0CompareUsage = r.Count == 1 && r.Cost > 0.029 && r.CacheSavings > 0.009
		}
		if r.Hour == 24 && r.Kind == "stage" && r.Function == "source.extract" {
			gotH24ExtractStage = r.Count == 1 && r.Failures == 1
		}
	}
	if !gotH0CompareStage || !gotH0CompareUsage || !gotH24ExtractStage {
		t.Fatalf("unexpected hourly buckets: %+v", full.Hourly)
	}

	// 2. Narrowing to hour=24 returns ONLY the 2 events in elapsed hour 24.
	raw24, err := s.DayActivityHour(ctx, scope, "2026-11-01", 24, 50, 0)
	if err != nil {
		t.Fatalf("DayActivityHour(24): %v", err)
	}
	var only24 dayActivityHourlyResponse
	if err := json.Unmarshal(raw24, &only24); err != nil {
		t.Fatal(err)
	}
	if only24.Hour == nil || *only24.Hour != 24 || only24.EventCount != 2 || len(only24.Events) != 2 {
		t.Fatalf("expected hour=24 with 2 events, got %+v", only24)
	}

	// 3. Out-of-range hour (25 on a 25h day, or 23 on a 23h spring-forward day) is rejected.
	if _, err := s.DayActivityHour(ctx, scope, "2026-11-01", 25, 50, 0); err != memory.ErrInvalid {
		t.Fatalf("expected ErrInvalid for hour=25 on 25h day, got %v", err)
	}
	if _, err := s.DayActivityHour(ctx, scope, "2026-03-08", 23, 50, 0); err != memory.ErrInvalid {
		t.Fatalf("expected ErrInvalid for hour=23 on 23h spring-forward DST day, got %v", err)
	}

	// 4. Owner isolation holds on DayActivityHour as well (otherOwner defaults to UTC 24h day; hour=0 has scope's events).
	rawOther, err := s.DayActivityHour(ctx, otherOwner, "2026-11-01", 0, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	var otherResp dayActivityHourlyResponse
	if err := json.Unmarshal(rawOther, &otherResp); err != nil {
		t.Fatal(err)
	}
	if otherResp.EventCount != 0 {
		t.Fatalf("other owner saw events: %+v", otherResp)
	}
}

func TestDayActivityDeduplicatesStageFailureEchoOfFailedCall(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), context.Background()
	workspaceCommand(t, s, scope, workspace.Command{
		Type:  "updateSettings",
		Patch: kernel.JSON(map[string]string{"timezone": "UTC"}),
	})
	day := time.Date(2026, 11, 2, 0, 30, 0, 0, time.UTC)
	failedJobID := string(memory.NewID())
	personaJobID := string(memory.NewID())
	embedJobID := string(memory.NewID())
	embedCallExecID := string(memory.NewID())

	// 1. A failed model call + companion stage failure with the same job_id & reason
	//    (whether matched via execution_id or root_execution_id, as in source.embed)
	//    must count as 1 failure (not 2) in both day summary and hourly buckets.
	if _, err := s.Pool.Exec(ctx,
		`INSERT INTO model_calls(owner_id,id,execution_id,root_execution_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,input_manifest,outcome,error_code,accounting_state,recovery_state,created_at,started_at,finished_at)
		 VALUES
		 ($1,gen_random_uuid(),$2,$2,1,1,'graph_weave','memory.graph_weave','chatgpt-direct','gpt-6.3-astra','{}'::jsonb,'failed','model_call_failed','settled','active',$6,$6,$7),
		 ($1,gen_random_uuid(),$3,$3,1,1,'persona','memory.persona','chatgpt-direct','gpt-6.3-astra','{}'::jsonb,'returned','','settled','active',$6,$6,$7),
		 ($1,gen_random_uuid(),$5,$4,1,1,'embedding','source.embed','openai-embedding','text-embedding-3-small','{}'::jsonb,'failed','vault_cloud_blocked','not_reserved','active',$6,$6,$7)`,
		string(scope.OwnerID), failedJobID, personaJobID, embedJobID, embedCallExecID, day, day.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx,
		`INSERT INTO background_stage_events(owner_id,job_id,stage,outcome,reason,count,at) VALUES
		 ($1,$2,'memory.graph_weave','failure','model_call_failed',1,$5),
		 ($1,$3,'memory.persona','failure','persona_output_invalid',1,$5),
		 ($1,$4,'source.embed','failure','vault_cloud_blocked',1,$5)`,
		string(scope.OwnerID), failedJobID, personaJobID, embedJobID, day.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}

	raw, err := s.DayActivity(ctx, scope, "2026-11-02", 50, 0)
	if err != nil {
		t.Fatalf("DayActivity: %v", err)
	}
	var resp struct {
		Summary struct {
			Failures int `json:"failures"`
		} `json:"summary"`
		Hourly []dayActivityHourlyRow `json:"hourly"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	// Expected failures = 1 (graph_weave call) + 1 (persona stage) + 1 (embedding call; source.embed stage echo deduped via root_execution_id) = 3.
	if resp.Summary.Failures != 3 {
		t.Fatalf("expected 3 deduplicated failures in summary, got %d (hourly=%+v)", resp.Summary.Failures, resp.Hourly)
	}
	totalHourlyFailures := 0
	for _, row := range resp.Hourly {
		totalHourlyFailures += row.Failures
		if row.Kind == "stage" && (row.Function == "memory.graph_weave" || row.Function == "source.embed") && row.Failures != 0 {
			t.Fatalf("expected %s stage echo failures=0, got %+v", row.Function, row)
		}
		if row.Kind == "stage" && row.Function == "memory.persona" && row.Failures != 1 {
			t.Fatalf("expected persona stage failure=1, got %+v", row)
		}
	}
	if totalHourlyFailures != 3 {
		t.Fatalf("expected 3 total hourly failures, got %d (%+v)", totalHourlyFailures, resp.Hourly)
	}
}
