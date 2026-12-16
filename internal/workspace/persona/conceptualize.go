package persona

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// Evidence aliases in the returned rankings resolve in both PromptJSON and
// EvidenceMap. The payload contains source data only.
type ConceptualizationDossier struct {
	LifeFacets          map[string][]string   `json:"lifeFacets"`
	CoreMotifs          []TopicSignal         `json:"coreMotifs"`
	PersonaVsCore       Rhythm                `json:"personaVsCore"`
	StatedVsRevealed    []ContrastSignal      `json:"statedVsRevealed"`
	RelationalGravity   Relationships         `json:"relationalGravity"`
	RecentDrift         []DriftSignal         `json:"recentDrift"`
	DecisionFingerprint DecisionFingerprint   `json:"decisionFingerprint"`
	LocationStays       []PlaceSummary        `json:"locationStays,omitempty"`
	PreviousSummary     string                `json:"previousSummary,omitempty"`
	Omitted             int                   `json:"omittedRows,omitempty"`
	EvidenceMap         map[string]memory.Ref `json:"-"`
	PromptJSON          string                `json:"-"`
}

type Grounding struct {
	Evidence []string `json:"evidence"`
	samples  []int
}

type TopicSignal struct {
	Keywords     []string `json:"keywords"`
	Polarity     Polarity `json:"polarity"`
	Count        int      `json:"count"`
	DistinctDays int      `json:"days,omitempty"`
	Connectors   int      `json:"connectors,omitempty"`
	EntityKinds  int      `json:"entityKinds,omitempty"`
	Grounding
}

type Rhythm struct {
	DaytimeCount    int           `json:"daytimeCount"`
	LateNightCount  int           `json:"lateNightCount"`
	LateNightShare  float64       `json:"lateNightShare"`
	TopicDivergence float64       `json:"topicDivergence"`
	Daytime         []TopicSignal `json:"daytime"`
	LateNight       []TopicSignal `json:"lateNight"`
}

type DriftSignal struct {
	Keywords      []string `json:"keywords"`
	Trend         string   `json:"trend"`
	Trend7d       string   `json:"trend7d"`
	Share7d       float64  `json:"share7d"`
	Share30d      float64  `json:"share30d"`
	BaselineShare float64  `json:"baselineShare"`
	Grounding
}

type PlaceSummary struct {
	PlaceName       string `json:"place"`
	Category        string `json:"category"`
	Visits          int    `json:"visits"`
	DurationMinutes int    `json:"minutes"`
}

func silent(r *ObservationRecord) bool {
	return r.Connector == "x" && (r.SubKind == "like" || r.SubKind == "bookmark")
}
func direct(r *ObservationRecord) bool {
	return !silent(r) && (r.SpeakerRole == "owner" || r.SignalTier == "direct_self" && (r.SpeakerRole == "" || r.SpeakerRole == "user"))
}

func facet(r *ObservationRecord, t time.Time) (public, private bool) {
	if t.IsZero() {
		return
	}
	owner := r.SpeakerRole == "owner" || r.SpeakerRole == "" && r.SignalTier != "attention_and_media"
	h := t.Hour()
	public = h >= 8 && h < 22 && (channel(r) == "mail" || owner && (r.Connector == "x" && r.SubKind == "post" || r.SubKind == "task" || r.SubKind == "execution"))
	private = late(t) && (silent(r) || owner && (channel(r) == "chat" || r.SubKind == "edit" || r.SubKind == "undo" || r.Category == "health" || r.Category == "relationship" || r.Category == "vulnerability"))
	return
}

func rankedTopics(rows []TopicSignal) {
	slices.SortStableFunc(rows, func(a, b TopicSignal) int { return cmp.Compare(b.Count, a.Count) })
}

func summarizePlaces(stays []LocationStaySignal, w windows) []PlaceSummary {
	type place struct{ name, category string }
	byPlace := map[place]*PlaceSummary{}
	for _, s := range stays {
		if s.DurationMinutes <= 0 || s.StartAt.After(w.now) || !s.StartAt.IsZero() && s.StartAt.Before(w.month) {
			continue
		}
		k := place{s.PlaceName, s.Category}
		if byPlace[k] == nil {
			byPlace[k] = &PlaceSummary{PlaceName: clip(k.name, 48), Category: clip(k.category, 24)}
		}
		p := byPlace[k]
		p.Visits++
		p.DurationMinutes += s.DurationMinutes
	}
	var out []PlaceSummary
	for _, p := range byPlace {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b PlaceSummary) int {
		return cmp.Or(cmp.Compare(b.DurationMinutes, a.DurationMinutes), cmp.Compare(a.PlaceName, b.PlaceName), cmp.Compare(a.Category, b.Category), cmp.Compare(b.Visits, a.Visits))
	})
	return out
}

