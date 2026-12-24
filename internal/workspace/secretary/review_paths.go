package secretary

import (
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
)

// A single version can occur in several layers. Prefer a known reader
// outcome, then actual pre-reader omission, then the most specific route.
// A path explains why a dependency is present, not that its text was sent.
var reviewPriority = map[string]int{
	"proof": 1, "history": 2, "workspace": 3, "anchor": 4, "handover": 5,
	"evidence": 6, "direct": 7, "stable": 8, "budget": 9,
	"skipped": 10, "fallback": 10, "reviewed": 11,
}

func (c *Context) notePath(path string, refs ...memory.Ref) {
	if c.reviewPaths == nil {
		c.reviewPaths = make(map[memory.Ref]string)
	}
	for _, ref := range refs {
		if reviewPriority[path] > reviewPriority[c.reviewPaths[ref]] {
			c.reviewPaths[ref] = path
		}
	}
}

func (c *Context) noteCandidates(trace contextbuilder.JEVTrace, claims []contextbuilder.Claim, excerpts []memory.RecallExcerpt) {
	// NewJEVTrace interleaves these exact input lists up to its cap. Only
	// references absent from that list can retain the budget classification.
	if len(trace.Candidates) < len(claims)+len(excerpts) {
		for _, m := range claims {
			c.notePath("budget", m.Ref)
		}
		for _, source := range excerpts {
			c.notePath("budget", source.Ref)
		}
	}
	path := "reviewed"
	if trace.Fallback == "skipped" {
		path = "skipped"
	} else if trace.Fallback != "" {
		path = "fallback"
	}
	for _, candidate := range trace.Candidates {
		c.notePath(path, candidate.Ref)
	}
}

// Never persist the raw recall set. These positions refer exclusively to
// records that independently survived in the answer's dependency vector.
func (c *Context) reviewSlots() []string {
	paths := make([]string, len(c.Dependencies))
	for i, ref := range c.Dependencies {
		if path := c.reviewPaths[ref]; path != "reviewed" {
			paths[i] = path
		}
	}
	return paths
}
