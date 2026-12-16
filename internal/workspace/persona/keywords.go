package persona

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
)

type features struct {
	vector   []float32
	words    []string
	entities []string
	polarity Polarity
}

// Remove connector phrases before SearchTokens splits them into CJK bigrams.
var connectorBoilerplate = strings.NewReplacer(
	"点赞", " ", "收藏", " ", "公开推文", " ", "推文", " ", "转推", " ",
	"主题", " ", "发件人", " ", "发件", " ", "收件人", " ", "收件", " ", "件人", " ",
	"时间", " ", "邮件", " ", "通知", " ", "我", " ",
	"原作者", " ", "发布时间", " ", "关联原帖", " ", "媒体", " ",
)

func keywords(title, text string) []string {
	if strings.HasPrefix(title, "X ") {
		if header, body, ok := strings.Cut(title, "): "); ok && strings.Contains(header, "(@") {
			title = body
		}
	}
	if strings.HasPrefix(text, "【X ") {
		if header, body, ok := strings.Cut(text, "】"); ok && strings.Contains(header, "原作者 @") {
			text = body
		}
	}
	tokens := memory.SearchTokens(connectorBoilerplate.Replace(clip(title, 80) + " " + clip(text, 160)))
	out := make([]string, 0, min(16, len(tokens)*2))
	prev := ""
	for _, w := range tokens {
		if utf8.RuneCountInString(w) < 2 {
			prev = ""
			continue
		}
		switch w {
		case "your", "from", "subject", "http", "https", "www", "com", "org", "net", "status",
			"the", "and", "or", "for", "in", "at", "is", "to", "of", "an", "on", "it", "are", "my", "not", "like", "love", "prefer", "enjoy", "hate", "avoid", "want", "plan", "dislike", "喜欢", "讨厌", "偏好", "热爱", "计划", "决定", "我想", "我爱", "我的", "我喜", "我讨", "我不", "一个", "这个", "的是", "今天", "打算", "准备":
			prev = ""
			continue
		}
		if w[0] < '0' || w[0] > '9' {
			out = append(out, clip(w, 24))
			if w[0] < utf8.RuneSelf {
				if prev != "" {
					out = append(out, clip(prev+" "+w, 32))
				}
				prev = w
			} else {
				prev = ""
			}
		}
		if len(out) >= 16 {
			break
		}
	}
	return out
}

type caption struct{ title, text, nature, category string }
type wording struct {
	words    []string
	polarity Polarity
}

func describe(records []ObservationRecord, active string) []features {
	vectors := centered(records, active, true)
	out := make([]features, len(records))
	const batchSize = 512
	batches := (len(records) + batchSize - 1) / batchSize
	parallelRows(batches, batchSize*64, func(batch int) {
		cache := make(map[caption]wording)
		for i := batch * batchSize; i < min(len(records), (batch+1)*batchSize); i++ {
			r := &records[i]
			key := caption{r.Title, r.Text, r.Nature, r.Category}
			w, ok := cache[key]
			if !ok {
				w.words = keywords(r.Title, r.Text)
				w.polarity = DetectPolarity(r.Title+" "+r.Text, r.Nature, r.Category)
				cache[key] = w
			}
			p := cmp.Or(r.Polarity, w.polarity)
			if p != PolarityPositive && p != PolarityNegative {
				p = PolarityNeutral
			}
			f := features{vector: vectors[i], words: w.words, polarity: p}
			for _, e := range r.Entities {
				if v := cmp.Or(e.ID, strings.ToLower(e.Name)); v != "" {
					f.entities = append(f.entities, e.Kind+"\x00"+v)
				}
			}
			out[i] = f
		}
	})
	return out
}

func overlap(a, b []string) int {
	n := 0
	for _, v := range a {
		if slices.Contains(b, v) {
			n++
		}
	}
	return n
}

// Polarity is enforced by the caller. Only the contrast ledger compares
// topics across polarity buckets.
func affinity(a, b *features) float32 {
	var score float32
	if len(a.vector) > 0 && len(b.vector) > 0 {
		score = cosine(a.vector, b.vector)
	} else if n := len(a.words) + len(b.words); n != 0 {
		score = float32(2*overlap(a.words, b.words)) / float32(n)
	}
	if overlap(a.entities, b.entities) > 0 {
		if len(a.vector) == 0 && len(b.vector) == 0 && len(a.words)+len(b.words) == 0 {
			return 1
		}
		score += 0.55
	}
	return score
}

func labels(records []ObservationRecord, fs []features, indices []int) []string {
	top := topKeywords(keywordCounts(records, fs, indices))
	if len(top) == 0 {
		r := &records[indices[0]]
		if r.Connector == "x" {
			return []string{cmp.Or(r.SubKind, modality(r.Modality))}
		}
		top = append(top, clip(cmp.Or(r.Title, r.Text, r.SubKind, modality(r.Modality)), 24))
	}
	return top
}

func keywordCounts(records []ObservationRecord, fs []features, indices []int) map[string]int {
	counts := map[string]int{}
	for _, i := range indices {
		for _, s := range fs[i].words {
			counts[s]++
		}
		for _, e := range records[i].Entities {
			if e.Name != "" {
				counts[clip(e.Name, 24)] += 2
			}
		}
	}
	return counts
}

func topKeywords(counts map[string]int) []string {
	top := make([]string, 0, 5)
	for s, n := range counts {
		pos := 0
		for pos < len(top) && (counts[top[pos]] > n || counts[top[pos]] == n && top[pos] < s) {
			pos++
		}
		if pos < 4 {
			top = slices.Insert(top, pos, s)
			top = top[:min(len(top), 4)]
		}
	}
	return top
}
