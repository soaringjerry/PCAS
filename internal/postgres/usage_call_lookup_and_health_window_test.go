package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/claimstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestBackgroundHealthLastFailureRespectsOneHourWindow(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), context.Background()
	if _, err := s.Pool.Exec(ctx,
		`INSERT INTO background_stage_events(owner_id,stage,outcome,reason,count,at) VALUES($1,'memory.organize','failure','schedule_background_write_busy',1,now()-interval '2 hours')`,
		string(scope.OwnerID),
	); err != nil {
		t.Fatal(err)
	}
	readStage := func(stage string) (int, string) {
		t.Helper()
		raw, err := s.BackgroundHealth(ctx, scope)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Stages []struct {
				Stage       string `json:"stage"`
				Failure     int    `json:"failure"`
				LastFailure string `json:"lastFailure"`
			} `json:"stages"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		for _, st := range body.Stages {
			if st.Stage == stage {
				return st.Failure, st.LastFailure
			}
		}
		t.Fatalf("stage %s not found in health", stage)
		return 0, ""
	}
	if failures, last := readStage("memory.organize"); failures != 0 || last != "" {
		t.Fatalf("expected old failure outside 1h window omitted, got failures=%d lastFailure=%q", failures, last)
	}
	if _, err := s.Pool.Exec(ctx,
		`INSERT INTO background_stage_events(owner_id,stage,outcome,reason,count,at) VALUES($1,'memory.organize','failure','model_call_failed',1,now()-interval '5 minutes')`,
		string(scope.OwnerID),
	); err != nil {
		t.Fatal(err)
	}
	if failures, last := readStage("memory.organize"); failures != 1 || last != "model_call_failed" {
		t.Fatalf("expected recent failure inside 1h window, got failures=%d lastFailure=%q", failures, last)
	}
}

func TestDayActivitySummaryCoversWholeDayAndExcludesOverflowAndReplaced(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), context.Background()
	workspaceCommand(t, s, scope, workspace.Command{Type: "updateSettings", Patch: kernel.JSON(map[string]string{"timezone": "UTC"})})
	now := time.Now().UTC()
	today := now.Format(time.DateOnly)

	// Insert: 1 active failed call, 1 replaced failed call, 1 deferred stage, 3 normal overflow events.
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{
			`INSERT INTO model_calls(owner_id,id,execution_id,root_execution_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,input_manifest,outcome,error_code,accounting_state,recovery_state,created_at,finished_at)
			 VALUES($1,gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),1,1,'query_embedding','query','embed','m','{}'::jsonb,'failed','model_call_failed','not_reserved','active',$2,$2)`,
			[]any{string(scope.OwnerID), now},
		},
		{
			`INSERT INTO model_calls(owner_id,id,execution_id,root_execution_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,input_manifest,outcome,error_code,accounting_state,recovery_state,recovery_reason,created_at,finished_at)
			 VALUES($1,gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),1,2,'secretary','answer','chatgpt','m','{}'::jsonb,'failed','model_call_failed','not_reserved','replaced','secretary_transient_retry',$2,$2)`,
			[]any{string(scope.OwnerID), now},
		},
		{
			`INSERT INTO background_stage_events(owner_id,stage,outcome,reason,count,at) VALUES($1,'memory.topic_project','deferred','topic_project_hourly_limit',1,$2)`,
			[]any{string(scope.OwnerID), now},
		},
		{
			`INSERT INTO background_stage_events(owner_id,stage,outcome,reason,count,at) VALUES($1,'secretary','overflow','recall_budget',5,$2),($1,'secretary','overflow','source_recall_budget',3,$2),($1,'secretary','overflow','history_context_limit',2,$2)`,
			[]any{string(scope.OwnerID), now},
		},
	} {
		if _, err := s.Pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}

	// Paginate with limit=1 so omittedEvents > 0, and verify summary still reports full-day totals.
	raw, err := s.DayActivity(ctx, scope, today, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		EventCount    int `json:"eventCount"`
		OmittedEvents int `json:"omittedEvents"`
		Summary       struct {
			Failures  int `json:"failures"`
			Deferrals int `json:"deferrals"`
			Overflows int `json:"overflows"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.EventCount != 6 || out.OmittedEvents != 5 {
		t.Fatalf("unexpected paging counts: %+v", out)
	}
	if out.Summary.Failures != 1 || out.Summary.Deferrals != 1 || out.Summary.Overflows != 3 {
		t.Fatalf("expected failures=1 (excluding overflow and replaced), deferrals=1, overflows=3; got %+v", out.Summary)
	}
}

