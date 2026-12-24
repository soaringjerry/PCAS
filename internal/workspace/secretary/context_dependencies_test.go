package secretary

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
)

type versionedContext struct {
	*contextStore
	item, history memory.Ref
}

func (s versionedContext) Sanitize(ctx context.Context, agent string, item workspace.Item) (workspace.Item, []memory.Ref, error) {
	clean, refs, err := s.contextStore.Sanitize(ctx, agent, item)
	if item.ID == "t1" {
		refs = append(refs, s.item)
	}
	return clean, refs, err
}

func (s versionedContext) Turns(ctx context.Context, conversation string, limit int, agent string, thing *string, deps *[]memory.Ref) ([]workspace.SecretaryTurn, error) {
	*deps = append(*deps, s.history, s.item)
	return s.contextStore.Turns(ctx, conversation, limit, agent, thing, deps)
}

func TestContextDependenciesPreserveOverlappingWorkspaceAndHistoryPaths(t *testing.T) {
	g := memory.NewContextGateway()
	s := versionedContext{newContextStore(), memory.Ref{ID: "item", Kind: memory.ClaimKind, Version: 2}, memory.Ref{ID: "history", Kind: memory.SourceKind, Version: 3}}
	c, err := Gather(memory.WithContextGateway(t.Context(), g), s, workspace.DeskTurnRequest{Text: "新一轮问题"}, "c")
	if err != nil {
		t.Fatal(err)
	}
	if c.reviewPaths[s.item] != "workspace" || c.reviewPaths[s.history] != "history" {
		t.Fatal(c.reviewPaths)
	}
	events := g.Events()
	if len(events) != 3 || events[0].Ref != s.item || events[1].Ref != s.history || events[2].Ref != s.item || events[0].Note == events[2].Note {
		t.Fatal(events)
	}
	for _, e := range events {
		if e.Source != "context_dependency" || e.Layer != "" || e.Alias != "" {
			t.Fatal(events)
		}
	}
}

func TestContextDependenciesDoNotInventOriginalsOrAPlacementForLiveAnchor(t *testing.T) {
	ref := func(id memory.ID) memory.Ref { return memory.Ref{ID: id, Version: 1, Kind: memory.SourceKind} }
	persona, live, both, unknown, proof := ref("persona-ref"), ref("live-ref"), ref("both-ref"), ref("legacy-ref"), ref("proof-ref")
	fixture := func() *reviewUnit {
		u := reviewFixture()
		u.anchor = roles.ContextAnchor{PersonaBrief: "静态画像摘要", DynamicCues: []string{"动态提示"}, Refs: []memory.Ref{persona, live, both, unknown},
			PersonaRefs: []memory.Ref{persona, both}, DynamicRefs: []memory.Ref{live, both}}
		u.proofRefs = []memory.Ref{proof}
		return u
	}
	want, prior := composeGateway(t, nil, fixture(), nil)
	g := memory.NewContextGateway()
	got, c := composeGateway(t, g, fixture(), nil)
	if got != want || prior.CachePrefixBytes != c.CachePrefixBytes || !slices.Equal(prior.Dependencies, c.Dependencies) || !slices.Equal(prior.Use.ReviewPaths, c.Use.ReviewPaths) || !slices.Equal(prior.Use.InputMarks, c.Use.InputMarks) {
		t.Fatalf("supporting references altered input or receipts\n%s\n%s", want, got)
	}
	if !strings.Contains(got[:c.CachePrefixBytes], "静态画像摘要") || !strings.Contains(got[c.CachePrefixBytes:], "动态提示") {
		t.Fatal(got)
	}
	events := g.Events()
	for _, r := range []memory.Ref{persona, live, both, unknown, proof} {
		stable := r == persona || r == both
		dependency := r != persona
		if !slices.Contains(c.Dependencies, r) || strings.Contains(got, string(r.ID)) || slices.ContainsFunc(events, func(e memory.ContextEvent) bool {
			return e.Ref == r && (e.Layer == "L4a" || e.Layer == "L4b" || e.Alias != "" || e.Action == "upgrade")
		}) {
			t.Fatal(r, events)
		}
		if stable != slices.ContainsFunc(events, func(e memory.ContextEvent) bool {
			return e.Ref == r && e.Source == "summary_anchor" && e.Layer == "BP2"
		}) ||
			dependency != slices.ContainsFunc(events, func(e memory.ContextEvent) bool {
				return e.Ref == r && e.Source == "context_dependency" && e.Layer == ""
			}) {
			t.Fatal(r, events)
		}
	}
	a := fixture().anchor
	a.PersonaBrief = ""
	g = memory.NewContextGateway()
	if !routeAnchor(g, a) || slices.ContainsFunc(g.Events(), func(e memory.ContextEvent) bool { return e.Source != "context_dependency" || e.Layer != "" }) {
		t.Fatal(g.Events())
	}
	encoded, err := json.Marshal(a)
	if err != nil || strings.Contains(string(encoded), "PersonaRefs") || strings.Contains(string(encoded), "DynamicRefs") {
		t.Fatal(err, string(encoded))
	}
}

func TestAttachmentAdmissionPreservesBytesAndRejectsBlockedVersions(t *testing.T) {
	g := memory.NewContextGateway()
	blocked := memory.Ref{ID: memory.NewID(), Kind: memory.SourceKind, Version: 1}
	visible := memory.Ref{ID: memory.NewID(), Kind: memory.SourceKind, Version: 1}
	g.Block(memory.ContextEvent{Ref: blocked, Reason: "vault_blocked"})
	var c Context
	c.AddAttachment(g, blocked, "restricted attachment")
	c.AddAttachment(g, visible, "")
	c.AddAttachment(g, visible, "sample  ")
	if c.AttachmentContext != "sample  \n" || len(c.Dependencies) != 1 || c.Dependencies[0] != visible {
		t.Fatal("wrong attachment or bytes")
	}
	if events := g.Events(); len(events) != 2 || events[1].Source != "context_dependency" || events[1].Ref != visible {
		t.Fatal(events)
	}
}
