package bench

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestHoldoutRecomputesBothArmsByQuestionAndNearestRankLatency(t *testing.T) {
	dir := t.TempDir()
	sample := dir + "/sample"
	var r Run
	for i := 1; i <= 20; i++ {
		for _, a := range []string{Current, Sieve} {
			r.Cells = append(r.Cells, Cell{Score: Score{Question: fmt.Sprint(i), Model: "M<&", Arm: a, Category: "who", Passed: i != 20, Prompt: 100}, LatencyMS: int64(i)})
		}
	}
	if err := (Run{Cells: r.Cells[38:]}).Report(sample); err != nil {
		t.Fatal(err)
	}
	ids, err := TuningIDs(sample+".json", "")
	if err != nil || len(ids) != 1 || !ids["20"] {
		t.Fatal(ids, err)
	}
	r.TuneIDs = ids
	out := dir + "/all"
	if err := r.Report(out); err != nil {
		t.Fatal(err)
	}
	var report struct {
		Metrics []Metric
		Holdout struct{ Metrics []Metric }
	}
	if err := json.Unmarshal(fileBytes(t, out+".json"), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Metrics) != 4 || len(report.Holdout.Metrics) != 4 {
		t.Fatal(report)
	}
	for i, m := range report.Metrics {
		h := report.Holdout.Metrics[i]
		if m.N != 20 || m.Accuracy != 95 || m.P95LatencyMS != 19 || h.N != 19 || h.Accuracy != 100 || h.P95LatencyMS != 19 {
			t.Fatal(m, h)
		}
	}
	md := string(fileBytes(t, out+".md"))
	if !strings.Contains(md, "All Questions (20)") || !strings.Contains(md, "Untuned Holdout Set (19)") {
		t.Fatal(md)
	}
	svg := fileBytes(t, out+"_jev_efficiency.svg")
	var root struct{ XMLName xml.Name }
	if err := xml.Unmarshal(svg, &root); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{Current, Sieve, "P95 Latency (ms)", "Mean Prompt Tokens", "Accuracy (%)", "M&lt;&amp;"} {
		if !strings.Contains(string(svg), label) {
			t.Fatal(label)
		}
	}
}

func TestTuningListsRejectMissingQuestionsAndEmptyHoldouts(t *testing.T) {
	path := t.TempDir() + "/ids"
	if err := os.WriteFile(path, []byte("one\ntwo\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, list := range []string{path, "one,two"} {
		ids, err := TuningIDs("", list)
		if err != nil || !ids["one"] || !ids["two"] || ValidateTuning(ids, ids) == nil || ValidateTuning(ids, map[string]bool{"one": true}) == nil {
			t.Fatal(ids, err)
		}
	}
}
