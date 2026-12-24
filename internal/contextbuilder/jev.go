package contextbuilder

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

const (
	jevCandidates = 16
	jevKeep       = 6
	jevOpen       = 2
	// JEVRunes is shared by verbatim excerpts and conversation windows.
	JEVRunes = 1400
)

var identifier = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// HideIdentifiers masks database identifiers before shortening any text.
func HideIdentifiers(text string) string {
	return identifier.ReplaceAllString(text, "（标识已隐藏）")
}

// JEVCandidate carries a server-side permission reference. Only the alias
// and single-line description enter the model input or the training record.
type JEVCandidate struct {
	ID      string     `json:"id"`
	Line    string     `json:"line"`
	Ref     memory.Ref `json:"-"`
	Clipped bool       `json:"-"`
}

// JEVUsage records the chosen reader separately from the answer. The
// journal and harvest use it, but Prompt never sends it to a model.
type JEVUsage struct {
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	Cost         float64 `json:"cost_usd"`
	Estimated    bool    `json:"estimated,omitempty"`
}

// JEVTrace separates validated decisions from failed or skipped judgments.
// A fallback has no negative labels, even when no originals were opened.
type JEVTrace struct {
	Usage       *JEVUsage            `json:"usage,omitempty"`
	Shadow      *JEVShadowComparison `json:"shadow,omitempty"`
	Query       string               `json:"query"`
	Candidates  []JEVCandidate       `json:"candidates"`
	Keep        []string             `json:"keep"`
	Open        []string             `json:"open"`
	Dropped     []string             `json:"dropped"`
	DropReasons []string             `json:"drop,omitempty"`
	Reason      string               `json:"_reason"`
	DurationMS  int64                `json:"duration_ms"`
	Fallback    string               `json:"fallback"`
}

// JEVShadowComparison never contains model text, queries or evidence.
type JEVShadowComparison struct {
	Provider       string  `json:"provider"`
	Model          string  `json:"model"`
	KeepOverlapPct float64 `json:"keepOverlapPct"`
	OpenMatch      bool    `json:"openMatch"`
	DurationMS     int64   `json:"durationMs"`
	Fallback       string  `json:"fallback"`
}

// CompareShadow measures Jaccard similarity and exact set equality. Two
// empty sets agree. Failed calls have no meaningful agreement measurements.
func (t JEVTrace) CompareShadow(provider, model string, other JEVTrace) *JEVShadowComparison {
	result := &JEVShadowComparison{Provider: provider, Model: model, DurationMS: other.DurationMS, Fallback: other.Fallback}
	if t.Fallback != "" {
		result.Fallback = "primary_failed"
	}
	if result.Fallback != "" {
		return result
	}
	intersection := func(a, b []string) int {
		n := 0
		for _, id := range a {
			if slices.Contains(b, id) {
				n++
			}
		}
		return n
	}
	common := intersection(t.Keep, other.Keep)
	result.KeepOverlapPct = 100
	if union := len(t.Keep) + len(other.Keep) - common; union > 0 {
		result.KeepOverlapPct = 100 * float64(common) / float64(union)
	}
	result.OpenMatch = len(t.Open) == len(other.Open) && intersection(t.Open, other.Open) == len(t.Open)
	return result
}

func jevClip(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit-1]) + "…"
}

func jevLine(s string) string {
	return strings.Join(strings.Fields(FoldLongURLs(HideIdentifiers(s))), " ")
}

// NewJEVTrace interleaves the two ranked lists so a long memory list
// cannot crowd every source out of the review. Alias numbers never change.
func NewJEVTrace(query string, claims []Claim, sent map[string]workspace.Memory, excerpts []memory.RecallExcerpt, loc *time.Location) JEVTrace {
	if loc == nil {
		loc = time.UTC
	}
	t := JEVTrace{Query: jevLine(query), Keep: []string{}, Open: []string{}, Dropped: []string{}}
	add := func(id string, ref memory.Ref, at time.Time, tag, summary string) {
		date := "日期未知"
		if !at.IsZero() {
			date = at.In(loc).Format(time.DateOnly)
		}
		line := fmt.Sprintf("%s | %s | %s | %s", id, date, jevClip(jevLine(tag), 24), jevLine(summary))
		const limit = 90
		t.Candidates = append(t.Candidates, JEVCandidate{
			ID: id, Line: jevClip(line, limit), Ref: ref, Clipped: utf8.RuneCountInString(line) > limit,
		})
	}
	for i := 0; i < max(len(claims), len(excerpts)) && len(t.Candidates) < jevCandidates; i++ {
		if i < len(claims) {
			c := claims[i]
			m := sent[c.Label]
			at, _ := time.Parse(time.RFC3339Nano, m.ExpressedAt)
			tag := "trust=" + m.Trust
			if m.Completed {
				tag += " 已完成"
			}
			add(c.Label, c.Ref, at, tag, m.Text)
		}
		if i < len(excerpts) && len(t.Candidates) < jevCandidates {
			e := excerpts[i]
			at, _ := ExcerptTime(e)
			summary := e.Title
			// Conversation titles are often identical for every turn.
			if strings.TrimSpace(summary) == "" || oneOf(e.Connector, "desk", "capture", "telegram", "desk-incomplete") {
				summary = e.Text
			}
			tag := strings.TrimSpace(e.Role + " " + e.Connector)
			if tag == "" {
				tag = "来源"
			}
			add(fmt.Sprintf("S%d", i+1), e.Ref, at, tag, summary)
		}
	}
	return t
}

