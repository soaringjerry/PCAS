package persona

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

type OverviewOptions struct {
	Connector            string
	Now                  time.Time
	Timezone             string
	ActiveEmbeddingModel string
}

type ChannelOverview struct {
	Connector    string            `json:"connector"`
	TotalCount   int               `json:"totalCount"`
	BySubKind    map[string]int    `json:"bySubKind"`
	ByModality   map[string]int    `json:"byModality"`
	EarliestAt   time.Time         `json:"earliestAt"`
	LatestAt     time.Time         `json:"latestAt"`
	Last7dCount  int               `json:"last7dCount"`
	Last30dCount int               `json:"last30dCount"`
	TopAuthors   []AuthorBucket    `json:"topAuthors"`
	Clusters     []OverviewCluster `json:"clusters"`
}

type AuthorBucket struct {
	Name      string     `json:"name"`
	Count     int        `json:"count"`
	LatestAt  time.Time  `json:"latestAt"`
	SampleRef memory.Ref `json:"sampleRef"`
}

type OverviewCluster struct {
	Label    string         `json:"label"`
	Keywords []string       `json:"keywords"`
	Polarity Polarity       `json:"polarity"`
	Count    int            `json:"count"`
	SharePct float64        `json:"sharePct"`
	Trend    string         `json:"trend"`
	Samples  []OverviewItem `json:"samples"`
}

type OverviewItem struct {
	Ref     memory.Ref `json:"ref"`
	Title   string     `json:"title"`
	Excerpt string     `json:"excerpt"`
	At      time.Time  `json:"at"`
}

type windows struct{ now, week, month, history time.Time }
type activity struct{ week, month, history int }

// Calendar subtraction preserves local wall time across DST transitions.
// The newest observation is the deterministic as-of time if none is supplied.
func periods(now time.Time, loc *time.Location, rs []ObservationRecord) windows {
	if now.IsZero() {
		for i := range rs {
			if rs[i].At.After(now) {
				now = rs[i].At
			}
		}
	}
	now = now.In(loc)
	return windows{now, now.AddDate(0, 0, -7), now.AddDate(0, 0, -30), now.AddDate(0, 0, -180)}
}

func (a *activity) count(t time.Time, w windows) {
	if t.IsZero() || t.After(w.now) {
		return
	}
	if !t.Before(w.week) {
		a.week++
	}
	if !t.Before(w.month) {
		a.month++
	} else if !t.Before(w.history) {
		a.history++
	}
}

func trend(current, base float64, stable string) string {
	switch {
	case current > 1.25*base:
		return "rising"
	case current < 0.8*base:
		return "cooling"
	default:
		return stable
	}
}

