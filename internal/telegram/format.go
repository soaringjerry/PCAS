package telegram

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/telegram/tghtml"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

const (
	maxTurnChunks       = 3
	maxTurnChunkUnits   = 3750
	maxTotalTurnUnits   = 10500
	shortOptionMaxUTF16 = 12
)

func clip(s string, n int) string {
	return tghtml.ClipPlain(s, n)
}

func cardItems[T any](items any) []T {
	b, _ := json.Marshal(items)
	var out []T
	_ = json.Unmarshal(b, &out)
	return out
}

func date(s *string, loc *time.Location) string {
	if s == nil || *s == "" {
		return "未定"
	}
	if t, err := time.Parse(time.RFC3339, *s); err == nil {
		local := t.In(loc)
		nowYear := time.Now().In(loc).Year()
		if local.Year() != nowYear {
			return local.Format("2006-01-02 15:04")
		}
		return local.Format("01-02 15:04")
	}
	return clip(*s, 20)
}

func singleLine(s string) string {
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

// format formats a secretary turn into a single Telegram HTML message (clipped
// safely within Telegram's 4096 limit) plus inline keyboard buttons, always
// prioritizing receipts, cards, and clarifying questions over verbose reply text.
func format(turn workspace.SecretaryTurn, prefix, timezone string) (string, [][]button) {
	parts, rows := buildTurnParts(turn, prefix, timezone)
	return assembleSingleMessage(parts), rows
}

// formatChunks renders a secretary turn as rich, Telegram-compliant HTML split
// cleanly into 1..3 balanced chunks so detailed replies are never chopped off
// mid-sentence or mid-tag, while keeping receipts, cards, clarifying questions,
// and buttons reliably preserved on the final chunk.
func formatChunks(turn workspace.SecretaryTurn, prefix, timezone string) ([]string, [][]button) {
	parts, rows := buildTurnParts(turn, prefix, timezone)
	return assembleChunks(parts), rows
}

type turnParts struct {
	prefixHTML  string
	replyHTML   string
	bubblesHTML []string
	footerHTML  string // receipts + cards + team collaboration summary
	askHTML     string
}

func buildTurnParts(turn workspace.SecretaryTurn, prefix, timezone string) (turnParts, [][]button) {
	loc, err := time.LoadLocation(timezone)
	if err != nil || strings.TrimSpace(timezone) == "" {
		loc = time.UTC
	}

	var parts turnParts
	var rows [][]button

	// 1. Voice memo transcript or inbound prefix in a sleek native quote bar.
	if prefix = strings.TrimSpace(prefix); prefix != "" {
		parts.prefixHTML = formatPrefixBlock(prefix)
	}

	// 2. Conversational reply (or natural multi-bubble short messages) rendered into Telegram HTML.
	if len(turn.Bubbles) >= 2 {
		for _, b := range turn.Bubbles {
			if trimmed := strings.TrimSpace(b); trimmed != "" {
				parts.bubblesHTML = append(parts.bubblesHTML, tghtml.MarkdownToHTML(trimmed))
			}
		}
	}
	if reply := strings.TrimSpace(turn.Reply); reply != "" {
		parts.replyHTML = tghtml.MarkdownToHTML(reply)
	} else if len(parts.bubblesHTML) > 0 {
		parts.replyHTML = strings.Join(parts.bubblesHTML, "\n\n")
	}

	// 3. Action receipts + structured provenance cards + collapsible team summary.
	var footers []string
	if receiptBlock, undoRows := formatReceiptsBlock(turn.Receipts); receiptBlock != "" {
		footers = append(footers, receiptBlock)
		rows = append(rows, undoRows...)
	}
	for _, card := range turn.Cards {
		if block := formatCardBlock(card, loc); block != "" {
			footers = append(footers, block)
		}
	}
	if teamBlock := formatTeamSummaryBlock(turn.TeamSummary, turn.TeamSteps); teamBlock != "" {
		footers = append(footers, teamBlock)
	}
	parts.footerHTML = strings.Join(footers, "\n\n")

	// 4. Clarifying question & smart-packed option buttons (always preserved).
	if turn.Ask != nil {
		parts.askHTML = formatAskBlock(turn.Ask)
		rows = append(rows, packOptionButtons(turn.Ask.Options, 90-len(rows))...)
	}
	return parts, rows
}

func joinNonEmpty(items ...string) string {
	var kept []string
	for _, item := range items {
		if s := strings.TrimSpace(item); s != "" {
			kept = append(kept, s)
		}
	}
	return strings.Join(kept, "\n\n")
}

func assembleSingleMessage(p turnParts) string {
	prefixHTML := p.prefixHTML
	replyHTML := p.replyHTML
	footerHTML := p.footerHTML
	askHTML := p.askHTML

	if prefixHTML == "" && replyHTML == "" && footerHTML == "" && askHTML == "" {
		return "收到。"
	}

	// Reserve space for ask, then footer (receipts/cards), then prefix, then reply.
	maxVisible := tghtml.SafeChunkUTF16
	askUnits := tghtml.VisibleUTF16Len(askHTML)
	remaining := maxVisible - askUnits
	if askHTML != "" {
		remaining -= 2
	}
	if remaining < 0 {
		remaining = 0
	}

	// Cap footer if extreme (e.g., 10,000-emoji task titles) while keeping ask intact.
	footerBudget := remaining
	if prefixHTML != "" || replyHTML != "" {
		footerBudget = min(remaining, 1600)
	}
	if footerHTML != "" && tghtml.VisibleUTF16Len(footerHTML) > footerBudget {
		footerHTML = tghtml.ClipHTML(footerHTML, max(footerBudget, 120))
	}
	footerUnits := tghtml.VisibleUTF16Len(footerHTML)
	bodyRemaining := remaining - footerUnits
	if footerHTML != "" {
		bodyRemaining -= 2
	}

	if prefixHTML != "" && tghtml.VisibleUTF16Len(prefixHTML) > min(bodyRemaining, 700) {
		prefixHTML = tghtml.ClipHTML(prefixHTML, max(min(bodyRemaining, 700), 80))
	}
	prefixUnits := tghtml.VisibleUTF16Len(prefixHTML)
	replyBudget := bodyRemaining - prefixUnits
	if prefixHTML != "" {
		replyBudget -= 2
	}
	if replyHTML != "" {
		if replyBudget < 80 {
			replyHTML = ""
		} else if tghtml.VisibleUTF16Len(replyHTML) > replyBudget {
			replyHTML = tghtml.ClipHTML(replyHTML, replyBudget)
		}
	}

	combined := joinNonEmpty(prefixHTML, replyHTML, footerHTML, askHTML)
	if combined == "" {
		return "收到。"
	}
	// Guarantee raw rune safety (<= 4096) even when dense markup is present.
	if rawRunes := utf8.RuneCountInString(combined); rawRunes > tghtml.MaxMessageUTF16 {
		overhead := rawRunes - tghtml.VisibleUTF16Len(combined)
		if overhead < 0 {
			overhead = 0
		}
		targetVisible := tghtml.MaxMessageUTF16 - overhead - 16
		if askHTML != "" {
			bodyOnly := joinNonEmpty(prefixHTML, replyHTML, footerHTML)
			avail := targetVisible - tghtml.VisibleUTF16Len(askHTML) - 2
			if avail < 120 {
				avail = 120
			}
			// Keep footer intact by clipping reply first when possible.
			if replyHTML != "" && footerHTML != "" {
				replyAvail := avail - tghtml.VisibleUTF16Len(prefixHTML) - tghtml.VisibleUTF16Len(footerHTML) - 6
				if replyAvail >= 80 {
					return joinNonEmpty(prefixHTML, tghtml.ClipHTML(replyHTML, replyAvail), footerHTML, askHTML)
				}
			}
			return tghtml.ClipHTML(bodyOnly, avail) + "\n\n" + askHTML
		}
		if targetVisible < 120 {
			targetVisible = 120
		}
		return tghtml.ClipHTML(combined, targetVisible)
	}
	return combined
}

func assembleChunks(p turnParts) []string {
	prefixHTML := p.prefixHTML
	replyHTML := p.replyHTML
	footerHTML := p.footerHTML
	askHTML := p.askHTML

	if len(p.bubblesHTML) >= 2 {
		return assembleMultiBubbleChunks(p)
	}

	if prefixHTML == "" && replyHTML == "" && footerHTML == "" && askHTML == "" {
		return []string{"收到。"}
	}

	// Fast path: everything fits comfortably in one clean Telegram message.
	full := joinNonEmpty(prefixHTML, replyHTML, footerHTML, askHTML)
	if tghtml.VisibleUTF16Len(full) <= maxTurnChunkUnits && utf8.RuneCountInString(full) <= tghtml.MaxMessageUTF16 {
		return []string{full}
	}

	// Reserve budget for tail sections (receipts/cards + clarifying question) so a
	// verbose reply never drops action receipts, sources, or questions.
	if footerHTML != "" && tghtml.VisibleUTF16Len(footerHTML) > 2200 {
		footerHTML = tghtml.ClipHTML(footerHTML, 2200)
	}
	tailHTML := joinNonEmpty(footerHTML, askHTML)
	tailUnits := tghtml.VisibleUTF16Len(tailHTML)

	bodyCap := maxTotalTurnUnits - tailUnits - 40
	if bodyCap < 600 {
		bodyCap = 600
	}
	if prefixHTML != "" && tghtml.VisibleUTF16Len(prefixHTML) > 800 {
		prefixHTML = tghtml.ClipHTML(prefixHTML, 800)
	}
	replyCap := bodyCap - tghtml.VisibleUTF16Len(prefixHTML)
	if replyCap < 400 {
		replyCap = 400
	}
	if replyHTML != "" && tghtml.VisibleUTF16Len(replyHTML) > replyCap {
		replyHTML = tghtml.ClipHTML(replyHTML, replyCap)
	}

	leadHTML := joinNonEmpty(prefixHTML, replyHTML)
	var chunks []string
	if leadHTML != "" {
		chunks = splitRespectingRawLimit(leadHTML, maxTurnChunkUnits)
		if len(chunks) > maxTurnChunks {
			kept := strings.Join(chunks[:maxTurnChunks], "\n\n")
			chunks = splitRespectingRawLimit(tghtml.ClipHTML(kept, maxTurnChunks*maxTurnChunkUnits-tailUnits-120), maxTurnChunkUnits)
			if len(chunks) > maxTurnChunks {
				chunks = chunks[:maxTurnChunks]
			}
		}
	}

	if tailHTML != "" {
		if len(chunks) == 0 {
			chunks = splitRespectingRawLimit(tailHTML, maxTurnChunkUnits)
		} else {
			last := chunks[len(chunks)-1]
			combined := last + "\n\n" + tailHTML
			if tghtml.VisibleUTF16Len(combined) <= tghtml.MaxMessageUTF16-64 && utf8.RuneCountInString(combined) <= tghtml.MaxMessageUTF16 {
				chunks[len(chunks)-1] = combined
			} else if len(chunks) < maxTurnChunks {
				chunks = append(chunks, splitRespectingRawLimit(tailHTML, maxTurnChunkUnits)...)
			} else {
				// Trim the final body chunk slightly so receipts/cards/question ALWAYS land cleanly.
				budget := maxTurnChunkUnits - tailUnits - 16
				if budget < 200 {
					budget = 200
				}
				trimmedLast := tghtml.ClipHTML(last, budget)
				merged := trimmedLast + "\n\n" + tailHTML
				if utf8.RuneCountInString(merged) > tghtml.MaxMessageUTF16 {
					merged = tghtml.ClipHTML(trimmedLast, max(budget-400, 120)) + "\n\n" + tailHTML
				}
				chunks[len(chunks)-1] = merged
			}
		}
	}
	if len(chunks) == 0 {
		return []string{"收到。"}
	}
	return chunks
}

func splitRespectingRawLimit(htmlStr string, maxUnits int) []string {
	chunks := tghtml.SplitHTML(htmlStr, maxUnits)
	out := make([]string, 0, len(chunks))
	for _, ch := range chunks {
		if utf8.RuneCountInString(ch) <= tghtml.MaxMessageUTF16 {
			out = append(out, ch)
			continue
		}
		// Dense markup (e.g., many long <a href="..."> tags) can push raw runes
		// past 4096 even when visible UTF-16 is smaller; split tighter cleanly.
		tighter := maxUnits * 2 / 3
		if tighter < 1200 {
			tighter = 1200
		}
		for _, sub := range tghtml.SplitHTML(ch, tighter) {
			if utf8.RuneCountInString(sub) > tghtml.MaxMessageUTF16 {
				sub = tghtml.ClipHTML(sub, 2000)
			}
			out = append(out, sub)
		}
	}
	return out
}

func formatPrefixBlock(prefix string) string {
	const voiceTag = "🎤 听到："
	if strings.HasPrefix(prefix, voiceTag) {
		heard := strings.TrimSpace(strings.TrimPrefix(prefix, voiceTag))
		inner := "🎤 <b>听到</b>：" + tghtml.Escape(clip(heard, 900))
		return tghtml.AutoBlockquote(inner, 3, 180)
	}
	return tghtml.AutoBlockquote(tghtml.Escape(clip(prefix, 900)), 3, 180)
}

func formatReceiptsBlock(receipts []workspace.DeskReceipt) (string, [][]button) {
	if len(receipts) == 0 {
		return "", nil
	}
	var lines []string
	var rows [][]button
	for _, r := range receipts {
		text := strings.TrimSpace(r.Text)
		// The hand-off receipt repeats the whole brief written for the agent;
		// in a chat it is enough to say who has it and that the result will follow.
		if r.Op == "delegate" && r.Status != "skipped" && r.Status != "failed" {
			who, _, _ := strings.Cut(text, "：")
			text = who + "，做完会发到这里"
		}
		clipped := clip(text, 240)
		escaped := tghtml.Escape(clipped)
		switch {
		case r.Undone:
			lines = append(lines, "↩️ <s>"+escaped+"</s> <i>（已撤销）</i>")
		case r.Status == "failed":
			line := "⚠️ " + escaped
			if reason := strings.TrimSpace(r.Reason); reason != "" && !strings.Contains(text, reason) {
				line += " <i>（" + tghtml.Escape(clip(reason, 80)) + "）</i>"
			}
			lines = append(lines, line)
		case r.Status == "skipped":
			lines = append(lines, "· "+escaped)
		default:
			lines = append(lines, "✓ "+escaped)
		}
		if r.Undoable && !r.Undone && r.ActionID != nil && len(*r.ActionID) <= 62 {
			rows = append(rows, []button{{Text: "↩️ 撤销 " + clip(r.Text, 18), Data: "u:" + *r.ActionID}})
		}
	}
	if len(lines) == 0 {
		return "", rows
	}
	if len(lines) == 1 {
		return tghtml.Blockquote(lines[0]), rows
	}
	inner := "📋 <b>执行回执</b>\n" + strings.Join(lines, "\n")
	return tghtml.AutoBlockquote(inner, 5, 320), rows
}

func formatCardBlock(card workspace.DeskCard, loc *time.Location) string {
	switch card.Kind {
	case "sources":
		items := cardItems[workspace.DeskSourceItem](card.Items)
		if len(items) == 0 {
			return ""
		}
		var quoteLines []string
		seen := make(map[string]bool, len(items))
		for _, item := range items {
			txt := singleLine(item.Text)
			if txt == "" || seen[txt] {
				continue
			}
			seen[txt] = true
			if len(quoteLines) >= 6 {
				break
			}
			timePrefix := ""
			if item.At != nil && strings.TrimSpace(*item.At) != "" {
				timePrefix = "<code>" + tghtml.Escape(date(item.At, loc)) + "</code> "
			}
			quoteLines = append(quoteLines, "• "+timePrefix+tghtml.Escape(clip(txt, 140)))
		}
		if len(quoteLines) == 0 {
			return tghtml.Blockquote(fmt.Sprintf("📎 <b>依据 %d 条记录</b>", len(items)))
		}
		header := fmt.Sprintf("📎 <b>依据 %d 条记录</b>", len(items))
		if len(items) > len(quoteLines) {
			quoteLines = append(quoteLines, fmt.Sprintf("<i>… 还有 %d 条依据</i>", len(items)-len(quoteLines)))
		}
		return tghtml.ExpandableBlockquote(header + "\n" + strings.Join(quoteLines, "\n"))

	case "links":
		items := cardItems[workspace.DeskLinkItem](card.Items)
		if len(items) == 0 {
			return ""
		}
		var lines []string
		for _, item := range items {
			if strings.TrimSpace(item.URL) != "" {
				lines = append(lines, "• "+tghtml.FormatLink(item.URL, ""))
			} else if strings.TrimSpace(item.Host) != "" {
				lines = append(lines, "• "+tghtml.Escape(clip(item.Host, 100)))
			}
		}
		if len(lines) == 0 {
			return ""
		}
		inner := "🔗 <b>参考链接</b>\n" + strings.Join(lines, "\n")
		return tghtml.AutoBlockquote(inner, 4, 280)

	case "timeline":
		items := cardItems[workspace.DeskTimelineItem](card.Items)
		if len(items) == 0 {
			return ""
		}
		title := strings.TrimSpace(card.Title)
		if title == "" {
			title = "相关记录"
		}
		var lines []string
		for i, item := range items {
			if i >= 8 {
				lines = append(lines, fmt.Sprintf("<i>… 还有 %d 条记录</i>", len(items)-i))
				break
			}
			icon := "•"
			suffix := ""
			body := tghtml.Escape(clip(singleLine(item.Text), 150))
			switch item.Status {
			case "done":
				icon = "✅"
			case "dropped":
				icon = "✕"
				body = "<s>" + body + "</s>"
				suffix = " <i>· 已取消</i>"
			case "changed":
				icon = "🔄"
				suffix = " <i>· 已变更</i>"
			}
			if len(item.Mentions) > 0 {
				var names []string
				for _, m := range item.Mentions {
					if name := strings.TrimSpace(m.Name); name != "" {
						names = append(names, name)
						if len(names) >= 2 {
							break
						}
					}
				}
				if len(names) > 0 {
					suffix += " <i>· " + tghtml.Escape(strings.Join(names, "、")) + "</i>"
				}
			}
			lines = append(lines, fmt.Sprintf("%s <code>%s</code> %s%s", icon, tghtml.Escape(date(item.At, loc)), body, suffix))
		}
		inner := "🕰 <b>" + tghtml.Escape(title) + "</b>\n" + strings.Join(lines, "\n")
		return tghtml.AutoBlockquote(inner, 4, 280)

	case "tasks":
		items := cardItems[workspace.DeskTaskItem](card.Items)
		if len(items) == 0 {
			return ""
		}
		var lines []string
		for i, item := range items {
			if i >= 8 {
				lines = append(lines, fmt.Sprintf("<i>… 还有 %d 项待办</i>", len(items)-i))
				break
			}
			icon := "○"
			titleHTML := "<b>" + tghtml.Escape(clip(item.Title, 140)) + "</b>"
			switch item.Status {
			case "done":
				icon = "✅"
				titleHTML = "<s>" + tghtml.Escape(clip(item.Title, 140)) + "</s>"
			case "doing":
				icon = "🔵"
			case "waiting":
				icon = "⏳"
			}
			dueStr := "<code>" + tghtml.Escape(date(item.Due, loc)) + "</code>"
			proj := ""
			if item.Project != nil && strings.TrimSpace(*item.Project) != "" {
				proj = " <i>[" + tghtml.Escape(clip(*item.Project, 24)) + "]</i>"
			}
			lines = append(lines, fmt.Sprintf("%s %s · %s%s", icon, titleHTML, dueStr, proj))
		}
		inner := "📌 <b>相关待办</b>\n" + strings.Join(lines, "\n")
		return tghtml.AutoBlockquote(inner, 5, 280)
	}
	return ""
}

func assembleMultiBubbleChunks(p turnParts) []string {
	prefixHTML := p.prefixHTML
	footerHTML := p.footerHTML
	askHTML := p.askHTML
	if footerHTML != "" && tghtml.VisibleUTF16Len(footerHTML) > 2200 {
		footerHTML = tghtml.ClipHTML(footerHTML, 2200)
	}
	if prefixHTML != "" && tghtml.VisibleUTF16Len(prefixHTML) > 800 {
		prefixHTML = tghtml.ClipHTML(prefixHTML, 800)
	}
	tailHTML := joinNonEmpty(footerHTML, askHTML)

	var chunks []string
	for i, b := range p.bubblesHTML {
		if i == 0 && prefixHTML != "" {
			b = joinNonEmpty(prefixHTML, b)
		}
		chunks = append(chunks, splitRespectingRawLimit(b, maxTurnChunkUnits)...)
	}
	if len(chunks) == 0 {
		if tailHTML != "" {
			return splitRespectingRawLimit(tailHTML, maxTurnChunkUnits)
		}
		return []string{"收到。"}
	}
	if tailHTML != "" {
		last := chunks[len(chunks)-1]
		combined := last + "\n\n" + tailHTML
		if tghtml.VisibleUTF16Len(combined) <= tghtml.MaxMessageUTF16-64 && utf8.RuneCountInString(combined) <= tghtml.MaxMessageUTF16 {
			chunks[len(chunks)-1] = combined
		} else {
			chunks = append(chunks, splitRespectingRawLimit(tailHTML, maxTurnChunkUnits)...)
		}
	}
	if len(chunks) > 5 {
		chunks = chunks[:5]
	}
	return chunks
}

func formatTeamSummaryBlock(summary string, steps []workspace.TeamStep) string {
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return ""
	}
	header := "<b>" + tghtml.Escape(clip(summary, 200)) + "</b>"
	if len(steps) == 0 {
		return tghtml.Blockquote(header)
	}
	var lines []string
	for i, st := range steps {
		if i >= 8 {
			lines = append(lines, fmt.Sprintf("<i>… 还有 %d 步，详见观测台</i>", len(steps)-i))
			break
		}
		who := strings.TrimSpace(st.RoleName)
		if who == "" {
			who = strings.TrimSpace(st.Role)
		}
		if who == "" {
			who = st.Tool
		}
		detail := strings.TrimSpace(st.Summary)
		if detail == "" {
			detail = st.Tool
		}
		dur := ""
		if st.DurationMS > 0 {
			dur = fmt.Sprintf(" <i>(%dms)</i>", st.DurationMS)
		}
		errTag := ""
		if st.Error != "" {
			errTag = " ⚠️"
		}
		round := st.Round
		if round <= 0 {
			round = 1
		}
		line := fmt.Sprintf("• <code>R%d</code> %s：%s%s%s", round, tghtml.Escape(who), tghtml.Escape(clip(detail, 100)), dur, errTag)
		if reason := singleLine(st.Reason); reason != "" {
			line += "\n   <i>↳ 原因：" + tghtml.Escape(clip(reason, 80)) + "</i>"
		}
		lines = append(lines, line)
	}
	return tghtml.ExpandableBlockquote(header + "\n" + strings.Join(lines, "\n"))
}

func formatAskBlock(ask *workspace.DeskAsk) string {
	if ask == nil || strings.TrimSpace(ask.Question) == "" {
		return ""
	}
	return "❓ <b>" + tghtml.Escape(clip(strings.TrimSpace(ask.Question), 500)) + "</b>"
}

// packOptionButtons packs short clarifying choices 2 per row for compact mobile
// tapping while keeping longer choices on comfortable full-width rows.
func packOptionButtons(options []string, maxRows int) [][]button {
	if len(options) == 0 || maxRows <= 0 {
		return nil
	}
	var rows [][]button
	var pending []button
	flush := func() {
		if len(pending) > 0 && len(rows) < maxRows {
			rows = append(rows, pending)
			pending = nil
		}
	}
	for i, option := range options {
		if len(rows) >= maxRows {
			break
		}
		label := clip(strings.TrimSpace(option), 60)
		btn := button{Text: label, Data: fmt.Sprintf("a:%d", i)}
		if tghtml.UTF16Len(label) <= shortOptionMaxUTF16 {
			pending = append(pending, btn)
			if len(pending) == 2 {
				flush()
			}
		} else {
			flush()
			if len(rows) < maxRows {
				rows = append(rows, []button{btn})
			}
		}
	}
	flush()
	return rows
}
