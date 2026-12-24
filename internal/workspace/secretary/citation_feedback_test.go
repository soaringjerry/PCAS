package secretary

import (
	"slices"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestBuildCitationFeedbackTracksDeliveredCitedJEVAndWebSearch(t *testing.T) {
	idKeptUsed := memory.NewID()
	idKeptUnused := memory.NewID()
	idDroppedRescued := memory.NewID()

	state := &Asking{
		Sent: map[string]workspace.Memory{
			"M1": {ID: string(idKeptUsed), Version: 1},
			"M2": {ID: string(idKeptUnused), Version: 1},
			"M3": {ID: string(idDroppedRescued), Version: 1},
		},
		JEV: &contextbuilder.JEVTrace{
			Candidates: []contextbuilder.JEVCandidate{
				{ID: "M1", Ref: memory.Ref{ID: idKeptUsed, Version: 1, Kind: memory.ClaimKind}},
				{ID: "M2", Ref: memory.Ref{ID: idKeptUnused, Version: 1, Kind: memory.ClaimKind}},
				{ID: "M3", Ref: memory.Ref{ID: idDroppedRescued, Version: 1, Kind: memory.ClaimKind}},
			},
			Keep:    []string{"M1", "M2"},
			Dropped: []string{"M3"},
		},
		ToolTraces: []ai.ToolTrace{
			{Tool: "archivist_search"},
			{Tool: "scout_web_search"},
		},
	}

	fb := BuildCitationFeedback(state, []string{"M1", "M3", "M1"})

	if fb.Version != 1 {
		t.Fatalf("version = %d, want 1", fb.Version)
	}
	if len(fb.DeliveredIDs) != 3 {
		t.Fatalf("delivered = %v, want 3 IDs", fb.DeliveredIDs)
	}
	if len(fb.CitedIDs) != 2 || !slices.Contains(fb.CitedIDs, string(idKeptUsed)) || !slices.Contains(fb.CitedIDs, string(idDroppedRescued)) {
		t.Fatalf("cited = %v", fb.CitedIDs)
	}
	if !slices.Equal(fb.UnusedDeliveredIDs, []string{string(idKeptUnused)}) {
		t.Fatalf("unused = %v, want [%s]", fb.UnusedDeliveredIDs, idKeptUnused)
	}
	if fb.JEVKeptCited != 1 || fb.JEVKeptUnused != 1 {
		t.Fatalf("jev kept cited/unused = %d/%d, want 1/1", fb.JEVKeptCited, fb.JEVKeptUnused)
	}
	if !slices.Equal(fb.JEVDroppedRescuedIDs, []string{string(idDroppedRescued)}) {
		t.Fatalf("rescued = %v, want [%s]", fb.JEVDroppedRescuedIDs, idDroppedRescued)
	}
	if !fb.WebSearchTriggered || fb.ToolCalls != 2 {
		t.Fatalf("webSearch=%v toolCalls=%d, want true/2", fb.WebSearchTriggered, fb.ToolCalls)
	}
}
