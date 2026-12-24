package callstore

import (
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
)

// Keep filter identities separate from all prompt dependencies, progress
// records and request metadata. Only the public event counts are mirrored
// so a replay can reject mismatched or removed payloads.
type interactivePrivacy struct {
	Events []modelcall.PrivacyBlockEvent `json:"events"`
	Refs   []memory.Ref                  `json:"refs"`
}

func privacyEvidence(prior interactiveReceipt, r modelcall.Request) *interactivePrivacy {
	if prior.Billing != nil {
		return prior.Privacy
	}
	var refs []memory.Ref
	for _, event := range r.PrivacyBlocks {
		if event.Stage == r.Stage && event.Drawer == "vault" && event.Reason == "vault_filtered" && event.Count >= len(event.FilteredRefs) {
			refs = append(refs, event.FilteredRefs...)
		}
	}
	if len(refs) == 0 {
		return nil
	}
	return &interactivePrivacy{Events: r.PrivacyBlocks, Refs: kernel.UniqueRefs(refs)}
}
