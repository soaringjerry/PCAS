package postgres

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/deskstore"
)

func TestObserveTagsSmokeSecretaryAndDeputyCalls(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), context.Background()
	var calls atomic.Int32
	secretaryModel(t, s, func(w http.ResponseWriter, _ *http.Request) {
		switch calls.Add(1) {
		case 1:
			secretaryModelReply(w, deskstore.SecretaryOutput{Reply: "正常答复。"})
		case 2:
			secretaryModelReply(w, deskstore.SecretaryOutput{
				Reply: "已交给副手检查。",
				Actions: []deskstore.SecretaryAction{{
					Op:     "delegate",
					Ref:    "new",
					Title:  "虚构折纸检查",
					Kind:   "breakdown",
					Prompt: "列出虚构薄纸的两个对折步骤",
				}},
			})
		default:
			secretaryModelReply(w, "- [ ] 虚构对折一次\n- [ ] 虚构对折两次")
		}
	})
	if _, err := s.Snapshot(ctx, scope); err != nil {
		t.Fatal(err)
	}

	normalReq := turnRequest("虚构普通对话")
	mustTurn(t, s, scope, normalReq)

	smokeGroup := string(memory.NewID())
	smokeReq := turnRequest("请副手做虚构折纸检查")
	smokeReq.SmokeID = smokeGroup
	smokeResp := mustTurn(t, s, scope, smokeReq)
	if len(smokeResp.State.Runs) != 1 {
		t.Fatalf("expected 1 smoke deputy run, got %d", len(smokeResp.State.Runs))
	}
	runID := smokeResp.State.Runs[0].ID
	if err := s.runAgentOnce(ctx); err != nil {
		t.Fatal(err)
	}

	today := time.Now().UTC().Format(time.DateOnly)
	beforeCleanup := readDayActivity(t, s, scope, today, 0, 0)
	var sawSmokeRun bool
	for _, ev := range beforeCleanup.Events {
		if ev.Kind == "run" && ev.EventID == runID {
			if smoke, _ := ev.Evidence["smoke"].(bool); !smoke {
				t.Fatalf("expected smoke run event to carry evidence.smoke=true, got %+v", ev.Evidence)
			}
			sawSmokeRun = true
		}
	}
	if !sawSmokeRun {
		t.Fatalf("expected active smoke run %s in day activity before cleanup", runID)
	}

	if err := s.CleanupSmoke(ctx, scope, smokeGroup); err != nil {
		t.Fatal(err)
	}

	afterCleanup := readDayActivity(t, s, scope, today, 0, 0)
	var normalUsageID, smokeSecretaryUsageID, smokeDeputyUsageID string
	for _, ev := range afterCleanup.Events {
		if ev.Kind != "call" || ev.ExecutionID == nil {
			continue
		}
		smokeFlag, hasSmokeKey := ev.Evidence["smoke"]
		usageID, _ := ev.Evidence["usageId"].(string)
		switch *ev.ExecutionID {
		case normalReq.RequestID:
			if hasSmokeKey {
				t.Fatalf("normal call should omit evidence.smoke, got %v", smokeFlag)
			}
			normalUsageID = usageID
		case smokeReq.RequestID:
			if b, _ := smokeFlag.(bool); !b {
				t.Fatalf("smoke secretary call should have evidence.smoke=true after cleanup, got %+v", ev.Evidence)
			}
			smokeSecretaryUsageID = usageID
		case runID:
			if b, _ := smokeFlag.(bool); !b {
				t.Fatalf("smoke deputy call should have evidence.smoke=true after cleanup, got %+v", ev.Evidence)
			}
			smokeDeputyUsageID = usageID
		}
	}
	if normalUsageID == "" || smokeSecretaryUsageID == "" || smokeDeputyUsageID == "" {
		t.Fatalf("missing call usage IDs after cleanup: normal=%q smokeSecretary=%q smokeDeputy=%q",
			normalUsageID, smokeSecretaryUsageID, smokeDeputyUsageID)
	}

	checkTraceSmoke := func(usageID string, wantSmoke bool) {
		t.Helper()
		raw, err := s.UsageCallTrace(ctx, scope, usageID)
		if err != nil {
			t.Fatalf("UsageCallTrace(%s): %v", usageID, err)
		}
		var parsed struct {
			Invocation *struct {
				Smoke bool `json:"smoke"`
			} `json:"invocation"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatal(err)
		}
		if parsed.Invocation == nil {
			t.Fatalf("expected invocation in trace for %s", usageID)
		}
		if parsed.Invocation.Smoke != wantSmoke {
			t.Fatalf("UsageCallTrace(%s) invocation.smoke=%t, want %t", usageID, parsed.Invocation.Smoke, wantSmoke)
		}
	}
	checkTraceSmoke(normalUsageID, false)
	checkTraceSmoke(smokeSecretaryUsageID, true)
	checkTraceSmoke(smokeDeputyUsageID, true)
}
