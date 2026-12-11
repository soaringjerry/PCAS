package graphintel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
)

const (
	// DetectiveMaxCandidates limits statistical candidates sent to the AI falsifier.
	DetectiveMaxCandidates = 18
	// DetectiveMaxInsights limits verified insights saved per pass.
	DetectiveMaxInsights = 8
	// ResonanceMinLift is the minimum conditional probability lift required.
	ResonanceMinLift = 2.5
	// ResonanceMinWeeks is the minimum independent ISO weeks required to prevent single-burst coincidences.
	ResonanceMinWeeks = 3
	// ResonanceMaxPValue is the strict Fisher exact p-value cutoff before BH-FDR adjustment.
	ResonanceMaxPValue = 0.05
	// SemanticBridgeMinCosine is the minimum centroid cosine similarity between graph-distant entities.
	SemanticBridgeMinCosine = 0.78
)

// EntityActivityPoint is one dated memory observation attached to an entity.
type EntityActivityPoint struct {
	ClaimID     string
	SourceID    string
	Connector   string
	Nature      string // fact, preference, decision, intention, plan
	Category    string
	MemoryLayer string
	Text        string
	SourceTitle string
	At          time.Time
}

// WorkItemActivity summarizes actual execution behavior for a project/entity.
type WorkItemActivity struct {
	ItemID        string
	Title         string
	Kind          string // task, project, idea
	Status        string // todo, doing, waiting, done, canceled
	ProjectID     string
	DeferredCount int
	UpdatedAt     time.Time
}

// DeadlineHint captures upcoming or recently expired deadlines linked to entities.
type DeadlineHint struct {
	ClaimID   string
	SourceID  string
	EntityIDs []string
	Title     string
	At        time.Time
}

// EntityCentroid holds the L2-normalized mean pgvector embedding of an entity's active claims.
type EntityCentroid struct {
	EntityID   string
	ClaimCount int
	Vector     []float64
}

// ConflictPairInput is a high-similarity pair of active rule/goal/decision claims for contradiction review.
type ConflictPairInput struct {
	ClaimAID   string
	SourceAID  string
	TextA      string
	DateA      string
	ClaimBID   string
	SourceBID  string
	TextB      string
	DateB      string
	EntityID   string
	Similarity float64
}

// DetectiveDataset is the pure read-only snapshot loaded by storage for 0-LLM mining.
type DetectiveDataset struct {
	Now              time.Time
	Nodes            []TopologyNode
	Edges            []TopologyEdge
	ActivityByEntity map[string][]EntityActivityPoint
	WorkItems        []WorkItemActivity
	Deadlines        []DeadlineHint
	Centroids        []EntityCentroid
	ConflictPairs    []ConflictPairInput
	DismissedKeys    map[string]bool
}

// DetectiveCandidate is one statistically qualified hypothesis ready for AI falsification.
type DetectiveCandidate struct {
	Alias               string          `json:"candidate"`
	Kind                string          `json:"kind"`
	DedupeKey           string          `json:"-"`
	EntityID            string          `json:"-"`
	EntityName          string          `json:"entityName,omitempty"`
	EntityKind          string          `json:"entityKind,omitempty"`
	SecondaryEntityID   string          `json:"-"`
	SecondaryEntityName string          `json:"secondaryEntityName,omitempty"`
	SecondaryEntityKind string          `json:"secondaryEntityKind,omitempty"`
	Headline            string          `json:"headline"`
	SampleCount         int             `json:"sampleCount"`
	CounterexampleCount int             `json:"counterexampleCount"`
	WindowDays          int             `json:"windowDays"`
	Score               float64         `json:"score"`
	Metrics             map[string]any  `json:"metrics"`
	Evidence            []InsightSource `json:"evidence"`
}

// VerifiedInsight is one falsification-checked discovery ready to persist.
type VerifiedInsight struct {
	Candidate         DetectiveCandidate
	Title             string
	Summary           string
	ActionHint        string
	LinkEntities      bool
	EdgeLabel         string
	Confidence        float64
	EvidenceClaimIDs  []string
	EvidenceSourceIDs []string
}

// DetectiveRunResult summarizes a detective discovery pass.
type DetectiveRunResult struct {
	CandidatesMined  int       `json:"candidatesMined"`
	InsightsSaved    int       `json:"insightsSaved"`
	HypothesesLinked int       `json:"hypothesesLinked"`
	Provider         string    `json:"provider,omitempty"`
	Model            string    `json:"model,omitempty"`
	InputTokens      int       `json:"inputTokens,omitempty"`
	OutputTokens     int       `json:"outputTokens,omitempty"`
	Cost             float64   `json:"cost,omitempty"`
	DurationMS       int64     `json:"durationMs,omitempty"`
	Insights         []Insight `json:"insights"`
}