func TestUsageSummaryRangeMedianAndUsageCallByID(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), context.Background()
	workspaceCommand(t, s, scope, workspace.Command{Type: "updateSettings", Patch: kernel.JSON(map[string]string{"timezone": "UTC"})})

	// Day 1: 3 calls of 100ms (daily median = 100). Day 2: 1 call of 1000ms (daily median = 1000).
	// Average of daily medians would be 550ms; true range median across [100, 100, 100, 1000] is 100ms.
	source, err := s.Ingest(ctx, scope, memory.IngestRequest{Connector: "note", ExternalID: "u-ref", ExternalVersion: "1", Title: "Note", Text: "Referenced source body", MediaType: "text/plain"})
	if err != nil {
		t.Fatal(err)
	}
	olderCallID := string(memory.NewID())
	for _, row := range []struct {
		id  string
		at  string
		ms  int64
		ref []memory.Ref
	}{
		{olderCallID, "2025-02-01T08:00:00Z", 100, []memory.Ref{{ID: source.ID, Version: 1, Kind: memory.SourceKind}}},
		{string(memory.NewID()), "2025-02-01T09:00:00Z", 100, nil},
		{string(memory.NewID()), "2025-02-01T10:00:00Z", 100, nil},
		{string(memory.NewID()), "2025-02-03T08:00:00Z", 1000, nil},
	} {
		refs := row.ref
		if refs == nil {
			refs = []memory.Ref{}
		}
		if _, err := s.Pool.Exec(ctx,
			`INSERT INTO model_usage(owner_id,id,at,purpose,agent_id,model,input_tokens,output_tokens,cost,memory_refs,duration_ms)
			 VALUES($1,$2,$3,'secretary','chatgpt','gpt-fake',100,20,0.01,$4,$5)`,
			string(scope.OwnerID), row.id, row.at, kernel.JSON(refs), row.ms,
		); err != nil {
			t.Fatal(err)
		}
	}

	rawSummary, err := s.UsageSummary(ctx, scope, "2025-02-01", "2025-02-04")
	if err != nil {
		t.Fatal(err)
	}
	var summary struct {
		Days     []struct{ Date string } `json:"days"`
		Purposes []struct {
			Purpose    string `json:"purpose"`
			Calls      int    `json:"calls"`
			DurationMs struct {
				Median float64 `json:"median"`
				Max    float64 `json:"max"`
			} `json:"durationMs"`
		} `json:"purposes"`
	}
	if err := json.Unmarshal(rawSummary, &summary); err != nil {
		t.Fatal(err)
	}
	if len(summary.Days) != 2 {
		t.Fatalf("expected days to keep omitting empty days, got %+v", summary.Days)
	}
	if len(summary.Purposes) != 1 || summary.Purposes[0].Calls != 4 || summary.Purposes[0].DurationMs.Median != 100 || summary.Purposes[0].DurationMs.Max != 1000 {
		t.Fatalf("expected true range median=100 max=1000 across 4 calls, got %+v", summary.Purposes)
	}

	// Direct lookup by ID resolves referenced source text and enforces owner isolation.
	rawCall, err := s.UsageCallByID(ctx, scope, olderCallID)
	if err != nil {
		t.Fatal(err)
	}
	var call struct {
		ID   string `json:"id"`
		Refs []struct {
			ID      string `json:"id"`
			Text    string `json:"text"`
			Deleted bool   `json:"deleted"`
		} `json:"refs"`
	}
	if err := json.Unmarshal(rawCall, &call); err != nil {
		t.Fatal(err)
	}
	if call.ID != olderCallID || len(call.Refs) != 1 || call.Refs[0].Deleted || call.Refs[0].Text != "Referenced source body" {
		t.Fatalf("unexpected direct call lookup: %+v", call)
	}
	if _, err := s.UsageCallByID(ctx, owner(), olderCallID); !errors.Is(err, memory.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for another owner, got %v", err)
	}
	if _, err := s.UsageCallByID(ctx, scope, "not-a-uuid"); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for malformed UUID, got %v", err)
	}
}

