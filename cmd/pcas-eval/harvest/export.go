package harvest

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"

	"github.com/soaringjerry/PCAS/cmd/pcas-eval/doing"
	"github.com/soaringjerry/PCAS/cmd/pcas-eval/evalfile"
	"github.com/soaringjerry/PCAS/internal/modelcall"
)

func lines(path string, read func([]byte) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(nil, 32<<20)
	for i := 1; scanner.Scan(); i++ {
		if err := read(scanner.Bytes()); err != nil {
			return fmt.Errorf("line %d: %w", i, err)
		}
	}
	return scanner.Err()
}

// A conversation and all its recorded sessions form a single component,
// even if some calls have only one of the two identifiers.
type components map[string]string

func (g components) root(id string) string {
	if g[id] == "" {
		g[id] = id
	}
	for id != g[id] {
		g[id] = g[g[id]]
		id = g[id]
	}
	return id
}

func (g components) link(c, s string) string {
	if c == "" {
		return g.root("session/" + s)
	}
	a := g.root("conversation/" + c)
	if s == "" {
		return a
	}
	b := g.root("session/" + s)
	g[max(a, b)] = min(a, b)
	return min(a, b)
}

func selectBest(samples []Sample, tracks []string, limit int) []Sample {
	slices.SortStableFunc(samples, func(a, b Sample) int {
		if a.Metadata.Quality != b.Metadata.Quality {
			return cmp.Compare(b.Metadata.Quality, a.Metadata.Quality)
		}
		return cmp.Compare(a.Metadata.Hash, b.Metadata.Hash)
	})
	seen := map[string]bool{}
	byTrack := map[string][]Sample{}
	for _, s := range samples {
		if !seen[s.Metadata.Hash] {
			seen[s.Metadata.Hash] = true
			byTrack[s.Metadata.Task] = append(byTrack[s.Metadata.Task], s)
		}
	}
	var result []Sample
	for i := 0; len(result) < limit; i++ {
		before := len(result)
		for _, k := range tracks {
			if bucket := byTrack[k]; i < len(bucket) && len(result) < limit {
				result = append(result, bucket[i])
			}
		}
		if len(result) == before {
			break
		}
	}
	return result
}

// Minimize the sum of normalized per-track deviations from ten percent.
// Whole groups are indivisible. Never force a split through a conversation.
func split(samples []Sample) (train, val []Sample) {
	totals := map[string]int{}
	groups := map[string]map[string]int{}
	for _, s := range samples {
		m := s.Metadata
		totals[m.Task]++
		if groups[m.Group] == nil {
			groups[m.Group] = map[string]int{}
		}
		groups[m.Group][m.Task]++
	}
	ids := slices.Sorted(maps.Keys(groups))
	counts := map[string]int{}
	validation := map[string]bool{}
	for len(ids) > 1 {
		best, gain := "", 0.0
		for _, id := range ids {
			if validation[id] {
				continue
			}
			delta := 0.0
			for _, task := range Tracks {
				total, n := totals[task], groups[id][task]
				if n == 0 {
					continue
				}
				target := math.Round(float64(total) * 0.1)
				old := float64(counts[task]) - target
				delta += (math.Abs(old) - math.Abs(old+float64(n))) / float64(total)
			}
			// If every group exceeds the target, use the closest one.
			if delta > gain || len(validation) == 0 && best == "" {
				gain, best = delta, id
			}
		}
		if best == "" || len(validation) == len(ids)-1 {
			break
		}
		validation[best] = true
		for k, n := range groups[best] {
			counts[k] += n
		}
	}
	for _, s := range samples {
		if validation[s.Metadata.Group] {
			val = append(val, s)
		} else {
			train = append(train, s)
		}
	}
	return train, val
}

type agreement struct {
	Compared        int     `json:"compared"`
	Fallbacks       int     `json:"fallbacks"`
	MeanKeepOverlap float64 `json:"mean_keep_overlap_pct"`
	OpenMatches     int     `json:"open_matches"`
}

type shadowStats map[string]map[string]*agreement

func (shadow shadowStats) observe(t Trace) {
	if j := t.Prompt.JEV; j != nil && j.Shadow != nil && t.eligible() {
		v := j.Shadow
		if shadow[v.Provider] == nil {
			shadow[v.Provider] = map[string]*agreement{}
		}
		if shadow[v.Provider][v.Model] == nil {
			shadow[v.Provider][v.Model] = new(agreement)
		}
		a := shadow[v.Provider][v.Model]
		if v.Fallback != "" || j.Fallback != "" {
			a.Fallbacks++
		} else {
			a.Compared++
			a.MeanKeepOverlap += (v.KeepOverlapPct - a.MeanKeepOverlap) / float64(a.Compared)
			if v.OpenMatch {
				a.OpenMatches++
			}
		}
	}
}

