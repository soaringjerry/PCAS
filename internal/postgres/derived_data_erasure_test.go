package postgres

import (
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestProactiveDeletionScrubsUncitedPersonaInputs(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	scope := personaOwner(t, s)
	owner := scope.OwnerID
	sid := insertGraphTestSource(t, s, scope, "gmail", "mail", "", "Secret title", "Secret body", time.Now())
	b4Exec(t, s, `INSERT INTO proactive_suggestions(owner_id,id,kind,title,source_id) VALUES($1,$2,'assignment','Secret title',$3)`, owner, memory.NewID(), sid)
	b4Exec(t, s, `INSERT INTO owner_personas(owner_id,mirror_json,dossier_stats,input_hash,built_at,stale)
 VALUES($1,'{"headline":"Secret"}','{"total":1}','hash',now(),false)`, owner)
	call := memory.NewID()
	b4Exec(t, s, `INSERT INTO model_calls(owner_id,id,execution_id,root_execution_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,input_manifest,outcome,accounting_state)
 VALUES($1,$2,$2,$2,1,1,'persona','answer','provider','model','{}','prepared','not_reserved')`, owner, call)
	b4Exec(t, s, `INSERT INTO model_call_payloads(owner_id,call_id,model_input) VALUES($1,$2,'Secret')`, owner, call)
	b4Exec(t, s, `INSERT INTO background_model_results(owner_id,job_id,purpose,prompt,output,reservation_id,provider_id,model,input_tokens,output_tokens,cost,refs)
 VALUES($1,$2,'persona','{}','Secret',$3,'provider','model',1,1,0,'[]')`, owner, memory.NewID(), memory.NewID())
	if err := s.Delete(ctx, scope, memory.DeleteRequest{Targets: []memory.Ref{{ID: sid, Version: 1, Kind: memory.SourceKind}}}); err != nil {
		t.Fatal(err)
	}
	var scrubbed bool
	if err := s.Pool.QueryRow(ctx, `SELECT mirror_json='{}' AND dossier_stats='{}' AND input_hash='' AND stale AND built_at IS NULL
 AND NOT EXISTS(SELECT 1 FROM proactive_suggestions WHERE owner_id=$1)
 AND NOT EXISTS(SELECT 1 FROM model_call_payloads WHERE owner_id=$1)
 AND NOT EXISTS(SELECT 1 FROM background_model_results WHERE owner_id=$1)
 FROM owner_personas WHERE owner_id=$1`, owner).Scan(&scrubbed); err != nil || !scrubbed {
		t.Fatal(scrubbed, err)
	}
}

func TestButlerPendingDraftPrecedesTwoHundredClosedActions(t *testing.T) {
	s := testStore(t)
	scope := personaOwner(t, s)
	b4Exec(t, s, `INSERT INTO butler_actions(owner_id,id,kind,state,subject,rationale,dedup_key,callback_token,created_at)
 SELECT $1,gen_random_uuid(),'email_reply_draft',CASE WHEN i=0 THEN 'draft' ELSE 'sent' END,
 'Subject','Review',i::text,md5(i::text),now()+i*interval '1 second' FROM generate_series(0,200) i`, scope.OwnerID)
	actions, err := s.ListButler(t.Context(), scope)
	if err != nil || len(actions) != 200 || actions[0].State != "draft" {
		t.Fatal(err, len(actions))
	}
}
