package memory

import (
	"sync"
	"testing"
)

func contextRef() Ref { return Ref{ID: NewID(), Kind: ClaimKind, Version: 1} }

func TestContextGatewayMergesPathsAndReopensAfterReview(t *testing.T) {
	g := NewContextGateway()
	ref, one, two := contextRef(), contextRef(), contextRef()
	for _, parent := range []Ref{one, two, two} {
		if !g.Admit(ContextEvent{Ref: ref, Source: "graph_hop", ParentRef: parent, Layer: "L4a"}) {
			t.Fatal("allowed path denied")
		}
	}
	if len(g.Events()) != 2 || !g.Active(ref) {
		t.Fatal(g.Events())
	}
	g.Evict(ContextEvent{Ref: ref, Actor: "budget_trim", Reason: "duplicate"})
	if !g.Active(ref) || !g.Events()[2].Retained {
		t.Fatal("copy removed original")
	}
	g.Evict(ContextEvent{Ref: ref, Actor: "jev_sieve", Reason: "duplicate"})
	if g.Active(ref) {
		t.Fatal("filtered item still active")
	}
	g.Admit(ContextEvent{Ref: ref, Source: "agent_probe", Role: "archivist", Round: 2, ToolIndex: 3, Layer: "L4b"})
	e := g.Events()
	if !g.Active(ref) || len(e) != 5 || e[4].Layer != "L4b" || e[4].Round != 2 || e[4].Role != "archivist" {
		t.Fatal(e)
	}
	e[4].Role = "modified"
	if g.Events()[4].Role != "archivist" {
		t.Fatal("mutable snapshot")
	}
}

func TestContextGatewayPrivacyAndOneHopBarrier(t *testing.T) {
	g := NewContextGateway()
	self, child, vault, private := contextRef(), contextRef(), contextRef(), contextRef()
	g.Admit(ContextEvent{Ref: self, Source: "self_leaf"})
	if g.CanExpand(self) || g.Admit(ContextEvent{Ref: child, ParentRef: self, Source: "graph_hop"}) || g.Active(child) {
		t.Fatal("self expanded")
	}
	if !g.Admit(ContextEvent{Ref: child, Source: "vector_seed"}) {
		t.Fatal("a separate path should remain available")
	}
	if g.Admit(ContextEvent{Ref: vault, Drawer: "vault"}) || g.Upgrade(ContextEvent{Ref: vault, Source: "jev_open"}) || g.Active(vault) {
		t.Fatal("vault passed")
	}
	if !g.Admit(ContextEvent{Ref: private, Drawer: "private"}) || !g.Active(private) {
		t.Fatal("private was denied")
	}
	local := NewContextGateway()
	local.SetVaultAllowed(true)
	if !local.Admit(ContextEvent{Ref: vault, Drawer: "vault"}) || !local.RequiresLocal() {
		t.Fatal("local vault denied")
	}
	local.SetVaultAllowed(false)
	if local.Active(vault) || local.CanExpand(vault) {
		t.Fatal("cloud reroute retained vault")
	}
}

func TestContextGatewayParallelProbeIsolation(t *testing.T) {
	g := NewContextGateway()
	shared := contextRef()
	g.Admit(ContextEvent{Ref: shared, Source: "summary_anchor", Layer: "BP2"})
	var wg sync.WaitGroup
	for i := 1; i <= 4; i++ {
		wg.Go(func() {
			ctx := WithProbe(WithContextGateway(t.Context(), g), 2, i, "archivist")
			probe := ProbeFrom(ctx)
			probe.Ref, probe.Source = shared, "retrieval"
			g.Admit(probe)
			candidate := contextRef()
			probe.Ref = candidate
			g.Admit(probe)
			g.CloseProbe(probe, nil)
			if g.Active(candidate) {
				t.Error("silent probe candidate")
			}
		})
	}
	wg.Wait()
	if !g.Active(shared) {
		t.Fatal("probe displaced main")
	}
	for i, e := range g.Events() {
		if e.Seq != i+1 || e.Ref == shared && e.Action == "evict" && !e.Retained {
			t.Fatal(e)
		}
	}
}

func TestContextGatewayProvenanceCannotAdmitOrEvictUnderlyingContent(t *testing.T) {
	g, ref := NewContextGateway(), contextRef()
	g.Admit(ContextEvent{Ref: ref, Source: "vector_seed", Layer: "L4a"})
	g.Admit(ContextEvent{Ref: ref, Source: "plan_entity"})
	g.Evict(ContextEvent{Ref: ref, Source: "plan_entity", Actor: "budget_trim", Reason: "over_budget"})
	if !g.Active(ref) || !g.Events()[2].Retained || g.Events()[1].Layer != "" {
		t.Fatal(g.Events())
	}
	g.Evict(ContextEvent{Ref: ref, Actor: "jev_sieve", Reason: "low_relevance"})
	e := ContextEvent{Ref: ref, Source: "context_dependency"}
	if !g.Admit(e) || !g.Admit(e) || g.Active(ref) || len(g.Events()) != 5 || g.Events()[4].Layer != "" {
		t.Fatal(g.Events())
	}
	if g.Admit(ContextEvent{Ref: contextRef(), Source: "plan_entity", Drawer: "vault"}) {
		t.Fatal("directory bypassed privacy guard")
	}
}

func TestContextGatewayLocalDirectoryRequiresLocalTransport(t *testing.T) {
	g, ref := NewContextGateway(), contextRef()
	g.SetVaultAllowed(true)
	if !g.Admit(ContextEvent{Ref: ref, Source: "plan_entity", Drawer: "vault"}) || g.Active(ref) || !g.RequiresLocal() {
		t.Fatal("local directory may contain protected names", g.Events())
	}
	g.SetVaultAllowed(false)
	if g.CanExpand(ref) || g.Events()[1].Reason != "vault_blocked" {
		t.Fatal("changed destination did not recheck directory", g.Events())
	}
}
