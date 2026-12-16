package handover

import (
	"slices"
	"sort"
	"time"
)

// Candidate holds the evidence counts for one eligible claim revision.
type Candidate struct {
	ID                                 string
	Version                            int
	Text, Category, Trust, Acquisition string
	Durable                            *bool
	Pinned                             bool
	DistinctSources, MentionCount      int
	ExpressedAt                        *time.Time
}

// SelectCandidates bounds the handover input without displacing pinned claims
// or the evidence for requirements and deadlines. ID order stabilizes numbering.
func SelectCandidates(candidates []Candidate, requiredIDs map[string]bool, limit int) []Candidate {
	if limit <= 0 {
		limit = 260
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
			// Preserve signal order within each category. Only use the
			// fallback group after all biographical groups are exhausted.
			categories := []string{"identity", "goal", "progress", "opinion", "taste", "other_person"}
			groups := make([][]Candidate, len(categories))
			var other []Candidate
			for _, c := range remaining {
				if i := slices.Index(categories, c.Category); i >= 0 {
					groups[i] = append(groups[i], c)
				} else {
					other = append(other, c)
				}
			}
			for round := 0; slots > 0; round++ {
				before := slots
				for _, group := range groups {
					if round < len(group) && slots > 0 {
						selected = append(selected, group[round])
						slots--
					}
				}
				if slots == before {
					selected = append(selected, other[:slots]...)
					break
				}
			}
		}
	}
	sort.Slice(selected, func(i, j int) bool { return selected[i].ID < selected[j].ID })
	return selected
}

func strongerSignal(a, b Candidate) bool {
	if (a.Trust == "repeated") != (b.Trust == "repeated") {
		return a.Trust == "repeated"
	}
	if (a.Acquisition == "direct") != (b.Acquisition == "direct") {
		return a.Acquisition == "direct"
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
