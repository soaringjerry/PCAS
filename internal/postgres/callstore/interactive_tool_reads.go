package callstore

import "github.com/soaringjerry/PCAS/internal/memory"

// Dispatch order includes duplicates and skipped calls. Keep each source
// vector private to the first receipt, never backfilling it during recovery.
func (r *interactiveReceipt) bindToolReads(prior interactiveReceipt) {
	if prior.Billing != nil {
		r.ToolRefs, r.ToolLinks, r.DiaryRefs = prior.ToolRefs, prior.ToolLinks, prior.DiaryRefs
		return
	}
	traces := r.Billing.ToolTraces
	for i, tr := range traces {
		if tr.Error != "" {
			continue
		}
		if tr.Tool == "self_read_diary" {
			if tr.MemoryRefs == nil && tr.DiaryRefs != nil && len(tr.DiaryRefs) == tr.Count {
				if r.DiaryRefs == nil {
					r.DiaryRefs = make([][]memory.Ref, len(traces))
				}
				r.DiaryRefs[i] = tr.DiaryRefs
			}
			continue
		}
		if tr.MemoryRefs != nil && tr.DiaryRefs == nil {
			if r.ToolRefs == nil {
				r.ToolRefs = make([][]memory.Ref, len(traces))
			}
			r.ToolRefs[i] = tr.MemoryRefs
			if len(tr.MemoryLinks) > 0 && (tr.Tool == "archivist_search_memories" || tr.Tool == "archivist_deep_research") {
				if r.ToolLinks == nil {
					r.ToolLinks = make([][]memory.RecallLink, len(traces))
				}
				r.ToolLinks[i] = tr.MemoryLinks
			}
		}
	}
}
