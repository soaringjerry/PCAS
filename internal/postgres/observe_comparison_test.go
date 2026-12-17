package postgres

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestObserveRejectsInvalidOrNonOwnerReadsBeforeOpeningTransaction(t *testing.T) {
	s := &Store{}
	scope := owner()
	id := string(memory.NewID())
	for _, ids := range [][2]string{{"invalid", ""}, {id, "invalid"}, {id, strings.ToUpper(id)}} {
		if _, err := s.ModelCallCacheXRay(t.Context(), scope, ids[0], ids[1]); !errors.Is(err, memory.ErrInvalid) {
			t.Fatal(err)
		}
	}
	if _, err := s.UsageCallReplay(t.Context(), scope, "bad"); !errors.Is(err, memory.ErrInvalid) {
		t.Fatal(err)
	}
	scope.IsOwner = false
	if _, err := s.ModelCallCacheXRay(t.Context(), scope, id, ""); !errors.Is(err, memory.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := s.UsageCallReplay(t.Context(), scope, id); !errors.Is(err, memory.ErrForbidden) {
		t.Fatal(err)
	}
}

func TestObserveSelectsScopedBaselinesAndReplaysRecordedUsage(t *testing.T) {
	s, scope, other := testStore(t), owner(), owner()
	ctx := t.Context()
	for _, who := range []memory.Scope{scope, other} {
		if _, err := s.Snapshot(ctx, who); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := s.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Unix(1000000000, 0).UTC()
	type sample struct{ call, usage, root string }
	seed := func(who memory.Scope, stage, role, conversation, root string) sample {
		t.Helper()
		now = now.Add(time.Second)
		if root == "" {
			root = string(memory.NewID())
		}
		v := sample{string(memory.NewID()), string(memory.NewID()), root}
		id, turn := string(who.OwnerID), string(memory.NewID())
		exec(`INSERT INTO desk_turns(owner_id,id,agent_id,question,answer,conversation_id,request_id)
    VALUES ($1,$2,'agent','sample question','sample answer',$3,$4)`, id, turn, conversation, string(memory.NewID()))
		exec(`INSERT INTO model_usage(owner_id,id,purpose,model,turn_id,input_tokens,cached_input_tokens,cache_write_tokens,output_tokens,cost,cache_savings,duration_ms)
   VALUES($1,$2,'secretary','sample',$3,5000,4000,500,120,0.1,0.08,700)`, id, v.usage, turn)
		exec(`INSERT INTO model_calls(owner_id,id,execution_id,root_execution_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,actual_mode,input_manifest,outcome,usage_id,accounting_state,created_at,started_at,finished_at)
   VALUES($1,$2,$3,$3,1,1,'secretary',$4,'provider','sample',jsonb_build_object('routingRole',$5::text),'{}','returned',$6,'settled',$7,$7,$7)`, id, v.call, v.root, stage, role, v.usage, now)
		exec(`INSERT INTO model_call_payloads(owner_id,call_id,model_input,prompt_json,request_meta)
   VALUES($1,$2,'sample','{"jev":{"keep":["M1"]}}','{"toolTraces":[{"tool":"self_read_diary","round":1,"count":3}],"privacyBlocks":[{"drawer":"vault","count":2}]}')`, id, v.call)
		return v
	}
	conv := string(memory.NewID())
	prior := seed(scope, "answer", "one", conv, "")
	elsewhere := seed(scope, "answer", "one", string(memory.NewID()), "")
	foreign := seed(other, "answer", "one", conv, "")
	current := seed(scope, "answer", "two", conv, "")
	check := seed(scope, "selfcheck", "two", conv, current.root)
	first := seed(scope, "reader", "one", conv, "")
	second := seed(scope, "reader", "two", conv, "")
	last := seed(scope, "reader", "one", conv, "")
	for _, tc := range []struct{ call, compare, mode, want string }{
		{current.call, "", "prev_turn", prior.call}, {check.call, "", "selfcheck_answer", current.call},
		{last.call, "", "same_role", first.call}, {second.call, "", "same_role", first.call},
		{current.call, elsewhere.call, "manual", elsewhere.call},
	} {
		r, err := s.ModelCallCacheXRay(ctx, scope, tc.call, tc.compare)
		if err != nil || r.BaselineMode != tc.mode || r.Baseline == nil || r.Baseline.ID != tc.want || len(r.Candidates) != 6 || r.Rounds[0].UncachedTokens != 500 || r.Verdict.SavedUSD != .08 {
			t.Fatal(tc, r, err)
		}
		for _, ref := range r.Candidates {
			if ref.ID == foreign.call || ref.ID == tc.call {
				t.Fatal(ref)
			}
		}
	}
	if _, err := s.ModelCallCacheXRay(ctx, scope, current.call, foreign.call); !errors.Is(err, memory.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := s.ModelCallCacheXRay(ctx, scope, foreign.call, ""); !errors.Is(err, memory.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := s.UsageCallReplay(ctx, scope, foreign.usage); !errors.Is(err, memory.ErrNotFound) {
		t.Fatal(err)
	}
	b, err := s.UsageCallReplay(ctx, scope, current.usage)
	if err != nil || b.CacheXRay == nil || b.CacheXRay.Baseline == nil || b.CacheXRay.Baseline.ID != prior.call || b.Summary.DurationMS != 700 || len(b.PrivacyBlocks) != 1 || len(b.SelfNotes) != 1 || len(b.JEVDecisions) != 1 {
		t.Fatal(b, err)
	}
}
