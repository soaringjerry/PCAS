package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestPhase4ObserveClosureEndpoints(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	scope := owner()
	other := owner()
	workspaceCommand(t, s, scope, workspace.Command{Type: "updateSettings", Patch: kernel.JSON(map[string]string{"timezone": "UTC"})})

	// 1. Seed sources (one normal, one redacted attachment) + a failed source job + an import batch.
	srcNormal, err := s.Ingest(ctx, scope, memory.IngestRequest{
		Connector:       "desk",
		ExternalID:      "p4-normal-1",
		ExternalVersion: "1",
		Title:           "Normal note",
		Text:            "Regular source content",
		MediaType:       "text/plain",
	})
	if err != nil {
		t.Fatal(err)
	}
	srcRedacted, err := s.Ingest(ctx, scope, memory.IngestRequest{
		Connector:       "archive",
		ExternalID:      "p4-archive-1",
		ExternalVersion: "1",
		Title:           "Redacted archive",
		Text:            "Archive placeholder",
		MediaType:       "application/zip",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `UPDATE source_versions SET attachment_redacted=true WHERE owner_id=$1 AND source_id=$2`, string(scope.OwnerID), string(srcRedacted.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO import_batches(owner_id,id,archive_id,name,state,total,stored,left_out,error_code) VALUES($1,$2,$3,'chatgpt.zip','done',100,98,2,'')`,
		string(scope.OwnerID), string(memory.NewID()), string(srcRedacted.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO memory_jobs(owner_id,id,record_id,record_version,stage,state,error_code) VALUES($1,$2,$3,$4,'source.parse','failed','ocr_failed')`,
		string(scope.OwnerID), string(memory.NewID()), string(srcNormal.ID), srcNormal.Version); err != nil {
		t.Fatal(err)
	}

	rawCov, err := s.InputCoverage(ctx, scope)
	if err != nil {
		t.Fatal(err)
	}
	var cov struct {
		SourcesTotal        int `json:"sourcesTotal"`
		RedactedAttachments int `json:"redactedAttachments"`
		SourceJobsFailed    int `json:"sourceJobsFailed"`
		Connectors          []struct {
			Connector string `json:"connector"`
			Total     int    `json:"total"`
		} `json:"connectors"`
		ImportBatches []struct {
			Name    string `json:"name"`
			LeftOut int    `json:"leftOut"`
		} `json:"importBatches"`
		Gaps []struct {
			SourceID string `json:"sourceId"`
			Reason   string `json:"reason"`
		} `json:"gaps"`
	}
	if err := json.Unmarshal(rawCov, &cov); err != nil {
		t.Fatal(err)
	}
	if cov.SourcesTotal < 2 || cov.RedactedAttachments != 1 || cov.SourceJobsFailed != 1 {
		t.Fatalf("unexpected coverage summary: %+v", cov)
	}
	if len(cov.ImportBatches) != 1 || cov.ImportBatches[0].LeftOut != 2 {
		t.Fatalf("unexpected import batches: %+v", cov.ImportBatches)
	}
	if len(cov.Gaps) < 2 {
		t.Fatalf("expected redacted + failed job gaps, got %+v", cov.Gaps)
	}
	// Owner isolation on InputCoverage.
	rawOtherCov, err := s.InputCoverage(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	var otherCov struct {
		SourcesTotal int `json:"sourcesTotal"`
	}
	if err := json.Unmarshal(rawOtherCov, &otherCov); err != nil {
		t.Fatal(err)
	}
	if otherCov.SourcesTotal != 0 {
		t.Fatalf("expected 0 sources for other owner, got %d", otherCov.SourcesTotal)
	}

	// 2. Seed date_tidy_checks with one drop (undoable action) and one keep (no action).
	claimID := memory.NewID()
	actionID := memory.NewID()
	if _, err := s.Pool.Exec(ctx, `INSERT INTO action_log(owner_id,id,source,summary,changes) VALUES($1,$2,'background_tidy','Dropped past flight','[]'::jsonb)`,
		string(scope.OwnerID), string(actionID)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO date_tidy_checks(owner_id,claim_id,claim_version,class,decision,reason,entry_title,title,action_id)
		VALUES($1,$2,1,'past','drop','Flight was months ago','Flight to Tokyo','', $3),
		      ($1,$4,1,'habit','keep','Ongoing weekly routine','Weekly run','', NULL)`,
		string(scope.OwnerID), string(claimID), string(actionID), string(memory.NewID())); err != nil {
		t.Fatal(err)
	}

	rawTidy, err := s.TidyDecisions(ctx, scope, "", 40, 0)
	if err != nil {
		t.Fatal(err)
	}
	var tidy struct {
		Counts struct {
			Total int `json:"total"`
			Drop  int `json:"drop"`
			Keep  int `json:"keep"`
		} `json:"counts"`
		Items []struct {
			Decision string `json:"decision"`
			Undoable bool   `json:"undoable"`
			Undone   bool   `json:"undone"`
			ActionID string `json:"actionId"`
		} `json:"items"`
		Total   int  `json:"total"`
		HasMore bool `json:"hasMore"`
	}
	if err := json.Unmarshal(rawTidy, &tidy); err != nil {
		t.Fatal(err)
	}
	if tidy.Counts.Total != 2 || tidy.Counts.Drop != 1 || tidy.Counts.Keep != 1 || len(tidy.Items) != 2 {
		t.Fatalf("unexpected tidy decisions: %+v", tidy)
	}
	rawDropOnly, err := s.TidyDecisions(ctx, scope, "drop", 40, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rawDropOnly, &tidy); err != nil {
		t.Fatal(err)
	}
	if tidy.Total != 1 || len(tidy.Items) != 1 || !tidy.Items[0].Undoable || tidy.Items[0].ActionID != string(actionID) {
		t.Fatalf("expected 1 undoable drop decision, got %+v", tidy)
	}
	if _, err := s.TidyDecisions(ctx, scope, "invalid_decision", 40, 0); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for bad decision filter, got %v", err)
	}

	// 3. Seed model_usage for a specific run_id and verify UsageCallsByRun.
	runID := memory.NewID()
	otherRunID := memory.NewID()
	for _, u := range []modelcall.Usage{
		{
			OwnerID:      scope.OwnerID,
			ID:           memory.NewID(),
			At:           time.Now().UTC(),
			Purpose:      "deputy",
			AgentID:      "chatgpt",
			Model:        "gpt-6.1-sol",
			InputTokens:  1200,
			OutputTokens: 300,
			Cost:         0.0025,
			RunID:        string(runID),
			MemoryRefs:   []memory.Ref{{Kind: memory.SourceKind, ID: srcNormal.ID, Version: srcNormal.Version}},
		},
		{
			OwnerID:      scope.OwnerID,
			ID:           memory.NewID(),
			At:           time.Now().UTC(),
			Purpose:      "deputy",
			AgentID:      "chatgpt",
			Model:        "gpt-6.1-sol",
			InputTokens:  400,
			OutputTokens: 100,
			Cost:         0.001,
			RunID:        string(otherRunID),
		},
	} {
		if err := s.RecordUsage(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	rawRunCalls, err := s.UsageCallsByRun(ctx, scope, string(runID))
	if err != nil {
		t.Fatal(err)
	}
	var runCalls struct {
		Items []struct {
			RunID string `json:"runId"`
			Refs  []struct {
				Text    string `json:"text"`
				Deleted bool   `json:"deleted"`
			} `json:"refs"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rawRunCalls, &runCalls); err != nil {
		t.Fatal(err)
	}
	if len(runCalls.Items) != 1 || runCalls.Items[0].RunID != string(runID) {
		t.Fatalf("expected 1 call for run %s, got %+v", runID, runCalls)
	}
	if len(runCalls.Items[0].Refs) != 1 || runCalls.Items[0].Refs[0].Deleted || runCalls.Items[0].Refs[0].Text == "" {
		t.Fatalf("expected resolved source ref on run call, got %+v", runCalls.Items[0].Refs)
	}
	if _, err := s.UsageCallsByRun(ctx, scope, "not-a-uuid"); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for bad runId, got %v", err)
	}

	// 4. Seed a multi-step secretary execution (embedding + answer + turn + dependencies + entity plan + action)
	// and verify UsageCallTrace returns the full end-to-end flowchart read model.
	turnID := memory.NewID()
	rootExecID := memory.NewID()
	embUsageID := memory.NewID()
	ansUsageID := memory.NewID()
	entID := b3Entity(t, s, scope, "person", "Alice Chen")
	depJSON, _ := json.Marshal([]memory.Ref{{Kind: memory.SourceKind, ID: srcNormal.ID, Version: srcNormal.Version}})
	if _, err := s.Pool.Exec(ctx, `INSERT INTO desk_turns (owner_id,id,agent_id,question,answer,dependencies,created_at,conversation_id,request_id,request_hash,response)
		VALUES ($1,$2,'api','When is the weekly report due?','Friday before 5pm based on your note.',$3::jsonb,$4,$5,$6,'\x01','{}'::jsonb)`,
		string(scope.OwnerID), string(turnID), string(depJSON), time.Now().UTC(), string(memory.NewID()), string(rootExecID)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO action_log (owner_id,id,source,turn_id,summary,changes,created_at)
		VALUES ($1,$2,'desk',$3,'Created task Weekly report','[{"table":"work_items","id":"task-weekly"}]'::jsonb,$4)`,
		string(scope.OwnerID), string(memory.NewID()), string(turnID), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	planRaw, _ := json.Marshal(map[string]any{"groups": []string{"self:rule", "entity:" + string(entID)}, "depth": "medium"})
	embDur := int64(240)
	ansDur := int64(1350)
	for _, u := range []modelcall.Usage{
		{
			OwnerID:      scope.OwnerID,
			ID:           embUsageID,
			At:           time.Now().UTC().Add(-2 * time.Second),
			Purpose:      "query_embedding",
			AgentID:      "openai",
			Model:        "text-embedding-3-small",
			InputTokens:  32,
			OutputTokens: 0,
			Cost:         0.0001,
			DurationMS:   &embDur,
		},
		{
			OwnerID:      scope.OwnerID,
			ID:           ansUsageID,
			At:           time.Now().UTC(),
			Purpose:      "secretary",
			AgentID:      "openai",
			Model:        "gpt-fake",
			InputTokens:  1500,
			OutputTokens: 220,
			Cost:         0.009,
			TurnID:       string(turnID),
			Tier:         "medium",
			Plan:         planRaw,
			MemoryRefs:   []memory.Ref{{Kind: memory.SourceKind, ID: srcNormal.ID, Version: srcNormal.Version}},
			DurationMS:   &ansDur,
		},
	} {
		if err := s.RecordUsage(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	hash64 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := s.Pool.Exec(ctx, `INSERT INTO model_calls
		(owner_id,id,execution_id,root_execution_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,input_manifest,outcome,usage_id,accounting_state,created_at,started_at,finished_at)
		VALUES ($1,$2,$3,$3,1,5,'query_embedding','query','openai','text-embedding-3-small','{"version":1,"memoryRefs":[]}'::jsonb,'returned',$4,'settled',$5,$5,$6)`,
		string(scope.OwnerID), string(memory.NewID()), string(rootExecID), string(embUsageID), now.Add(-2*time.Second), now.Add(-1500*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO model_calls
		(owner_id,id,execution_id,root_execution_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,prompt_name,instruction_hash,schema_name,schema_hash,input_manifest,outcome,usage_id,accounting_state,created_at,started_at,finished_at)
		VALUES ($1,$2,$3,$3,1,5,'secretary','answer','openai','gpt-fake','secretary-system',$4,'secretary_reply',$4,'{"version":1,"memoryRefs":[],"inputBytes":12400,"coverage":"legacy_context_builder","gaps":["attachment_redacted"]}'::jsonb,'returned',$5,'settled',$6,$6,$7)`,
		string(scope.OwnerID), string(memory.NewID()), string(rootExecID), hash64, string(ansUsageID), now.Add(-1400*time.Millisecond), now); err != nil {
		t.Fatal(err)
	}

	rawTrace, err := s.UsageCallTrace(ctx, scope, string(ansUsageID))
	if err != nil {
		t.Fatal(err)
	}
	var trace struct {
		Invocation *struct {
			PromptName string   `json:"promptName"`
			SchemaName string   `json:"schemaName"`
			InputBytes int64    `json:"inputBytes"`
			Gaps       []string `json:"gaps"`
		} `json:"invocation"`
		Chain []struct {
			Function  string `json:"function"`
			IsCurrent bool   `json:"isCurrent"`
		} `json:"chain"`
		PlanGroups []struct {
			Key  string `json:"key"`
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"planGroups"`
		Turn *struct {
			Question       string   `json:"question"`
			Answer         string   `json:"answer"`
			DependencyKeys []string `json:"dependencyKeys"`
		} `json:"turn"`
		Actions []struct {
			Summary string   `json:"summary"`
			ItemIDs []string `json:"itemIds"`
		} `json:"actions"`
	}
	if err := json.Unmarshal(rawTrace, &trace); err != nil {
		t.Fatal(err)
	}
	if trace.Invocation == nil || trace.Invocation.PromptName != "secretary-system" || trace.Invocation.InputBytes != 12400 || len(trace.Invocation.Gaps) != 1 {
		t.Fatalf("unexpected trace invocation: %+v", trace.Invocation)
	}
	if len(trace.Chain) != 2 || trace.Chain[0].Function != "query_embedding" || !trace.Chain[1].IsCurrent {
		t.Fatalf("expected 2-step chain ending on secretary answer, got %+v", trace.Chain)
	}
	if len(trace.PlanGroups) != 2 || trace.PlanGroups[1].Name != "Alice Chen" {
		t.Fatalf("expected resolved entity name Alice Chen in planGroups, got %+v", trace.PlanGroups)
	}
	if trace.Turn == nil || trace.Turn.Question == "" || len(trace.Turn.DependencyKeys) != 1 {
		t.Fatalf("expected turn question and 1 dependencyKey, got %+v", trace.Turn)
	}
	if len(trace.Actions) != 1 || trace.Actions[0].Summary != "Created task Weekly report" {
		t.Fatalf("expected 1 action in trace, got %+v", trace.Actions)
	}
	if _, err := s.UsageCallTrace(ctx, owner(), string(ansUsageID)); !errors.Is(err, memory.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for another owner, got %v", err)
	}

	// Ensure Store implements the HTTP workspace interface expectations cleanly.
	var _ *Store = s
	_ = workspace.Settings{}
}
