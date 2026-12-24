package contextbuilder

import (
	"slices"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestUseGatewayJoinsStaticAndRankedAndRetainsBudgetFallback(t *testing.T) {
	g := memory.NewContextGateway()
	ctx := memory.WithContextGateway(t.Context(), g)
	s := &useStore{memories: map[string]workspace.Memory{
		"fixed": {ID: "fixed", Version: 1, Text: "常驻", PrivacyDrawer: "private", Confirmation: "confirmed"},
		"long":  {ID: "long", Version: 2, Text: strings.Repeat("超", globalRequirementRunes)},
		"vault": {ID: "vault", Version: 3, Text: "禁止外发", PrivacyDrawer: "vault"},
	}, overflow: map[string]int{}}
	ranked := []workspace.Memory{}
	for _, id := range []string{"fixed", "long", "vault"} {
		s.requirements = append(s.requirements, workspace.AssistantRequirement{MemoryID: id, Unrestricted: true})
		ranked = append(ranked, s.memories[id])
	}
	u := UseContext{Installed: true}
	if err := FinishUse(ctx, s, workspace.Agent{}, nil, ranked, &u); err != nil {
		t.Fatal(err)
	}
	if len(u.Rules) != 1 || u.Rules[0].ID != "fixed" || len(u.Supplemental) != 1 || u.Supplemental[0].ID != "long" || len(u.Dependencies) != 2 {
		t.Fatal(u.Dependencies, g.Events())
	}
	for id, reason := range map[string]string{"fixed": "duplicate", "long": "over_budget", "vault": "vault_blocked"} {
		ref := claimRef(s.memories[id])
		if g.Active(ref) != (id != "vault") || !slices.ContainsFunc(g.Events(), func(e memory.ContextEvent) bool { return e.Ref == ref && e.Reason == reason }) {
			t.Fatal(id, g.Events())
		}
	}
}

func TestEvidenceTrimPreservesAnIndependentEarlierSummary(t *testing.T) {
	g := memory.NewContextGateway()
	existing := memory.Ref{ID: "existing", Kind: memory.SourceKind, Version: 2}
	g.Admit(memory.ContextEvent{Ref: existing, Source: "retrieval", Layer: "L4a"})
	TrimEvidence(g, existing, memory.Ref{}, "原对话数量上限")
	events := g.Events()
	if !g.Active(existing) || len(events) != 3 || events[1].Reason != "over_budget" || events[2].Layer != "L4a" {
		t.Fatal(events)
	}
}
