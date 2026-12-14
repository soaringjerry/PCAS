package bench

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"

	"github.com/soaringjerry/PCAS/cmd/pcas-eval/doing"
	"github.com/soaringjerry/PCAS/cmd/pcas-eval/evalfile"
	"github.com/soaringjerry/PCAS/internal/ai"
)

func (c Cell) customID(judge bool, model string) string {
	if !judge {
		return "a-" + c.ID
	}
	// Bind the verdict to the exact answer, reference and judge.
	system, input := c.input(true)
	return "j-" + doing.SHA(c.ID + model + system + input)[:40]
}

func (r Run) Export(path string, judge bool) error {
	// The API accepts one model per input file. Keep model names out of paths.
	files := map[string]*bytes.Buffer{}
	var order []string
	for _, c := range r.Cells {
		model := c.Model
		if judge {
			model = r.Judge
		}
		if judge != (c.Answer != "") || !judge && c.PromptText == "" {
			return fmt.Errorf("incomplete batch state")
		}
		if files[model] == nil {
			files[model] = new(bytes.Buffer)
			order = append(order, model)
		}
		system, user := c.input(judge)
		body := map[string]any{"model": model, "max_completion_tokens": 4096, "messages": []map[string]string{{"role": "system", "content": system}, {"role": "user", "content": user}}}
		line := map[string]any{"custom_id": c.customID(judge, model), "method": "POST", "url": "/v1/chat/completions", "body": body}
		if err := json.NewEncoder(files[model]).Encode(line); err != nil {
			return err
		}
	}
	for i, model := range order {
		name := path
		if i > 0 {
			name = fmt.Sprintf("%s.%d.jsonl", strings.TrimSuffix(path, ".jsonl"), i+1)
		}
		if err := evalfile.Write(name, files[model].Bytes()); err != nil {
			return err
		}
		fmt.Printf("batch %s model=%s\n", name, model)
	}
	return nil
}

type batchLine struct {
	ID       string `json:"custom_id"`
	Error    any
	Response struct {
		Status int `json:"status_code"`
		Body   struct {
			Choices []struct {
				Message struct{ Content string }
				Finish  string `json:"finish_reason"`
			}
			Usage struct {
				Prompt     int `json:"prompt_tokens"`
				Completion int `json:"completion_tokens"`
				Cost       *float64
			}
		}
	}
}

// Import validates the full result set before publishing any scores. Input
// order is immaterial. Output files from different models can be concatenated.
func (r *Run) Import(reader io.Reader, judge bool) error {
	cells := make([]Cell, len(r.Cells))
	copy(cells, r.Cells)
	pending := map[string]*Cell{}
	for i := range cells {
		c := &cells[i]
		id := c.customID(judge, r.Judge)
		if pending[id] != nil || judge != (c.Answer != "") {
			return fmt.Errorf("invalid batch state")
		}
		pending[id] = c
	}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(nil, 16<<20)
	for scanner.Scan() {
		var line batchLine
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			return err
		}
		c := pending[line.ID]
		if c == nil {
			return fmt.Errorf("unknown or repeated custom_id %q", line.ID)
		}
		delete(pending, line.ID)
		body := line.Response.Body
		if line.Error != nil || line.Response.Status != 200 || len(body.Choices) != 1 || body.Choices[0].Finish != "" && body.Choices[0].Finish != "stop" {
			return fmt.Errorf("failed or incomplete response for %s", line.ID)
		}
		model := c.Model
		if judge {
			model = r.Judge
		}
		usage := body.Usage
		result := ai.Result{Text: body.Choices[0].Message.Content, InputTokens: usage.Prompt, OutputTokens: usage.Completion}
		if usage.Cost != nil {
			result.Cost = *usage.Cost
		} else {
			price, ok := r.Prices[model]
			if !ok {
				return fmt.Errorf("missing USD rates for %s", model)
			}
			result.Cost = (price.Input*float64(usage.Prompt) + price.Output*float64(usage.Completion)) / 2e6
			result.CostEstimated = true
		}
		if err := c.accept(judge, result); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if len(pending) != 0 {
		return fmt.Errorf("%d missing batch responses", len(pending))
	}
	r.Cells = cells
	return nil
}

func Resume(out, input, export string, tuned ...map[string]bool) error {
	judge := export == ""
	state := out + "_answers.state.json"
	if judge {
		state = out + "_judge.state.json"
	}
	b, err := os.ReadFile(state)
	if err != nil {
		return err
	}
	var run Run
	if err = json.Unmarshal(b, &run); err != nil {
		return err
	}
	for _, ids := range tuned {
		if len(ids) == 0 {
			continue
		}
		if len(run.TuneIDs) > 0 && !maps.Equal(ids, run.TuneIDs) {
			return fmt.Errorf("tuning IDs differ from saved batch")
		}
		run.TuneIDs = ids
	}
	if !run.Batch || len(run.Cells) == 0 {
		return fmt.Errorf("invalid batch state")
	}
	f, err := os.Open(input)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = run.Import(f, judge); err != nil {
		return err
	}
	if judge {
		return run.Report(out)
	}
	if err = run.Export(export, true); err != nil {
		return err
	}
	return evalfile.JSON(out+"_judge.state.json", run)
}
