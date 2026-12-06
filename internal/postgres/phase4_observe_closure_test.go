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

	// Ensure Store implements the HTTP workspace interface expectations cleanly.
	var _ *Store = s
	_ = workspace.Settings{}
}