// BuildChannelOverview uses a caller-filtered slice or selects opts.Connector.
// Mixed streams with no filter retain their combined totals.
func BuildChannelOverview(records []ObservationRecord, opts OverviewOptions) ChannelOverview {
	out := ChannelOverview{Connector: opts.Connector, BySubKind: map[string]int{}, ByModality: map[string]int{}}
	if opts.Connector != "" {
		for i := range records {
			if records[i].Connector == opts.Connector {
				continue
			}
			selected := make([]ObservationRecord, 0, len(records))
			for j := range records {
				if records[j].Connector == opts.Connector {
					selected = append(selected, records[j])
				}
			}
			records = selected
			break
		}
	} else if len(records) > 0 {
		out.Connector = records[0].Connector
	}
	out.TotalCount = len(records)
	loc := location(opts.Timezone)
	w := periods(opts.Now, loc, records)
	authors := map[string]*AuthorBucket{}
	var total activity
	for i := range records {
		r := &records[i]
		if r.Connector != out.Connector {
			out.Connector = ""
		}
		out.BySubKind[r.SubKind]++
		out.ByModality[modality(r.Modality)]++
		if !r.At.IsZero() && (out.EarliestAt.IsZero() || r.At.Before(out.EarliestAt)) {
			out.EarliestAt = r.At
		}
		if r.At.After(out.LatestAt) {
			out.LatestAt = r.At
		}
		total.count(r.At, w)
		name := strings.TrimSpace(r.AuthorOrPeer)
		if name == "" {
			continue
		}
		a := authors[name]
		if a == nil {
			a = &AuthorBucket{Name: name}
			authors[name] = a
		}
		if a.Count == 0 || r.At.After(a.LatestAt) || r.At.Equal(a.LatestAt) && compareRef(r.Ref, a.SampleRef) < 0 {
			a.LatestAt, a.SampleRef = r.At, r.Ref
		}
		a.Count++
	}
	out.Last7dCount, out.Last30dCount = total.week, total.month
	for _, a := range authors {
		out.TopAuthors = append(out.TopAuthors, *a)
	}
	slices.SortFunc(out.TopAuthors, func(a, b AuthorBucket) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), b.LatestAt.Compare(a.LatestAt), cmp.Compare(a.Name, b.Name))
	})
	out.TopAuthors = out.TopAuthors[:min(len(out.TopAuthors), 10)]
	fs := describe(records, opts.ActiveEmbeddingModel)
	topics := cluster(records, fs, loc, 8)
	if len(records) >= 100 {
		topics = overviewGroups(records, fs, topics)
	}
	for _, c := range topics {
		o := OverviewCluster{Label: strings.Join(c.Keywords, " · "), Keywords: c.Keywords, Polarity: c.Polarity, Count: len(c.Indices), SharePct: 100 * ratio(len(c.Indices), len(records))}
		var a activity
		for _, i := range c.Indices {
			a.count(records[i].At, w)
		}
		// Compare daily rates in the latest week and preceding 23 days.
		o.Trend = trend(float64(a.week)/7, float64(a.month-a.week)/23, "steady")
		for _, i := range representatives(c.Indices, fs, 3) {
			r := &records[i]
			o.Samples = append(o.Samples, OverviewItem{r.Ref, clip(r.Title, 100), excerpt(r, 160), r.At})
		}
		out.Clusters = append(out.Clusters, o)
	}
	return out
}

func representatives(ids []int, fs []features, n int) []int {
	best := make([]int, 0, n+1)
	scores := make([]float32, 0, n+1)
	for _, i := range ids {
		score := affinity(&fs[ids[0]], &fs[i])
		if i == ids[0] {
			score = 2
		}
		j := 0
		for j < len(best) && scores[j] >= score {
			j++
		}
		if j < n {
			best = slices.Insert(best, j, i)
			scores = slices.Insert(scores, j, score)
			best = best[:min(n, len(best))]
			scores = scores[:len(best)]
		}
	}
	return best
}

// overviewGroups refines the largest topics if fewer than six medoids
// survive. A homogeneous stream can have repeated labels. Reference order
// breaks ties without fabricating new keywords or changing polarity.
func overviewGroups(rs []ObservationRecord, fs []features, topics []TopicCluster) []TopicCluster {
	for len(topics) < 6 {
		c := topics[0]
		indices := c.Indices
		// Keep the closest half with its medoid. Equal scores retain ID order.
		center := &fs[indices[0]]
		scores := make(map[int]float32, len(indices))
		for _, i := range indices {
			scores[i] = affinity(center, &fs[i])
		}
		slices.SortStableFunc(indices[1:], func(a, b int) int { return cmp.Compare(scores[b], scores[a]) })
		mid := len(indices) / 2
		topics = topics[1:]
		for _, ids := range [][]int{indices[:mid], indices[mid:]} {
			topics = append(topics, TopicCluster{Polarity: c.Polarity, Indices: ids, Keywords: labels(rs, fs, ids)})
		}
		slices.SortFunc(topics, func(a, b TopicCluster) int {
			return cmp.Or(cmp.Compare(len(b.Indices), len(a.Indices)), compareRef(rs[a.Indices[0]].Ref, rs[b.Indices[0]].Ref))
		})
	}
	return topics
}
