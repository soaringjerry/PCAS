package postgres

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/butler"
)

func TestButlerRetryReplacesRejectedDraftAndKeepsBothCalls(t *testing.T) {
	s, scope := testStore(t), owner()
	ctx := context.Background()
	var calls atomic.Int32
	secretaryModel(t, s, func(w http.ResponseWriter, r *http.Request) {
		draft := ""
		if calls.Add(1) > 1 {
			draft = "Tuesday works for me."
		}
		secretaryModelReply(w, map[string]any{"relevant": true, "rationale": "Confirm the meeting", "draftBody": draft, "expiresOrDueAt": ""})
	})
	at := time.Now().Add(-time.Hour)
	src, err := s.IngestConnectorRecord(ctx, scope, "gmail", connectors.Record{
		ID: "gmail:meeting", Title: "Please confirm our meeting", Text: "Does Tuesday work?",
		MediaType: "message/rfc822", ExpressedAt: &at, Role: "email", Mail: &connectors.MailHeaders{From: "alex@example.org"},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := butler.Patrol{Store: s, Generator: jobCalls(s), Now: time.Now}
	j := leaseStage(t, s, scope, src.Ref, butler.Stage+":mail")
	requireRecoveryFailure(t, p.Process(ctx, j), "butler_output_invalid", false)
	if err := s.Block(ctx, j, "butler_output_invalid"); err != nil {
		t.Fatal(err)
	}
	if saved, err := jobCalls(s).HasSavedResult(ctx, j); err != nil || saved {
		t.Fatalf("blocked job retained invalid draft: saved=%v err=%v", saved, err)
	}
	workspaceCommand(t, s, scope, workspace.Command{Type: "retryJob", ID: string(j.ID)})
	if err := p.Process(ctx, leaseStage(t, s, scope, src.Ref, j.Stage)); err != nil {
		t.Fatal(err)
	}
	actions, err := s.PendingButler(ctx, scope)
	if err != nil || len(actions) != 1 || actions[0].Body != "Tuesday works for me." || actions[0].Recipient != "alex@example.org" {
		t.Fatal(actions, err)
	}
	var settled int
	err = s.Pool.QueryRow(ctx, `SELECT count(*) FROM model_calls c
 JOIN model_usage u ON (u.owner_id,u.id)=(c.owner_id,c.usage_id)
 WHERE c.owner_id=$1 AND c.execution_id=$2 AND c.accounting_state='settled' AND c.outcome='returned'`,
		string(scope.OwnerID), string(j.ID)).Scan(&settled)
	if err != nil || calls.Load() != 2 || settled != 2 {
		t.Fatalf("calls=%d settled with usage=%d err=%v", calls.Load(), settled, err)
	}
}

func TestRetryDiscardsOnlyInvalidJobOutputs(t *testing.T) {
	s, scope := testStore(t), owner()
	ctx := context.Background()
	src := mustIngest(t, s, scope, input())
	for _, tc := range []struct {
		code, purpose string
		manual, keep  bool
	}{
		{"graph_weave_output_invalid", "graph_weave", false, false},
		{"processing_failed", "persona", false, true},
		{"persona_output_invalid", "persona", true, false},
		{"topic_project_uncertain", "topic_project", true, false},
		{"processing_failed", "graph_detective", true, true},
		{"model_output_invalid", "deputy_input", true, true},
	} {
		t.Run(tc.purpose+"/"+tc.code, func(t *testing.T) {
			j := leaseStage(t, s, scope, src.Ref, "memory."+tc.purpose+":"+tc.code)
			if _, err := s.Pool.Exec(ctx, `INSERT INTO background_model_results(owner_id,job_id,purpose,prompt,output,reservation_id,provider_id,model,input_tokens,output_tokens,cost,refs)
 VALUES($1,$2,$3,'{}','result',gen_random_uuid(),'test','test',1,1,0,'[]')`, string(scope.OwnerID), string(j.ID), tc.purpose); err != nil {
				t.Fatal(err)
			}
			if tc.manual {
				// Reproduce a job blocked before the queue cleared rejected output.
				if _, err := s.Pool.Exec(ctx, `UPDATE memory_jobs SET state='blocked',error_code=$2,lease_token=NULL,lease_until=NULL WHERE id=$1`, string(j.ID), tc.code); err != nil {
					t.Fatal(err)
				}
				workspaceCommand(t, s, scope, workspace.Command{Type: "retryJob", ID: string(j.ID)})
			} else {
				if err := s.Retry(ctx, j, tc.code); err != nil {
					t.Fatal(err)
				}
				if err := s.Block(ctx, j, "model_output_invalid"); !errors.Is(err, worker.ErrLeaseLost) {
					t.Fatalf("expired worker could change the result: %v", err)
				}
			}
			var kept bool
			err := s.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM background_model_results WHERE owner_id=$1 AND job_id=$2)`, string(scope.OwnerID), string(j.ID)).Scan(&kept)
			if err != nil || kept != tc.keep {
				t.Fatalf("cache retained=%v want=%v err=%v", kept, tc.keep, err)
			}
		})
	}
}
