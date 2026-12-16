package postgres

import (
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
)

func TestSelfcheckUsesAnswerProviderUnlessAuditorHasExplicitPreference(t *testing.T) {
	for _, pin := range []string{"", "auditor-model"} {
		s, scope := testStore(t), owner()
		var calls atomic.Int32
		secretaryModel(t, s, func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 1 {
				time.Sleep(250 * time.Millisecond)
				secretaryModelReply(w, `{"reply":"draft","missingKeyInfo":true,"memoryPlan":{"depth":"medium","groups":[]},"actions":[{"op":"create_task","title":"review invoice"}]}`)
				return
			}
			secretaryModelReply(w, `{"reply":"checked","actions":[{"op":"create_task","title":"review invoice"}]}`)
		})
		reg := registryOf(s)
		reg.SettingsPath = filepath.Join(t.TempDir(), "settings.json")
		for _, id := range []string{"front", "auditor-model"} {
			p := reg.Config.Providers[0]
			p.ID, p.Model = id, id
			reg.Config.Providers = append(reg.Config.Providers, p)
		}
		if _, err := reg.SaveRoutingPolicy(ai.RoutingPolicy{AutoEnabled: true, SecretaryProvider: "front", BackgroundProvider: "model"}); err != nil {
			t.Fatal(err)
		}
		if pin != "" {
			b4Exec(t, s, `INSERT INTO role_profiles(owner_id,role_key,preferred_provider) VALUES($1,'auditor',$2)`, scope.OwnerID, pin)
		}
		turn := mustTurn(t, s, scope, turnRequest("Review the invoice"))
		if turn.Turn.Reply != "checked" || calls.Load() != 2 {
			t.Fatal(turn.Turn.Reply, calls.Load())
		}
		var answer, review, role string
		var sticky bool
		err := s.Pool.QueryRow(t.Context(), `SELECT a.provider_id,c.provider_id,c.actual_mode->>'routingRole',coalesce((c.actual_mode->>'routingSticky')::boolean,false)
 FROM model_calls a JOIN model_calls c USING(owner_id,execution_id)
 WHERE a.owner_id=$1 AND a.stage='answer' AND c.stage='selfcheck'`, scope.OwnerID).Scan(&answer, &review, &role, &sticky)
		want := "front"
		if pin != "" {
			want = pin
		}
		if err != nil || answer != "front" || review != want || role != "auditor" || sticky != (pin == "") {
			t.Fatalf("pin=%q answer=%q review=%q role=%q sticky=%v err=%v", pin, answer, review, role, sticky, err)
		}
	}
}

func TestSelfcheckRoleUsesLatestDraftWithinOwnerAndRootExecution(t *testing.T) {
	s, scope := testStore(t), owner()
	request := modelcall.Request{OwnerID: scope.OwnerID, ExecutionID: memory.NewID(), RootExecutionID: memory.NewID(), Stage: "selfcheck:final", Function: "secretary", CachePrefixBytes: 100}
	add := func(owner, execution, root memory.ID, stage, provider string) {
		t.Helper()
		b4Exec(t, s, `INSERT INTO model_calls(owner_id,id,execution_id,root_execution_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,input_manifest,outcome,accounting_state)
 VALUES ($1,gen_random_uuid(),$2,$3,1,1,'secretary',$4,$5,'test','{}','prepared','not_reserved')`, owner, execution, root, stage, provider)
	}
	add(scope.OwnerID, request.ExecutionID, memory.NewID(), "model", "earlier")
	add(scope.OwnerID, memory.NewID(), request.RootExecutionID, "draft", "latest")
	add(scope.OwnerID, request.ExecutionID, request.RootExecutionID, "reader", "reader")
	add(scope.OwnerID, memory.NewID(), memory.NewID(), "answer", "unrelated")
	add(memory.NewID(), request.ExecutionID, request.RootExecutionID, "answer", "foreign")
	hint := s.Journal().RoleRouting(t.Context(), request)
	if hint.RoleKey != "auditor" || hint.SameExecutionProviderID != "latest" {
		t.Fatalf("unexpected hint %+v", hint)
	}
	request.Stage = "reader"
	if hint := s.Journal().RoleRouting(t.Context(), request); hint.SameExecutionProviderID != "" {
		t.Fatalf("reader inherited draft provider %+v", hint)
	}
}
