package bench

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
)

type completions struct{ active, peak, calls atomic.Int32 }

func (c *completions) RoundTrip(req *http.Request) (*http.Response, error) {
	n := c.active.Add(1)
	defer c.active.Add(-1)
	c.calls.Add(1)
	for peak := c.peak.Load(); n > peak && !c.peak.CompareAndSwap(peak, n); peak = c.peak.Load() {
	}
	var body struct {
		Model    string
		Messages []struct{ Content string }
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		return nil, err
	}
	if req.URL.Path != "/v1/chat/completions" || len(body.Messages) != 2 {
		return nil, fmt.Errorf("unexpected request")
	}
	time.Sleep(5 * time.Millisecond)
	text := "answer"
	if body.Model == "judge" {
		text = `{"passed":true}`
	}
	data := fmt.Sprintf(`{"choices":[{"message":{"content":%q}}],"usage":{"prompt_tokens":50,"completion_tokens":3}}`, text)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
}

func TestLiveModelSweepSharesEvidenceAndBoundsInflightCalls(t *testing.T) {
	var transport completions
	models := &ai.Registry{HTTP: &http.Client{Transport: &transport}}
	for _, name := range []string{"small", "large", "judge"} {
		models.Config.Providers = append(models.Config.Providers, ai.Provider{ID: name, Protocol: "openai", Model: name, BaseURL: "https://example.invalid/v1", InputPerMillion: 2, OutputPerMillion: 5})
	}
	run := Run{Judge: "judge"}
	var reads atomic.Int32
	err := run.Build(t.Context(), []Question{{ID: "a"}, {ID: "b"}}, Arms, []string{"small", "large"}, 2, func(_ context.Context, q Question, arm string) (Evidence, error) {
		reads.Add(1)
		time.Sleep(5 * time.Millisecond)
		return Evidence{Text: arm + q.ID}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = run.Live(t.Context(), models, 2); err != nil {
		t.Fatal(err)
	}
	if reads.Load() != 10 || transport.calls.Load() != 40 || transport.peak.Load() != 2 {
		t.Fatal(reads.Load(), transport.calls.Load(), transport.peak.Load())
	}
	for _, c := range run.Cells {
		if c.LatencyMS < 10 || !c.Passed || c.Prompt != 50 || c.AnswerUSD != .000115 {
			t.Fatal(c)
		}
	}
}
