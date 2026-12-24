// Package harvest filters recorded calls. It does not query or mutate a workspace.
package harvest

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/soaringjerry/PCAS/cmd/pcas-eval/doing"
	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/interpretation/extraction"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

const (
	JEV     = "jev_sieve"
	Tools   = "tool_route"
	Extract = "memory_extract"
)

var Tracks = []string{JEV, Tools, Extract}

// Lineage must include the sources behind rejected candidates and the
// dependencies of tools, claims and earlier turns. Aliases alone cannot
// establish training eligibility.
type Reference struct {
	ID        string `json:"id"`
	Connector string `json:"connector"`
	Role      string `json:"role"`
	Excluded  bool   `json:"excluded"`
	Stale     bool   `json:"stale"`
}
type Claim struct {
	SubjectType string `json:"subject_type"`
	Compared    bool   `json:"compared"`
	Retired     string `json:"retired"`
}
type Trace struct {
	Turn         string      `json:"turn_id"`
	Conversation string      `json:"conversation_id"`
	Session      string      `json:"session_id"`
	Function     string      `json:"function"`
	Stage        string      `json:"stage"`
	Application  string      `json:"application"`
	Outcome      string      `json:"outcome"`
	Error        string      `json:"error_detail"`
	Smoke        string      `json:"smoke_id"`
	Truncated    bool        `json:"truncated"`
	Complete     bool        `json:"lineage_complete"`
	Lineage      []Reference `json:"lineage"`
	Exclusions   []string    `json:"training_exclusions"`
	Cost         float64     `json:"cost_usd"`
	Prompt       struct {
		Raw string                   `json:"rawPrompt"`
		JEV *contextbuilder.JEVTrace `json:"jev"`
	} `json:"prompt"`
	Tools  []ai.ToolTrace `json:"toolTraces"`
	Output string         `json:"raw_output"`
	Claims []Claim        `json:"claims"`
	Reason string         `json:"_reason"`
}

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}
type Metadata struct {
	ReaderUsage *contextbuilder.JEVUsage `json:"reader_usage,omitempty"`
	Task        string                   `json:"task"`
	Positive    []string                 `json:"positive_ids"`
	Negative    []string                 `json:"negative_ids"`
	Reason      string                   `json:"_reason"`
	Cost        float64                  `json:"cost_usd"`
	Quality     float64                  `json:"quality_score"`
	Group       string                   `json:"session_hash"`
	Hash        string                   `json:"input_hash"`
}
type Sample struct {
	Messages []Message `json:"messages"`
	Metadata Metadata  `json:"metadata"`
}

