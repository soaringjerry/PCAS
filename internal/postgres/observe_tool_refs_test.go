package postgres

import (
	"context"
	"encoding/json"
	"fmt"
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

func TestObserveBindsToolEvidenceFromTheOriginalInteractiveReceipt(t *testing.T) {
	s, scope := testStore(t), owner()
	var counter atomic.Int32
	secretaryModel(t, s, func(w http.ResponseWriter, r *http.Request) {
		if counter.Add(1) == 1 {
			fmt.Fprint(w, `{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"a","type":"function","function":{"name":"archivist_search_sources","arguments":"{}"}}]}}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
			return
		}
		secretaryModelReply(w, "Fictitious reply.")
	})
	request := admittedInteractiveRequest(t, s, scope, "model")
	now := time.Now()
	visible := b3Source(t, s, scope, "Project review on Thursday", now)
	private := b3Source(t, s, scope, "Restricted personal record", now)
	hidden := b3Source(t, s, scope, "Restricted protected record", now)
	stale := b3Source(t, s, scope, "Restricted stale record", now)
	stale.Version++
	missing := memory.Ref{ID: memory.NewID(), Kind: memory.SourceKind, Version: 1}
	workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(private.ID), Drawer: "private"})
	workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(hidden.ID), Drawer: "vault"})
	request.Tools = []ai.ToolDef{{Name: "archivist_search_sources"}}
	request.Execute = func(ctx context.Context, call ai.ToolCall) (string, ai.ToolTrace) {
		return "Restricted tool output", ai.ToolTrace{Tool: call.Name, Role: "archivist", Count: 5, Query: "Restricted query",
			MemoryRefs: []memory.Ref{visible, hidden, stale, missing, private}}
	}
	ctx := t.Context()
	paid, err := s.Gateway().Call(ctx, request)
	if err != nil || counter.Load() != 2 {
		t.Fatal(err, counter.Load())
	}
	usage := request.Policy.(callstore.InteractiveCallPolicy).Usage
	b, err := s.UsageCallReplay(ctx, scope, string(usage.ID))
	if err != nil {
		t.Fatal(err)
	}
	portable, err := json.Marshal(b)
	if err != nil || strings.Contains(string(portable), "memoryIds") || strings.Contains(string(portable), string(visible.ID)) ||
		strings.Contains(string(portable), "Project review") || strings.Contains(string(portable), "Restricted") {
		t.Fatal("per-dispatch evidence crossed the portable boundary", err)
	}
	view := b.WithGraphKeys()
	if len(view.Rounds) != 2 || len(view.Rounds[0].Tools) != 1 || len(view.MemoryDetails) != 1 ||
		!slices.Equal(view.Rounds[0].Tools[0].MemoryIDs, []string{view.MemoryDetails[0].ID}) {
		t.Fatal(view.Rounds, view.MemoryDetails)
	}
	item := view.MemoryDetails[0]
	if item.Source != "tool" || item.NodeID != "" || item.GraphKey != "source:"+string(visible.ID) ||
		!strings.Contains(item.Preview, "Project review") {
		t.Fatal(item)
	}
	read := activity.ReplayRecordRequest{DetailKey: item.DetailKey}
	if detail, err := s.UsageReplayMemory(ctx, scope, string(usage.ID), read); err != nil || detail.Text != "Project review on Thursday" {
		t.Fatal("missing actual tool source", detail, err)
	}
	raw, err := json.Marshal(view)
	if err != nil || strings.Contains(string(raw), "Restricted") {
		t.Fatal("sensitive preview or tool data leaked", err)
	}
	for _, ref := range []memory.Ref{private, hidden, missing, stale} {
		if strings.Contains(string(raw), string(ref.ID)) {
			t.Fatal("unavailable identity linked to replay")
		}
	}
	// Authorization is checked again on each replay, including when the last
	// remaining tool reference can no longer be displayed.
	workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(visible.ID), Drawer: "vault"})
	b, err = s.UsageCallReplay(ctx, scope, string(usage.ID))
	view = b.WithGraphKeys()
	if err != nil || len(view.MemoryDetails) != 0 || view.Rounds[0].Tools[0].MemoryIDs == nil || len(view.Rounds[0].Tools[0].MemoryIDs) > 0 {
		t.Fatal(view.MemoryDetails, err)
	}
	// A mismatched dispatch vector cannot be applied to changed traces.
	_, err = s.Pool.Exec(ctx, `UPDATE model_call_payloads SET request_meta=jsonb_set(request_meta,'{toolTraces,0,count}','7')
	 WHERE owner_id=$1 AND call_id=$2`, scope.OwnerID, paid.InvocationID)
	if err != nil {
		t.Fatal(err)
	}
	b, err = s.UsageCallReplay(ctx, scope, string(usage.ID))
	if err != nil || b.WithGraphKeys().Rounds[0].Tools[0].MemoryIDs != nil {
		t.Fatal("changed traces retained a source binding", err)
	}
}