type stats struct {
	Train         int     `json:"train"`
	Val           int     `json:"val"`
	Positive      int     `json:"positive"`
	Negative      int     `json:"negative"`
	PositiveRatio float64 `json:"positive_ratio"`
	NegativeRatio float64 `json:"negative_ratio"`
}

func Export(path, judge, out string, tracks []string, minimum, maximum int) error {
	return ExportSources(path, nil, judge, out, tracks, minimum, maximum)
}

// Source streams database records through the same filter and split as JSONL.
type Source func(emit func(Trace)) error

func ExportSources(path string, db Source, judge, out string, tracks []string, minimum, maximum int) error {
	if minimum < 1 || maximum < minimum || maximum > 1500 {
		return fmt.Errorf("require 1 <= min-samples <= max-samples <= 1500")
	}
	var passed map[string]bool
	if judge != "" {
		passed = map[string]bool{}
		if err := lines(judge, func(b []byte) error {
			var row struct {
				ID     string `json:"turn_id"`
				Passed *bool  `json:"passed"`
			}
			if err := json.Unmarshal(b, &row); err != nil {
				return err
			}
			if _, ok := passed[row.ID]; ok || row.ID == "" || row.Passed == nil {
				return fmt.Errorf("invalid or duplicate judge score")
			}
			passed[row.ID] = *row.Passed
			return nil
		}); err != nil {
			return err
		}
	}
	groups := components{}
	var samples []Sample
	records := 0
	// Compare eligible observations before deduplication and selection.
	shadow := shadowStats{}
	mode := "jsonl"
	emit := func(t Trace) {
		records++
		group := groups.link(clean(t.Conversation), clean(t.Session))
		shadow.observe(t)
		for _, s := range Filter(t, tracks, passed) {
			s.Metadata.Group = group
			samples = append(samples, s)
		}
	}
	if db != nil {
		mode = "database_readonly"
		if err := db(emit); err != nil {
			return err
		}
	}
	if path != "" {
		if db != nil {
			mode = "database_readonly+jsonl"
		}
		if err := lines(path, func(b []byte) error {
			var t Trace
			if err := modelcall.DecodeStrict(b, &t); err != nil {
				return fmt.Errorf("invalid recorded trace fields")
			}
			emit(t)
			return nil
		}); err != nil {
			return err
		}
	}
	selected := selectBest(samples, tracks, maximum)
	if len(selected) < minimum {
		return fmt.Errorf("only %d distinct eligible samples from %d traces, minimum %d", len(selected), records, minimum)
	}
	for i := range selected {
		m := &selected[i].Metadata
		m.Group = doing.SHA(groups.root(m.Group))
	}
	train, val := split(selected)
	counts := map[string]*stats{}
	for _, track := range tracks {
		counts[track] = new(stats)
	}
	for _, part := range []struct {
		suffix string
		rows   []Sample
	}{{"_train.jsonl", train}, {"_val.jsonl", val}} {
		var data bytes.Buffer
		for _, s := range part.rows {
			m := s.Metadata
			v := counts[m.Task]
			if part.suffix == "_train.jsonl" {
				v.Train++
			} else {
				v.Val++
			}
			v.Positive += len(m.Positive)
			v.Negative += len(m.Negative)
			if err := json.NewEncoder(&data).Encode(s); err != nil {
				return err
			}
		}
		if err := evalfile.Write(out+part.suffix, data.Bytes()); err != nil {
			return err
		}
	}
	for _, v := range counts {
		if n := v.Positive + v.Negative; n > 0 {
			v.PositiveRatio = float64(v.Positive) / float64(n)
			v.NegativeRatio = float64(v.Negative) / float64(n)
		}
	}
	configs := map[string]string{}
	for _, size := range []string{"7B", "14B"} {
		config := fmt.Sprintf(`base_model: Qwen/Qwen2.5-%s-Instruct
chat_template: tokenizer_default
datasets:
  - path: %q
    type: chat_template
    roles_to_train: ["assistant"]
`, size, out+"_train.jsonl")
		if len(val) > 0 {
			config += fmt.Sprintf("test_datasets:\n  - path: %q\n    type: chat_template\n    roles_to_train: [\"assistant\"]\n", out+"_val.jsonl")
		}
		configs[size] = config + fmt.Sprintf(`val_set_size: 0
adapter: lora
lora_r: 16
lora_alpha: 32
lora_target_linear: true
sequence_len: 8192
micro_batch_size: 1
gradient_accumulation_steps: 8
num_epochs: 2
learning_rate: 0.0001
optimizer: adamw_torch
lr_scheduler: cosine
gradient_checkpointing: true
bf16: auto
output_dir: %q
`, out+"-"+size+"-lora")
	}
	return evalfile.JSON(out+"_manifest.json", map[string]any{"source_mode": mode, "jev_shadow": shadow, "records": records, "eligible_before_dedup": len(samples), "selected": len(selected), "train": len(train), "val": len(val), "tracks": counts, "axolotl_yaml": configs})
}
