package modelcall

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

var decisionAlias = regexp.MustCompile(`(?m)(?:^|\[)([MS][0-9]{1,63})\b`)

func decisionBatch(model, prompt string) (ai.DecisionRequest, []string) {
	req := ai.DecisionRequest{Model: model, State: prompt, Questions: make(map[string]json.RawMessage)}
	var digest struct {
		Query      string   `json:"query"`
		Candidates []string `json:"candidates"`
	}
	var ids []string
	add := func(id string) {
		if _, exists := req.Questions[id]; !exists {
			ids = append(ids, id)
			req.Questions[id] = json.RawMessage(strings.ReplaceAll(string(prompts.MustSchema("jev-decision").Bytes()), "{{CANDIDATE_ID}}", id))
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
		req.Questions["probe"] = json.RawMessage(string(prompts.MustSchema("decision-probe").Bytes()))
	}
	return req, ids
}

// Each candidate still has one choice. Combine mutually exclusive reasons
// into the same rejection probability used for ranking and provider probes.
// A legacy three-way distribution has no per-item reason.
func rejectionProbability(a ai.DecisionAnswer) (float64, bool) {
	for _, p := range a.Probabilities {
		if !(p >= 0 && p <= 1) {
			return 0, false
		}
	}
	if p, legacy := a.Probabilities["drop"]; legacy {
		for _, label := range []string{"low_rel", "outdated", "dup"} {
			if _, mixed := a.Probabilities[label]; mixed {
				return 0, false
			}
		}
		return p, a.Choice == "drop" || a.Choice == "keep" || a.Choice == "open"
	}
	var total float64
	for _, label := range []string{"low_rel", "outdated", "dup"} {
		p, ok := a.Probabilities[label]
		if !ok {
			return 0, false
		}
		total += p
	}
	switch a.Choice {
	case "low_rel", "outdated", "dup", "keep", "open":
		return min(total, 1), total <= 1.000001
	}
	return 0, false
}

// Rank in digest order on ties. Openings must be a subset of the six
// retained labels, as required by the JEV validator.
func rankDecisions(resp ai.DecisionResponse, ids []string) (string, error) {
	keep, open := []string{}, []string{}
	var dropped []string
	scores := make(map[string]float64, len(ids))
	if len(ids) == 0 {
		if _, ok := resp.Answers["probe"]; !ok {
			return "", memory.ErrInvalid
		}
	}
	for _, id := range ids {
		a := resp.Answers[id]
		drop, ok := rejectionProbability(a)
		if !ok {
			return "", memory.ErrInvalid
		}
		if _, ok := a.Probabilities["open"]; a.Choice == "open" && !ok {
			return "", memory.ErrInvalid
		}
		scores[id] = drop
		if a.Choice == "keep" || a.Choice == "open" || drop <= 0.5 {
			keep = append(keep, id)
		} else if a.Choice != "drop" {
			dropped = append(dropped, id+":"+a.Choice)
		}
	}
	sort.SliceStable(keep, func(i, j int) bool {
		return scores[keep[i]] < scores[keep[j]]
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
		Drop   []string `json:"drop,omitempty"`
	}{keep, open, reason, dropped})
	return string(out), err
}

type decisionProviders interface {
	DecisionProvider() (ai.Provider, bool)
	CallDecision(context.Context, ai.Provider, ai.DecisionRequest) (ai.DecisionResponse, ai.Result, error)
}

func (g *Gateway) decide(ctx context.Context, p ai.Provider, prompt string) (ai.Result, ai.DecisionResponse, error) {
	providers, ok := g.providers.(decisionProviders)
	if !ok {
		return ai.Result{}, ai.DecisionResponse{}, ErrNotConfigured
	}
	req, ids := decisionBatch(p.Model, prompt)
	resp, usage, err := providers.CallDecision(ctx, p, req)
	if err == nil {
		usage.Text, err = rankDecisions(resp, ids)
		if usage.OutputEstimated {
			usage.OutputTokens = len([]rune(usage.Text))
		}
	}
	return usage, resp, err
}

// JEVRoute contains no endpoint or credentials. A dedicated provider stays
// outside the automatic pool even when the canary percentage is zero.
type JEVRoute struct {
	Provider, Model string
	Canary          bool
}

// JEVRoute selects a stable canary cohort without exposing provider secrets.
func (g *Gateway) JEVRoute(turn string) JEVRoute {
	if g == nil {
		return JEVRoute{}
	}
	registry, ok := g.providers.(interface {
		JEVProvider() (ai.Provider, bool)
		JEVCanaryPercent() int
	})
	if !ok {
		return JEVRoute{}
	}
	p, ok := registry.JEVProvider()
	if !ok || p.Disabled {
		return JEVRoute{}
	}
	digest := sha256.Sum256([]byte(turn))
	bucket := int(binary.BigEndian.Uint64(digest[:8]) % 100)
	return JEVRoute{Provider: p.ID, Model: p.Model, Canary: turn != "" && bucket < registry.JEVCanaryPercent()}
}
