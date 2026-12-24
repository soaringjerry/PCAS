package reader

import (
	"slices"
	"testing"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestReaderUsesOneGatewayForOverlappingAndFailedPages(t *testing.T) {
	g := memory.NewContextGateway()
	ctx := memory.WithContextGateway(t.Context(), g)
	ref := func(id memory.ID) memory.Ref { return memory.Ref{ID: id, Kind: memory.ClaimKind, Version: 1} }
	g.Admit(memory.ContextEvent{Ref: ref("prior"), Source: "summary_anchor", Layer: "BP2"})
	g.Block(memory.ContextEvent{Ref: ref("restricted"), Actor: "privacy_guard", Reason: "vault_blocked"})
	f := &fake{members: map[string][]string{
		"one":   {"restricted", "selected", "other", "prior"},
		"two":   {"selected", "other"},
		"three": {"not-returned"},
	}, failing: "three"}
	picked, refs, _ := service(f).Read(ctx, ctx, Task{}, contextbuilder.UseContext{Index: index("one", "two", "three"), Selected: true, RequiredGroups: []string{"one", "two", "three"}})
	if len(picked) != 1 || picked[0].ID != "selected" || slices.Contains(refs, ref("restricted")) || g.Active(ref("other")) || g.Active(ref("not-returned")) || !g.Active(ref("selected")) || !g.Active(ref("prior")) {
		t.Fatal(picked, refs, g.Events())
	}
	for id, reason := range map[memory.ID]string{"prior": "duplicate", "selected": "duplicate", "other": "reader_filtered", "not-returned": "reader_filtered"} {
		if !slices.ContainsFunc(g.Events(), func(e memory.ContextEvent) bool {
			return e.Ref.ID == id && e.Role == "reader" && e.Actor == "reader" && e.Reason == reason
		}) {
			t.Fatal(id, g.Events())
		}
	}
}

func TestReaderCannotAdmitAfterCollectionOrSendVaultWithDefaultPolicy(t *testing.T) {
	g := memory.NewContextGateway()
	pages := readerPages{g: g, prior: map[memory.Ref]bool{}}
	ms := []workspace.Memory{{ID: "private", Version: 1, PrivacyDrawer: "private"}, {ID: "vault", Version: 1, PrivacyDrawer: "vault"}}
	chosen := pages.admit(ms)
	if len(chosen) != 1 || chosen[0].ID != "private" {
		t.Fatal(chosen, g.Events())
	}
	pages.finish(nil)
	count := len(g.Events())
	if len(pages.admit(ms)) != 0 || len(g.Events()) != count || g.Active(readerRef(ms[0])) {
		t.Fatal(g.Events())
	}
}
