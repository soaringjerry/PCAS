package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/httpapi"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestModelCallPayloadInspectionCapturesInteractiveAndBackgroundCallsAndPrunesByRetention(t *testing.T) {
	s, scope := testStore(t), owner()
	ctx := context.Background()

	// 1. Run a real deputy call through the full gateway and verify its full
	// system prompt, user context input, and raw output remain inspectable
	// AFTER background_model_results is cleaned up!
	secretaryModel(t, s, func(w http.ResponseWriter, r *http.Request) {
		secretaryModelReply(w, "Complete deputy draft output for payload inspection.")
	})
	state := workspaceCommand(t, s, scope, workspace.Command{Type: "addTask", Title: "Inspect full AI prompt context"})
	state = workspaceCommand(t, s, scope, workspace.Command{
		Type:    "requestRun",
		ThingID: state.Tasks[0].ID,
		AgentID: "model",
		Kind:    "summary",
		Prompt:  "Summarize the payload inspection task with full context.",
	})
	if err := s.RunDeputyOnce(ctx); err != nil {
		t.Fatalf("RunDeputyOnce: %v", err)
	}

	var callID string
	if err := s.Pool.QueryRow(ctx, `SELECT id::text FROM model_calls WHERE owner_id=$1 AND function_name='deputy' AND stage='answer' ORDER BY created_at DESC LIMIT 1`, string(scope.OwnerID)).Scan(&callID); err != nil {
		t.Fatalf("find deputy model_call: %v", err)
	}

	// Verify model_call_payloads stays completely independent even after
	// temporary background_model_results rows are discarded.
	if _, err := s.Pool.Exec(ctx, `DELETE FROM background_model_results WHERE owner_id=$1`, string(scope.OwnerID)); err != nil {
		t.Fatal(err)
	}

	// Read via HTTP endpoint GET /v1/workspace/model-calls/{id}/payload.
	srv := httpapi.New(s, s, phase5TestAuth{scope: scope}, func(context.Context) error { return nil }, slog.Default(), httpapi.Options{Workspace: s})
	req := httptest.NewRequest("GET", "/v1/workspace/model-calls/"+callID+"/payload", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET payload status=%d body=%s", rec.Code, rec.Body.String())
	}

	var payload struct {
		CallID       string `json:"callId"`
		Function     string `json:"function"`
		Stage        string `json:"stage"`
		HasPayload   bool   `json:"hasPayload"`
		Instructions string `json:"instructions"`
		ModelInput   string `json:"modelInput"`
		RawOutput    string `json:"rawOutput"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if !payload.HasPayload || payload.CallID != callID || payload.Function != "deputy" || payload.Stage != "answer" {
		t.Fatalf("unexpected payload metadata: %+v", payload)
	}
	if strings.TrimSpace(payload.Instructions) == "" {
		t.Fatalf("expected non-empty system instructions captured")
	}
	if !strings.Contains(payload.ModelInput, "Summarize the payload inspection task with full context.") {
		t.Fatalf("expected user context / task prompt in modelInput, got: %q", payload.ModelInput)
	}
	if !strings.Contains(payload.RawOutput, "Complete deputy draft output for payload inspection.") {
		t.Fatalf("expected raw model output captured, got: %q", payload.RawOutput)
	}

	// Non-owner cannot inspect another owner's call payload.
	if _, err := s.ModelCallPayload(ctx, owner(), callID); !errors.Is(err, memory.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for another owner, got %v", err)
	}

	// DayActivity exposes hasPayload=true on the call event.
	rawDay, err := s.DayActivity(ctx, scope, "", 100, 0)
	if err != nil {
		t.Fatalf("DayActivity: %v", err)
	}
	if !strings.Contains(string(rawDay), `"hasPayload":true`) {
		t.Fatalf("expected DayActivity to mark hasPayload=true, got: %s", string(rawDay))
	}

	// 2. Verify retention pruning removes expired payloads while preserving
	// model_calls and returning hasPayload=false gracefully for historical rows.
	if _, err := s.Pool.Exec(ctx, `UPDATE model_call_payloads SET created_at=now()-interval '45 days' WHERE owner_id=$1 AND call_id=$2::uuid`, string(scope.OwnerID), callID); err != nil {
		t.Fatal(err)
	}
	pruned, err := s.Calls.PruneCallPayloads(ctx, 30*24*time.Hour)
	if err != nil || pruned != 1 {
		t.Fatalf("expected 1 payload pruned after 30d retention, got pruned=%d err=%v", pruned, err)
	}
	rawAfter, err := s.ModelCallPayload(ctx, scope, callID)
	if err != nil {
		t.Fatalf("expected historical call after prune to still return metadata, got %v", err)
	}
	var afterPayload struct {
		HasPayload bool `json:"hasPayload"`
	}
	_ = json.Unmarshal(rawAfter, &afterPayload)
	if afterPayload.HasPayload {
		t.Fatalf("expected hasPayload=false after retention pruning")
	}
}
