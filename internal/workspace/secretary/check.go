package secretary

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func intPointerValue(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

// ShouldSelfcheck separates the cost of reading memory from the need to
// reconsider a draft. Only evidence added after generation counts.
func ShouldSelfcheck(answer Output, addedMemory bool) bool {
	return addedMemory || (answer.MissingKeyInfo && len(answer.Actions) > 0) || NeedsCheck(answer)
}

// NeedsCheck flags destructive or external proposals even from providers
// without schema enforcement. It does not authorize any new operation.
func NeedsCheck(out Output) bool {
	removals := 0
	for _, a := range out.Actions {
		op := strings.ToLower(strings.TrimSpace(a.Op))
		if strings.Contains(op, "delete") || strings.Contains(op, "send") {
			return true
		}
		for part := range strings.SplitSeq(op, "_") {
			switch part {
			case "remove", "erase", "purge", "wipe", "clear", "destroy", "overwrite", "drop", "revoke",
				"external", "publish", "share", "forward", "submit", "post", "broadcast", "export",
				"pay", "payment", "transfer", "purchase", "refund", "bulk", "batch":
				return true
			}
		}
		// A single cancellation or date dismissal is reversible. Review
		// batches that would remove several commitments from view.
		switch op {
		case "close_date":
			if a.As == "dropped" {
				removals++
			}
		case "update":
			if status, _ := TextField(a.Set, "status"); status == "cancelled" {
				removals++
			}
		}
		if removals > 1 {
			return true
		}
	}
	return false
}

// HasEditorialLeak detects review commentary introduced by a self-check.
// A term already used by the owner or the draft can be part of the subject.
func HasEditorialLeak(userText, beforeText, afterText string) bool {
	for _, marker := range []string{"上一版", "原草稿", "初稿", "待自查", "自查后", "自查发现", "已修正", "已自查", "经自查", "复核后", "复核发现"} {
		if strings.Contains(afterText, marker) && !strings.Contains(userText, marker) && !strings.Contains(beforeText, marker) {
			return true
		}
	}
	return false
}

// Keep the constrained action slots, including skips, even if the text
// and its accompanying citations must revert to the draft.
func guardCheckedReply(userText string, before, after Output) Output {
	draft := before.Reply + "\n" + strings.Join(before.Bubbles, "\n")
	checked := after.Reply + "\n" + strings.Join(after.Bubbles, "\n")
	if HasEditorialLeak(userText, draft, checked) {
		before.Actions = after.Actions
		return before
	}
	return after
}

// Slots stay in their original order so N references cannot be rebound. A
// rejected revision keeps the original slot; the checker cannot add authority.
// ConstrainCheck returns the answer after its self-check. The check can
// drop an action or correct its fields. It cannot add an action, move an
// action to another item, project, or document, or change what is remembered.
func ConstrainCheck(before, after Output) Output {
	actions := append([]Action{}, before.Actions...)
	for i := len(after.Actions); i < len(actions); i++ {
		actions[i].SelfcheckDropped = true
	}
	for i, a := range after.Actions {
		if i >= len(actions) {
			break
		}
		old := before.Actions[i]
		if a.Op == "skip" {
			actions[i].SelfcheckDropped = true
			continue
		}
		if old.Op == "delegate" && (old.Kind != a.Kind || pointerValue(old.DocumentID) != pointerValue(a.DocumentID) || intPointerValue(old.BaseVersion) != intPointerValue(a.BaseVersion)) || old.Op == "add_steps" && len(a.Steps) > len(old.Steps) || old.Op == "close_date" && old.As != a.As {
			continue
		}
		if old.ParseErr != nil || a.ParseErr != nil || old.Op != a.Op || old.Ref != a.Ref || pointerValue(old.Project) != pointerValue(a.Project) {
			continue
		}
		// Changing a project in an update redirects the action to another object.
		if string(old.Set["project"]) != string(a.Set["project"]) {
			continue
		}
		actions[i] = a
	}
	after.Actions = actions
	after.MemoryPlan = before.MemoryPlan
	after.Remember = before.Remember
	if len(after.Bubbles) == 0 && len(before.Bubbles) > 0 && strings.TrimSpace(after.Reply) == strings.TrimSpace(before.Reply) {
		after.Bubbles = append([]string{}, before.Bubbles...)
	}
	return after
}

// HeavyTaskText is what the heavy reader is asked about: the owner's
// sentence and the open item.
func HeavyTaskText(text string, this *workspace.Item) string {
	if this != nil {
		text += "\n事项：" + this.Title + "\n" + this.Notes + "\n" + this.Body + "\n目标：" + this.Goal
	}
	return text
}

// AddRead gives each memory that a reader picked an alias, unless the turn
// already showed it, and returns the lines that are added to the model input.
// withTrust is true for the reading before the answer.
func AddRead(sent map[string]workspace.Memory, picked []workspace.Memory, loc *time.Location, withTrust bool) string {
	return addRead(sent, picked, loc, withTrust, nil)
}

func addRead(sent map[string]workspace.Memory, picked []workspace.Memory, loc *time.Location, withTrust bool, clipped map[string]bool) string {
	return addReadMarked(nil, sent, picked, loc, withTrust, clipped, nil)
}

func addReadMarked(g *memory.ContextGateway, sent map[string]workspace.Memory, picked []workspace.Memory, loc *time.Location, withTrust bool, clipped map[string]bool, written *inputWrites) string {
	var out strings.Builder
	for _, m := range picked {
		alias := ""
		for id, old := range sent {
			if old.ID == m.ID {
				alias = id
				break
			}
		}
		fresh := alias == ""
		if fresh {
			alias = contextbuilder.PreferredAlias("M", m.ShortID, sent)
		} else if !clipped[alias] {
			g.Evict(memory.ContextEvent{Ref: claim(alias, m).Ref, Alias: alias, Actor: "reader", Role: "reader", Reason: "duplicate", Note: "已提供完整记忆"})
			continue
		}
		if !g.Admit(memory.ContextEvent{Ref: claim(alias, m).Ref, Alias: alias, Role: "reader", Source: "retrieval", Layer: "L4a", Drawer: m.PrivacyDrawer, Note: "重档选用"}) {
			continue
		}
		if fresh {
			sent[alias] = m
		} else {
			delete(clipped, alias)
		}
		if withTrust {
			line := fmt.Sprintf("重档读者补充 [%s / trust=%s] %s\n", alias, m.Trust, HideIdentifiers(m.Text+contextbuilder.MemorySuffix(m, loc)))
			out.WriteString("\n" + line)
			written.add(claim(alias, m).Ref, "other", line)
		} else {
			fmt.Fprintf(&out, "\n重读补充 [%s] %s\n", alias, HideIdentifiers(m.Text))
		}
	}
	return out.String()
}

// PlannedGroups returns the keys of the groups that the answer names by
// their permanent typed pointer (AR*/PJ*/TP*/PE*/OR*/PL*/E*/SF:*), raw key,
// or legacy positional alias G1, G2, and so on.
func PlannedGroups(aliases []string, index []workspace.StatusCardRef) []string {
	keys := []string{}
	for _, alias := range aliases {
		if g, ok := contextbuilder.MatchDirectoryAlias(alias, index); ok {
			keys = append(keys, g.Key)
		}
	}
	return keys
}

// SelfcheckSkipped is the receipt of a self-check that did not finish. The
// draft is kept.
func SelfcheckSkipped(err error) workspace.DeskReceipt {
	text := "自查未完成，保留了原稿。"
	if errors.Is(err, ai.ErrUnsupportedCapability) {
		text = "当前模型不支持自查所需的输出格式，保留了原稿。"
	}
	return workspace.DeskReceipt{Op: "selfcheck", Text: text, Status: "skipped", Reason: ErrorType("selfcheck", err)}
}

// SelfcheckApplication says what became of the self-check call of a turn:
// "applied", "skipped" when the check failed, or "not_applicable" when the
// turn did not finish. reason is the class of the check's failure.
func SelfcheckApplication(checkErr, turnErr error) (application, reason string) {
	application = "applied"
	if checkErr != nil {
		application, reason = "skipped", ErrorType("selfcheck", checkErr)
	}
	if turnErr != nil {
		application = "not_applicable"
	}
	return application, reason
}

// AnswerApplication says what became of the answer call of a turn: "applied",
// or "not_applicable" with the class of the failure of the turn.
func AnswerApplication(stage string, turnErr error) (application, reason string) {
	if turnErr != nil {
		return "not_applicable", ErrorType(stage, turnErr)
	}
	return "applied", ""
}

// CaptureReceipt is what the owner reads when a turn did not finish. unordered
// is true when the turn lost its place in the conversation; hasText is false
// when the owner sent attachments only.
func CaptureReceipt(stage string, err error, unordered, hasText bool) string {
	text := CaptureText(stage, err)
	if unordered {
		text = "已记下原话；这轮操作未完成，为避免覆盖后续改动，请重新说明要做的事"
	}
	if !hasText {
		text = strings.Replace(text, "已记下原话", "附件已存好", 1)
	}
	return text
}
