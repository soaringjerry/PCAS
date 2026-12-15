package persona

import (
	"cmp"
	"slices"
	"time"
)

// TopicCluster.Indices refers to the original dataset. The medoid comes
// first, followed by the other members in reference order.
type TopicCluster struct {
	Polarity     Polarity
	Keywords     []string
	Indices      []int
	DistinctDays int
	Pinned       bool
}

// ClusterTopics isolates different attitudes before fitting topic medoids.
func ClusterTopics(ds Dataset) []TopicCluster {
	return cluster(ds.Records, describe(ds.Records, ds.ActiveEmbeddingModel), location(ds.Timezone), 0)
}

// A positive limit requests a complete partition for the channel overview.
// Macro analysis instead leaves weak matches unassigned and filters noise.
func cluster(rs []ObservationRecord, fs []features, loc *time.Location, limit int) []TopicCluster {
	order := func(i, j int) int { return compareRef(rs[i].Ref, rs[j].Ref) }
	var buckets [3][]int
	for i, f := range fs {
		b := 0
		if f.polarity == PolarityPositive {
			b = 1
		} else if f.polarity == PolarityNegative {
			b = 2
		}
		buckets[b] = append(buckets[b], i)
	}
	var quota [3]int
	for i, b := range buckets {
		if len(b) == 0 {
			continue
		}
		if !slices.IsSortedFunc(b, order) {
			slices.SortStableFunc(b, order)
		}
		quota[i] = 1
		if limit == 0 {
			quota[i] = min(16, len(b))
		}
	}
	for n := quota[0] + quota[1] + quota[2]; n < limit; n++ {
		pick := -1
		for i, b := range buckets {
			if quota[i] >= len(b) {
				continue
			}
			if pick < 0 || len(b)*quota[pick] > len(buckets[pick])*quota[i] {
				pick = i
			}
		}
		if pick < 0 {
			break
		}
		quota[pick]++
	}
	var result []TopicCluster
	for bi, b := range buckets {
		if len(b) == 0 {
			continue
		}
		seeds := medoids(b, fs, quota[bi])
		groups := make([][]int, len(seeds))
		for j, i := range seeds {
			groups[j] = []int{i}
		}
		chosen := make([]int, len(b))
		parallelRows(len(b), len(seeds)*64, func(k int) {
			i := b[k]
			best := -1
			var high float32 = -2
			for j, s := range seeds {
				if i == s {
					chosen[k] = -1
					return
				}
				score := affinity(&fs[i], &fs[s])
				if score > high {
					best, high = j, score
				}
			}
			if limit == 0 && high < 0.2 {
				best = -2
			}
			chosen[k] = best
		})
		// A rare topic can be absent from the bounded medoid sample. Preserve
		// repeated lexical or entity anchors without forcing them into a seed.
		overflow := map[string]int{}
		for k, j := range chosen {
			if j == -1 {
				continue
			}
			i := b[k]
			if j == -2 {
				key := ""
				if len(fs[i].entities) > 0 {
					key = fs[i].entities[0]
				} else if len(fs[i].words) > 0 {
					key = fs[i].words[0]
				}
				pos, ok := overflow[key]
				if key == "" || !ok {
					pos = len(groups)
					overflow[key] = pos
					groups = append(groups, nil)
				}
				j = pos
			}
			groups[j] = append(groups[j], i)
		}
		for _, g := range groups {
			days := map[int]bool{}
			pinned := false
			if limit == 0 {
				for _, i := range g {
					r := &rs[i]
					if !r.At.IsZero() {
						days[day(r.At.In(loc))] = true
					}
					pinned = pinned || r.Pinned && r.Category == "rule"
				}
				if len(rs) >= 30 && !pinned && len(g) < 3 && len(days) < 2 {
					continue
				}
			}
			result = append(result, TopicCluster{fs[g[0]].polarity, labels(rs, fs, g), g, len(days), pinned})
		}
	}
	sortTopics(rs, result)
	return result
}

func sortTopics(rs []ObservationRecord, topics []TopicCluster) {
	slices.SortFunc(topics, func(a, b TopicCluster) int {
		return cmp.Or(cmp.Compare(len(b.Indices), len(a.Indices)), compareRef(rs[a.Indices[0]].Ref, rs[b.Indices[0]].Ref))
	})
}

// Fit on a deterministic stratified sample in reference order. This bounds
// pairwise work independently of archive size. Every row is then assigned.
func medoids(indices []int, fs []features, k int) []int {
	n := min(len(indices), 96)
	sample := make([]int, n)
	for i := range sample {
		// Vary the position within each stratum. A fixed stride could
		// select only one topic in an interleaved export.
		start, end := i*len(indices)/n, (i+1)*len(indices)/n
		offset := int(uint64(uint32(i)*0x9e3779b9) * uint64(end-start) >> 32)
		sample[i] = indices[start+offset]
	}
	sim := make([]float32, n*n)
	first := 0
	var peak float32 = -1
	for i, a := range sample {
		for j := 0; j <= i; j++ {
			v := affinity(&fs[a], &fs[sample[j]])
			sim[i*n+j], sim[j*n+i] = v, v
		}
	}
	for i := range sample {
		var density float32
		for _, v := range sim[i*n : (i+1)*n] {
			density += max(0, v)
		}
		if density > peak {
			peak, first = density, i
		}
	}
	seeds := []int{first}
	best := slices.Clone(sim[first*n : (first+1)*n])
	for len(seeds) < k {
		next := -1
		for i, v := range best {
			if (next < 0 || v < best[next]) && !slices.Contains(seeds, i) {
				next = i
			}
		}
		if next < 0 || best[next] >= 0.85 {
			break
		}
		seeds = append(seeds, next)
		for i := range best {
			best[i] = max(best[i], sim[next*n+i])
		}
	}
	assignment := make([]int, n)
	for range 4 {
		slices.Sort(seeds)
		for i := range sample {
			pick := 0
			for j, s := range seeds {
				if i == s {
					pick = j
					break
				}
				if sim[i*n+s] > sim[i*n+seeds[pick]] {
					pick = j
				}
			}
			assignment[i] = pick
		}
		next := slices.Clone(seeds)
		totals := make([]float32, len(seeds))
		for i, g := range assignment {
			var sum float32
			for j, h := range assignment {
				if g == h {
					sum += sim[i*n+j]
				}
			}
			if sum > totals[g] {
				totals[g], next[g] = sum, i
			}
		}
		if slices.Equal(next, seeds) {
			break
		}
		seeds = next
	}
	slices.Sort(seeds)
	for i, s := range seeds {
		seeds[i] = sample[s]
	}
	return seeds
}