// MineCandidates executes all 5 deterministic zero-LLM criminological & behavioral miners
// with strict anti-pseudoscience thresholds and returns ranked candidates for AI falsification.
func MineCandidates(ds DetectiveDataset) []DetectiveCandidate {
	now := ds.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nodeByID := make(map[string]TopologyNode, len(ds.Nodes))
	nodeByKey := make(map[string]TopologyNode, len(ds.Nodes))
	for _, n := range ds.Nodes {
		if n.IsOwnerSelf {
			continue
		}
		if n.EntityID != "" {
			nodeByID[n.EntityID] = n
		}
		nodeByKey[n.Key] = n
	}

	var all []DetectiveCandidate
	all = append(all, mineSilenceAndExpiryCliffs(ds, nodeByID, now)...)
	all = append(all, mineSayDoGaps(ds, nodeByID, now)...)
	all = append(all, mineSemanticDarkBridges(ds, nodeByID, nodeByKey)...)
	all = append(all, mineTemporalResonance(ds, nodeByID, now)...)
	all = append(all, mineStructuralHubs(ds, nodeByKey)...)
	all = append(all, mineConflicts(ds, nodeByID)...)

	// Drop previously user-dismissed patterns (permanent negative feedback memory).
	filtered := make([]DetectiveCandidate, 0, len(all))
	seenKey := map[string]bool{}
	for _, c := range all {
		if c.DedupeKey == "" || seenKey[c.DedupeKey] || ds.DismissedKeys[c.DedupeKey] {
			continue
		}
		seenKey[c.DedupeKey] = true
		filtered = append(filtered, c)
	}

	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].Score != filtered[j].Score {
			return filtered[i].Score > filtered[j].Score
		}
		return filtered[i].DedupeKey < filtered[j].DedupeKey
	})
	if len(filtered) > DetectiveMaxCandidates {
		filtered = filtered[:DetectiveMaxCandidates]
	}
	for i := range filtered {
		filtered[i].Alias = fmt.Sprintf("K%d", i+1)
	}
	return filtered
}

