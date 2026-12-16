package persona

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

type DecisionFingerprint struct {
	CompletionRatio    float64 `json:"completionRatio"`
	DeadlineBurstiness float64 `json:"deadlineBurstiness"`
	UndoRatio          float64 `json:"undoRatio"`
	LateNightActions   int     `json:"lateNightActions"`
	UndoCount          int     `json:"undoCount"`
}

func fingerprint(ds Dataset) DecisionFingerprint {
	done, due, burst, total := 0, 0, 0, 0
	for _, w := range ds.WorkItems {
		if w.Status == "dropped" || w.Status == "canceled" {
			continue
		}
		total++
		if w.Status != "done" {
			continue
		}
		done++
		if w.CompletedAt != nil && w.DueAt != nil {
			due++
			// Fraction of dated completions in the last 24 hours before the deadline.
			if left := w.DueAt.Sub(*w.CompletedAt); left >= 0 && left <= 24*time.Hour {
				burst++
			}
		}
	}
	a := ds.ActionStats
	return DecisionFingerprint{ratio(done, total), ratio(burst, due), ratio(a.UndoCount, a.TotalActions), a.LateNightActions, a.UndoCount}
}

type ContrastSignal struct {
	Kind       string   `json:"kind"`
	Keywords   []string `json:"keywords"`
	Stated     int      `json:"stated"`
	Aversions  int      `json:"aversions"`
	Intentions int      `json:"intentions"`
	Revealed   int      `json:"revealed"`
	Completed  int      `json:"completed"`
	Stale      int      `json:"stale"`
	Undos      int      `json:"undos"`
	Grounding
}

type account struct {
	ContrastSignal
	days            map[int]bool
	threads         map[string]bool
	anchor          int
	claims, actions []int
}

type ledger struct {
	accounts        []*account
	dayTasks        []int
	projects, terms map[string]int
	loc             *time.Location
}

func (a *account) flag(t time.Time) {
	if !t.IsZero() {
		a.days[day(t)] = true
	}
}

func paid(r *ObservationRecord) bool {
	if channel(r) != "mail" {
		return false
	}
	text := strings.ToLower(r.Title + " " + r.Text)
	if containsAny(text, "未付款", "待支付", "unpaid", "payment due", "payment failed") {
		return false
	}
	return r.SubKind == "receipt" || r.SubKind == "paid" || containsAny(text, "已付款", "支付成功", "收据", "payment received", "paid invoice", "receipt") ||
		(r.SubKind == "bill" || r.SubKind == "billing") && strings.Contains(text, "paid")
}

func (a *account) observe(r *ObservationRecord, i int, p Polarity, loc *time.Location) {
	if direct(r) {
		intent := r.Nature == "intention" || r.Nature == "plan" || r.Category == "goal"
		if intent || r.Nature == "preference" || r.Category == "identity" || r.Category == "taste" || p == PolarityNegative {
			a.Stated++
			a.claims = append(a.claims, i)
			if p == PolarityNegative {
				a.Aversions++
			} else if intent {
				a.Intentions++
				a.flag(r.At.In(loc))
			}
		}
	}
	deep := r.ConversationTurns >= 8 && (r.SpeakerRole == "" || r.SpeakerRole == "owner") && !silent(r)
	if deep && r.ConversationID != "" {
		deep = !a.threads[r.ConversationID]
		a.threads[r.ConversationID] = true
	}
	if silent(r) || deep || paid(r) {
		a.Revealed++
		a.actions = append(a.actions, i)
	}
	if r.SubKind == "undo" && (r.SpeakerRole == "" || r.SpeakerRole == "owner") {
		a.Undos++
	}
}

