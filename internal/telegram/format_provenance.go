package telegram

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/telegram/tghtml"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// Resolve the visible evidence first, even when the timeline arrived before it.
func formatProvenanceCards(cards []workspace.DeskCard, loc *time.Location, replyHTML string) string {
	var tasks []workspace.DeskTaskItem
	var timelines []workspace.DeskCard
	var sources []workspace.DeskSourceItem
	var links []workspace.DeskLinkItem
	for _, card := range cards {
		switch card.Kind {
		case "tasks":
			tasks = append(tasks, cardItems[workspace.DeskTaskItem](card.Items)...)
		case "timeline":
			timelines = append(timelines, card)
		case "sources":
			sources = append(sources, cardItems[workspace.DeskSourceItem](card.Items)...)
		case "links":
			links = append(links, cardItems[workspace.DeskLinkItem](card.Items)...)
		}
	}
	shown := map[string]bool{}
	evidence := formatSources(sources, loc, shown)
	blocks := []string{formatTasks(tasks, loc)}
	for _, card := range timelines {
		blocks = append(blocks, formatTimeline(card, loc, shown))
	}
	return joinNonEmpty(append(blocks, evidence, formatLinks(links, replyHTML))...)
}

func formatTasks(items []workspace.DeskTaskItem, loc *time.Location) string {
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

func formatTimeline(card workspace.DeskCard, loc *time.Location, shown map[string]bool) string {
	items := cardItems[workspace.DeskTimelineItem](card.Items)
	title := cmp.Or(strings.TrimSpace(card.Title), "相关记录")
	if title == "相关记录" {
		items = slices.DeleteFunc(items, func(item workspace.DeskTimelineItem) bool {
			return item.Status == "" && len(item.Mentions) == 0 && shown[singleLine(item.Text)]
		})
	}
	if len(items) == 0 {
		return ""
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
}

func sourceBadge(item workspace.DeskSourceItem) string {
	switch strings.ToLower(strings.TrimSpace(item.Connector)) {
	case "gmail":
		return "Gmail"
	case "x", "twitter":
		return "X"
	case "telegram":
		return "Telegram"
	case "desk", "capture", "desk-incomplete":
		return "对话"
	case "google_calendar", "ics":
		return "日历"
	case "upload", "document":
		return "文档"
	case "source":
		return "原件"
	}
	if item.Kind == "source" {
		return "原件"
	}
	return ""
}

func cleanEvidenceSnippet(text string) string {
	plain := tghtml.StripToPlain(tghtml.MarkdownToHTML(text))
	return strings.TrimLeft(singleLine(plain), "▎• ")
}

func clipEvidence(text string, limit int) string {
	runes := []rune(text)
	if len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return text
}

func formatSources(items []workspace.DeskSourceItem, loc *time.Location, shown map[string]bool) string {
	if len(items) == 0 {
		return ""
	}
	var channels, lines []string
	var hasConnector, hasSource, hasClaim bool
	for _, item := range items {
		badge := sourceBadge(item)
		channel := badge
		if channel == "" && item.Kind == "claim" {
			channel = "记忆"
		}
		hasConnector = hasConnector || strings.TrimSpace(item.Connector) != ""
		hasSource = hasSource || item.Kind == "source"
		hasClaim = hasClaim || item.Kind == "claim"
		if channel != "" && !slices.Contains(channels, channel) {
			channels = append(channels, channel)
		}

		key := singleLine(item.Text)
		if len(lines) >= 6 || key == "" || shown[key] {
			continue
		}
		snippet := cleanEvidenceSnippet(item.Text)
		if snippet == "" {
			continue
		}
		shown[key] = true
		line := "• "
		if item.At != nil && strings.TrimSpace(*item.At) != "" {
			line += "<code>" + tghtml.Escape(date(item.At, loc)) + "</code> "
		}
		label := singleLine(item.Label)
		if label != "" && label != "秘书原话" && label != "未完成的秘书原话" && label != key && label != snippet && label != badge {
			if badge != "" {
				badge += " · "
			}
			badge += clipEvidence(label, 28)
		}
		if badge != "" {
			line += "<i>[" + tghtml.Escape(badge) + "]</i> "
		}
		lines = append(lines, line+tghtml.Escape(clipEvidence(snippet, 130)))
	}
	header := fmt.Sprintf("📎 <b>依据 %d 条记录</b>", len(items))
	if len(channels) > 0 && (hasConnector || hasSource && hasClaim) {
		header += " <i>· " + strings.Join(channels, " / ") + "</i>"
	}
	if len(lines) == 0 {
		return tghtml.Blockquote(header)
	}
	if more := len(items) - len(lines); more > 0 {
		lines = append(lines, fmt.Sprintf("<i>… 还有 %d 条依据</i>", more))
	}
	return tghtml.ExpandableBlockquote(header + "\n" + strings.Join(lines, "\n"))
}

func formatLinks(items []workspace.DeskLinkItem, replyHTML string) string {
	seen := map[string]bool{}
	var lines []string
	for _, item := range items {
		key := item.DedupKey()
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		if link := strings.TrimSpace(item.URL); link != "" {
			if strings.Contains(replyHTML, `<a href="`+tghtml.Escape(link)+`">`) {
				continue
			}
			lines = append(lines, "• "+tghtml.FormatLink(link, ""))
		} else {
			lines = append(lines, "• "+tghtml.Escape(clip(strings.TrimSpace(item.Host), 100)))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	inner := "🔗 <b>参考链接</b>\n" + strings.Join(lines, "\n")
	return tghtml.AutoBlockquote(inner, 3, 220)
}

var roleIcons = map[string]string{
	"archivist": "🗂", "scout": "🔭", "butler": "🎩", "shopkeeper": "🏪", "specialist": "🧠",
}

func formatTeamSummaryBlock(summary string, steps []workspace.TeamStep) string {
	summary = strings.TrimSpace(summary)
	if summary == "" && len(steps) == 0 {
		return ""
	}
	header := "<b>" + tghtml.Escape(clip(cmp.Or(summary, "🤝 本轮协作"), 200)) + "</b>"
	if len(steps) == 0 {
		return tghtml.Blockquote(header)
	}
	maxRound := 1
	for _, st := range steps {
		maxRound = max(maxRound, st.Round)
	}
	var lines []string
	for i := 0; i < len(steps); {
		if len(lines) >= 8 {
			lines = append(lines, fmt.Sprintf("<i>… 还有 %d 步，详见观测台</i>", len(steps)-i))
			break
		}
		st := steps[i]
		end := i + 1
		for end < len(steps) && sameTeamStep(st, steps[end]) {
			st.DurationMS += steps[end].DurationMS
			end++
		}
		lines = append(lines, formatTeamStep(st, end-i, maxRound >= 2))
		i = end
	}
	return tghtml.ExpandableBlockquote(header + "\n" + strings.Join(lines, "\n"))
}

// Ignore timing but keep rounds, outcomes and reasons distinct.
func sameTeamStep(a, b workspace.TeamStep) bool {
	a.DurationMS, b.DurationMS = 0, 0
	return a == b
}

func formatTeamStep(st workspace.TeamStep, repeats int, multiRound bool) string {
	line := "• "
	if multiRound {
		line += fmt.Sprintf("<code>R%d</code> ", max(st.Round, 1))
	}
	who := cmp.Or(singleLine(st.RoleName), singleLine(st.Role), st.Tool)
	if icon := roleIcons[st.Role]; icon != "" && !strings.HasPrefix(who, icon) {
		line += icon + " "
	}
	detail := cmp.Or(singleLine(st.Summary), st.Tool)
	line += "<b>" + tghtml.Escape(who) + "</b>：" + tghtml.Escape(clip(detail, 100))
	if repeats > 1 {
		line += fmt.Sprintf(" ×%d", repeats)
	}
	if st.DurationMS >= 1000 {
		line += fmt.Sprintf(" <i>(%.1fs)</i>", float64(st.DurationMS)/1000)
	} else if st.DurationMS > 0 {
		line += fmt.Sprintf(" <i>(%dms)</i>", st.DurationMS)
	}
	if st.Error != "" {
		line += " ⚠️ <i>未跑通</i>"
	}
	if reason := singleLine(st.Reason); reason != "" && !strings.Contains(detail, reason) {
		line += "\n   <i>↳ 原因：" + tghtml.Escape(clip(reason, 80)) + "</i>"
	}
	return line
}
