package persona

import (
	"math"
	"runtime"
	"slices"
	"sync"
)

type space struct {
	model string
	dim   int
}

func dominant(records []ObservationRecord, active string) space {
	counts := map[space]int{}
	var best space
	for i := range records {
		r := &records[i]
		if len(r.Vector) == 0 || active != "" && r.EmbeddingModel != active {
			continue
		}
		s := space{r.EmbeddingModel, len(r.Vector)}
		counts[s]++
		if counts[s] > counts[best] || counts[s] == counts[best] && (s.model < best.model || s.model == best.model && s.dim < best.dim) {
			best = s
		}
	}
	return best
}

// FilterDominantSpace preserves record positions and non-vector signals.
// Ties prefer the lexicographically first model, then the smaller dimension.
// The returned records share read-only slices with the input.
func FilterDominantSpace(records []ObservationRecord, active string) []ObservationRecord {
	s := dominant(records, active)
	out := slices.Clone(records)
	for i := range out {
		if out[i].EmbeddingModel != s.model || len(out[i].Vector) != s.dim {
			out[i].Vector = nil
		}
	}
	return out
}

// CenterVectorsByBucket returns fresh full-dimensional centered vectors.
// Filter first to specify a preferred model. Zero residuals fall back to words.
func CenterVectorsByBucket(records []ObservationRecord) []ObservationRecord {
	out := slices.Clone(records)
	for i, v := range centered(records, "", false) {
		out[i].Vector = v
	}
	return out
}

type bucket struct{ modality, channel string }
type mean struct {
	sum []float64
	n   int
}

func (m *mean) add(v []float32) {
	for i, x := range v {
		m.sum[i] += float64(x)
	}
	m.n++
}

func (m *mean) finish() {
	if m.n == 0 {
		return
	}
	for i := range m.sum {
		m.sum[i] /= float64(m.n)
	}
}

func centered(records []ObservationRecord, active string, compact bool) [][]float32 {
	s := dominant(records, active)
	vectors := make([][]float32, len(records))
	if s.dim == 0 {
		return vectors
	}
	d := s.dim
	// Linear projection commutes with subtracting the bucket mean. Bound
	// cosine work on large matrices while retaining contributions from all axes.
	if compact && d > 64 && len(records)*d > 512*512 {
		d = 64
	}
	buf := make([]float32, d*len(records))
	parallelRows(len(records), s.dim, func(i int) {
		r := &records[i]
		if r.EmbeddingModel != s.model || len(r.Vector) != s.dim {
			return
		}
		v := buf[i*d : (i+1)*d : (i+1)*d]
		if d == s.dim {
			copy(v, r.Vector)
		} else {
			project(v, r.Vector)
		}
		vectors[i] = v
	})
	global := mean{sum: make([]float64, d)}
	groups := map[bucket]*mean{}
	means := make([]*mean, len(records))
	for i, v := range vectors {
		if v == nil {
			continue
		}
		r := &records[i]
		k := bucket{modality(r.Modality), channel(r)}
		m := groups[k]
		if m == nil {
			m = &mean{sum: make([]float64, d)}
			groups[k] = m
		}
		means[i] = m
		m.add(v)
		global.add(v)
	}
	global.finish()
	for _, m := range groups {
		m.finish()
	}
	for i, v := range vectors {
		if v == nil {
			continue
		}
		m := means[i]
		if m.n < 4 {
			m = &global
		}
		var norm float64
		for j, x := range v {
			y := float64(x) - m.sum[j]
			norm += y * y
			v[j] = float32(y)
		}
		if norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
			vectors[i] = nil
			continue
		}
		inv := 1 / math.Sqrt(norm)
		for j, x := range v {
			v[j] = float32(float64(x) * inv)
		}
	}
	return vectors
}

// Signed feature hashing uses a fixed integer mixer, never process-local
// hash seeds. Each block has a different permutation of the output axes.
func project(dst, src []float32) {
	for block := uint32(1); len(src) > 0; block++ {
		h := block * 0x9e3779b9
		start := int(h >> 26)
		sign := float32(1)
		if h&0x10000 != 0 {
			sign = -1
		}
		width := min(64, len(src))
		split := min(64-start, width)
		fold(dst[start:], src[:split], sign)
		fold(dst, src[split:width], sign)
		src = src[width:]
	}
}

func fold(dst, src []float32, sign float32) {
	dst = dst[:len(src)]
	for i, x := range src {
		dst[i] += x * sign
	}
}

func parallelRows(n, d int, run func(int)) {
	workers := min(4, runtime.GOMAXPROCS(0), n)
	if n*d < 250000 || workers < 2 {
		for i := range n {
			run(i)
		}
		return
	}
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			for i := w * n / workers; i < (w+1)*n/workers; i++ {
				run(i)
			}
		})
	}
	wg.Wait()
}

func cosine(a, b []float32) float32 {
	var dot float32
	for i, x := range a {
		dot += x * b[i]
	}
	return dot
}