// 1. Silence Cliff & Expiring Resource Radar (e.g. Speechmatics credits expiring in 2 days + drop/warning).
func mineSilenceAndExpiryCliffs(ds DetectiveDataset, nodeByID map[string]TopologyNode, now time.Time) []DetectiveCandidate {
	var out []DetectiveCandidate

	// 1a. Edges with explicit valid_to expiring within [-3d, +14d] or active deadlines tied to entities.
	expiringByEntity := map[string][]struct {
		label    string
		at       time.Time
		partner  string
		sourceID string
		claimID  string
	}{}
	for _, e := range ds.Edges {
		if e.ValidTo == "" {
			continue
		}
		vt := parseOptionalDate(e.ValidTo)
		if vt == nil {
			continue
		}
		daysLeft := vt.Sub(now).Hours() / 24.0
		if daysLeft < -3 || daysLeft > 14 {
			continue
		}
		srcNode := nodeByID[strings.TrimPrefix(strings.TrimPrefix(e.Source, "entity:"), "place:")]
		tgtNode := nodeByID[strings.TrimPrefix(strings.TrimPrefix(e.Target, "entity:"), "place:")]
		if srcNode.EntityID == "" && tgtNode.EntityID == "" {
			continue
		}
		eid := srcNode.EntityID
		partner := tgtNode.EntityID
		if eid == "" {
			eid = tgtNode.EntityID
			partner = ""
		}
		var sid, cid string
		if len(e.EvidenceSources) > 0 {
			sid = e.EvidenceSources[0]
		}
		if len(e.EvidenceClaimIDs) > 0 {
			cid = e.EvidenceClaimIDs[0]
		}
		expiringByEntity[eid] = append(expiringByEntity[eid], struct {
			label    string
			at       time.Time
			partner  string
			sourceID string
			claimID  string
		}{label: e.Label, at: *vt, partner: partner, sourceID: sid, claimID: cid})
	}
	for _, dl := range ds.Deadlines {
		daysLeft := dl.At.Sub(now).Hours() / 24.0
		if daysLeft < -2 || daysLeft > 14 {
			continue
		}
		for _, eid := range dl.EntityIDs {
			if _, ok := nodeByID[eid]; !ok {
				continue
			}
			expiringByEntity[eid] = append(expiringByEntity[eid], struct {
				label    string
				at       time.Time
				partner  string
				sourceID string
				claimID  string
			}{label: dl.Title, at: dl.At, sourceID: dl.SourceID, claimID: dl.ClaimID})
		}
	}

	for eid, items := range expiringByEntity {
		n := nodeByID[eid]
		pts := ds.ActivityByEntity[eid]
		if len(pts) < 2 {
			continue
		}
		first := items[0]
		daysLeft := int(math.Round(first.at.Sub(now).Hours() / 24.0))
		ev := pickRecentEvidence(pts, 5)
		var secID, secName, secKind string
		if first.partner != "" {
			if pn, ok := nodeByID[first.partner]; ok {
				secID, secName, secKind = pn.EntityID, pn.Name, pn.Kind
			}
		}
		out = append(out, DetectiveCandidate{
			Kind:                InsightSilenceCliff,
			DedupeKey:           fmt.Sprintf("expiry:%s:%s", eid, first.at.Format("2006-01")),
			EntityID:            eid,
			EntityName:          n.Name,
			EntityKind:          n.Kind,
			SecondaryEntityID:   secID,
			SecondaryEntityName: secName,
			SecondaryEntityKind: secKind,
			Headline:            fmt.Sprintf("%s 相关期限/额度「%s」距今约 %d 天", n.Name, clipRunes(first.label, 30), daysLeft),
			SampleCount:         len(pts),
			CounterexampleCount: 0,
			WindowDays:          30,
			Score:               9.5 - math.Abs(float64(daysLeft))*0.18,
			Metrics: map[string]any{
				"daysUntilExpiry": daysLeft,
				"expiryDate":      first.at.Format("2006-01-02"),
				"relatedMemories": len(pts),
			},
			Evidence: ev,
		})
	}

	// 1b. Cadence silence cliffs: entities active across >= 5 distinct days in past 120d whose
	// current gap exceeds 2.5x their median inter-event gap (and >= 21 days silent).
	cutoff120 := now.AddDate(0, 0, -120)
	for eid, pts := range ds.ActivityByEntity {
		n, ok := nodeByID[eid]
		if !ok || (n.Kind != "person" && n.Kind != "project" && n.Kind != "organization") {
			continue
		}
		daySet := map[string]time.Time{}
		for _, p := range pts {
			if p.At.After(cutoff120) && !p.At.After(now.Add(24*time.Hour)) {
				dk := p.At.UTC().Format("2006-01-02")
				if _, exists := daySet[dk]; !exists {
					daySet[dk] = p.At.UTC()
				}
			}
		}
		if len(daySet) < 5 {
			continue
		}
		days := make([]time.Time, 0, len(daySet))
		for _, t := range daySet {
			days = append(days, t)
		}
		sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })
		gaps := make([]float64, 0, len(days)-1)
		for i := 1; i < len(days); i++ {
			g := days[i].Sub(days[i-1]).Hours() / 24.0
			if g > 0 {
				gaps = append(gaps, g)
			}
		}
		if len(gaps) < 4 {
			continue
		}
		sort.Float64s(gaps)
		medianGap := gaps[len(gaps)/2]
		if medianGap < 2 {
			medianGap = 2
		}
		silentDays := now.Sub(days[len(days)-1]).Hours() / 24.0
		ratio := silentDays / medianGap
		if silentDays < 21 || silentDays > 110 || ratio < 2.5 {
			continue
		}
		out = append(out, DetectiveCandidate{
			Kind:                InsightSilenceCliff,
			DedupeKey:           fmt.Sprintf("silence:%s:%s", eid, days[len(days)-1].Format("2006-01")),
			EntityID:            eid,
			EntityName:          n.Name,
			EntityKind:          n.Kind,
			Headline:            fmt.Sprintf("%s 连续静默 %.0f 天（历史常态间隔 %.1f 天，偏离 %.1fx）", n.Name, silentDays, medianGap, ratio),
			SampleCount:         len(days),
			CounterexampleCount: 0,
			WindowDays:          120,
			Score:               4.5 + math.Min(3.5, ratio*0.65),
			Metrics: map[string]any{
				"silentDays":     math.Round(silentDays),
				"medianGapDays":  math.Round(medianGap*10) / 10,
				"deviationRatio": math.Round(ratio*10) / 10,
				"activeDays120d": len(days),
			},
			Evidence: pickRecentEvidence(pts, 5),
		})
	}
	return out
}

