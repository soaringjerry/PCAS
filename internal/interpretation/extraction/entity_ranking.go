package extraction

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// EntityCandidate describes one current, unmerged name and its supporting claims.
type EntityCandidate struct {
	Name, Type  string
	Aliases     []string
	CoreProject bool
	Mentions    int
	UpdatedAt   time.Time
	NearMatch   string
	tier        int
}

func (e EntityCandidate) shadowOfAny(all []EntityCandidate) bool {
	if e.CoreProject || e.Mentions > 5 {
		return false
	}
	for _, canon := range all {
		if !canon.CoreProject && canon.Mentions < max(10, e.Mentions*5) {
			continue
		}
		compatible := e.Type == canon.Type || oneOf(e.Type, "project", "organization", "topic") && oneOf(canon.Type, "project", "organization")
		if compatible && memory.NearEntityMatch(e.Name, canon.Name) {
			return true
		}
	}
	return false
}

func (e EntityCandidate) priority() bool {
	return oneOf(e.Type, "person", "project", "organization")
}

// RankEntities prefers names in the source, then possible transcription errors,
// then context. Unmatched names compete on project status, use and recency.
func RankEntities(all []EntityCandidate, source string, tokens []string, context string) []EntityCandidate {
	idents := memory.ExtractIdentifierTokens(source)
	source, context = strings.ToLower(source), strings.ToLower(context)
	selected := make([]EntityCandidate, 0, len(all))
	for _, e := range all {
		if e.shadowOfAny(all) {
			continue
		}
		names := append([]string{e.Name}, e.Aliases...)
		e.tier, e.NearMatch = 1, ""
		for _, name := range names {
			key := strings.ToLower(strings.TrimSpace(name))
			if key == "" {
				continue
			}
			if strings.Contains(source, key) || slices.Contains(tokens, key) {
				e.tier = 4
				break
			}
			if strings.Contains(context, key) {
				e.tier = 2
			}
		}
		if e.tier < 4 {
			for _, ident := range idents {
				if slices.ContainsFunc(names, func(name string) bool { return memory.NearEntityMatch(ident, name) }) {
					e.tier, e.NearMatch = 3, ident
					break
				}
			}
		}
		selected = append(selected, e)
	}
	sort.SliceStable(selected, func(i, j int) bool {
		a, b := selected[i], selected[j]
		if a.tier != b.tier {
			return a.tier > b.tier
		}
		if a.CoreProject != b.CoreProject {
			return a.CoreProject
		}
		if a.Mentions != b.Mentions {
			return a.Mentions > b.Mentions
		}
		if a.priority() != b.priority() {
			return a.priority()
		}
		return a.UpdatedAt.After(b.UpdatedAt)
	})
	return selected[:min(32, len(selected))]
}
