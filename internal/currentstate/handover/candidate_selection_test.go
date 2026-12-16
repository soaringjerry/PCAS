package handover

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestCandidateSelectionKeepsEveryClaimThroughTheDefaultLimit(t *testing.T) {
	var candidates []Candidate
	for i := 180; i >= 0; i-- {
		candidates = append(candidates, Candidate{ID: fmt.Sprintf("%03d", i)})
	}
	for _, n := range []int{0, 1, 50, 180, 181} {
		input := candidates[:n]
		original := slices.Clone(input)
		got := SelectCandidates(input, nil, 0)
		want := slices.Clone(original)
		slices.Reverse(want)
		if !slices.Equal(got, want[:min(n, 180)]) || !slices.Equal(input, original) {
			t.Fatalf("selection for %d candidates lost a claim, reordered the input or broke ID tie ordering", n)
		}
	}
}

func TestCandidateSelectionAlwaysKeepsPinnedAndRequiredClaims(t *testing.T) {
	candidates := []Candidate{
		{ID: "rule"}, {ID: "pinned", Pinned: true}, {ID: "deadline", Pinned: true},
		{ID: "strong", Trust: "repeated"}, {ID: "weak"},
	}
	required := map[string]bool{"rule": true, "deadline": true, "absent": true}
	for _, limit := range []int{1, 3, 4} {
		want := []Candidate{candidates[2], candidates[1], candidates[0]}
		if limit == 4 {
			want = append(want, candidates[3])
		}
		if got := SelectCandidates(candidates, required, limit); !slices.Equal(got, want) {
			t.Errorf("limit %d: got %v, want %v", limit, got, want)
		}
	}
}

func TestCandidateSelectionRanksEvidenceBeforeRecency(t *testing.T) {
	older, newer := time.Unix(1, 0), time.Unix(2, 0)
	yes, no := true, false
	// In descending signal order. A smaller ID wins only a complete tie.
	ranked := []Candidate{
		{ID: "g", Trust: "repeated"},
		{ID: "f", Durable: &yes},
		{ID: "e", DistinctSources: 3},
		{ID: "d", MentionCount: 2},
		{ID: "c", ExpressedAt: &newer},
		{ID: "b", ExpressedAt: &older},
		{ID: "a", Durable: &no},
		{ID: "z"},
	}
	for i := 1; i < len(ranked); i++ {
		for _, pair := range [][]Candidate{{ranked[i-1], ranked[i]}, {ranked[i], ranked[i-1]}} {
			got := SelectCandidates(pair, nil, 1)
			if len(got) != 1 || got[0] != ranked[i-1] {
				t.Errorf("selecting from %v: got %v, want %v", pair, got, ranked[i-1])
			}
		}
	}
}
