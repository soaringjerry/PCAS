package bench

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/soaringjerry/PCAS/cmd/pcas-eval/evalfile"
	"github.com/soaringjerry/PCAS/cmd/pcas-eval/harvest"
)

type Metric struct {
	P95LatencyMS int64    `json:"p95_latency_ms"`
	Model        string   `json:"model"`
	Arm          string   `json:"arm"`
	Category     string   `json:"category"`
	N            int      `json:"count"`
	Correct      int      `json:"correct"`
	Accuracy     float64  `json:"accuracy_pct"`
	Prompt       float64  `json:"mean_prompt_tokens"`
	Cost         float64  `json:"usd_per_100"`
	Reduction    *float64 `json:"jev_prompt_reduction_pct,omitempty"`
	Frontier     bool     `json:"pareto,omitempty"`
}

type group struct{ model, arm, category string }

func summarize(cells []Cell) []Metric {
	groups := map[group]*Metric{}
	times := map[group][]int64{}
	var rows []Metric
	for _, c := range cells {
		for _, category := range slices.Compact([]string{"", c.Category}) {
			k := group{c.Model, c.Arm, category}
			if groups[k] == nil {
				groups[k] = &Metric{Model: c.Model, Arm: c.Arm, Category: category}
			}
			m := groups[k]
			times[k] = append(times[k], c.LatencyMS)
			m.N++
			if c.Passed {
				m.Correct++
			}
			m.Prompt += float64(c.Prompt)
			m.Cost += c.AnswerUSD + c.RetrievalUSD
		}
	}
	for k, m := range groups {
		slices.Sort(times[k])
		// Nearest rank, ceil(0.95*N) minus one for zero-based indexing.
		m.P95LatencyMS = times[k][m.N-1-m.N/20]
		m.Prompt /= float64(m.N)
		m.Cost *= 100 / float64(m.N)
		m.Accuracy = 100 * float64(m.Correct) / float64(m.N)
	}
	for _, m := range groups {
		if b := groups[group{m.Model, Current, m.Category}]; m.Arm == Sieve && b != nil && b.Prompt > 0 {
			v := 100 * (1 - m.Prompt/b.Prompt)
			m.Reduction = &v
		}
		if m.Category == "" {
			m.Frontier = true
			for _, other := range groups {
				if other.Category == "" && other.Cost <= m.Cost && other.Accuracy >= m.Accuracy && (other.Cost < m.Cost || other.Accuracy > m.Accuracy) {
					m.Frontier = false
					break
				}
			}
		}
		rows = append(rows, *m)
	}
	slices.SortFunc(rows, func(a, b Metric) int {
		if a.Model != b.Model {
			return strings.Compare(a.Model, b.Model)
		}
		if a.Arm != b.Arm {
			return slices.Index(Arms, a.Arm) - slices.Index(Arms, b.Arm)
		}
		return strings.Compare(a.Category, b.Category)
	})
	return rows
}

