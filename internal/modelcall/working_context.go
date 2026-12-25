package modelcall

import (
	"context"
	"slices"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
)

// guardProbe wraps the actual provider callback. A denied result is never
// appended to the conversation. Dispatch ordinals are assigned by the tool
// loop, including calls running concurrently in a single round.
func (g *Gateway) guardProbe(r Request, provider ai.Provider, execute ai.ToolExecutor) ai.ToolExecutor {
	if execute == nil {
		return nil
	}
	ledger := r.ContextGateway
	return func(ctx context.Context, call ai.ToolCall) (string, ai.ToolTrace) {
		if ledger != nil {
			ctx = memory.WithContextGateway(ctx, ledger)
		}
		output, tr := execute(ctx, call)
		e := memory.ProbeFrom(ctx)
		if tr.Role != "" {
			e.Role = tr.Role
		}
		if tr.Error != "" || output == "" {
			if ledger != nil {
				ledger.CloseProbe(e, nil)
			}
			return output, tr
		}
		refs := slices.Concat(tr.MemoryRefs, tr.DiaryRefs)
		denied := func() (string, ai.ToolTrace) {
			if ledger != nil {
				ledger.CloseProbe(e, nil)
			}
			return `{"error":"access denied"}`, ai.ToolTrace{Tool: call.Name, Role: tr.Role, Error: "access_denied"}
		}
		// A model can be re-routed after admission. Re-check the actual
		// destination before exposing output, including inherited vault ancestry.
		if len(refs) > 0 && !provider.IsLocalOrLAN() && g.privacy != nil {
			blocked, err := g.privacy.HasVaultRefs(ctx, r.OwnerID, refs)
			if err != nil {
				return denied()
			}
			if blocked {
				for _, ref := range refs {
					if vault, err := g.privacy.HasVaultRefs(ctx, r.OwnerID, []memory.Ref{ref}); err == nil && vault {
						CountFilteredRef(ctx, ref)
					}
				}
				return denied()
			}
		}
		if ledger == nil {
			return output, tr
		}
		e.Source, e.Note, e.Layer = "agent_probe", tr.Reason, "L4b"
		for _, ref := range tr.MemoryRefs {
			e.Ref, e.ParentRef = ref, memory.Ref{}
			for _, l := range tr.MemoryLinks {
				if l.To == ref && l.Via == "hop" {
					e.ParentRef = l.From
					break
				}
			}
			if !ledger.Admit(e) {
				return denied()
			}
		}
		e.Source, e.Drawer, e.ParentRef = "self_leaf", "system_self", memory.Ref{}
		for _, ref := range tr.DiaryRefs {
			e.Ref = ref
			if !ledger.Admit(e) {
				return denied()
			}
		}
		ledger.CloseProbe(e, refs)
		return output, tr
	}
}
