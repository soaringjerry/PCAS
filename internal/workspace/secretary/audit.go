package secretary

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

type correctionKey struct{}

// WithCorrectionCallback associates the post-reply delivery with one turn.
func WithCorrectionCallback(ctx context.Context, callback func(context.Context, string, string, string)) context.Context {
	return context.WithValue(ctx, correctionKey{}, callback)
}

func CorrectionCallback(ctx context.Context) func(context.Context, string, string, string) {
	callback, _ := ctx.Value(correctionKey{}).(func(context.Context, string, string, string))
	return callback
}

type AuditTier uint8

const (
	AuditTierNone AuditTier = iota
	AuditTierAsync
	AuditTierSync
)

func replySummary(answer Output) string {
	reply := strings.TrimSpace(answer.Reply)
	bubbles := strings.TrimSpace(strings.Join(answer.Bubbles, "\n\n"))
	if bubbles == "" || bubbles == reply {
		return reply
	}
	return strings.TrimSpace(reply + "\n" + bubbles)
}

func ClassifyAuditTier(st *Asking, answer Output, addedMemory bool) AuditTier {
	if ShouldSelfcheck(answer, addedMemory) {
		return AuditTierSync
	}
	if st == nil || replySummary(answer) == "" {
		return AuditTierNone
	}
	// The secretary-output schema calls the cited aliases "used".
	// Light-mode simple capture actions stay 0-LLM; deep recall, tool checks,
	// source reads, and read-only grounded Q&A run async post-reply audit.
	if len(st.ToolTraces) > 0 || strings.TrimSpace(st.ToolFindings) != "" || st.Tier == "heavy" || len(st.Sources) > 0 || (len(answer.Actions) == 0 && len(answer.Used) > 0) {
		return AuditTierAsync
	}
	return AuditTierNone
}

type auditEvidenceItem struct {
	Alias string `json:"alias"`
	Label string `json:"label,omitempty"`
	Text  string `json:"text"`
}

type auditAction struct {
	Op      string `json:"op"`
	Ref     string `json:"ref"`
	Summary string `json:"summary"`
}

type auditInput struct {
	Question string        `json:"question"`
	Reply    string        `json:"reply"`
	Actions  []auditAction `json:"actions,omitempty"`
	Evidence struct {
		Memories     []auditEvidenceItem `json:"memories,omitempty"`
		Sources      []auditEvidenceItem `json:"sources,omitempty"`
		ToolFindings string              `json:"toolFindings,omitempty"`
	} `json:"evidence"`
}

// Put cited aliases first. Stable ordering makes clipping independent of map iteration.
func auditAliases[T any](items map[string]T, used []string) []string {
	keys := slices.Sorted(maps.Keys(items))
	cited := make(map[string]bool, len(used))
	for _, alias := range used {
		cited[alias] = true
	}
	slices.SortStableFunc(keys, func(a, b string) int {
		if cited[a] == cited[b] {
			return 0
		}
		if cited[a] {
			return -1
		}
		return 1
	})
	return keys
}

