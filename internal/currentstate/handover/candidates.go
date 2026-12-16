package handover

import (
	"slices"
	"sort"
	"time"
)

// Candidate holds the evidence counts for one eligible claim revision.
type Candidate struct {
	ID                            string
	Version                       int
	Text, Category, Trust         string
	Durable                       *bool
	Pinned                        bool
	DistinctSources, MentionCount int
	ExpressedAt                   *time.Time
}

// SelectCandidates bounds the handover input without displacing pinned claims
// or the evidence for requirements and deadlines. ID order stabilizes numbering.
func SelectCandidates(candidates []Candidate, requiredIDs map[string]bool, limit int) []Candidate {
	if limit <= 0 {
		limit = 180
	}
	var selected []Candidate
	if len(candidates) <= limit {
		selected = slices.Clone(candidates)
	} else {
		remaining := make([]Candidate, 0, len(candidates))
		for _, c := range candidates {
			if c.Pinned || requiredIDs[c.ID] {
				selected = append(selected, c)
			} else {
				remaining = append(remaining, c)
			}
		}
		if slots := limit - len(selected); slots > 0 {
			sort.Slice(remaining, func(i, j int) bool { return strongerSignal(remaining[i], remaining[j]) })
			selected = append(selected, remaining[:slots]...)
		}
	}
	sort.Slice(selected, func(i, j int) bool { return selected[i].ID < selected[j].ID })
	return selected
}

func strongerSignal(a, b Candidate) bool {
	if (a.Trust == "repeated") != (b.Trust == "repeated") {
		return a.Trust == "repeated"
	}
	ad, bd := a.Durable != nil && *a.Durable, b.Durable != nil && *b.Durable
	if ad != bd {
		return ad
	}
	if a.DistinctSources != b.DistinctSources {
		return a.DistinctSources > b.DistinctSources
	}
	if a.MentionCount != b.MentionCount {
		return a.MentionCount > b.MentionCount
	}
	if (a.ExpressedAt == nil) != (b.ExpressedAt == nil) {
		return a.ExpressedAt != nil
	}
	if a.ExpressedAt != nil && !a.ExpressedAt.Equal(*b.ExpressedAt) {
		return a.ExpressedAt.After(*b.ExpressedAt)
	}
	return a.ID < b.ID
}
