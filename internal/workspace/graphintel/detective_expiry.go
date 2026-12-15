package graphintel

import (
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
)

type expiryEvent struct {
	label, partner, sourceID, claimID string
	at                                time.Time
}

func eligibleExpiryNode(n TopologyNode) bool {
	return n.EntityID != "" && !n.IsOwnerSelf && n.Kind != "area"
}

func deadlineEntities(ids []string, nodes map[string]TopologyNode, activity map[string][]EntityActivityPoint) (string, string) {
	rank := func(id string) int {
		switch nodes[id].Kind {
		case "organization", "person":
			return 3
		case "project":
			return 2
		case "topic", "place":
			return 1
		}
		return 0
	}
	var eligible []string
	for _, id := range ids {
		if eligibleExpiryNode(nodes[id]) && len(activity[id]) >= 2 {
			eligible = append(eligible, id)
		}
	}
	if len(eligible) == 0 {
		return "", ""
	}
	sort.Slice(eligible, func(i, j int) bool {
		a, b := eligible[i], eligible[j]
		if rank(a) != rank(b) {
			return rank(a) > rank(b)
		}
		if len(activity[a]) != len(activity[b]) {
			return len(activity[a]) < len(activity[b])
		}
		return a < b
	})
	for _, id := range eligible[1:] {
		if id != eligible[0] && rank(id) >= 2 {
			return eligible[0], id
		}
	}
	return eligible[0], ""
}

var expiryLabelDate = regexp.MustCompile(`[0-9]{4}[-./年][0-9]{1,2}[-./月][0-9]{1,2}日?`)

func (e expiryEvent) subject() string {
	if e.claimID != "" {
		return e.claimID
	}
	if e.sourceID != "" {
		return e.sourceID
	}
	if tag := compactName(expiryLabelDate.ReplaceAllString(e.label, "")); tag != "" {
		return clipRunes(tag, 80)
	}
	return "item"
}

func (e expiryEvent) evidence(pts []EntityActivityPoint) []InsightSource {
	tokens := map[string]bool{}
	for _, token := range memory.SearchTokens(expiryLabelDate.ReplaceAllString(e.label, "")) {
		if utf8.RuneCountInString(token) >= 2 {
			tokens[token] = true
		}
	}
	// Rank the triggering claim ahead of other claims from the same source.
	var groups [4][]EntityActivityPoint
	for _, p := range pts {
		group := 3
		switch {
		case e.claimID != "" && p.ClaimID == e.claimID:
			group = 0
		case e.sourceID != "" && p.SourceID == e.sourceID:
			group = 1
		default:
			for _, token := range memory.SearchTokens(p.Text) {
				if tokens[token] {
					group = 2
					break
				}
			}
		}
		groups[group] = append(groups[group], p)
	}
	const limit = 5
	out := make([]InsightSource, 0, limit)
	claims, excerpts := map[string]bool{}, map[string]bool{}
	for _, group := range groups {
		for _, ev := range pickRecentEvidence(group, len(group)) {
			text := strings.TrimSpace(ev.Excerpt)
			if (ev.ClaimID != "" && claims[ev.ClaimID]) || (text != "" && excerpts[text]) {
				continue
			}
			claims[ev.ClaimID], excerpts[text] = true, true
			out = append(out, ev)
			if len(out) == limit {
				return out
			}
		}
	}
	return out
}
