package ai

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
)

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

type DecisionRequest struct {
	Model     string                     `json:"model"`
	State     string                     `json:"state"`
	Questions map[string]json.RawMessage `json:"questions"`
}

type DecisionAnswer struct {
	Choice        string             `json:"choice"`
	Probabilities map[string]float64 `json:"probabilities"`
}

type DecisionResponse struct {
	Model   string                    `json:"model"`
	Answers map[string]DecisionAnswer `json:"answers"`
	Usage   struct {
		Input  *int    `json:"input_tokens"`
		Output *int    `json:"output_tokens"`
		Cost   float64 `json:"cost"`
	} `json:"usage"`
}

// CallDecision submits a prepared request using the selected provider snapshot.
func (r *Registry) CallDecision(ctx context.Context, p Provider, req DecisionRequest) (resp DecisionResponse, result Result, err error) {
	if p.Protocol != DecisionProtocol || !r.providerAvailable(p) {
		return resp, result, memory.ErrUnavailable
	}
	endpoint, err := decisionEndpoint(p.BaseURL)
	if err != nil {
		return resp, result, err
	}
	p.BaseURL = endpoint
	defer measureInvocation(ctx, &result)()
	if err = r.call(ctx, p, "", req, &resp); err != nil {
		return resp, result, err
	}
	if p.apiKey != "" && strings.Contains(resp.Model, p.apiKey) {
		resp.Model = ""
	}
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
		result.OutputEstimated = true
	}
	result.Cost = resp.Usage.Cost
	if result.Cost <= 0 {
		result.Cost = float64(result.InputTokens) * p.InputPerMillion / 1e6
		result.CostEstimated = p.InputPerMillion > 0
	}
	return resp, result, nil
}

type DecisionTestResult struct {
	OK            bool               `json:"ok"`
	LatencyMS     int64              `json:"latency_ms"`
	Model         string             `json:"model"`
	Choice        string             `json:"choice,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Error         string             `json:"error,omitempty"`
}
