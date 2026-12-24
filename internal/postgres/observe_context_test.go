package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/callstore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/activity"
)

func TestObserveContextReAdmissionAndPortableBoundary(t *testing.T) {
	ctx, s, scope := t.Context(), testStore(t), owner()
	var counter atomic.Int32
	secretaryModel(t, s, func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if strings.Contains(string(raw), "contextEvents") || strings.Contains(string(raw), "low_relevance") || strings.Contains(string(raw), "never-release") {
			t.Error("ledger or vault bytes reached provider")
		}
		if counter.Add(1) == 1 {
			fmt.Fprint(w, `{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"a","type":"function","function":{"name":"archivist_search_sources","arguments":"{}"}}]}}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
			return
		}
		if !strings.Contains(string(raw), "synthetic-private-text") {
			t.Error("normal private tool output was removed")
		}
		secretaryModelReply(w, "Fictitious reply.")
	})
	request := admittedInteractiveRequest(t, s, scope, "model")
	request.Stage, request.Function = "answer", "secretary"
	private := b3Source(t, s, scope, "synthetic-private-text", time.Now())
	vault := b3Source(t, s, scope, "never-release", time.Now())
	for ref, drawer := range map[memory.Ref]string{private: "private", vault: "vault"} {
		workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(ref.ID), Drawer: drawer})
	}
	ledger := memory.NewContextGateway()
	request.ContextGateway = ledger
	ledger.Admit(memory.ContextEvent{Source: "vector_seed", Ref: private, Drawer: "private", Layer: "L4a"})
	ledger.Evict(memory.ContextEvent{Actor: "jev_sieve", Ref: private, Reason: "low_relevance", Alias: "S1"})
	ledger.Admit(memory.ContextEvent{Source: "retrieval", Ref: vault, Drawer: "vault"})
	request.Tools = []ai.ToolDef{{Name: "archivist_search_sources"}}
	request.Execute = func(toolCtx context.Context, call ai.ToolCall) (string, ai.ToolTrace) {
		if memory.GatewayFrom(toolCtx) != ledger {
			t.Error("tool has different gateway")
		}
		return "synthetic-private-text", ai.ToolTrace{Tool: call.Name, Role: "archivist", Reason: "sample verification", Count: 1, MemoryRefs: []memory.Ref{private}}
	}
	paid, err := s.Gateway().Call(ctx, request)
	if err != nil || counter.Load() != 2 {
		t.Fatal(err, counter.Load())
	}
	id := string(request.Policy.(callstore.InteractiveCallPolicy).Usage.ID)
	b, err := s.UsageCallReplay(ctx, scope, id)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	b1Absent(t, string(raw), "synthetic-private-text", "never-release", "sample verification", "graphKey", "detailKey", string(vault.ID), string(private.ID))
	view := b.WithGraphKeys()
	if len(view.ContextEvents) != 4 || len(view.MemoryDetails) != 2 || len(view.PrivacyBlocks) != 1 || view.PrivacyBlocks[0].Drawer != "vault" {
		t.Fatal(view.ContextEvents, view.MemoryDetails, view.PrivacyBlocks)
	}
	a := view.ContextEvents
	if a[0].MemoryID != a[3].MemoryID || a[1].Reason != "low_relevance" || a[2].Action != "block" || a[3].Source != "agent_probe" || a[3].Round != 1 || a[3].ToolIndex != 1 || a[3].Note != "sample verification" {
		t.Fatal(a)
	}
	if len(view.Rounds) < 2 || len(view.Rounds[0].Tools) != 1 || !slices.Equal(view.Rounds[0].Tools[0].MemoryIDs, []string{a[3].MemoryID}) {
		t.Fatal(view.Rounds)
	}
	item := view.MemoryDetails[0]
	if item.Status != "visible" || item.Drawer != "private" || item.Preview != "synthetic-private-text" || item.InputSegmentID != "" {
		t.Fatal(item)
	}
	req := activity.ReplayRecordRequest{DetailKey: item.DetailKey}
	if _, err := s.UsageReplayMemory(ctx, scope, id, req); !errors.Is(err, memory.ErrForbidden) {
		t.Fatal("implicit private reveal", err)
	}
	req.Reveal = true
	if rec, err := s.UsageReplayMemory(ctx, scope, id, req); err != nil || rec.Text != "synthetic-private-text" {
		t.Fatal(rec, err)
	}
	b3Exec(t, s, `UPDATE model_call_payloads SET request_meta=request_meta-'contextEvents' WHERE owner_id=$1 AND call_id=$2`, scope.OwnerID, paid.InvocationID)
	old, err := s.UsageCallReplay(ctx, scope, id)
	if err != nil || len(old.ContextEvents) != 0 {
		t.Fatal("legacy replay failed", err)
	}
}

func TestObserveDirectoryRecordsVersionAndClaimWithoutAdmittingEntity(t *testing.T) {
	s, scope := testStore(t), owner()
	secretaryModel(t, s, func(http.ResponseWriter, *http.Request) { t.Error("unexpected call") })
	g := memory.NewContextGateway()
	ctx := memory.WithContextGateway(t.Context(), g)
	person := b3Entity(t, s, scope, "person", "Example Visitor")
	subject := b3Entity(t, s, scope, "self", "Synthetic owner")
	ref := b3Claim(t, s, scope, b3ClaimSpec{Subject: subject, Text: "Review this itinerary", Mentions: []b3Mention{{person, "person"}}})
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	u, err := s.StartUseContextTx(ctx, tx, scope)
	if err != nil {
		t.Fatal(err)
	}
	agent := workspace.Agent{ID: "model", MemoryKinds: []string{"plan"}}
	ranked := []workspace.Memory{{ID: string(ref.ID), Version: ref.Version, Mentions: []workspace.MemoryMention{{EntityID: string(person)}}}}
	if err = s.FinishUseContextTx(ctx, tx, scope, agent, nil, "Test", ranked, &u); err != nil {
		t.Fatal(err)
	}
	entity := memory.Ref{ID: person, Kind: memory.EntityKind, Version: 1}
	if !slices.Contains(u.Groups, "entity:"+string(person)) || g.Active(entity) {
		t.Fatal(u.Groups, g.Events())
	}
	for _, e := range g.Events() {
		if e.Source == "plan_entity" && e.Ref == entity && e.ParentRef == ref && e.Layer == "" {
			return
		}
	}
	t.Fatal(g.Events())
}
