package secretary

import (
	"context"
	"slices"
	"strings"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
)

// CitationFeedback is an observe-only shadow record comparing memories
// delivered into a secretary turn against the citations actually used in the
// final reply. It must never mutate retrieval ranking, decay, or JEV behavior.
type CitationFeedback struct {
	Version              int      `json:"version"`
	DeliveredIDs         []string `json:"deliveredIds"`
	CitedIDs             []string `json:"citedIds"`
	UnusedDeliveredIDs   []string `json:"unusedDeliveredIds"`
	JEVKeptCited         int      `json:"jevKeptCited"`
	JEVKeptUnused        int      `json:"jevKeptUnused"`
	JEVDroppedRescuedIDs []string `json:"jevDroppedRescuedIds,omitempty"`
	WebSearchTriggered   bool     `json:"webSearchTriggered"`
	ToolCalls            int      `json:"toolCalls"`
}

// citationFeedbackRecorder is an optional Session capability for persisting
// shadow citation telemetry alongside the answer call payload.
type citationFeedbackRecorder interface {
	RecordCitationFeedback(ctx context.Context, feedback CitationFeedback) error
}

// BuildCitationFeedback summarizes delivered vs cited memories and JEV
// outcomes from a completed secretary turn without touching any mutable state.
func BuildCitationFeedback(state *Asking, usedAliases []string) CitationFeedback {
	fb := CitationFeedback{
		Version:            1,
		DeliveredIDs:       []string{},
		CitedIDs:           []string{},
		UnusedDeliveredIDs: []string{},
	}
	if state == nil {
		return fb
	}

	aliasToID := make(map[string]string, len(state.Sent)+len(state.Sources))
	deliveredSet := make(map[string]bool, len(state.Sent)+len(state.Sources))
	for alias, m := range state.Sent {
		if m.ID == "" {
			continue
		}
		aliasToID[alias] = m.ID
		if !deliveredSet[m.ID] {
			deliveredSet[m.ID] = true
			fb.DeliveredIDs = append(fb.DeliveredIDs, m.ID)
		}
	}
	for alias, src := range state.Sources {
		if src.MemoryID == "" {
			continue
		}
		aliasToID[alias] = src.MemoryID
		if !deliveredSet[src.MemoryID] {
			deliveredSet[src.MemoryID] = true
			fb.DeliveredIDs = append(fb.DeliveredIDs, src.MemoryID)
		}
	}
	slices.Sort(fb.DeliveredIDs)

	citedSet := make(map[string]bool, len(usedAliases))
	for _, alias := range usedAliases {
		id := aliasToID[alias]
		if id == "" || citedSet[id] {
			continue
		}
		citedSet[id] = true
		fb.CitedIDs = append(fb.CitedIDs, id)
	}
	slices.Sort(fb.CitedIDs)

	for _, id := range fb.DeliveredIDs {
		if !citedSet[id] {
			fb.UnusedDeliveredIDs = append(fb.UnusedDeliveredIDs, id)
		}
	}

	if state.JEV != nil && state.JEV.Fallback == "" {
		candID := make(map[string]string, len(state.JEV.Candidates))
		for _, c := range state.JEV.Candidates {
			if c.Ref.ID != "" {
				candID[c.ID] = string(c.Ref.ID)
			} else if mapped := aliasToID[c.ID]; mapped != "" {
				candID[c.ID] = mapped
			}
		}
		keptSeen := make(map[string]bool)
		for _, alias := range append(slices.Clone(state.JEV.Keep), state.JEV.Open...) {
			id := candID[alias]
			if id == "" || keptSeen[id] {
				continue
			}
			keptSeen[id] = true
			if citedSet[id] {
				fb.JEVKeptCited++
			} else {
				fb.JEVKeptUnused++
			}
		}
		rescuedSeen := make(map[string]bool)
		for _, alias := range state.JEV.Dropped {
			id := candID[alias]
			if id == "" || rescuedSeen[id] || !citedSet[id] {
				continue
			}
			rescuedSeen[id] = true
			fb.JEVDroppedRescuedIDs = append(fb.JEVDroppedRescuedIDs, id)
		}
		slices.Sort(fb.JEVDroppedRescuedIDs)
	}

	fb.ToolCalls = len(state.ToolTraces)
	for _, trace := range state.ToolTraces {
		name := strings.ToLower(trace.Tool)
		if name == "web_search" || name == "scout_web_search" || strings.Contains(name, "web_search") {
			fb.WebSearchTriggered = true
			break
		}
	}
	return fb
}

// attachJEV stores a shallow pointer to the JEV verdict on Asking so shadow
// citation feedback can evaluate JEV precision/recall at turn commit.
func attachJEV(state *Asking, trace *contextbuilder.JEVTrace) {
	if state != nil && trace != nil {
		state.JEV = trace
	}
}
