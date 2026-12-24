package activity

import (
	"slices"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// ReplayToolMemoryLink uses only the dispatch's owner-visible memory IDs.
// A vector hit starts at this tool's query, not at the original question.
type ReplayToolMemoryLink struct {
	From string `json:"from,omitempty"`
	To   string `json:"to"`
	Via  string `json:"via"`
}

func (t *ReplayRoundToolInfo) bindMemoryLinks(known map[memory.Ref]string, initial, extra []ReplayReference) {
	// A tool may read a memory already in the answer inventory, but mere
	// presence in that inventory cannot establish a link for this tool.
	var visible []ReplayReference
	for _, group := range [][]ReplayReference{initial, extra} {
		for _, r := range group {
			ref := r.RecallRef
			if ref.Kind == memory.ClaimKind && slices.Contains(t.refs, ref) &&
				slices.Contains(t.memoryIDs, known[ref]) && r.detail().Status == "visible" {
				visible = append(visible, r)
			}
		}
	}
	_, routes := recordedRoutes(visible, t.links)
	for _, l := range t.links {
		if route, ok := routes[l.To]; ok && route == l {
			t.memoryLinks = append(t.memoryLinks, ReplayToolMemoryLink{From: known[l.From], To: known[l.To], Via: l.Via})
		}
	}
}
