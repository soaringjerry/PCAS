package persona

import (
	"cmp"
	"slices"
	"unicode/utf8"
)

// Keep a fixed order for assigning evidence numbers, independent of map order.
var facetNames = []string{"identityAndTrajectory", "valuesAndWorldview", "aestheticsAndTastes", "ambitionsAndProjects", "relationshipsAndIntimacy", "silentAttentionX"}

// Include isolated biographical statements even when they do not recur often
// enough to form a motif. Sample one per topic before revisiting a topic.
func facetSamples(rs []ObservationRecord, fs []features, cs []TopicCluster) map[string][]int {
	topics := make([]int, len(rs))
	for j, c := range cs {
		for _, i := range c.Indices {
			topics[i] = j + 1
		}
	}
	samples := map[string][]int{}
	add := func(name string, i int) { samples[name] = append(samples[name], i) }
	for i := range rs {
		r := &rs[i]
		if !eligible(r.Ref) || utf8.RuneCountInString(r.Text) < 18 {
			continue
		}
		if silent(r) {
			add("silentAttentionX", i)
			continue
		}
		if !direct(r) {
			continue
		}
		switch r.Category {
		case "identity":
			add("identityAndTrajectory", i)
		case "opinion":
			add("valuesAndWorldview", i)
		case "taste":
			add("aestheticsAndTastes", i)
		case "goal", "progress":
			add("ambitionsAndProjects", i)
		}
		if social(r) {
			add("relationshipsAndIntimacy", i)
		}
	}
	for name, ids := range samples {
		slices.SortFunc(ids, func(i, j int) int {
			return cmp.Or(cmp.Compare(len(fs[j].words), len(fs[i].words)), rs[j].At.Compare(rs[i].At), compareRef(rs[i].Ref, rs[j].Ref))
		})
		seen := map[int]bool{}
		var first, more []int
		for _, i := range ids {
			if seen[topics[i]] {
				more = append(more, i)
				continue
			}
			first = append(first, i)
			seen[topics[i]] = true
		}
		samples[name] = append(first, more...)
	}
	return samples
}
