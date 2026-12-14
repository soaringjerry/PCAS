package bench

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/cmd/pcas-eval/evalfile"
	"github.com/soaringjerry/PCAS/cmd/pcas-eval/harvest"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
)

func fileBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func replies(t *testing.T, path string, judge bool) []byte {
	var out []byte
	for _, line := range bytes.Split(bytes.TrimSpace(fileBytes(t, path)), []byte("\n")) {
		var req struct {
			ID          string `json:"custom_id"`
			Method, URL string
			Body        struct {
				Model    string
				Messages []struct{ Content string }
			}
		}
		if err := json.Unmarshal(line, &req); err != nil {
			t.Fatal(err)
		}
		if req.Method != "POST" || req.URL != "/v1/chat/completions" || len(req.Body.Messages) != 2 || req.ID == "" {
			t.Fatal(req)
		}
		prompt := req.Body.Messages[1].Content
		if strings.Contains(prompt, "secret gold") != judge || strings.Contains(prompt, "candidate text") != judge {
			t.Fatal("answer/reference disclosure or missing judge context")
		}
		content := "candidate text"
		if judge {
			content = `{"passed":true}`
		}
		response := fmt.Sprintf(`{"custom_id":%q,"response":{"status_code":200,"body":{"choices":[{"message":{"content":%q}}],"usage":{"prompt_tokens":100,"completion_tokens":10}}}}`+"\n", req.ID, content)
		out = append([]byte(response), out...)
	}
	return out
}

func TestUnorderedAnswerAndJudgeBatchesJoinByCustomID(t *testing.T) {
	dir := t.TempDir()
	out := dir + "/sweep"
	r := Run{Batch: true, Judge: "large", Prices: Prices{"large": {4, 10}, "small": {1, 2}}}
	qs := []Question{{ID: "q_1:/", Category: "x", Text: "a", Gold: "secret gold"}, {ID: "q2", Category: "y", Text: "b", Gold: "secret gold"}}
	if err := r.Build(t.Context(), qs, []string{Raw}, []string{"large", "small"}, 2, func(context.Context, Question, string) (Evidence, error) { return Evidence{Text: "facts"}, nil }); err != nil {
		t.Fatal(err)
	}
	if err := r.Export(dir+"/requests.jsonl", false); err != nil {
		t.Fatal(err)
	}
	if err := evalfile.JSON(out+"_answers.state.json", r); err != nil {
		t.Fatal(err)
	}
	a, b := replies(t, dir+"/requests.jsonl", false), replies(t, dir+"/requests.2.jsonl", false)
	for _, data := range [][]byte{a, bytes.Join([][]byte{a, a}, nil), []byte(`{"custom_id":"unknown"}`), bytes.Replace(append(bytes.Clone(a), b...), []byte("200"), []byte("429"), 1)} {
		if err := r.Import(bytes.NewReader(data), false); err == nil {
			t.Fatal("bad batch accepted")
		}
	}
	if err := evalfile.Write(dir+"/answer", append(b, a...)); err != nil {
		t.Fatal(err)
	}
	if err := Resume(out, dir+"/answer", dir+"/judge.jsonl"); err != nil {
		t.Fatal(err)
	}
	if err := evalfile.Write(dir+"/grade", replies(t, dir+"/judge.jsonl", true)); err != nil {
		t.Fatal(err)
	}
	if err := Resume(out, dir+"/grade", ""); err != nil {
		t.Fatal(err)
	}
	var report struct{ Scores []Score }
	data := fileBytes(t, out+".json")
	if err := json.Unmarshal(data, &report); err != nil || len(report.Scores) != 4 || bytes.Contains(data, []byte("secret gold")) {
		t.Fatal(err)
	}
	for _, s := range report.Scores {
		if !s.Passed || s.JudgeUSD != .00025 || s.Model == "small" && s.AnswerUSD != .00006 {
			t.Fatal(s)
		}
	}
}

func TestLadderAndParetoSeparateCategoryAccuracyAndJudgeCost(t *testing.T) {
	var r Run
	for i, arm := range Arms {
		for j, cat := range []string{"dates", "who & where"} {
			r.Cells = append(r.Cells, Cell{Score: Score{Model: "A&B", Arm: arm, Category: cat, Passed: i > 0 || j == 0, Prompt: 200 - 20*i, AnswerUSD: float64(i+1) / 100, JudgeUSD: 42}})
		}
	}
	rows := summarize(r.Cells)
	if len(rows) != 15 || rows[0].Accuracy != 50 || rows[0].Cost != 1 || !rows[0].Frontier || !rows[3].Frontier || rows[6].Frontier || rows[12].Reduction == nil || *rows[12].Reduction < 14 {
		t.Fatal(rows)
	}
	out := t.TempDir() + "/result"
	if err := r.Report(out); err != nil {
		t.Fatal(err)
	}
	csvRows, err := csv.NewReader(bytes.NewReader(fileBytes(t, out+".csv"))).ReadAll()
	if err != nil || len(csvRows) != 16 || csvRows[13][7] != "14.29" {
		t.Fatal(err, csvRows)
	}
	for _, ext := range []string{"_ablation_ladder.svg", "_pareto_cost_accuracy.svg"} {
		svg := fileBytes(t, out+ext)
		var root struct{ XMLName xml.Name }
		if err := xml.Unmarshal(svg, &root); err != nil || root.XMLName.Local != "svg" || !bytes.Contains(svg, []byte("A&amp;B")) {
			t.Fatal(err)
		}
	}
	if !bytes.Contains(fileBytes(t, out+".md"), []byte("who & where")) {
		t.Fatal("category absent")
	}
}

func TestRecordedBenchmarkSieveOnlyTrainsWithMatchingJudgePass(t *testing.T) {
	dir := t.TempDir()
	trace := &contextbuilder.JEVTrace{Query: "find", Candidates: []contextbuilder.JEVCandidate{{ID: "M1", Line: "M1 | fact"}, {ID: "S1", Line: "S1 | noise"}}, Keep: []string{"M1"}, Open: []string{}, Dropped: []string{"S1"}, Reason: "match"}
	r := Run{RecordJEV: true, Cells: []Cell{{Score: Score{ID: "passed", Category: "time", Arm: Sieve, Model: "small", Passed: true}, History: "conversation", JEV: trace}}}
	if err := r.Report(dir + "/report"); err != nil {
		t.Fatal(err)
	}
	input := dir + "/report_jev.jsonl"
	if err := harvest.Export(input, "", dir+"/bad", harvest.Tracks, 1, 10); err == nil {
		t.Fatal("missing judge accepted")
	}
	if err := harvest.Export(input, dir+"/report_scores.jsonl", dir+"/gold", harvest.Tracks, 1, 10); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(fileBytes(t, dir+"/gold_train.jsonl"), []byte("jev_sieve")) {
		t.Fatal("missing SFT sample")
	}
}