func (r Run) Report(out string) error {
	questions := map[string]bool{}
	var untuned []Cell
	for _, c := range r.Cells {
		questions[c.Question] = true
		if len(r.TuneIDs) > 0 && !r.TuneIDs[c.Question] {
			untuned = append(untuned, c)
		}
	}
	if err := ValidateTuning(r.TuneIDs, questions); err != nil {
		return err
	}
	metrics := summarize(r.Cells)
	report := map[string]any{"reader": r.Reader, "embedding": r.Embedding, "top_k": r.TopK, "judge": r.Judge, "seed": r.Seed, "batch": r.Batch, "prices": r.Prices, "metrics": metrics, "question_count": len(questions)}
	var md strings.Builder
	fmt.Fprintf(&md, "# Memory benchmark\n\nJudge `%s` · seed %d · batch %t\n\n", r.Judge, r.Seed, r.Batch)
	md.WriteString("Cost includes retrieval, the evidence reader and generation per 100 queries. It excludes ingestion and judging. JEV reduction compares answer prompts with L4 without JEV.\n\n")
	var buf, log, traces bytes.Buffer
	w := csv.NewWriter(&buf)
	headings := []string{"Model", "Arm", "Category", "N", "Correct", "Accuracy (%)", "Mean prompt tokens", "JEV reduction (%)", "USD / 100", "Pareto", "P95 latency (ms)"}
	if err := metricTable(&md, w, "All Questions", len(questions), metrics, headings); err != nil {
		return err
	}
	if len(r.TuneIDs) > 0 {
		holdout := summarize(untuned)
		report["holdout"] = map[string]any{"question_count": len(questions) - len(r.TuneIDs), "metrics": holdout}
		if err := metricTable(&md, nil, "Untuned Holdout Set", len(questions)-len(r.TuneIDs), holdout, headings); err != nil {
			return err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return err
	}
	type timedScore struct {
		Score
		LatencyMS int64 `json:"latency_ms"`
	}
	scores := make([]timedScore, len(r.Cells))
	for i, c := range r.Cells {
		scores[i] = timedScore{c.Score, c.LatencyMS}
		if r.RecordJEV && c.JEV != nil && c.Arm == Sieve {
			// The opt-in covers benchmark histories only. Never claim that an
			// evaluation was a production turn or an owner-confirmed label.
			trace := harvest.Trace{Turn: c.ID, Session: c.History, Function: "benchmark", Stage: "reader:jev", Outcome: "returned", Application: "applied", Cost: c.RetrievalUSD + c.AnswerUSD, Complete: true, Exclusions: []string{}, Lineage: []harvest.Reference{{ID: c.History, Connector: "benchmark"}}}
			trace.Prompt.JEV = c.JEV
			if err := json.NewEncoder(&traces).Encode(trace); err != nil {
				return err
			}
		}
		if err := json.NewEncoder(&log).Encode(scores[i]); err != nil {
			return err
		}
	}
	if r.RecordJEV {
		if err := evalfile.Write(out+"_jev.jsonl", traces.Bytes()); err != nil {
			return err
		}
	}
	for _, file := range []struct {
		suffix string
		body   []byte
	}{
		{".csv", buf.Bytes()}, {".md", []byte(md.String())}, {"_scores.jsonl", log.Bytes()},
		{"_jev_efficiency.svg", efficiency(metrics, r.Batch)}, {"_ablation_ladder.svg", ladder(metrics)}, {"_pareto_cost_accuracy.svg", pareto(metrics)},
	} {
		if err := evalfile.Write(out+file.suffix, file.body); err != nil {
			return err
		}
	}
	report["scores"] = scores
	return evalfile.JSON(out+".json", report)
}

func canvas(w, h int, title string) *strings.Builder {
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" font-family="Arial,sans-serif" font-size="16" fill="#132d48"><rect width="100%%" height="100%%" fill="white"/><text x="32" y="44" font-size="26" font-weight="bold">%s</text>`, w, h, title)
	return &b
}

func ladder(rows []Metric) []byte {
	groups := map[group]Metric{}
	models, categories := map[string]bool{}, map[string]bool{}
	for _, m := range rows {
		groups[group{m.Model, m.Arm, m.Category}] = m
		models[m.Model] = true
		categories[m.Category] = true
	}
	b := canvas(1220, 97+len(models)*(102+36*len(categories)), "4-Layer Memory Ablation Ladder")
	b.WriteString(`<text x="32" y="74">Answer accuracy (%) · Darker cells indicate higher accuracy</text>`)
	y := 118
	for _, model := range slices.Sorted(maps.Keys(models)) {
		fmt.Fprintf(b, `<text x="32" y="%d" font-weight="bold">%s</text>`, y, html.EscapeString(model))
		y += 30
		for i, label := range []string{"L1 · Raw", "L2 · Claims", "L3 · Hybrid", "L4 · State", "L4 · State + JEV"} {
			fmt.Fprintf(b, `<text x="%d" y="%d" text-anchor="middle">%s</text>`, 357+i*182, y, label)
		}
		for _, cat := range slices.Sorted(maps.Keys(categories)) {
			y += 36
			label := cat
			if label == "" {
				label = "Overall"
			}
			fmt.Fprintf(b, `<text x="32" y="%d">%s</text>`, y, html.EscapeString(label))
			for i, arm := range Arms {
				m, ok := groups[group{model, arm, cat}]
				if !ok {
					continue
				}
				ink := "#132d48"
				if m.Accuracy >= 54 {
					ink = "white"
				}
				fmt.Fprintf(b, `<rect x="%d" y="%d" width="178" height="32" rx="4" fill="#005666" fill-opacity="%.3f"/><text x="%d" y="%d" text-anchor="middle" fill="%s">%.1f%%</text>`, 268+182*i, y-22, .08+.0092*m.Accuracy, 357+182*i, y, ink, m.Accuracy)
			}
		}
		y += 32
		if v := groups[group{model, Sieve, ""}].Reduction; v != nil {
			fmt.Fprintf(b, `<text x="268" y="%d">JEV answer prompt reduction vs L4 without JEV · %.1f%%</text>`, y, *v)
		}
		y += 40
	}
	return []byte(b.String() + "</svg>")
}

func pareto(rows []Metric) []byte {
	var points []Metric
	var high float64
	for _, m := range rows {
		if m.Category == "" {
			points = append(points, m)
			high = max(high, m.Cost)
		}
	}
	if high == 0 {
		high = 1
	}
	slices.SortStableFunc(points, func(a, b Metric) int {
		if a.Cost < b.Cost {
			return -1
		}
		if a.Cost > b.Cost {
			return 1
		}
		return 0
	})
	b := canvas(1440, max(630, 150+28*len(points)), "Cheap Small Model + PCAS vs Frontier Raw Context")
	b.WriteString(`<text x="32" y="80">Accuracy (%)</text><text x="819" y="80">● Pareto frontier     ○ Dominated</text><text x="348" y="597">Cost per 100 queries (USD)</text>`)
	for i := 0; i <= 5; i++ {
		y := 520 - 80*i
		fmt.Fprintf(b, `<path d="M90 %d h650" stroke="#cedbe3"/><text x="72" y="%d" text-anchor="end">%d</text><text x="%d" y="553" text-anchor="middle">%.4g</text>`, y, y+5, i*20, 90+i*130, high*float64(i)/5)
	}
	var path, marks strings.Builder
	for i, m := range points {
		x, y := 90+650*m.Cost/high, 520-4*m.Accuracy
		color := "#9a4816"
		if m.Frontier {
			color = "#006c6a"
			fmt.Fprintf(&path, "%.2f,%.2f ", x, y)
		}
		label := html.EscapeString(m.Model + " / " + m.Arm)
		fmt.Fprintf(&marks, `<circle cx="%.2f" cy="%.2f" r="11" fill="%s"><title>%s</title></circle><text x="%.2f" y="%.2f" font-size="12" text-anchor="middle" fill="white">%d</text>`, x, y, color, label, x, y+4, i+1)
		symbol := "○"
		if m.Frontier {
			symbol = "●"
		}
		fmt.Fprintf(b, `<text x="819" y="%d" fill="%s">%s %d. %s · %.1f%% · $%.4g</text>`, 119+28*i, color, symbol, i+1, label, m.Accuracy, m.Cost)
	}
	fmt.Fprintf(b, `<polyline points="%s" stroke="#006c6a" stroke-width="3" fill="none"/>%s</svg>`, path.String(), marks.String())
	return []byte(b.String())
}

func metricTable(md *strings.Builder, w *csv.Writer, title string, n int, metrics []Metric, headings []string) error {
	fmt.Fprintf(md, "## %s (%d)\n\n", title, n)
	fmt.Fprintf(md, "| %s |\n|%s\n", strings.Join(headings, " | "), strings.Repeat("---|", len(headings)))
	if w != nil {
		if err := w.Write(headings); err != nil {
			return err
		}
	}
	for _, m := range metrics {
		category := m.Category
		if category == "" {
			category = "Overall"
		}
		reduction := ""
		if m.Reduction != nil {
			reduction = fmt.Sprintf("%.2f", *m.Reduction)
		}
		frontier := ""
		if m.Frontier {
			frontier = "yes"
		}
		fields := []string{m.Model, m.Arm, category, strconv.Itoa(m.N), strconv.Itoa(m.Correct), fmt.Sprintf("%.2f", m.Accuracy), fmt.Sprintf("%.1f", m.Prompt), reduction, fmt.Sprintf("%.8f", m.Cost), frontier, strconv.FormatInt(m.P95LatencyMS, 10)}
		if w != nil {
			if err := w.Write(fields); err != nil {
				return err
			}
		}
		fmt.Fprintf(md, "| %s |\n", strings.Join(fields, " | "))
	}

	md.WriteByte('\n')
	return nil
}

// Each column uses one scale across all models. Missing arms have no bars.
func efficiency(rows []Metric, batch bool) []byte {
	pairs := map[string]map[string]Metric{}
	limits := [3]float64{1, 1, 100}
	for _, m := range rows {
		if m.Category != "" || (m.Arm != Current && m.Arm != Sieve) {
			continue
		}
		if pairs[m.Model] == nil {
			pairs[m.Model] = map[string]Metric{}
		}
		pairs[m.Model][m.Arm] = m
		limits[0] = max(limits[0], m.Prompt)
		limits[1] = max(limits[1], float64(m.P95LatencyMS))
	}
	b := canvas(1120, max(180, 124+116*len(pairs)), "JEV efficiency · L4 current state")
	note := "Latency includes recall, evidence review and answer generation."
	if batch {
		note = "Batch latency is unavailable. Zero indicates an unmeasured value."
	}
	if len(pairs) == 0 {
		note = "No L4 arms in this run."
	}
	fmt.Fprintf(b, `<text x="32" y="75">%s</text>`, note)
	for i, title := range []string{"Mean Prompt Tokens", "P95 Latency (ms)", "Accuracy (%)"} {
		fmt.Fprintf(b, `<text x="%d" y="110" font-weight="bold">%s</text>`, 165+i*315, title)
	}
	for i, model := range slices.Sorted(maps.Keys(pairs)) {
		y := 145 + i*116
		fmt.Fprintf(b, `<rect x="20" y="%d" width="1080" height="106" rx="8" fill="#f2f6fa"/><text x="32" y="%d" font-weight="bold">%s</text>`, y-23, y, html.EscapeString(model))
		for j, arm := range []string{Current, Sieve} {
			m, ok := pairs[model][arm]
			if !ok {
				continue
			}
			row := y + 31 + j*31
			color := []string{"#526984", "#00776d"}[j]
			fmt.Fprintf(b, `<g fill="%s"><title>%s</title><text x="32" y="%d">JEV %s</text>`, color, arm, row, []string{"Off", "On"}[j])
			labels := []string{fmt.Sprintf("%.1f", m.Prompt), strconv.FormatInt(m.P95LatencyMS, 10), fmt.Sprintf("%.1f%%", m.Accuracy)}
			for k, value := range []float64{m.Prompt, float64(m.P95LatencyMS), m.Accuracy} {
				x := 165 + k*315
				fmt.Fprintf(b, `<rect x="%d" y="%d" width="%.2f" height="16" rx="3"/><text x="%d" y="%d" text-anchor="end">%s</text>`, x, row-14, 202*value/limits[k], x+284, row, labels[k])
			}
			b.WriteString("</g>")
		}
	}
	return []byte(b.String() + "</svg>")
}