func TestUsageCallRefsResolveChunkEpisodeSummaryEntityAndDayActivityOrdersNewestFirst(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), context.Background()
	workspaceCommand(t, s, scope, workspace.Command{Type: "updateSettings", Patch: kernel.JSON(map[string]string{"timezone": "UTC"})})

	// Seed an active source + chunk + episode + summary + entity + one genuinely missing ref.
	src := mustIngest(t, s, scope, memory.IngestRequest{
		Connector:       "manual",
		ExternalID:      "chunk-parent",
		ExternalVersion: "1",
		Title:           "Chunk parent source",
		Text:            "原文切片所在文档正文内容",
		MediaType:       "text/plain",
	})
	chunkID := memory.NewID()
	episodeID := memory.NewID()
	summaryID := memory.NewID()
	entityID := memory.NewID()
	missingID := memory.NewID()
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, rec := range []struct {
			id   memory.ID
			kind memory.Kind
		}{
			{chunkID, memory.ChunkKind},
			{episodeID, memory.EpisodeKind},
			{summaryID, memory.SummaryKind},
			{entityID, memory.EntityKind},
		} {
			if err := claimstore.CreateRecord(ctx, tx, scope.OwnerID, rec.id, rec.kind, "system"); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO chunks(owner_id,id,version,source_id,source_version,ordinal,start_rune,end_rune,body,search_text) VALUES($1,$2,1,$3,1,0,0,12,'这是活跃的原文切片内容','这是活跃的原文切片内容')`,
			string(scope.OwnerID), string(chunkID), string(src.Ref.ID)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO episodes(owner_id,id,version,title) VALUES($1,$2,1,'十月墨尔本出行情景')`,
			string(scope.OwnerID), string(episodeID)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO derived_views(owner_id,id,version,purpose,body) VALUES($1,$2,1,'summary','学业阶段摘要预览')`,
			string(scope.OwnerID), string(summaryID)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO entities(owner_id,id) VALUES($1,$2)`, string(scope.OwnerID), string(entityID)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO entity_versions(owner_id,entity_id,version,entity_type,name) VALUES($1,$2,1,'project','PSY2042')`,
			string(scope.OwnerID), string(entityID))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	usageID := string(memory.NewID())
	callID := string(memory.NewID())
	refs := kernel.JSON([]memory.Ref{
		{ID: chunkID, Version: 1, Kind: memory.ChunkKind},
		{ID: episodeID, Version: 1, Kind: memory.EpisodeKind},
		{ID: summaryID, Version: 1, Kind: memory.SummaryKind},
		{ID: entityID, Version: 1, Kind: memory.EntityKind},
		{ID: missingID, Version: 1, Kind: memory.ClaimKind},
	})
	now := time.Now().UTC()
	earlier := now.Add(-10 * time.Minute)
	if _, err := s.Pool.Exec(ctx, `INSERT INTO model_usage(owner_id,id,at,purpose,agent_id,model,input_tokens,output_tokens,cost,memory_refs) VALUES($1,$2,$3,'embedding','embed','text-embedding-3-small',25,0,0.0001,$4)`,
		string(scope.OwnerID), usageID, now, refs); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO model_calls(owner_id,id,execution_id,root_execution_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,input_manifest,outcome,accounting_state,recovery_state,usage_id,created_at,started_at,finished_at)
	 VALUES($1,$2,$2,$2,1,1,'embedding','index','embed','text-embedding-3-small','{}'::jsonb,'returned','settled','active',$3,$4,$4,$4)`,
		string(scope.OwnerID), callID, usageID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO model_call_payloads(owner_id,call_id,instructions,model_input,raw_output) VALUES($1,$2,'sys','in','out')`,
		string(scope.OwnerID), callID); err != nil {
		t.Fatal(err)
	}
	// Insert an earlier stage event to verify DayActivity sorts newest-first (DESC).
	if _, err := s.Pool.Exec(ctx, `INSERT INTO background_stage_events(owner_id,stage,outcome,reason,count,at) VALUES($1,'memory.organize','success','',1,$2)`,
		string(scope.OwnerID), earlier); err != nil {
		t.Fatal(err)
	}

	raw, err := s.UsageCallByID(ctx, scope, usageID)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		CallID     string `json:"callId"`
		HasPayload bool   `json:"hasPayload"`
		Refs       []struct {
			ID            string `json:"id"`
			Kind          string `json:"kind"`
			Text          string `json:"text"`
			Deleted       bool   `json:"deleted"`
			SourceID      string `json:"sourceId"`
			SourceVersion int    `json:"sourceVersion"`
		} `json:"refs"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.CallID != callID || !got.HasPayload {
		t.Fatalf("expected callId=%s hasPayload=true, got %+v", callID, got)
	}
	if len(got.Refs) != 5 {
		t.Fatalf("expected 5 refs, got %d", len(got.Refs))
	}
	if got.Refs[0].Deleted || got.Refs[0].Text != "这是活跃的原文切片内容" || got.Refs[0].SourceID != string(src.Ref.ID) || got.Refs[0].SourceVersion != 1 {
		t.Fatalf("active chunk was falsely marked deleted or lost parent source: %+v", got.Refs[0])
	}
	if got.Refs[1].Deleted || got.Refs[1].Text != "十月墨尔本出行情景" {
		t.Fatalf("active episode failed resolution: %+v", got.Refs[1])
	}
	if got.Refs[2].Deleted || got.Refs[2].Text != "学业阶段摘要预览" {
		t.Fatalf("active summary failed resolution: %+v", got.Refs[2])
	}
	if got.Refs[3].Deleted || got.Refs[3].Text != "PSY2042" {
		t.Fatalf("active entity failed resolution: %+v", got.Refs[3])
	}
	if !got.Refs[4].Deleted {
		t.Fatalf("genuinely missing ref must remain deleted=true: %+v", got.Refs[4])
	}

	// Verify DayActivity orders newest event first (DESC).
	day := readDayActivity(t, s, scope, now.Format(time.DateOnly), 20, 0)
	if len(day.Events) < 2 {
		t.Fatalf("expected >=2 events, got %d", len(day.Events))
	}
	if day.Events[0].Kind != "call" || day.Events[0].EventID != callID {
		t.Fatalf("expected newest call event first (DESC), got first=%+v second=%+v", day.Events[0], day.Events[1])
	}
}