// Prompt omits the outcome fields and all internal references.
func (t JEVTrace) Prompt() string {
	lines := make([]string, len(t.Candidates))
	for i, c := range t.Candidates {
		lines[i] = c.Line
	}
	return string(asJSON(struct {
		Query      string   `json:"query"`
		Candidates []string `json:"candidates"`
	}{t.Query, lines}))
}

// DecideResult keeps the actual reader charge even when the answer uses
// a different provider or the reader is free.
func (t *JEVTrace) DecideResult(result ai.Result, local bool) {
	t.Usage = &JEVUsage{InputTokens: result.InputTokens, OutputTokens: result.OutputTokens, Cost: result.Cost,
		Estimated: result.InputEstimated || result.OutputEstimated || result.CostEstimated}
	if local {
		t.DecideLocal(result.Text)
	} else {
		t.Decide(result.Text)
	}
}

// Decide validates plain-text provider replies too. Only reviewed aliases
// can be retained, and an open request cannot bypass the keep decision.
func (t *JEVTrace) Decide(raw string) {
	t.decide(raw, false)
}

// DecideLocal rejects invalid or over-budget labels before a canary can
// influence the answer. Primary providers retain their existing sanitizer.
func (t *JEVTrace) DecideLocal(raw string) {
	t.decide(raw, true)
}

func (t *JEVTrace) decide(raw string, strict bool) {
	t.Keep, t.Open, t.Dropped = []string{}, []string{}, []string{}
	t.Reason, t.Fallback, t.DropReasons = "", "", nil
	var result struct {
		Keep           []string        `json:"keep"`
		Open           []string        `json:"open"`
		Reason         string          `json:"reason"`
		DecisionReason json.RawMessage `json:"_reason"`
		Drop           json.RawMessage `json:"drop"`
	}
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```") && strings.HasSuffix(raw, "```") {
		if first, last := strings.IndexByte(raw, '{'), strings.LastIndexByte(raw, '}'); first >= 0 && last > first {
			raw = raw[first : last+1]
		}
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if !json.Valid([]byte(raw)) || dec.Decode(&result) != nil {
		t.Fallback = "invalid_output"
		return
	}
	// The native Decisions adapter emits the trace spelling. Preserve
	// the registered "reason" contract for strict local comparisons.
	if result.DecisionReason != nil && (strict || result.Reason != "" || json.Unmarshal(result.DecisionReason, &result.Reason) != nil) {
		t.Fallback = "invalid_output"
		return
	}
	if result.Keep == nil || result.Open == nil || strings.TrimSpace(result.Reason) == "" {
		t.Fallback = "invalid_output"
		return
	}
	valid := make(map[string]bool, len(t.Candidates))
	for _, c := range t.Candidates {
		valid[c.ID] = true
	}
	for _, id := range result.Keep {
		if valid[id] && !slices.Contains(t.Keep, id) && len(t.Keep) < jevKeep {
			t.Keep = append(t.Keep, id)
		}
	}
	for _, id := range result.Open {
		if !valid[id] || slices.Contains(t.Open, id) || len(t.Open) >= jevOpen {
			continue
		}
		if !slices.Contains(t.Keep, id) && len(t.Keep) < jevKeep {
			t.Keep = append(t.Keep, id)
		}
		if slices.Contains(t.Keep, id) {
			t.Open = append(t.Open, id)
		}
	}
	if strict && (!slices.Equal(result.Keep, t.Keep) || !slices.Equal(result.Open, t.Open)) {
		t.Keep, t.Open = nil, nil
		t.Fallback = "invalid_output"
		return
	}
	for _, c := range t.Candidates {
		if !slices.Contains(t.Keep, c.ID) {
			t.Dropped = append(t.Dropped, c.ID)
		}
	}
	t.Reason = jevClip(jevLine(result.Reason), 80)
	// Per-item explanations must never change a validated selection.
	if len(result.Drop) > 0 {
		if json.Unmarshal(result.Drop, &t.DropReasons) != nil {
			t.DropReasons = nil
		}
		t.DropReasons = t.CompactDropReasons()
	}
}

// BudgetEvidence reserves each window's share for its anchor first. Keep
// the nearest neighbors that fit, in chronological order, and retain the
// permission proofs even when a neighboring message must be omitted.
func BudgetEvidence(groups []EvidenceGroup, remaining int) []EvidenceGroup {
	var out []EvidenceGroup
	for i, group := range groups {
		if remaining <= 0 {
			break
		}
		limit := remaining / (len(groups) - i)
		messages := slices.Clone(group.Window.Messages)
		for j := range messages {
			messages[j].Text = FoldLongURLs(HideIdentifiers(messages[j].Text))
		}
		anchor := slices.IndexFunc(messages, func(m memory.ConversationMessage) bool { return m.Anchor })
		if anchor < 0 || limit == 0 {
			continue
		}
		lo, hi := anchor, anchor+1
		body := jevClip(messages[anchor].Text, limit)
		used := utf8.RuneCountInString(body)
		for lo > 0 || hi < len(messages) {
			before := lo > 0 && (hi == len(messages) || anchor-lo < hi-anchor)
			next := hi
			if before {
				next = lo - 1
			}
			n := utf8.RuneCountInString(messages[next].Text)
			if used+n > limit {
				break
			}
			if before {
				lo--
			} else {
				hi++
			}
			used += n
		}
		group.Window.Messages = messages[lo:hi]
		if lo > 0 || hi < len(messages) || body != messages[anchor].Text {
			group.Window.Gaps = append(slices.Clone(group.Window.Gaps), "原对话仅显示部分内容。")
		}
		group.Window.Messages[anchor-lo].Text = body
		out = append(out, group)
		remaining -= used
	}
	return out
}
