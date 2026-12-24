package postgres

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/callstore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/activity"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

func TestObserveToolLinksFollowOnlyOneAuthorizedDispatch(t *testing.T) {
	ctx, s, scope := t.Context(), testStore(t), owner()
	var modelInput atomic.Value
	var counter atomic.Int32
	secretaryModel(t, s, func(w http.ResponseWriter, r *http.Request) {
		if counter.Add(1) == 1 {
			fmt.Fprint(w, `{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"a","type":"function","function":{"name":"archivist_search_memories","arguments":"{\"query\":\"unmatched\"}"}}]}}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		modelInput.Store(string(raw))
		secretaryModelReply(w, "Synthetic reply.")
	})
	parent, child, _, recall := observeRecallFixture(t, s, scope)
	request := admittedInteractiveRequest(t, s, scope, "model")
	session := teamtools.NewSession(teamtools.SessionConfig{
		Scope: scope, Agent: workspace.Agent{ID: "model", MemoryKinds: []string{"plan"}},
		Deps: teamtools.Dependencies{Store: s.TeamToolsStore(), Recall: recall},
	})
	request.Tools = []ai.ToolDef{{Name: "archivist_search_memories"}}
	request.Execute = session.Execute
	request.OnProgress = func(p ai.ToolProgress) {
		for _, tr := range p.Calls {
			if tr.MemoryLinks != nil {
				t.Error("internal links reached progress")
			}
		}
	}
	paid, err := s.Gateway().Call(ctx, request)
	if err != nil || counter.Load() != 2 {
		t.Fatal(err, counter.Load())
	}
	b1Absent(t, modelInput.Load().(string), string(parent.ID), string(child.ID), "memoryLinks", "toolLinks")
	want := []memory.RecallLink{{To: parent, Via: "vector"}, {From: parent, To: child, Via: "hop"}}
	if len(paid.ToolTraces) != 1 || !slices.Equal(paid.ToolTraces[0].MemoryLinks, want) {
		t.Fatal("missing real search evidence", paid.ToolTraces)
	}
	// A replayed billing save must preserve the original dispatch receipt.
	paid.ToolTraces[0].MemoryLinks = nil
	if err := s.Journal().Save(ctx, request, paid); err != nil {
		t.Fatal(err)
	}
	usage := string(request.Policy.(callstore.InteractiveCallPolicy).Usage.ID)
	check := func() activity.ReplayRoundToolInfo {
		t.Helper()
		compact, err := s.UsageCallReplay(ctx, scope, usage)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(compact)
		if err != nil {
			t.Fatal(err)
		}
		b1Absent(t, string(raw), string(parent.ID), string(child.ID), "memoryLinks", "toolLinks", "memoryIds")
		view := compact.WithGraphKeys()
		if len(view.Rounds) != 2 || len(view.Rounds[0].Tools) != 1 {
			t.Fatal(view.Rounds)
		}
		for _, d := range view.MemoryDetails {
			if d.Source != "tool" || d.Via != "" || d.ParentID != "" {
				t.Fatal("agent traversal changed initial recall", d)
			}
		}
		return view.Rounds[0].Tools[0]
	}
	tool := check()
	if len(tool.MemoryIDs) != 2 || len(tool.MemoryLinks) != 2 ||
		tool.MemoryLinks[0].Via != "vector" || tool.MemoryLinks[0].From != "" ||
		tool.MemoryLinks[1].Via != "hop" || tool.MemoryLinks[0].To != tool.MemoryLinks[1].From ||
		tool.MemoryLinks[1].From == tool.MemoryLinks[1].To ||
		!slices.Contains(tool.MemoryIDs, tool.MemoryLinks[1].From) || !slices.Contains(tool.MemoryIDs, tool.MemoryLinks[1].To) {
		t.Fatal(tool)
	}
	trace, err := s.UsageCallTrace(ctx, scope, usage)
	if err != nil {
		t.Fatal(err)
	}
	b1Absent(t, string(trace), string(parent.ID), string(child.ID), "memoryLinks", "toolLinks")
	workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(parent.ID), Drawer: "private"})
	if got := check(); len(got.MemoryIDs) != 1 || len(got.MemoryLinks) != 0 {
		t.Fatal("changed visibility retained the discovery path", got)
	}
	workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(parent.ID), Drawer: "work"})
	b3Exec(t, s, `UPDATE model_call_payloads SET request_meta=jsonb_set(request_meta,'{toolTraces,0,count}','9') WHERE call_id=$1`, paid.InvocationID)
	if got := check(); got.MemoryIDs != nil || got.MemoryLinks != nil {
		t.Fatal("dispatch mismatch retained evidence", got)
	}
}
