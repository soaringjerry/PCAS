package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

var decisionAlias = regexp.MustCompile(`(?m)(?:^|\[)([MS][0-9]{1,63})\b`)

func decisionEndpoint(base string) (string, error) {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", memory.ErrInvalid
	}
	if !strings.HasSuffix(u.Path, "/decisions") {
		u.Path, u.RawPath = "/api/alpha/decisions", ""
	}
	return u.String(), nil
}

type decisionRequest struct {
	Model     string                     `json:"model"`
	State     string                     `json:"state"`
	Questions map[string]json.RawMessage `json:"questions"`
}

func decisionBatch(model, prompt string) (decisionRequest, []string) {
	req := decisionRequest{Model: model, State: prompt, Questions: make(map[string]json.RawMessage)}
	var digest struct {
		Query      string   `json:"query"`
		Candidates []string `json:"candidates"`
	}
	var ids []string
	add := func(id string) {
		if _, exists := req.Questions[id]; !exists {
			ids = append(ids, id)
			req.Questions[id] = json.RawMessage(fmt.Sprintf(prompts.Must("jev-decision").Text(), id))
		}
	}
	if json.Unmarshal([]byte(prompt), &digest) == nil && digest.Candidates != nil {
		// Only the leading alias is authoritative. The query and candidate
		// summaries can themselves mention other bracketed labels.
		req.State = digest.Query + "\n" + strings.Join(digest.Candidates, "\n")
		for _, line := range digest.Candidates {
			if match := decisionAlias.FindStringSubmatch(line); match != nil && strings.HasPrefix(line, match[0]) {
				add(match[1])
			}
		}
	} else {
		for _, match := range decisionAlias.FindAllStringSubmatch(prompt, -1) {
			add(match[1])
		}
	}
	if len(ids) == 0 {
		req.Questions["probe"] = json.RawMessage(prompts.Must("decision-probe").Text())
	}
	return req, ids
}

type decisionAnswer struct {
	Choice        string             `json:"choice"`
	Probabilities map[string]float64 `json:"probabilities"`
}

type decisionResponse struct {
	Model   string                    `json:"model"`
	Answers map[string]decisionAnswer `json:"answers"`
	Usage   struct {
		Input  *int    `json:"input_tokens"`
		Output *int    `json:"output_tokens"`
		Cost   float64 `json:"cost"`
	} `json:"usage"`
}

// Rank in digest order on ties. Openings must be a subset of the six
// retained labels, as required by the JEV validator.
func (resp decisionResponse) rank(ids []string) (string, error) {
	keep, open := []string{}, []string{}
	if len(ids) == 0 {
		if _, ok := resp.Answers["probe"]; !ok {
			return "", memory.ErrInvalid
		}
	}
	for _, id := range ids {
		a := resp.Answers[id]
		drop, ok := a.Probabilities["drop"]
		if !ok || (a.Choice != "keep" && a.Choice != "open" && a.Choice != "drop") {
			return "", memory.ErrInvalid
		}
		if _, ok := a.Probabilities["open"]; a.Choice == "open" && !ok {
			return "", memory.ErrInvalid
		}
		for _, probability := range a.Probabilities {
			if probability < 0 || probability > 1 {
				return "", memory.ErrInvalid
			}
		}
		if a.Choice != "drop" || drop <= 0.5 {
			keep = append(keep, id)
		}
	}
	sort.SliceStable(keep, func(i, j int) bool {
		return resp.Answers[keep[i]].Probabilities["drop"] < resp.Answers[keep[j]].Probabilities["drop"]
	})
	keep = keep[:min(6, len(keep))]
	for _, id := range keep {
		if resp.Answers[id].Choice == "open" {
			open = append(open, id)
		}
	}
	sort.SliceStable(open, func(i, j int) bool {
		return resp.Answers[open[i]].Probabilities["open"] > resp.Answers[open[j]].Probabilities["open"]
	})
	open = open[:min(2, len(open))]
	reason := fmt.Sprintf("按相关概率保留 %d 条，排除 %d 条，按原文核对概率展开 %d 条。", len(keep), len(ids)-len(keep), len(open))
	out, err := json.Marshal(struct {
		Keep   []string `json:"keep"`
		Open   []string `json:"open"`
		Reason string   `json:"_reason"`
	}{keep, open, reason})
	return string(out), err
}

func (r *Registry) decide(ctx context.Context, p Provider, prompt string) (Result, decisionResponse, error) {
	var resp decisionResponse
	endpoint, err := decisionEndpoint(p.BaseURL)
	if err != nil {
		return Result{}, resp, err
	}
	p.BaseURL = endpoint
	req, ids := decisionBatch(p.Model, prompt)
	if err := r.call(ctx, p, "", req, &resp); err != nil {
		return Result{}, resp, err
	}
	text, err := resp.rank(ids)
	result := Result{Text: text}
	// A reported zero is exact, including for models with no output charge.
	if resp.Usage.Input != nil && *resp.Usage.Input >= 0 {
		result.InputTokens = *resp.Usage.Input
	} else {
		result.InputTokens = len([]rune(req.State))
		result.InputEstimated = true
	}
	if resp.Usage.Output != nil && *resp.Usage.Output >= 0 {
		result.OutputTokens = *resp.Usage.Output
	} else {
		result.OutputTokens = len([]rune(text))
		result.OutputEstimated = true
	}
	result.Cost = resp.Usage.Cost
	if result.Cost <= 0 {
		result.Cost = float64(result.InputTokens) * p.InputPerMillion / 1e6
		result.CostEstimated = p.InputPerMillion > 0
	}
	return result, resp, err
}

type DecisionTestResult struct {
	OK            bool               `json:"ok"`
	LatencyMS     int64              `json:"latency_ms"`
	Model         string             `json:"model"`
	Choice        string             `json:"choice,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Error         string             `json:"error,omitempty"`
}

// TestDecision uses a synthetic candidate so the owner can inspect a real
// choice distribution without sending any workspace data.
func (r *Registry) TestDecision(ctx context.Context) DecisionTestResult {
	p, ok := r.DecisionProvider()
	if !ok {
		return DecisionTestResult{Error: formatProviderTestError(memory.ErrUnavailable)}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	start := time.Now()
	_, resp, err := r.decide(ctx, p, "What is the invoice total?\nM1 | The invoice total is $42.50.")
	out := DecisionTestResult{LatencyMS: time.Since(start).Milliseconds(), Model: p.Model}
	if err != nil {
		out.Error = formatProviderTestError(err)
		return out
	}
	if resp.Model != "" && !strings.Contains(resp.Model, p.apiKey) {
		out.Model = resp.Model
	}
	answer := resp.Answers["M1"]
	probabilities := make(map[string]float64, 3)
	for _, label := range []string{"drop", "keep", "open"} {
		value, ok := answer.Probabilities[label]
		if !ok {
			out.Error = "决策接口未返回完整的示例概率"
			return out
		}
		probabilities[label] = value
	}
	out.OK = true
	out.Choice = answer.Choice
	out.Probabilities = probabilities
	return out
}