// 2. Say-Do Gap & Attention Sink: repeated intentions/plans across >= 3 distinct dates with 0 completed work items.
func mineSayDoGaps(ds DetectiveDataset, nodeByID map[string]TopologyNode, now time.Time) []DetectiveCandidate {
	var out []DetectiveCandidate

	// Match work items by lowercase title fragment.
	doneCountByTerm := map[string]int{}
	openCountByTerm := map[string]int{}
	for _, wi := range ds.WorkItems {
		low := strings.ToLower(strings.TrimSpace(wi.Title))
		if low == "" {
			continue
		}
		if wi.Status == "done" {
			doneCountByTerm[low]++
		} else if wi.Status == "todo" || wi.Status == "doing" || wi.Status == "waiting" {
			openCountByTerm[low]++
		}
	}

	cutoff180 := now.AddDate(0, 0, -180)
	for eid, pts := range ds.ActivityByEntity {
		n, ok := nodeByID[eid]
		if !ok || (n.Kind != "project" && n.Kind != "topic" && n.Kind != "area") {
			continue
		}
		var intents []EntityActivityPoint
		distinctDays := map[string]bool{}
		distinctChannels := map[string]bool{}
		factProgressCount := 0
		for _, p := range pts {
			if p.At.Before(cutoff180) {
				continue
			}
			if p.Nature == "intention" || p.Nature == "plan" {
				intents = append(intents, p)
				distinctDays[p.At.UTC().Format("2006-01-02")] = true
				if p.Connector != "" {
					distinctChannels[p.Connector] = true
				}
			} else if p.Category == "progress" {
				factProgressCount++
			}
		}
		if len(distinctDays) < 3 || len(intents) < 3 {
			continue
		}
		// Check if matching work items were actually completed.
		lowName := strings.ToLower(strings.TrimSpace(n.Name))
		doneTasks := 0
		openTasks := 0
		for title, cnt := range doneCountByTerm {
			if lowName != "" && strings.Contains(title, lowName) {
				doneTasks += cnt
			}
		}
		for title, cnt := range openCountByTerm {
			if lowName != "" && strings.Contains(title, lowName) {
				openTasks += cnt
			}
		}
		if doneTasks > 0 || factProgressCount >= len(intents) {
			continue
		}
		gapScore := 5.0 + math.Min(3.5, float64(len(distinctDays))*0.55) + float64(len(distinctChannels)-1)*0.6
		out = append(out, DetectiveCandidate{
			Kind:                InsightSayDoGap,
			DedupeKey:           fmt.Sprintf("saydo:%s", eid),
			EntityID:            eid,
			EntityName:          n.Name,
			EntityKind:          n.Kind,
			Headline:            fmt.Sprintf("关于「%s」跨 %d 天反复表达打算/计划（%d 次），已完成任务为 0", n.Name, len(distinctDays), len(intents)),
			SampleCount:         len(intents),
			CounterexampleCount: factProgressCount,
			WindowDays:          180,
			Score:               gapScore,
			Metrics: map[string]any{
				"intentionMentions": len(intents),
				"distinctDays":      len(distinctDays),
				"completedTasks":    doneTasks,
				"openTasks":         openTasks,
				"progressMentions":  factProgressCount,
				"channels":          len(distinctChannels),
			},
			Evidence: pickSpreadEvidence(intents, 5),
		})
	}
	return out
}