// BuildConceptualizationDossier computes descriptive signals. Time of day
// and investment are observations, not diagnoses or authorization.
func BuildConceptualizationDossier(ds Dataset) ConceptualizationDossier {
	loc := location(ds.Timezone)
	rs := portraitRecords(ds.Records)
	w := periods(ds.Now, loc, rs)
	fs := describe(rs, ds.ActiveEmbeddingModel)
	cs := cluster(rs, fs, loc, 0)
	d := ConceptualizationDossier{Omitted: len(ds.Records) - len(rs), PreviousSummary: clip(ds.PreviousSummary, 600), LocationStays: summarizePlaces(ds.LocationStays, w)}
	d.DecisionFingerprint = fingerprint(ds)
	rhythm := &d.PersonaVsCore
	// A named person or creator can matter even if their topic did not recur.
	people, creators := newRanking(), newRanking()
	var total activity
	var timed, night int
	for i := range rs {
		r := &rs[i]
		total.count(r.At, w)
		t := r.At.In(loc)
		for _, e := range r.Entities {
			if e.Kind == "person" && e.Name != "" {
				people.add(cmp.Or(e.ID, aliasKey(e.Name)), e.Name, i, t, fs[i].words[:min(len(fs[i].words), 4)])
			}
		}
		if r.Connector == "x" && r.AuthorOrPeer != "" && r.SpeakerRole != "owner" && (r.SubKind != "post" || r.SpeakerRole == "x_reference") {
			creators.add(aliasKey(r.AuthorOrPeer), r.AuthorOrPeer, i, t, fs[i].words[:min(len(fs[i].words), 4)])
		}
		if !t.IsZero() && (direct(r) || silent(r) || r.SpeakerRole == "owner" || channel(r) == "mail" || r.SpeakerRole == "" && channel(r) == "chat") {
			timed++
			if late(t) {
				night++
			}
		}
		pub, priv := facet(r, t)
		if pub {
			rhythm.DaytimeCount++
		}
		if priv {
			rhythm.LateNightCount++
		}
	}
	for _, item := range ds.WorkItems {
		if item.Status != "done" || item.CompletedAt == nil || item.CompletedAt.IsZero() {
			continue
		}
		t := item.CompletedAt.In(loc)
		timed++
		if late(t) {
			night++
		}
		if t.Hour() >= 8 && t.Hour() < 22 {
			rhythm.DaytimeCount++
		}
	}
	rhythm.LateNightShare = ratio(night+ds.ActionStats.LateNightActions, timed+ds.ActionStats.TotalActions)
	links := newLedger(cs, fs, rs, loc)
	links.attach(ds, w)

	var pairs [][2]int
	var days, nights int
	for ci, c := range cs {
		connectors, kinds := map[string]bool{}, map[string]bool{}
		var a activity
		var pub, priv, standards []int
		for _, i := range c.Indices {
			r := &rs[i]
			if r.Connector != "" {
				connectors[r.Connector] = true
			}
			t := r.At.In(loc)
			a.count(r.At, w)
			public, private := facet(r, t)
			if public {
				pub = append(pub, i)
			}
			if private {
				priv = append(priv, i)
			}
			if direct(r) && c.Polarity != PolarityNeutral && social(r) {
				standards = append(standards, i)
			}
			for _, e := range r.Entities {
				if e.Kind != "" {
					kinds[e.Kind] = true
				}
			}
		}
		topic := func(ids []int) TopicSignal {
			return TopicSignal{Keywords: c.Keywords, Polarity: c.Polarity, Count: len(ids), Grounding: Grounding{samples: representatives(ids, fs, 3)}}
		}
		if len(c.Indices) > 1 && (len(connectors) >= 2 || len(kinds) >= 2 || c.DistinctDays >= 3) || c.Pinned {
			row := topic(c.Indices)
			row.DistinctDays, row.Connectors, row.EntityKinds = c.DistinctDays, len(connectors), len(kinds)
			d.CoreMotifs = append(d.CoreMotifs, row)
		}
		if len(standards) > 0 {
			d.RelationalGravity.Standards = append(d.RelationalGravity.Standards, topic(standards))
		}
		dp := len(pub) + links.dayTasks[ci]
		if dp > 0 {
			if len(pub) == 0 {
				pub = c.Indices[:1]
			}
			row := topic(pub)
			row.Count = dp
			rhythm.Daytime = append(rhythm.Daytime, row)
		}
		if len(priv) > 0 {
			rhythm.LateNight = append(rhythm.LateNight, topic(priv))
		}
		pairs = append(pairs, [2]int{dp, len(priv)})
		days += dp
		nights += len(priv)
		if a.month+a.history > 0 {
			row := DriftSignal{Keywords: c.Keywords, Share7d: ratio(a.week, total.week), Share30d: ratio(a.month, total.month), BaselineShare: ratio(a.history, total.history), Grounding: Grounding{samples: representatives(c.Indices, fs, 2)}}
			row.Trend = trend(row.Share30d, row.BaselineShare, "core")
			row.Trend7d = trend(row.Share7d, row.BaselineShare, "core")
			d.RecentDrift = append(d.RecentDrift, row)
		}
	}
	// Total variation distance between the two empirical topic distributions.
	if days > 0 && nights > 0 {
		for _, p := range pairs {
			rhythm.TopicDivergence += math.Abs(ratio(p[0], days)-ratio(p[1], nights)) / 2
		}
	}
	rankedTopics(rhythm.Daytime)
	rankedTopics(rhythm.LateNight)
	rankedTopics(d.RelationalGravity.Standards)
	d.RelationalGravity.People = people.sorted()
	d.RelationalGravity.Creators = creators.sorted()
	d.StatedVsRevealed = links.contrasts()
	d.pack(rs, fs, loc, facetSamples(rs, fs, cs))
	return d
}
