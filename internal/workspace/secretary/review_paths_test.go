package secretary

import (
	"fmt"
	"slices"
	"testing"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestReviewPathsSeparateCandidateBudgetFromActualReaderDecisions(t *testing.T) {
	var claims []contextbuilder.Claim
	sent := map[string]workspace.Memory{}
	for n := range 18 {
		id := fmt.Sprintf("M%d", n+1)
		m := recalled(string(memory.NewID()), "review")
		sent[id] = m
		claims = append(claims, claim(id, m))
	}
	trace := contextbuilder.NewJEVTrace("question", claims, sent, nil, nil)
	if len(trace.Candidates) != 16 {
		t.Fatal(len(trace.Candidates))
	}
	trace.Decide(`{"keep":["M1"],"open":[],"reason":"included"}`)
	// M2 is also a history dependency, M17 is needed by a role anchor
	// and M18 is absent from all dependency slots. Only M17 can be named
	// as an omitted candidate in the answer's own memory list.
	c := Context{Dependencies: []memory.Ref{claims[0].Ref, claims[1].Ref, claims[16].Ref}}
	c.notePath("history", claims[1].Ref)
	c.notePath("anchor", claims[16].Ref)
	c.noteCandidates(trace, claims, nil)
	c.notePath("proof", claims[16].Ref)
	if got := c.reviewSlots(); !slices.Equal(got, []string{"", "", "budget"}) {
		t.Fatal(got)
	}
	for _, f := range []string{"timeout", "skipped"} {
		trace.Fallback = f
		other := Context{Dependencies: c.Dependencies}
		other.noteCandidates(trace, claims, nil)
		expected := "fallback"
		if f == "skipped" {
			expected = "skipped"
		}
		if got := other.reviewSlots(); !slices.Equal(got, []string{expected, expected, "budget"}) {
			t.Fatal(got)
		}
	}
}