// 3. pgvector Semantic Dark Bridges: graph-distant (>=3 hops or disconnected) entity pairs
// whose claim embedding centroids have cosine similarity >= 0.78.
func mineSemanticDarkBridges(ds DetectiveDataset, nodeByID map[string]TopologyNode, nodeByKey map[string]TopologyNode) []DetectiveCandidate {
	if len(ds.Centroids) < 2 {
		return nil
	}
	// Precompute unweighted adjacency for fast 2-hop distance check.
	adj := map[string]map[string]bool{}
	for _, e := range ds.Edges {
		if adj[e.Source] == nil {
			adj[e.Source] = map[string]bool{}
		}
		if adj[e.Target] == nil {
			adj[e.Target] = map[string]bool{}
		}
		adj[e.Source][e.Target] = true
		adj[e.Target][e.Source] = true
	}
	withinTwoHops := func(ka, kb string) bool {
		if ka == kb || adj[ka][kb] {
			return true
		}
		for mid := range adj[ka] {
			if adj[mid][kb] {
				return true
			}
		}
		return false
	}

	// Cap centroid pairs to top 160 well-supported entities to stay sub-50ms.
	valid := make([]EntityCentroid, 0, len(ds.Centroids))
	for _, c := range ds.Centroids {
		n, ok := nodeByID[c.EntityID]
		if !ok || c.ClaimCount < 2 || len(c.Vector) == 0 || n.Kind == "area" {
			continue
		}
		valid = append(valid, c)
	}
	sort.Slice(valid, func(i, j int) bool {
		if valid[i].ClaimCount != valid[j].ClaimCount {
			return valid[i].ClaimCount > valid[j].ClaimCount
		}
		return valid[i].EntityID < valid[j].EntityID
	})
	if len(valid) > 160 {
		valid = valid[:160]
	}

	var out []DetectiveCandidate
	for i := 0; i < len(valid); i++ {
		na := nodeByID[valid[i].EntityID]
		for j := i + 1; j < len(valid); j++ {
			nb := nodeByID[valid[j].EntityID]
			if len(valid[i].Vector) != len(valid[j].Vector) {
				continue
			}
			// Skip trivial name duplicates/substrings (ontology merge candidates, not hidden bridges).
			la, lb := compactAlphaNum(na.Name), compactAlphaNum(nb.Name)
			if la != "" && lb != "" && (la == lb || strings.Contains(la, lb) || strings.Contains(lb, la)) {
				continue
			}
			if withinTwoHops(na.Key, nb.Key) {
				continue
			}
			sim := cosineSimilarity(valid[i].Vector, valid[j].Vector)
			if sim < SemanticBridgeMinCosine {
				continue
			}
			ev := append(pickRecentEvidence(ds.ActivityByEntity[na.EntityID], 3), pickRecentEvidence(ds.ActivityByEntity[nb.EntityID], 3)...)
			aID, bID := na.EntityID, nb.EntityID
			if aID > bID {
				aID, bID = bID, aID
			}
			out = append(out, DetectiveCandidate{
				Kind:                InsightSemanticBridge,
				DedupeKey:           fmt.Sprintf("sembridge:%s:%s", aID, bID),
				EntityID:            na.EntityID,
				EntityName:          na.Name,
				EntityKind:          na.Kind,
				SecondaryEntityID:   nb.EntityID,
				SecondaryEntityName: nb.Name,
				SecondaryEntityKind: nb.Kind,
				Headline:            fmt.Sprintf("「%s」与「%s」在图上无直接连线，但深层语义高度相通（相似度 %.2f）", na.Name, nb.Name, sim),
				SampleCount:         valid[i].ClaimCount + valid[j].ClaimCount,
				CounterexampleCount: 0,
				WindowDays:          365,
				Score:               4.0 + (sim-SemanticBridgeMinCosine)*22.0,
				Metrics: map[string]any{
					"cosineSimilarity": math.Round(sim*1000) / 1000,
					"graphHops":        ">=3",
					"claimsA":          valid[i].ClaimCount,
					"claimsB":          valid[j].ClaimCount,
				},
				Evidence: ev,
			})
		}
	}
	// Keep only top 6 dark bridges so they don't crowd out other insight families.
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

// 4. Directed Lagged Temporal Resonance with exact one-tailed Fisher Exact Test + BH-FDR + counterexamples.
func mineTemporalResonance(ds DetectiveDataset, nodeByID map[string]TopologyNode, now time.Time) []DetectiveCandidate {
	const lookbackDays = 180
	const lagWindowDays = 3 // A occurs on day d -> B occurs in [d+1, d+3]

	startDay := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -lookbackDays)
	// Map each eligible entity to the set of day indices [0..lookbackDays] it appeared on.
	type entityDays struct {
		eid      string
		daySet   map[int]bool
		daySlice []int
	}
	var series []entityDays
	for eid, pts := range ds.ActivityByEntity {
		n, ok := nodeByID[eid]
		if !ok || n.Kind == "area" {
			continue
		}
		dset := map[int]bool{}
		for _, p := range pts {
			d := int(p.At.UTC().Truncate(24*time.Hour).Sub(startDay).Hours() / 24.0)
			if d >= 0 && d <= lookbackDays {
				dset[d] = true
			}
		}
		if len(dset) < 4 || len(dset) > lookbackDays/2 {
			continue
		}
		sl := make([]int, 0, len(dset))
		for d := range dset {
			sl = append(sl, d)
		}
		sort.Ints(sl)
		series = append(series, entityDays{eid: eid, daySet: dset, daySlice: sl})
	}
	sort.Slice(series, func(i, j int) bool {
		if len(series[i].daySlice) != len(series[j].daySlice) {
			return len(series[i].daySlice) > len(series[j].daySlice)
		}
		return series[i].eid < series[j].eid
	})
	if len(series) > 60 {
		series = series[:60]
	}

	type rawHit struct {
		cand DetectiveCandidate
		pval float64
	}
	var rawHits []rawHit
	totalTests := 0

	for i := 0; i < len(series); i++ {
		a := series[i]
		// Precompute exposed days: days d where A occurred in [d-lagWindowDays, d-1].
		exposed := map[int]bool{}
		for _, ad := range a.daySlice {
			for delta := 1; delta <= lagWindowDays; delta++ {
				if ad+delta <= lookbackDays {
					exposed[ad+delta] = true
				}
			}
		}
		if len(exposed) == 0 || len(exposed) >= lookbackDays-10 {
			continue
		}

		for j := 0; j < len(series); j++ {
			if i == j {
				continue
			}
			b := series[j]
			totalTests++

			// 2x2 contingency table over days [0..lookbackDays]:
			//   k11: exposed & B occurred
			//   k10: exposed & B did NOT occur
			//   k01: not exposed & B occurred
			//   k00: not exposed & B did NOT occur
			var k11, k10, k01, k00 int
			hitWeeks := map[int]bool{}
			for d := 0; d <= lookbackDays; d++ {
				inExp := exposed[d]
				hasB := b.daySet[d]
				switch {
				case inExp && hasB:
					k11++
					hitWeeks[d/7] = true
				case inExp && !hasB:
					k10++
				case !inExp && hasB:
					k01++
				default:
					k00++
				}
			}
			if k11 < 3 || len(hitWeeks) < ResonanceMinWeeks {
				continue
			}
			// Count how many A-burst events were followed by B vs NOT followed by B (transparent counterexamples!).
			aHits, aMisses := 0, 0
			for _, ad := range a.daySlice {
				matched := false
				for delta := 1; delta <= lagWindowDays; delta++ {
					if b.daySet[ad+delta] {
						matched = true
						break
					}
				}
				if matched {
					aHits++
				} else {
					aMisses++
				}
			}
			if aHits < 3 {
				continue
			}

			pBase := float64(k11+k01) / float64(lookbackDays+1)
			pCond := float64(k11) / float64(k11+k10)
			if pBase <= 0 {
				continue
			}
			lift := pCond / pBase
			if lift < ResonanceMinLift {
				continue
			}
			pval := FisherExactOneTailed(k11, k10, k01, k00)
			if pval >= ResonanceMaxPValue {
				continue
			}

			na, nb := nodeByID[a.eid], nodeByID[b.eid]
			ev := append(pickRecentEvidence(ds.ActivityByEntity[a.eid], 3), pickRecentEvidence(ds.ActivityByEntity[b.eid], 3)...)
			rawHits = append(rawHits, rawHit{
				pval: pval,
				cand: DetectiveCandidate{
					Kind:                InsightTemporalResonance,
					DedupeKey:           fmt.Sprintf("resonance:%s->%s", a.eid, b.eid),
					EntityID:            a.eid,
					EntityName:          na.Name,
					EntityKind:          na.Kind,
					SecondaryEntityID:   b.eid,
					SecondaryEntityName: nb.Name,
					SecondaryEntityKind: nb.Kind,
					Headline:            fmt.Sprintf("「%s」出现后 1–3 天内「%s」伴随率提升 %.1fx（跨 %d 周命中 %d 次，未命中 %d 次）", na.Name, nb.Name, lift, len(hitWeeks), aHits, aMisses),
					SampleCount:         aHits,
					CounterexampleCount: aMisses,
					WindowDays:          lookbackDays,
					Score:               5.2 + math.Min(3.5, math.Log2(lift)*1.4) + float64(len(hitWeeks))*0.25,
					Metrics: map[string]any{
						"lift":             math.Round(lift*100) / 100,
						"pValue":           math.Round(pval*10000) / 10000,
						"lagDays":          lagWindowDays,
						"independentWeeks": len(hitWeeks),
						"hitCount":         aHits,
						"missCount":        aMisses,
					},
					Evidence: ev,
				},
			})
		}
	}

	if len(rawHits) == 0 {
		return nil
	}
	// Benjamini-Hochberg FDR control (q = 0.15) to suppress multiple-testing false positives.
	sort.Slice(rawHits, func(i, j int) bool { return rawHits[i].pval < rawHits[j].pval })
	m := max(totalTests, len(rawHits))
	maxPass := -1
	const qFDR = 0.15
	for rank, h := range rawHits {
		threshold := (float64(rank+1) / float64(m)) * qFDR
		if h.pval <= threshold {
			maxPass = rank
		}
	}
	if maxPass < 0 {
		// Still allow ultra-strong p < 0.005 patterns with >= 4 distinct weeks.
		var elite []DetectiveCandidate
		for _, h := range rawHits {
			if h.pval < 0.005 && h.cand.SampleCount >= 4 {
				elite = append(elite, h.cand)
			}
			if len(elite) >= 3 {
				break
			}
		}
		return elite
	}
	out := make([]DetectiveCandidate, 0, min(maxPass+1, 4))
	for i := 0; i <= maxPass && len(out) < 4; i++ {
		out = append(out, rawHits[i].cand)
	}
	return out
}

