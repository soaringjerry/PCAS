package secretary

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
)

func composeGateway(t *testing.T, g *memory.ContextGateway, u *reviewUnit, judge EvidenceJudge) (string, Context) {
	t.Helper()
	c := Context{Judge: judge, Agent: workspace.Agent{ID: "secretary"}, Memories: map[string]workspace.Memory{}}
	recall := func(ctx context.Context, _ memory.Scope, _ memory.RecallRequest) (memory.RecallResult, error) {
		if memory.GatewayFrom(ctx) != g {
			t.Fatal("recall lost its turn")
		}
		r := memory.RecallResult{Excerpts: u.excerpts}
		for _, m := range u.memories {
			r.Memories = append(r.Memories, claim("", m).Ref)
		}
		if len(r.Memories) > 0 {
			r.Links = []memory.RecallLink{{Via: "vector", To: r.Memories[0]}}
			if len(r.Excerpts) > 0 {
				r.Links = append(r.Links, memory.RecallLink{Via: "hop", From: r.Memories[0], To: r.Excerpts[0].Ref})
			}
		}
		// The actual team retriever carries sources twice as well as
		// structured graph hits with no claim row.
		for _, e := range u.excerpts {
			r.Memories = append(r.Memories, e.Ref)
		}
		r.Memories = append(r.Memories, memory.Ref{ID: "entity", Kind: memory.EntityKind, Version: 1})
		return r, nil
	}
	input, _, err := Compose(memory.WithContextGateway(t.Context(), g), u, workspace.DeskTurnRequest{Text: "核对账单原文"}, &c, recall, time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	return input, c
}

func TestGatewayMixedRecallDoesNotDenySourcesOrEntitiesMissingFromClaimRows(t *testing.T) {
	g := memory.NewContextGateway()
	u := reviewFixture()
	prompt, c := composeGateway(t, g, u, nil)
	if !slices.Equal(u.requested, []string{"bill"}) || !strings.Contains(prompt, "广告正文") || c.Sources["S2"].SourceID != "second" {
		t.Fatal(u.requested, prompt, c.Sources)
	}
	for _, ref := range []memory.Ref{u.excerpts[0].Ref, u.excerpts[1].Ref, {ID: "entity", Kind: memory.EntityKind, Version: 1}} {
		if !g.Active(ref) || slices.ContainsFunc(g.Events(), func(e memory.ContextEvent) bool { return e.Ref == ref && e.Action == "block" }) {
			t.Fatal(ref, g.Events())
		}
	}
}

func TestContextGatewayDoesNotChangeReviewOrModelBytes(t *testing.T) {
	for _, decision := range []string{
		`{"keep":["M1","S2"],"open":["M1","S2"],"reason":"核对金额","drop":["S1:low_rel"]}`,
		`{"keep":["M1"],"open":[],"reason":"摘要足够"}`,
		"invalid",
	} {
		t.Run(decision, func(t *testing.T) {
			var prompts []string
			judge := func(ctx context.Context, _ string, trace contextbuilder.JEVTrace) contextbuilder.JEVTrace {
				prompts = append(prompts, trace.Prompt())
				trace.Decide(decision)
				return trace
			}
			want, original := composeGateway(t, nil, reviewFixture(), judge)
			g := memory.NewContextGateway()
			u := reviewFixture()
			got, c := composeGateway(t, g, u, judge)
			if got != want || c.CachePrefixBytes != original.CachePrefixBytes || !slices.Equal(c.Dependencies, original.Dependencies) || len(prompts) != 2 || prompts[0] != prompts[1] {
				t.Fatalf("gateway changed bytes or dependencies\n%s\n%s", got, want)
			}
			bill := claim("", u.memories[0]).Ref
			first, second := u.excerpts[0].Ref, u.excerpts[1].Ref
			anchor := memory.Ref{ID: "anchor", Kind: memory.SourceKind, Version: 1}
			events := g.Events()
			if !g.Active(bill) || !slices.ContainsFunc(events, func(e memory.ContextEvent) bool { return e.Ref == bill && e.Source == "vector_seed" }) ||
				!slices.ContainsFunc(events, func(e memory.ContextEvent) bool {
					return e.Ref == first && e.ParentRef == bill && e.Source == "graph_hop"
				}) {
				t.Fatal(events)
			}
			upgrade := func(ref memory.Ref, parent memory.Ref) bool {
				return slices.ContainsFunc(events, func(e memory.ContextEvent) bool {
					return e.Ref == ref && e.ParentRef == parent && e.Source == "jev_open" && e.Action == "upgrade" && e.Layer == "L4b"
				})
			}
			if strings.Contains(decision, "low_rel") {
				if g.Active(first) || !g.Active(second) || !g.Active(anchor) || !upgrade(second, memory.Ref{}) || !upgrade(anchor, bill) || !upgrade(bill, memory.Ref{}) ||
					!slices.ContainsFunc(events, func(e memory.ContextEvent) bool {
						return e.Ref == first && e.Actor == "jev_sieve" && e.Reason == "low_relevance"
					}) ||
					!slices.ContainsFunc(events, func(e memory.ContextEvent) bool { return e.Ref == anchor && e.Reason == "over_budget" }) {
					t.Fatal(events)
				}
			} else if slices.ContainsFunc(events, func(e memory.ContextEvent) bool { return e.Source == "jev_open" }) {
				t.Fatal(events)
			}
			if decision == "invalid" && (!g.Active(first) || !g.Active(second) || slices.ContainsFunc(events, func(e memory.ContextEvent) bool { return e.Actor == "jev_sieve" })) {
				t.Fatal(events)
			}
		})
	}
}

func TestGatewayRejectsVaultAndSelfHopsBeforeTheJudge(t *testing.T) {
	for _, drawer := range []string{"vault", "private", "system_self"} {
		t.Run(drawer, func(t *testing.T) {
			g := memory.NewContextGateway()
			u := reviewFixture()
			u.memories[0].PrivacyDrawer = drawer
			// This adapter always returns the original, unfiltered excerpts.
			// Test the guard on the actual recalled paths separately.
			bill := claim("", u.memories[0]).Ref
			r := memory.RecallResult{Memories: []memory.Ref{bill}, Excerpts: u.excerpts, Links: []memory.RecallLink{{From: bill, To: u.excerpts[0].Ref, Via: "hop"}}}
			routeRecall(g, &r, u.memories)
			if (len(r.Memories) > 0) != (drawer != "vault") || (len(r.Excerpts) == 2) != (drawer == "private") {
				t.Fatal(r, g.Events())
			}
			u.excerpts = nil
			input, _ := composeGateway(t, g, u, nil)
			if strings.Contains(input, "账单金额") != (drawer != "vault") || len(u.opened) > 0 != (drawer == "private") {
				t.Fatal(input, g.Events())
			}
		})
	}
}

func TestGatewayLabelsCandidateLimitWithoutNegativeDecision(t *testing.T) {
	u := reviewFixture()
	for len(u.memories) < 20 {
		m := u.memories[0]
		m.ID = fmt.Sprintf("bill%d", len(u.memories))
		u.memories = append(u.memories, m)
	}
	for len(u.excerpts) < 15 {
		e := u.excerpts[0]
		e.Ref.ID = memory.ID(fmt.Sprintf("src%d", len(u.excerpts)))
		u.excerpts = append(u.excerpts, e)
	}
	g := memory.NewContextGateway()
	composeGateway(t, g, u, func(_ context.Context, _ string, trace contextbuilder.JEVTrace) contextbuilder.JEVTrace {
		trace.Fallback = "skipped"
		return trace
	})
	last := claim("", u.memories[len(u.memories)-1]).Ref
	if g.Active(last) || !slices.ContainsFunc(g.Events(), func(e memory.ContextEvent) bool { return e.Ref == last && e.Reason == "over_budget" }) ||
		slices.ContainsFunc(g.Events(), func(e memory.ContextEvent) bool { return e.Actor == "jev_sieve" }) {
		t.Fatal(g.Events())
	}
}

func TestGatewayOpenRequiresAvailableSource(t *testing.T) {
	g := memory.NewContextGateway()
	u := reviewFixture()
	u.excerpts[1].Text = strings.Repeat("文", contextbuilder.JEVRunes+10)
	composeGateway(t, g, u, func(_ context.Context, _ string, trace contextbuilder.JEVTrace) contextbuilder.JEVTrace {
		trace.Decide(`{"keep":["M1","S2"],"open":["M1","S2"],"reason":"核实"}`)
		return trace
	})
	ref := claim("", u.memories[0]).Ref
	if len(u.opened) != 0 || !g.Active(ref) || !g.Active(u.excerpts[1].Ref) || slices.ContainsFunc(g.Events(), func(e memory.ContextEvent) bool { return e.Ref == ref && e.Source == "jev_open" }) {
		t.Fatal(g.Events())
	}
}

func TestGatewayJEVDropDoesNotRemoveIndependentAnchor(t *testing.T) {
	g := memory.NewContextGateway()
	u := reviewFixture()
	ref := u.excerpts[0].Ref
	u.anchor.Refs = []memory.Ref{ref}
	u.anchor.PersonaRefs = []memory.Ref{ref}
	u.anchor.PersonaBrief = "常用语言偏好"
	prompt, c := composeGateway(t, g, u, func(_ context.Context, _ string, trace contextbuilder.JEVTrace) contextbuilder.JEVTrace {
		trace.Decide(`{"keep":["M1"],"open":[],"reason":"保留账单"}`)
		return trace
	})
	if !g.Active(ref) || !slices.Contains(c.Dependencies, ref) || strings.Contains(prompt, "广告正文") || strings.Contains(prompt, "促销") {
		t.Fatal(prompt, g.Events())
	}
	if _, ok := c.Sources["S1"]; ok {
		t.Fatal(c.Sources)
	}
	if !slices.ContainsFunc(g.Events(), func(e memory.ContextEvent) bool {
		return e.Ref == ref && e.Actor == "jev_sieve" && e.Retained
	}) {
		t.Fatal(g.Events())
	}
}

func TestGatewayDoesNotPromoteClippingMarkerAsOriginal(t *testing.T) {
	g := memory.NewContextGateway()
	u := reviewFixture()
	u.excerpts[1].Text = strings.Repeat("文", contextbuilder.JEVRunes-1)
	prompt, c := composeGateway(t, g, u, func(_ context.Context, _ string, trace contextbuilder.JEVTrace) contextbuilder.JEVTrace {
		trace.Decide(`{"keep":["M1","S2"],"open":["M1","S2"],"reason":"核实"}`)
		return trace
	})
	ref := claim("", u.memories[0]).Ref
	if !strings.Contains(prompt, "…") || !g.Active(ref) || slices.ContainsFunc(g.Events(), func(e memory.ContextEvent) bool {
		return e.Source == "jev_open" && (e.Ref == ref || e.ParentRef == ref)
	}) {
		t.Fatal(g.Events())
	}
	if c.Sources["S3"].Text != "…" {
		t.Fatal(c.Sources)
	}
}

type collectingTurnStore struct{ turns []*memory.ContextGateway }

func (s *collectingTurnStore) Turn(ctx context.Context, _ memory.Scope, _ workspace.DeskTurnRequest, _ Steps) (workspace.DeskTurnResponse, error) {
	s.turns = append(s.turns, memory.GatewayFrom(ctx))
	return workspace.DeskTurnResponse{}, nil
}

func TestDeskTurnOwnsSeparateGatewayEvenWithSharedCaller(t *testing.T) {
	store := &collectingTurnStore{}
	service := Service{Store: store}
	outer := memory.NewContextGateway()
	ctx := memory.WithContextGateway(t.Context(), outer)
	for range 2 {
		if _, err := service.DeskTurn(ctx, memory.Scope{}, workspace.DeskTurnRequest{}); err != nil {
			t.Fatal(err)
		}
	}
	if len(store.turns) != 2 || slices.Contains(store.turns, nil) || slices.Contains(store.turns, outer) || store.turns[0] == store.turns[1] {
		t.Fatal(store.turns)
	}
}

func TestAnchorSelfLeavesFlowThroughContextGatewayAsTerminalLeaves(t *testing.T) {
	g := memory.NewContextGateway()
	entityRef := memory.Ref{ID: memory.NewID(), Kind: memory.EntityKind, Version: 1}
	leafRef := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 1}
	otherRef := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 1}

	if !routeAnchor(g, roles.ContextAnchor{SelfLeaves: []roles.SelfLeaf{{Ref: leafRef, ParentRef: entityRef}}}) {
		t.Fatal("expected anchor with valid 1-hop self leaf to route cleanly")
	}
	if g.CanExpand(leafRef) {
		t.Fatal("1-hop system_self leaf must not allow further graph expansion")
	}
	if g.Admit(memory.ContextEvent{Ref: otherRef, ParentRef: leafRef, Source: "graph_hop", Layer: "L4a"}) {
		t.Fatal("2-hop expansion from a system_self leaf must be blocked")
	}
	events := g.Events()
	if len(events) != 2 || events[0].Source != "self_leaf" || events[0].Drawer != "system_self" || events[0].ParentRef != entityRef ||
		events[1].Action != "block" || events[1].Reason != "parent_denied" {
		t.Fatalf("unexpected self-leaf ledger events: %+v", events)
	}
}