// Keep polarity-specific motifs intact. Join their ledgers only for a
// shared topic anchor, similar wording or strongly aligned medoids.
func newLedger(cs []TopicCluster, fs []features, rs []ObservationRecord, loc *time.Location) ledger {
	l := ledger{accounts: make([]*account, len(cs)), dayTasks: make([]int, len(cs)), terms: map[string]int{}, projects: map[string]int{}, loc: loc}
	anchors := map[string]int{}
	for j, c := range cs {
		f := &fs[c.Indices[0]]
		var a *account
		for _, key := range f.entities {
			if strings.HasPrefix(key, "person\x00") {
				continue
			}
			if k, ok := anchors[key]; ok {
				a = l.accounts[k]
				break
			}
		}
		if a == nil {
			best := float32(0.59)
			for k := range min(j, 48) {
				if cs[k].Polarity == c.Polarity {
					continue
				}
				g := &fs[cs[k].Indices[0]]
				score := float32(2*overlap(f.words, g.words)) / float32(max(1, len(f.words)+len(g.words)))
				if len(f.vector) > 0 && len(g.vector) > 0 {
					score = max(score, cosine(f.vector, g.vector))
				}
				if score > best {
					a, best = l.accounts[k], score
				}
			}
		}
		if a == nil {
			a = &account{anchor: c.Indices[0], ContrastSignal: ContrastSignal{Keywords: c.Keywords}, days: map[int]bool{}, threads: map[string]bool{}}
		}
		l.accounts[j] = a
		for _, i := range c.Indices {
			r := &rs[i]
			a.observe(r, i, c.Polarity, loc)
			for _, e := range r.Entities {
				if e.Kind == "project" && e.ID != "" {
					if _, ok := l.projects[e.ID]; !ok {
						l.projects[e.ID] = j
					}
				}
				if e.Name != "" {
					for _, s := range keywords("", e.Name) {
						if _, ok := l.terms[s]; !ok {
							l.terms[s] = j
						}
					}
				}
			}
			for _, s := range fs[i].words {
				if _, ok := l.terms[s]; !ok {
					l.terms[s] = j
				}
			}
			for _, s := range fs[i].entities {
				if _, ok := anchors[s]; !ok {
					anchors[s] = j
				}
			}
		}
	}
	return l
}

func (l ledger) match(title, project string) int {
	if j, ok := l.projects[project]; ok {
		return j
	}
	votes := map[int]int{}
	pick := -1
	for _, s := range keywords(title, "") {
		if j, ok := l.terms[s]; ok {
			votes[j]++
			if pick < 0 || votes[j] > votes[pick] || votes[j] == votes[pick] && j < pick {
				pick = j
			}
		}
	}
	return pick
}

func (l ledger) attach(ds Dataset, w windows) {
	for _, item := range ds.WorkItems {
		j := l.match(item.Title, item.ProjectID)
		if j < 0 {
			continue
		}
		a := l.accounts[j]
		switch item.Status {
		case "done":
			a.Completed++
			a.Revealed++
			if item.CompletedAt != nil {
				h := item.CompletedAt.In(l.loc).Hour()
				if h >= 8 && h < 22 {
					l.dayTasks[j]++
				}
			}
		case "open", "active", "waiting", "doing", "in_progress", "todo":
			t := item.UpdatedAt
			if t.IsZero() {
				t = item.CreatedAt
			}
			if !t.IsZero() && t.Before(w.week) || item.DueAt != nil && item.DueAt.Before(w.now) {
				a.Stale++
				a.flag(item.CreatedAt.In(l.loc))
			}
		}
	}
	for _, s := range ds.ActionStats.RecentUndoExamples {
		if j := l.match(s, ""); j >= 0 {
			l.accounts[j].Undos++
		}
	}
}

func (l ledger) contrasts() []ContrastSignal {
	var out []ContrastSignal
	seen := map[*account]bool{}
	for _, a := range l.accounts {
		if seen[a] {
			continue
		}
		seen[a] = true
		row := a.ContrastSignal
		if len(a.claims) > 0 {
			row.samples = append(row.samples, a.claims[0])
		}
		row.samples = append(row.samples, a.actions[:min(2, len(a.actions))]...)
		if len(a.claims) > 1 {
			row.samples = append(row.samples, a.claims[1])
		}
		if len(row.samples) == 0 {
			row.samples = []int{a.anchor}
		}
		if row.Revealed >= 2 && (row.Stated == 0 || row.Aversions > 0 || row.Revealed >= 4*row.Stated) {
			row.Kind = "implicit_love"
			out = append(out, row)
		}
		if row.Completed == 0 && len(a.days) >= 2 && row.Intentions+row.Stale >= 2 {
			row.Kind = "resistance_gap"
			out = append(out, row)
		}
	}
	slices.SortStableFunc(out, func(a, b ContrastSignal) int {
		return cmp.Compare(b.Revealed+b.Intentions+b.Stale+b.Undos, a.Revealed+a.Intentions+a.Stale+a.Undos)
	})
	return out
}