// BuildAuditInput uses an allowlist. The original model input and tool traces
// contain private context and must never be serialized into this request.
func BuildAuditInput(st *Asking, answer Output) (payload json.RawMessage, hasVault bool, ok bool) {
	if st == nil {
		return nil, false, false
	}
	input := auditInput{Question: clipPreviewRunes(strings.TrimSpace(st.Text), 800), Reply: clipPreviewRunes(replySummary(answer), 1600)}
	for _, a := range answer.Actions[:min(len(answer.Actions), ActionLimit)] {
		if a.SelfcheckDropped {
			continue
		}
		status, _ := TextField(a.Set, "status")
		title, _ := TextField(a.Set, "title")
		summary := strings.Join(strings.Fields(strings.Join([]string{a.Title, a.Name, title, a.As, status, pointerValue(a.Due), a.Kind}, " ")), " ")
		input.Actions = append(input.Actions, auditAction{clipPreviewRunes(a.Op, 40), clipPreviewRunes(a.Ref, 24), clipPreviewRunes(summary, 96)})
	}
	e := &input.Evidence
	findings := strings.TrimSpace(st.ToolFindings)
	if st.objectiveFindings != nil {
		findings = *st.objectiveFindings
	} else {
		// A caller without typed findings cannot safely split a mixed digest.
		for _, trace := range st.ToolTraces {
			if trace.Tool == "self_read_diary" || trace.Tool == "archivist_read_persona" {
				findings = ""
				break
			}
		}
	}
	// Reserve space for sources and tools even with a long question and reply.
	remaining := min(2400, max(900, 2800-utf8.RuneCountInString(input.Question)-utf8.RuneCountInString(input.Reply)-100*len(input.Actions)))
	share := remaining / 3
	if len(st.Sources) > 0 {
		remaining -= share
	}
	if findings != "" {
		remaining -= share
	}
	for _, alias := range auditAliases(st.Sent, answer.Used) {
		m := st.Sent[alias]
		if m.MemoryOrigin == selfmemory.OriginSystemSelf || m.Category == selfmemory.OriginSystemSelf || m.AppliesTo == selfmemory.OriginSystemSelf {
			continue
		}
		text := clipPreviewRunes(HideIdentifiers(strings.TrimSpace(m.Text)), min(220, remaining))
		if text == "" {
			continue
		}
		hasVault = hasVault || m.PrivacyDrawer == "vault"
		e.Memories = append(e.Memories, auditEvidenceItem{Alias: clipPreviewRunes(alias, 24), Text: text})
		remaining -= utf8.RuneCountInString(text)
		if remaining == 0 || len(e.Memories) == 16 {
			break
		}
	}
	if len(st.Sources) > 0 {
		remaining += share
	}
	for _, alias := range auditAliases(st.Sources, answer.Used) {
		s := st.Sources[alias]
		text := clipPreviewRunes(strings.TrimSpace(s.Text), min(320, remaining))
		if text == "" || s.Kind == selfmemory.OriginSystemSelf {
			continue
		}
		e.Sources = append(e.Sources, auditEvidenceItem{Alias: clipPreviewRunes(alias, 24), Label: clipPreviewRunes(s.Label, 64), Text: text})
		remaining -= utf8.RuneCountInString(text)
		if remaining == 0 || len(e.Sources) == 8 {
			break
		}
	}
	if findings != "" {
		e.ToolFindings = clipPreviewRunes(findings, remaining+share)
	}
	if len(input.Actions)+len(e.Memories)+len(e.Sources) == 0 && e.ToolFindings == "" {
		return nil, false, false
	}
	payload, err := json.Marshal(input)
	return payload, hasVault, err == nil
}

type AuditVerdict struct {
	Pass       bool   `json:"pass"`
	Severity   string `json:"severity"`
	Issue      string `json:"issue"`
	Correction string `json:"correction"`
}

func ParseAuditVerdict(raw string) (AuditVerdict, error) {
	body, ok := prompts.StripJSONFence(raw)
	// A missing or null pass must not be interpreted as a rejection.
	var parsed struct {
		Pass       *bool   `json:"pass"`
		Severity   *string `json:"severity"`
		Issue      *string `json:"issue"`
		Correction *string `json:"correction"`
	}
	if !ok || modelcall.DecodeStrict([]byte(body), &parsed) != nil || parsed.Pass == nil || parsed.Severity == nil || parsed.Issue == nil || parsed.Correction == nil {
		return AuditVerdict{}, memory.ErrInvalid
	}
	return AuditVerdict{*parsed.Pass, *parsed.Severity, *parsed.Issue, *parsed.Correction}, nil
}

func (v AuditVerdict) hardDefect() bool {
	return !v.Pass && strings.EqualFold(strings.TrimSpace(v.Severity), "hard")
}

func SanitizeAuditCorrection(userText, replyText string, v AuditVerdict) (string, bool) {
	text := strings.TrimSpace(v.Correction)
	if !v.hardDefect() || text == "" || strings.ContainsRune(text, '\x00') || HasEditorialLeak(userText, replyText, text) {
		return "", false
	}
	for _, marker := range []string{"审核", "审稿", "提示词", "自查", "复核", "模型", "原草稿", "初稿", "明察"} {
		if strings.Contains(text, marker) {
			return "", false
		}
	}
	text = strings.TrimSpace(clipPreviewRunes(text, 240))
	return text, text != ""
}
