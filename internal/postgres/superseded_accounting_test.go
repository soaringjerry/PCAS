package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestSupersededTurnSettlesReservationAndMarksReplaced(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(fmt.Sprint("partial=", partial), func(t *testing.T) {
			s, scope := testStore(t), owner()
			ctx, ctrl := workspace.WithSupersede(t.Context())
			secretaryModel(t, s, func(w http.ResponseWriter, r *http.Request) {
				var body struct{ Messages []any }
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if partial && len(body.Messages) == 2 {
					fmt.Fprint(w, `{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"a","type":"function","function":{"name":"lookup","arguments":"{}"}}]}}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
					return
				}
				ctrl.TrySupersede()
				<-ctx.Done()
			})
			p := &registryOf(s).Config.Providers[0]
			p.InputPerMillion, p.OutputPerMillion, p.CostMode = 1, 2, "paid"
			req := admittedInteractiveRequest(t, s, scope, p.ID)
			req.Tools = []ai.ToolDef{{Name: "lookup"}}
			req.Execute = func(context.Context, ai.ToolCall) (string, ai.ToolTrace) { return "{}", ai.ToolTrace{} }
			_, err := s.Gateway().Call(ctx, req)
			var failure *modelcall.Failure
			if !errors.Is(context.Cause(ctx), workspace.ErrSuperseded) || !errors.Is(err, modelcall.ErrTurnSuperseded) || !errors.As(err, &failure) || failure.Details.Cancellation != "superseded" || failure.Details.OutcomeUnknown {
				t.Fatal(err)
			}
			var cost float64
			var correct bool
			err = s.Pool.QueryRow(t.Context(), `SELECT b.reserved_cost::float8, c.outcome='failed' AND c.accounting_state='settled' AND c.recovery_state='replaced' AND c.recovery_reason='turn_superseded' AND c.error_code='turn_superseded' AND b.reserved_cost=u.cost AND NOT u.cost_estimated FROM model_calls c JOIN background_usage b ON (b.owner_id,b.id)=(c.owner_id,c.reservation_id) JOIN model_usage u ON (u.owner_id,u.id)=(c.owner_id,c.usage_id) WHERE c.owner_id=$1 AND c.id=$2`, scope.OwnerID, failure.InvocationID).Scan(&cost, &correct)
			want := 0.0
			if partial {
				want = 0.00003
			}
			if err != nil || !correct || cost != want {
				t.Fatal(err, correct, cost)
			}
			raw, err := s.DayActivity(t.Context(), scope, "", 50, 0)
			if err != nil || !strings.Contains(string(raw), `"failures":0`) || !strings.Contains(string(raw), `"unknownCostInvocations":0`) || !strings.Contains(string(raw), `"heldReservations":0`) {
				t.Fatal("unexpected day accounting", err)
			}
		})
	}
}

func TestSoftTimeoutSettlesEmbeddingAndPreparationWithoutAlarms(t *testing.T) {
	s, scope := testStore(t), owner()
	secretaryModel(t, s, func(http.ResponseWriter, *http.Request) { t.Error("unexpected generation") })
	req := admittedInteractiveRequest(t, s, scope, "model")
	models := registryOf(s)
	queryEmbeddingModel(t, s, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(4 * time.Second):
			t.Error("expected canceled embedding")
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	_, err := s.Recall(modelcall.WithSoftTimeoutFallback(ctx, "lexical_recall_fallback"), scope, memory.RecallRequest{Query: "sample", Mode: memory.Remember})
	if err == nil {
		t.Fatal("expected timeout")
	}
	calls := queryCalls(t, s, scope)
	if len(calls) != 1 || calls[0].Code != "soft_timeout_fallback" || calls[0].Accounting != "settled" || calls[0].Reserved == nil || *calls[0].Reserved != 0 || !strings.Contains(calls[0].Journal, "lexical_recall_fallback") {
		t.Fatal("embedding did not release reservation", err)
	}
	s.SetModels(models)
	journal := s.CallRecords()
	for i, tc := range []struct {
		cause    error
		fb, code string
	}{
		{context.DeadlineExceeded, "full_evidence_fallback", "soft_timeout_fallback"},
		{context.DeadlineExceeded, "", "preparation_timeout"},
		{context.Canceled, "", "canceled"},
		{workspace.ErrBudget, "", "budget_exceeded"},
		{errors.New("reserve user@example.org"), "", "reservation_failed"},
	} {
		req.Stage = fmt.Sprintf("reader:%d", i)
		id, err := journal.Prepare(t.Context(), req, registryOf(s).Config.Providers[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := journal.PreparationFailed(modelcall.WithSoftTimeoutFallback(t.Context(), tc.fb), req, id, tc.cause); err != nil {
			t.Fatal(err)
		}
		var code, state, reason, detail string
		if err := s.Pool.QueryRow(t.Context(), `SELECT c.error_code,c.recovery_state,c.recovery_reason,p.error_detail FROM model_calls c JOIN model_call_payloads p ON (c.owner_id,c.id)=(p.owner_id,p.call_id) WHERE c.owner_id=$1 AND c.id=$2`, scope.OwnerID, id).Scan(&code, &state, &reason, &detail); err != nil || code != tc.code || reason != tc.fb || (state == "replaced") != (tc.fb != "") || detail == "" || strings.Contains(detail, "@") {
			t.Fatal(err, code, state, reason)
		}
	}
}
