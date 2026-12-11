package graphintel

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func pickRecentEvidence(pts []EntityActivityPoint, limit int) []InsightSource {
	cp := append([]EntityActivityPoint(nil), pts...)
	sort.Slice(cp, func(i, j int) bool { return cp[i].At.After(cp[j].At) })
	out := make([]InsightSource, 0, min(limit, len(cp)))
	seen := map[string]bool{}
	for _, p := range cp {
		if len(out) >= limit {
			break
		}
		key := p.ClaimID
		if key == "" {
			key = p.SourceID
		}
		if key != "" && seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, InsightSource{
			SourceID:     p.SourceID,
			ClaimID:      p.ClaimID,
			ClaimVersion: p.ClaimVersion,
			Title:        clipRunes(p.SourceTitle, 80),
			Excerpt:      clipRunes(p.Text, 220),
			Connector:    p.Connector,
			At:           p.At.UTC().Format("2006-01-02"),
		})
	}
	return out
}

func pickSpreadEvidence(pts []EntityActivityPoint, limit int) []InsightSource {
	cp := append([]EntityActivityPoint(nil), pts...)
	sort.Slice(cp, func(i, j int) bool { return cp[i].At.Before(cp[j].At) })
	out := make([]InsightSource, 0, min(limit, len(cp)))
	seenDay := map[string]bool{}
	for _, p := range cp {
		if len(out) >= limit {
			break
		}
		day := p.At.UTC().Format("2006-01-02")
		if seenDay[day] && len(cp) > limit {
			continue
		}
		seenDay[day] = true
		out = append(out, InsightSource{
			SourceID:     p.SourceID,
			ClaimID:      p.ClaimID,
			ClaimVersion: p.ClaimVersion,
			Title:        clipRunes(p.SourceTitle, 80),
			Excerpt:      clipRunes(p.Text, 220),
			Connector:    p.Connector,
			At:           day,
		})
	}
	return out
}

// ParseDetectiveOutput strictly validates the AI falsifier's JSON output against mined candidates.
func ParseDetectiveOutput(raw string, candidates []DetectiveCandidate) ([]VerifiedInsight, bool) {
	text := strings.TrimSpace(raw)
	if idx := strings.Index(text, "{"); idx >= 0 {
		if end := strings.LastIndex(text, "}"); end > idx {
			text = text[idx : end+1]
		}
	}
	var env struct {
		Insights []struct {
			Candidate    string  `json:"candidate"`
			Title        string  `json:"title"`
			Summary      string  `json:"summary"`
			ActionHint   string  `json:"actionHint"`
			LinkEntities bool    `json:"linkEntities"`
			EdgeLabel    string  `json:"edgeLabel"`
			Confidence   float64 `json:"confidence"`
		} `json:"insights"`
	}
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		return nil, false
	}

	byAlias := make(map[string]DetectiveCandidate, len(candidates))
	for _, c := range candidates {
		byAlias[strings.ToUpper(strings.TrimSpace(c.Alias))] = c
	}

	out := make([]VerifiedInsight, 0, min(len(env.Insights), DetectiveMaxInsights))
	seen := map[string]bool{}
	for _, item := range env.Insights {
		if len(out) >= DetectiveMaxInsights {
			break
		}
		cand, ok := byAlias[strings.ToUpper(strings.TrimSpace(item.Candidate))]
		if !ok || seen[cand.DedupeKey] {
			continue
		}
		if item.Confidence < 0.65 {
			continue
		}
		if item.Confidence > 0.98 {
			item.Confidence = 0.98
		}
		title := clipRunes(strings.TrimSpace(item.Title), 80)
		summary := clipRunes(strings.TrimSpace(item.Summary), 400)
		if title == "" || summary == "" {
			continue
		}
		seen[cand.DedupeKey] = true
		var cIDs, sIDs []string
		for _, ev := range cand.Evidence {
			if ev.ClaimID != "" {
				cIDs = appendUnique(cIDs, ev.ClaimID)
			}
			if ev.SourceID != "" {
				sIDs = appendUnique(sIDs, ev.SourceID)
			}
		}
		link := item.LinkEntities && cand.EntityID != "" && cand.SecondaryEntityID != "" && cand.EntityID != cand.SecondaryEntityID
		edgeLabel := clipRunes(strings.TrimSpace(item.EdgeLabel), 28)
		if link && edgeLabel == "" {
			edgeLabel = InsightKindLabel(cand.Kind)
		}
		out = append(out, VerifiedInsight{
			Candidate:         cand,
			Title:             title,
			Summary:           summary,
			ActionHint:        clipRunes(strings.TrimSpace(item.ActionHint), 120),
			LinkEntities:      link,
			EdgeLabel:         edgeLabel,
			Confidence:        item.Confidence,
			EvidenceClaimIDs:  cIDs,
			EvidenceSourceIDs: sIDs,
		})
	}
	return out, true
}
func marshalDetectivePrompt(candidates []DetectiveCandidate) ([]byte, []memory.Ref, error) {
	refs := []memory.Ref{}
	seenRef := map[string]bool{}
	for _, c := range candidates {
		for _, ev := range c.Evidence {
			if ev.ClaimID != "" && !seenRef[ev.ClaimID] && memory.ID(ev.ClaimID).Valid() {
				seenRef[ev.ClaimID] = true
				ver := ev.ClaimVersion
				if ver <= 0 {
					ver = 1
				}
				refs = append(refs, memory.Ref{ID: memory.ID(ev.ClaimID), Version: ver, Kind: memory.ClaimKind})
			}
		}
	}
	b, err := json.Marshal(map[string]any{"candidates": candidates})
	return b, refs, err
}
