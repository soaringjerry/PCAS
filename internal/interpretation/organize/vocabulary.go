package organize

import (
	"slices"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// FilterVocabulary omits likely transcription duplicates from the vocabulary.
// A description or an official project always preserves the group.
func FilterVocabulary(groups []Group) []Group {
	canonical := make(map[string][]Group)
	for _, g := range groups {
		if oneOf(g.Type, "project", "topic") && (g.Official || g.Mentions >= 10) {
			canonical[g.Type] = append(canonical[g.Type], g)
		}
	}
	return slices.DeleteFunc(groups, func(g Group) bool {
		if g.Official || g.Description != "" || g.Mentions > 5 {
			return false
		}
		for _, canon := range canonical[g.Type] {
			if (canon.Official || canon.Mentions >= max(10, g.Mentions*5)) && memory.NearEntityMatch(g.Name, canon.Name) {
				return true
			}
		}
		return false
	})
}