func clean(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
func (t Trace) eligible() bool {
	if !t.Complete || t.Exclusions == nil || len(t.Lineage) == 0 || t.Application != "applied" || t.Outcome != "returned" || t.Error != "" || t.Smoke != "" || t.Truncated || t.Cost < 0 || clean(t.Turn) == "" || clean(t.Conversation+t.Session) == "" {
		return false
	}
	for _, v := range []string{t.Turn, t.Conversation, t.Session, t.Stage, t.Function} {
		if strings.HasPrefix(clean(v), "desk_smoke_") {
			return false
		}
	}
	source := false
	for _, id := range t.Exclusions {
		if clean(id) != "" && (clean(id) == clean(t.Turn) || clean(id) == clean(t.Session) || clean(id) == clean(t.Conversation)) {
			return false
		}
	}
	for _, ref := range t.Lineage {
		if ref.Excluded || ref.Stale || clean(ref.ID) == "" || clean(ref.Connector) == "x" || clean(ref.Connector) == "x_twitter" || clean(ref.Role) == "x_reference" || strings.HasPrefix(clean(ref.ID), "desk_smoke_") {
			return false
		}
		for _, id := range t.Exclusions {
			if clean(id) == clean(ref.ID) {
				return false
			}
		}
		if clean(ref.Connector) != "" {
			source = true
		}
	}
	for _, step := range t.Tools {
		if clean(step.Tool) == "scout_check_x" || step.Error != "" || step.ErrorDetail != "" || strings.Contains(clean(step.Summary), "read_failed") {
			return false
		}
	}
	return source
}

func encoded(v any) string { data, _ := json.Marshal(v); return string(data) }

func sample(task, system, input, output, reason string, quality float64) Sample {
	mask := contextbuilder.HideIdentifiers
	messages := []Message{{"system", mask(system)}, {"user", mask(input)}, {"assistant", mask(output)}}
	return Sample{Messages: messages, Metadata: Metadata{Task: task, Hash: doing.SHA(clean(messages[1].Content)), Reason: mask(reason), Quality: quality, Positive: []string{}, Negative: []string{}}}
}

var alias = regexp.MustCompile(`^[MS][1-9][0-9]*$`)

func sieve(t contextbuilder.JEVTrace) (Sample, bool) {
	if u := t.Usage; u != nil && (u.Cost < 0 || u.InputTokens < 0 || u.OutputTokens < 0) {
		return Sample{}, false
	}
	if t.Fallback != "" || clean(t.Reason) == "" || clean(t.Query) == "" || len(t.Keep) == 0 || t.Open == nil || len(t.Dropped) == 0 || len(t.Candidates) > 16 {
		return Sample{}, false
	}
	seen := map[string]bool{}
	for _, c := range t.Candidates {
		if !alias.MatchString(c.ID) || seen[c.ID] || !strings.HasPrefix(c.Line, c.ID+" | ") {
			return Sample{}, false
		}
		seen[c.ID] = true
	}
	output := encoded(struct {
		Keep   []string `json:"keep"`
		Open   []string `json:"open"`
		Reason string   `json:"reason"`
		Drop   []string `json:"drop,omitempty"`
	}{t.Keep, t.Open, t.Reason, t.CompactDropReasons()})
	// Replay validation so unknown, repeated and over-budget labels cannot
	// silently turn into positives. Dropped must be the exact complement.
	check := contextbuilder.JEVTrace{Candidates: t.Candidates}
	check.Decide(output)
	if check.Fallback != "" || !slices.Equal(check.Keep, t.Keep) || !slices.Equal(check.Open, t.Open) || !slices.Equal(check.Dropped, t.Dropped) {
		return Sample{}, false
	}
	s := sample(JEV, prompts.Must("jev-sieve").Text(), t.Prompt(), output, t.Reason, 1)
	s.Metadata.ReaderUsage = t.Usage
	s.Metadata.Positive = t.Keep
	s.Metadata.Negative = t.Dropped
	return s, true
}

func route(t Trace) (Sample, bool) {
	if clean(t.Prompt.Raw) == "" || len(t.Tools) == 0 {
		return Sample{}, false
	}
	type step struct {
		Round  int    `json:"round"`
		Tool   string `json:"tool"`
		Query  string `json:"query,omitempty"`
		Reason string `json:"reason"`
	}
	var plan []step
	var reasons, labels []string
	empty, hits, last := 0, 0, 0
	for _, v := range t.Tools {
		if clean(v.Reason) == "" || clean(v.Tool) == "" || v.Round < 1 || v.Round < last || v.Count < 0 {
			return Sample{}, false
		}
		last = v.Round
		if v.Count == 0 {
			empty++
			if empty >= 3 {
				return Sample{}, false
			}
		} else {
			empty = 0
			hits++
		}
		plan = append(plan, step{v.Round, v.Tool, v.Query, v.Reason})
		reasons = append(reasons, v.Reason)
		labels = append(labels, contextbuilder.HideIdentifiers(v.Tool))
	}
	if hits == 0 {
		return Sample{}, false
	}
	s := sample(Tools, "Select the tools needed to answer the request. Return a JSON array of steps with round, tool, optional query and reason.", t.Prompt.Raw, encoded(plan), strings.Join(reasons, " / "), float64(hits)/float64(len(plan)))
	s.Metadata.Positive = labels
	return s, true
}

func extract(t Trace) (Sample, bool) {
	var input struct {
		Source  string
		Context struct{ Role string } `json:"source_context"`
	}
	if json.Unmarshal([]byte(t.Prompt.Raw), &input) != nil || clean(input.Context.Role) == "x_reference" {
		return Sample{}, false
	}
	out, ok := extraction.ParseOutput(t.Output)
	if !ok || len(out.Items) == 0 || len(out.Items) != len(t.Claims) || len(out.Signals)+len(out.Relations) > 0 {
		return Sample{}, false
	}
	quality := 1.0
	var labels []string
	for i, item := range out.Items {
		c := t.Claims[i]
		if !c.Compared || c.Retired != "" || !slices.Contains([]string{"self", "person", "organization", "thing", "place", "project", "topic"}, c.SubjectType) ||
			!extraction.Statement(item) || !extraction.Grounded(item, input.Source) || item.Confidence < 0.8 || clean(item.Subject) == "" || clean(item.Subject) == "unknown" || clean(item.Quote) == "" {
			return Sample{}, false
		}
		quality = min(quality, item.Confidence)
		labels = append(labels, c.SubjectType)
	}
	reason := t.Reason
	if clean(reason) == "" {
		reason = "Source quotation verified. Claims retained after comparison."
	}
	s := sample(Extract, prompts.Must("structured-extraction").Text(), t.Prompt.Raw, encoded(out), reason, quality)
	s.Metadata.Positive = labels
	return s, true
}

// Filter can return both a sieve and a tool plan from one completed answer.
func Filter(t Trace, tracks []string, passed map[string]bool) []Sample {
	if !t.eligible() {
		return nil
	}
	var result []Sample
	for _, track := range tracks {
		var s Sample
		var ok bool
		switch {
		case track == JEV && t.Function == "benchmark" && t.Stage == "reader:jev" && t.Prompt.JEV != nil && passed[t.Turn]:
			s, ok = sieve(*t.Prompt.JEV)
		case track == JEV && t.Function == "secretary" && t.Stage == "answer" && t.Prompt.JEV != nil && (passed == nil || passed[t.Turn]):
			s, ok = sieve(*t.Prompt.JEV)
		case track == Tools && (t.Function == "secretary" || t.Function == "deputy") && t.Stage == "answer":
			s, ok = route(t)
		case track == Extract && t.Function == "extraction":
			s, ok = extract(t)
		}
		if ok {
			s.Metadata.Cost = t.Cost
			if s.Metadata.ReaderUsage != nil {
				s.Metadata.Cost = s.Metadata.ReaderUsage.Cost
			}
			result = append(result, s)
		}
	}
	return result
}
