package graphintel

import (
	"sort"
	"time"
)

const duplicateOverlap = 0.60

// Count each evidence reference at most once. Match claims first, then
// distinct sources among the remaining references. Empty IDs never match.
func evidenceOverlap(a, b []InsightSource) float64 {
	total := min(len(a), len(b))
	if total < 2 {
		return 0
	}
	claims, sources := map[string]bool{}, map[string]bool{}
	for _, x := range a {
		if x.ClaimID == "" || claims[x.ClaimID] {
			continue
		}
		for _, y := range b {
			if x.ClaimID == y.ClaimID {
				claims[x.ClaimID] = true
				break
			}
		}
	}
	for _, x := range a {
		if x.SourceID == "" || claims[x.ClaimID] || sources[x.SourceID] {
			continue
		}
		for _, y := range b {
			if x.SourceID == y.SourceID && !claims[y.ClaimID] {
				sources[x.SourceID] = true
				break
			}
		}
	}
	return float64(len(claims)+len(sources)) / float64(total)
}

func duplicateEvidence(a, b []InsightSource) bool {
	return evidenceOverlap(a, b) >= duplicateOverlap
}

func (c DetectiveCandidate) coveredBy(h ExistingInsightSummary) bool {
	if c.Kind != h.Kind || (h.State != "confirmed" && h.State != "dismissed") {
		return false
	}
	if c.TriggerClaimID != "" {
		for _, ev := range h.Evidence {
			if ev.ClaimID == c.TriggerClaimID {
				return true
			}
		}
	}
	overlap := evidenceOverlap(c.Evidence, h.Evidence)
	if overlap >= duplicateOverlap {
		return true
	}
	if c.Kind != InsightSilenceCliff || c.Metrics["expiryDate"] == nil || c.EntityID == "" || c.EntityID != h.EntityID {
		return false
	}
	return (c.SecondaryEntityID != "" && c.SecondaryEntityID == h.SecondaryEntityID) ||
		overlap >= 0.50
}

func distinctCandidates(raw []DetectiveCandidate, ds DetectiveDataset) []DetectiveCandidate {
	sort.Slice(raw, func(i, j int) bool {
		if raw[i].Score != raw[j].Score {
			return raw[i].Score > raw[j].Score
		}
		return raw[i].DedupeKey < raw[j].DedupeKey
	})
	out := raw[:0]
next:
	for _, c := range raw {
		if c.DedupeKey == "" || ds.DismissedKeys[c.DedupeKey] {
			continue
		}
		for _, h := range ds.ExistingInsights {
			if c.coveredBy(h) {
				continue next
			}
		}
		for _, kept := range out {
			if c.DedupeKey == kept.DedupeKey || duplicateEvidence(c.Evidence, kept.Evidence) {
				continue next
			}
		}
		out = append(out, c)
	}
	return out
}

func (c DetectiveCandidate) sameExpiry(h ExistingInsightSummary) bool {
	if c.Kind != InsightSilenceCliff || c.EntityID == "" || c.EntityID != h.EntityID || h.ExpiryDate == "" {
		return false
	}
	date, _ := c.Metrics["expiryDate"].(string)
	a, b := parseOptionalDate(date), parseOptionalDate(h.ExpiryDate)
	return a != nil && b != nil && a.Sub(*b).Abs() <= 3*24*time.Hour
}

// SaveTarget rechecks owner feedback after verification. Prefer an exact
// active key, then the newest matching active row in the locked snapshot.
func (c DetectiveCandidate) SaveTarget(history []ExistingInsightSummary) (target *ExistingInsightSummary, skip bool) {
	for i := range history {
		h := &history[i]
		if c.coveredBy(*h) {
			return nil, true
		}
		if c.DedupeKey != "" && h.DedupeKey == c.DedupeKey {
			if h.State != "active" || h.Kind != c.Kind {
				return nil, true
			}
			target = h
		} else if target == nil && h.State == "active" && h.Kind == c.Kind &&
			(c.sameExpiry(*h) || duplicateEvidence(c.Evidence, h.Evidence)) {
			target = h
		}
	}
	return target, false
}

// DistinctInsights keeps the most specific, recent card in display order.
// Reviewed rows block active duplicates even when another reviewed row hides them.
func DistinctInsights(rows []Insight, state string) []Insight {
	order := make([]int, len(rows))
	updated := make([]time.Time, len(rows))
	for i := range rows {
		order[i] = i
		updated[i], _ = time.Parse(time.RFC3339, rows[i].UpdatedAt)
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := rows[order[i]], rows[order[j]]
		if (a.State == "active") != (b.State == "active") {
			return b.State == "active"
		}
		if (a.EntityKind == "area") != (b.EntityKind == "area") {
			return b.EntityKind == "area"
		}
		return updated[order[i]].After(updated[order[j]])
	})

	// Only compare cards sharing an ID. The display limit applies after deduplication.
	index := map[string][]int{}
	visible := make([]bool, len(rows))
	for _, i := range order {
		row := &rows[i]
		show := row.State != "dismissed" && (state == "" || row.State == state)
		for _, ev := range row.Evidence {
			if !show {
				break
			}
			for _, id := range []string{ev.ClaimID, ev.SourceID} {
				for _, j := range index[id] {
					other := &rows[j]
					if row.Kind == other.Kind && (row.State == "active" || visible[j]) && duplicateEvidence(row.Evidence, other.Evidence) {
						show = false
						break
					}
				}
			}
		}
		visible[i] = show
		if show || row.State != "active" {
			for _, ev := range row.Evidence {
				if ev.ClaimID != "" {
					index[ev.ClaimID] = append(index[ev.ClaimID], i)
				}
				if ev.SourceID != "" {
					index[ev.SourceID] = append(index[ev.SourceID], i)
				}
			}
		}
	}
	out := rows[:0]
	for i, show := range visible {
		if show {
			out = append(out, rows[i])
		}
	}
	return out
}
