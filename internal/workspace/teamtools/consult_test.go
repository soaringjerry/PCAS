package teamtools

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestConsultResolvesSessionPointersAndReadsProjectBeforeCallingGateway(t *testing.T) {
	id := string(memory.NewID())
	project := workspace.Item{ID: id, Title: "demo project", Goal: "project goal"}
	store := &fakeToolsStore{projects: map[string]ProjectInspection{id: {
		Project:  project,
		Handover: &workspace.ProjectHandover{Conclusion: []workspace.ProjectSentence{{Text: "project conclusion"}}, Blockers: []workspace.ProjectSentence{{Text: "project blocker"}}, NextSteps: []workspace.ProjectSentence{{Text: "project step"}}},
		Tasks:    []workspace.Item{{Title: "open task", Status: "todo"}, {Title: "closed task", Status: "done"}, {Title: "cancelled task", Status: "cancelled"}},
		Docs:     []ProjectDocSummary{{Excerpt: "unrequested doc"}},
	}}}
	owner := memory.NewID()
	turn := memory.NewID()
	var calls []modelcall.Request
	gateway := modelcall.New(&stubProviders{}, &stubAccounting{}, &stubResults{}, &stubJournal{onPrepare: func(r modelcall.Request) { calls = append(calls, r) }})
	session := NewSession(SessionConfig{
		Deps: Dependencies{Store: store, Gateway: gateway}, AllowConsult: true,
		Scope: memory.Scope{OwnerID: owner, PrincipalID: "owner", IsOwner: true},
		Agent: workspace.Agent{ID: "synthetic"}, TurnID: string(turn),
		Projects: []workspace.Item{project},
		Sent:     map[string]workspace.Memory{"M1": {Text: "memory text"}, "M2": {Text: "unrequested memory"}},
		Sources:  map[string]workspace.DeskSourceItem{"S2": {Label: "source label", Text: "source text"}},
	})
	defs := session.Tools()
	i := slices.IndexFunc(defs, func(d ai.ToolDef) bool { return d.Name == "consult_specialist" })
	if i < 0 || defs[i].Parameters["properties"].(map[string]any)["refs"] == nil || slices.Contains(defs[i].Parameters["required"].([]string), "refs") {
		t.Fatal("optional refs unavailable")
	}
	ctx := modelcall.WithExecution(context.Background(), modelcall.Request{OwnerID: owner, ExecutionID: turn, RootExecutionID: turn, Policy: modelcall.InteractivePolicy{Kind: "secretary"}})
	call := ai.ToolCall{Name: "consult_specialist", Arguments: json.RawMessage(`{"role":"shop:P1","question":"check progress","refs":["M1","s2","P1","M1"],"reason":"review"}`)}
	out, tr := session.Execute(ctx, call)
	if tr.Error != "" || tr.Role != "shop:"+id || tr.Count != 1 || tr.Summary != "已完成后台专项核查" || !strings.Contains(out, `"opinion"`) || len(calls) != 1 {
		t.Fatalf("bad consultation trace %+v", tr)
	}
	in := calls[0]
	if in.Stage != "specialist:shop:"+id || in.Execute != nil || len(in.Tools) != 0 {
		t.Fatal("incorrect route or recursive tools")
	}
	for _, text := range []string{"[M1] memory text", "[S2] source label source text", "[P1] demo project project goal", "project conclusion", "project blocker", "project step", "open task"} {
		if strings.Count(in.ModelInput, text) != 1 {
			t.Errorf("missing or duplicate %q", text)
		}
	}
	for _, text := range []string{id, "unrequested doc", "unrequested memory", "closed task", "cancelled task"} {
		if strings.Contains(in.ModelInput, text) {
			t.Errorf("unexpected data %q", text)
		}
	}
	store.projectErr = memory.ErrForbidden
	call.Arguments = json.RawMessage(`{"role":"shop:` + id + `","question":"check again"}`)
	if _, tr := session.Execute(ctx, call); tr.Error != "read_failed" || len(calls) != 1 {
		t.Fatal("failed project read still triggered model call")
	}
}

func TestConsultPointerDigestBoundsEveryAliasAndRejectsFuzzyProjects(t *testing.T) {
	cfg := SessionConfig{Sent: map[string]workspace.Memory{}, Projects: []workspace.Item{{Title: "P99 unrelated"}}}
	refs := []string{"P99", "S1", "invalid"}
	for i := 1; i <= 30; i++ {
		key := fmt.Sprintf("M%d", i)
		cfg.Sent[key] = workspace.Memory{Text: strings.Repeat("证据", 1000)}
		refs = append(refs, key)
	}
	digest, _, _ := NewSession(cfg).consultPointers(refs)
	if utf8.RuneCountInString(digest) > 1200 || !utf8.ValidString(digest) || strings.Contains(digest, "unrelated") || strings.Contains(digest, "invalid") {
		t.Fatal("unsafe pointer resolution")
	}
	for _, ref := range refs[3:] {
		if !strings.Contains(digest, "["+ref+"] 证据") {
			t.Errorf("omitted %s", ref)
		}
	}

	repeated := append(refs, make([]string, 200)...)
	for i := len(refs); i < len(repeated); i++ {
		repeated[i] = "M1"
	}
	if got, _, _ := NewSession(cfg).consultPointers(repeated); got != digest {
		t.Fatal("duplicate pointers displaced usable references")
	}
}
