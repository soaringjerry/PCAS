package graphintel

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// 1. Silence Cliff & Expiring Resource Radar (e.g. trial credits expiring in 2 days + drop/warning).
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
		// Sort earliest-expiring item first so items[0] is deterministically the most urgent deadline.
		sort.Slice(items, func(i, j int) bool {
			if !items[i].at.Equal(items[j].at) {
				return items[i].at.Before(items[j].at)
			}
			return items[i].label < items[j].label
		})
		first := items[0]
		daysLeft := int(math.Round(first.at.Sub(now).Hours() / 24.0))
		ev := pickRecentEvidence(pts, 5)
		var secID, secName, secKind string
		if first.partner != "" {
			if pn, ok := nodeByID[first.partner]; ok {
				secID, secName, secKind = pn.EntityID, pn.Name, pn.Kind
			}
		}
		lblTag := compactName(clipRunes(first.label, 16))
		if lblTag == "" {
			lblTag = "item"
		}
		out = append(out, DetectiveCandidate{
			Kind:                InsightSilenceCliff,
			DedupeKey:           fmt.Sprintf("expiry:%s:%s:%s", eid, first.at.Format("2006-01-02"), lblTag),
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

	// Match work items via explicit ProjectID first (no short Chinese substring false positives).
	doneByProjID := map[string]int{}
	openByProjID := map[string]int{}
	projTitleToID := map[string]string{}
	doneCountByTerm := map[string]int{}
	openCountByTerm := map[string]int{}
	for _, wi := range ds.WorkItems {
		low := strings.ToLower(strings.TrimSpace(wi.Title))
		if wi.Kind == "project" && low != "" && wi.ItemID != "" {
			projTitleToID[low] = wi.ItemID
		}
		if wi.ProjectID != "" {
			if wi.Status == "done" {
				doneByProjID[wi.ProjectID]++
			} else if wi.Status == "todo" || wi.Status == "doing" || wi.Status == "waiting" {
				openByProjID[wi.ProjectID]++
			}
		}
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
		// Prefer explicit project ID match; only fall back to title matching for sufficiently specific names.
		lowName := strings.ToLower(strings.TrimSpace(n.Name))
		doneTasks := 0
		openTasks := 0
		if pid := projTitleToID[lowName]; pid != "" {
			doneTasks = doneByProjID[pid]
			openTasks = openByProjID[pid]
		} else if len([]rune(lowName)) >= 3 {
			for title, cnt := range doneCountByTerm {
				if title == lowName || (len([]rune(lowName)) >= 4 && strings.Contains(title, lowName)) {
					doneTasks += cnt
				}
			}
			for title, cnt := range openCountByTerm {
				if title == lowName || (len([]rune(lowName)) >= 4 && strings.Contains(title, lowName)) {
					openTasks += cnt
				}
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
	if len(series) > 90 {
		series = series[:90]
	}

	// Build user active-day mask ONCE (ignoring bulk-import burst days with >25 claims across >10 entities)
	// so temporal resonance never confuses "days user was online" with genuine lead-lag lift.
	dayClaimCount := map[int]int{}
	dayEntitySet := map[int]map[string]bool{}
	for eid, pts := range ds.ActivityByEntity {
		for _, p := range pts {
			d := int(p.At.UTC().Truncate(24*time.Hour).Sub(startDay).Hours() / 24.0)
			if d < 0 || d > lookbackDays {
				continue
			}
			dayClaimCount[d]++
			if dayEntitySet[d] == nil {
				dayEntitySet[d] = map[string]bool{}
			}
			dayEntitySet[d][eid] = true
		}
	}
	activeDay := make([]bool, lookbackDays+1)
	activeDayCount := 0
	for d := 0; d <= lookbackDays; d++ {
		if dayClaimCount[d] == 0 {
			continue
		}
		if dayClaimCount[d] > 25 && len(dayEntitySet[d]) > 10 {
			continue
		}
		activeDay[d] = true
		activeDayCount++
	}
	// Fallback when dataset is sparse/synthetic with only a few active days.
	useActiveMask := activeDayCount >= 14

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

			// Restrict 2x2 contingency table to active user days (or calendar days when sparse):
			//   k11: exposed & B occurred
			//   k10: exposed & B did NOT occur
			//   k01: not exposed & B occurred
			//   k00: not exposed & B did NOT occur
			var k11, k10, k01, k00 int
			hitWeeks := map[int]bool{}
			denomDays := 0
			for d := 0; d <= lookbackDays; d++ {
				if useActiveMask && !activeDay[d] {
					continue
				}
				denomDays++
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
			if k11 < 3 || len(hitWeeks) < ResonanceMinWeeks || denomDays <= 0 {
				continue
			}
			// Circular-shift permutation guard (8 deterministic shifts): reject if random phase shifts
			// produce nearly as many coincidences (autocorrelation / periodic calendar artifact).
			if useActiveMask {
				shifts := []int{11, 23, 37, 53, 67, 83, 101, 127}
				permExceed := 0
				span := lookbackDays + 1
				for _, sh := range shifts {
					shHits := 0
					for d := 0; d <= lookbackDays; d++ {
						if !activeDay[d] {
							continue
						}
						if exposed[(d+sh)%span] && b.daySet[d] {
							shHits++
						}
					}
					if shHits >= k11 {
						permExceed++
					}
				}
				if permExceed >= 2 {
					continue
				}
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

			pBase := float64(k11+k01) / float64(denomDays)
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