// 5. Structural Bridge Hubs: non-area entities with top Brandes betweenness spanning >= 2 distinct communities.
func mineStructuralHubs(ds DetectiveDataset, nodeByKey map[string]TopologyNode) []DetectiveCandidate {
	if len(ds.Nodes) < 12 {
		return nil
	}
	commNeighbors := map[string]map[int]bool{}
	for _, e := range ds.Edges {
		na, okA := nodeByKey[e.Source]
		nb, okB := nodeByKey[e.Target]
		if !okA || !okB {
			continue
		}
		if commNeighbors[na.Key] == nil {
			commNeighbors[na.Key] = map[int]bool{}
		}
		if commNeighbors[nb.Key] == nil {
			commNeighbors[nb.Key] = map[int]bool{}
		}
		commNeighbors[na.Key][nb.CommunityID] = true
		commNeighbors[nb.Key][na.CommunityID] = true
	}

	var out []DetectiveCandidate
	for _, n := range ds.Nodes {
		if n.IsOwnerSelf || n.Kind == "area" || n.Betweenness < 0.45 || n.EntityID == "" {
			continue
		}
		bridged := len(commNeighbors[n.Key])
		if bridged < 2 {
			continue
		}
		ev := pickRecentEvidence(ds.ActivityByEntity[n.EntityID], 5)
		if len(ev) < 3 {
			continue
		}
		out = append(out, DetectiveCandidate{
			Kind:                InsightStructuralHub,
			DedupeKey:           fmt.Sprintf("hub:%s", n.EntityID),
			EntityID:            n.EntityID,
			EntityName:          n.Name,
			EntityKind:          n.Kind,
			Headline:            fmt.Sprintf("「%s」是横跨 %d 个不同生活/工作社区的隐藏关键枢纽（介数 %.2f）", n.Name, bridged, n.Betweenness),
			SampleCount:         n.Count,
			CounterexampleCount: 0,
			WindowDays:          365,
			Score:               4.2 + n.Betweenness*2.5 + float64(bridged)*0.4,
			Metrics: map[string]any{
				"betweenness":        n.Betweenness,
				"communitiesBridged": bridged,
				"memoryCount":        n.Count,
			},
			Evidence: ev,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// 6. Rule/Goal/Decision Potential Conflicts (high-similarity semantic pairs passed to AI falsifier).
func mineConflicts(ds DetectiveDataset, nodeByID map[string]TopologyNode) []DetectiveCandidate {
	var out []DetectiveCandidate
	for _, cp := range ds.ConflictPairs {
		if cp.ClaimAID == "" || cp.ClaimBID == "" || cp.ClaimAID == cp.ClaimBID {
			continue
		}
		aID, bID := cp.ClaimAID, cp.ClaimBID
		if aID > bID {
			aID, bID = bID, aID
		}
		var eName, eKind string
		if n, ok := nodeByID[cp.EntityID]; ok {
			eName, eKind = n.Name, n.Kind
		}
		out = append(out, DetectiveCandidate{
			Kind:                InsightConflict,
			DedupeKey:           fmt.Sprintf("conflict:%s:%s", aID, bID),
			EntityID:            cp.EntityID,
			EntityName:          eName,
			EntityKind:          eKind,
			Headline:            fmt.Sprintf("两条高相关目标/规则可能存在隐性张力（相似度 %.2f）", cp.Similarity),
			SampleCount:         2,
			CounterexampleCount: 0,
			WindowDays:          365,
			Score:               4.6 + (cp.Similarity-0.75)*10.0,
			Metrics: map[string]any{
				"similarity": math.Round(cp.Similarity*1000) / 1000,
			},
			Evidence: []InsightSource{
				{ClaimID: cp.ClaimAID, SourceID: cp.SourceAID, Excerpt: clipRunes(cp.TextA, 240), At: cp.DateA},
				{ClaimID: cp.ClaimBID, SourceID: cp.SourceBID, Excerpt: clipRunes(cp.TextB, 240), At: cp.DateB},
			},
		})
		if len(out) >= 3 {
			break
		}
	}
	return out
}

// FisherExactOneTailed computes the exact upper-tail hypergeometric p-value P(X >= k11)
// for a 2x2 contingency table using log-gamma stability (zero external dependencies).
func FisherExactOneTailed(k11, k10, k01, k00 int) float64 {
	if k11 < 0 || k10 < 0 || k01 < 0 || k00 < 0 {
		return 1.0
	}
	r1 := k11 + k10
	r2 := k01 + k00
	c1 := k11 + k01
	n := r1 + r2
	if n == 0 {
		return 1.0
	}
	logChoose := func(nn, kk int) float64 {
		if kk < 0 || kk > nn {
			return math.Inf(-1)
		}
		a, _ := math.Lgamma(float64(nn + 1))
		b, _ := math.Lgamma(float64(kk + 1))
		c, _ := math.Lgamma(float64(nn - kk + 1))
		return a - b - c
	}
	logDen := logChoose(n, c1)
	maxK := min(r1, c1)
	p := 0.0
	for k := k11; k <= maxK; k++ {
		if c1-k > r2 || c1-k < 0 {
			continue
		}
		lp := logChoose(r1, k) + logChoose(r2, c1-k) - logDen
		p += math.Exp(lp)
	}
	if p > 1.0 {
		return 1.0
	}
	return p
}

func cosineSimilarity(a, b []float64) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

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
			SourceID:  p.SourceID,
			ClaimID:   p.ClaimID,
			Title:     clipRunes(p.SourceTitle, 80),
			Excerpt:   clipRunes(p.Text, 220),
			Connector: p.Connector,
			At:        p.At.UTC().Format("2006-01-02"),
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
			SourceID:  p.SourceID,
			ClaimID:   p.ClaimID,
			Title:     clipRunes(p.SourceTitle, 80),
			Excerpt:   clipRunes(p.Text, 220),
			Connector: p.Connector,
			At:        day,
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

// DetectiveStore is the narrow storage contract required by DetectiveService.
type DetectiveStore interface {
	LoadDetectiveDataset(ctx context.Context, owner memory.ID, now time.Time) (DetectiveDataset, error)
	SaveDetectiveInsights(ctx context.Context, owner memory.ID, items []VerifiedInsight) (saved int, linked int, err error)
	SaveDetectiveJobInsights(ctx context.Context, job worker.Job, items []VerifiedInsight) error
	FinishEmptyDetectiveJob(ctx context.Context, job worker.Job) error
	DiscardDetectiveJobResult(ctx context.Context, job worker.Job) error
	ListInsights(ctx context.Context, scope memory.Scope, state string) ([]Insight, error)
}

// DetectiveService runs the 2-stage criminological/behavioral discovery pipeline
// (0-LLM statistical mining + single-call AI falsification through modelcall.Gateway).
type DetectiveService struct {
	Store     DetectiveStore
	Generator JobGenerator
	Gateway   *modelcall.Gateway
	Now       func() time.Time
}

func (s DetectiveService) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}

// Process executes one background memory.graph_detective job via jobcall.Generator.
func (s DetectiveService) Process(ctx context.Context, job worker.Job) error {
	if s.Store == nil || s.Generator == nil {
		return &worker.JobError{Code: "provider_not_configured"}
	}
	ds, err := s.Store.LoadDetectiveDataset(ctx, job.OwnerID, s.now())
	if err != nil {
		return err
	}
	candidates := MineCandidates(ds)
	if len(candidates) == 0 {
		return s.Store.FinishEmptyDetectiveJob(ctx, job)
	}
	payloadBytes, refs, err := marshalDetectivePrompt(candidates)
	if err != nil {
		return err
	}
	_, output, err := s.Generator.GenerateForJob(
		ctx,
		job,
		"graph_detective",
		prompts.Must("graph-detective"),
		string(payloadBytes),
		payloadBytes,
		refs,
	)
	if err != nil {
		return err
	}
	verified, ok := ParseDetectiveOutput(output, candidates)
	if !ok {
		_ = s.Store.DiscardDetectiveJobResult(ctx, job)
		return &worker.JobError{Code: "graph_detective_output_invalid", Retry: true}
	}
	return s.Store.SaveDetectiveJobInsights(ctx, job, verified)
}

// RunNow runs one owner-triggered detective discovery pass through modelcall.Gateway.
func (s DetectiveService) RunNow(ctx context.Context, scope memory.Scope) (DetectiveRunResult, error) {
	var out DetectiveRunResult
	out.Insights = []Insight{}
	if !scope.IsOwner || !scope.OwnerID.Valid() {
		return out, memory.ErrForbidden
	}
	if s.Store == nil {
		return out, memory.ErrInvalid
	}
	ds, err := s.Store.LoadDetectiveDataset(ctx, scope.OwnerID, s.now())
	if err != nil {
		return out, err
	}
	candidates := MineCandidates(ds)
	out.CandidatesMined = len(candidates)
	if len(candidates) == 0 {
		list, _ := s.Store.ListInsights(ctx, scope, "")
		out.Insights = list
		return out, nil
	}
	if s.Gateway == nil {
		return out, ErrGraphAIUnavailable
	}
	payloadBytes, refs, err := marshalDetectivePrompt(candidates)
	if err != nil {
		return out, err
	}
	execID := memory.NewID()
	token := memory.NewID()
	req := modelcall.Request{
		OwnerID:               scope.OwnerID,
		ExecutionID:           execID,
		RootExecutionID:       execID,
		Function:              "graph_detective",
		Stage:                 "answer",
		ProviderID:            "auto",
		Instructions:          prompts.Must("graph-detective"),
		ModeFallback:          true,
		ContextBuilderVersion: "graph-detective-v1",
		Prompt:                payloadBytes,
		ModelInput:            string(payloadBytes),
		Refs:                  refs,
		Policy: modelcall.InteractivePolicy{
			Kind:    "ontology",
			Token:   string(token),
			Origin:  time.Now().UTC().Format(time.RFC3339Nano),
			AgentID: "archivist",
			Usage: modelcall.Usage{
				Purpose:    "graph_detective",
				Tier:       "light",
				MemoryRefs: refs,
			},
		},
	}

	started := time.Now()
	paid, err := s.Gateway.Call(modelcall.Timed(ctx, "graph_detective"), req)
	durMS := time.Since(started).Milliseconds()
	if err != nil {
		if errors.Is(err, modelcall.ErrNotConfigured) || errors.Is(err, modelcall.ErrNotAvailable) {
			return out, fmt.Errorf("%w: %v", ErrGraphAIUnavailable, err)
		}
		return out, err
	}
	verified, ok := ParseDetectiveOutput(paid.Output, candidates)
	if !ok {
		return out, memory.ErrInvalid
	}
	saved, linked, err := s.Store.SaveDetectiveInsights(ctx, scope.OwnerID, verified)
	if err != nil {
		return out, err
	}
	list, err := s.Store.ListInsights(ctx, scope, "")
	if err != nil {
		return out, err
	}
	out.InsightsSaved = saved
	out.HypothesesLinked = linked
	out.Provider = paid.Provider
	out.Model = paid.Model
	out.InputTokens = paid.InputTokens
	out.OutputTokens = paid.OutputTokens
	out.Cost = paid.Cost
	out.DurationMS = durMS
	out.Insights = list
	return out, nil
}

func marshalDetectivePrompt(candidates []DetectiveCandidate) ([]byte, []memory.Ref, error) {
	refs := []memory.Ref{}
	seenRef := map[string]bool{}
	for _, c := range candidates {
		for _, ev := range c.Evidence {
			if ev.ClaimID != "" && !seenRef[ev.ClaimID] && memory.ID(ev.ClaimID).Valid() {
				seenRef[ev.ClaimID] = true
				refs = append(refs, memory.Ref{ID: memory.ID(ev.ClaimID), Version: 1, Kind: memory.ClaimKind})
			}
		}
	}
	b, err := json.Marshal(map[string]any{"candidates": candidates})
	return b, refs, err
}
