package telegram

import (
	"context"
	"fmt"
	"html"
	"sort"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/telegram/tghtml"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

var zhWeekdays = [7]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

func formatZHDate(t time.Time) string {
	return fmt.Sprintf("%02d月%02d日 %s", int(t.Month()), t.Day(), zhWeekdays[t.Weekday()])
}

func relativeDayHeading(day, now time.Time) string {
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	targetStart := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, now.Location())
	diffDays := int(targetStart.Sub(todayStart).Hours() / 24)
	label := formatZHDate(targetStart)
	switch diffDays {
	case 0:
		return "今天 · " + label
	case 1:
		return "明天 · " + label
	case 2:
		return "后天 · " + label
	default:
		return label
	}
}

func loadLocation(tz string) *time.Location {
	if strings.TrimSpace(tz) != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	return time.UTC
}

func projectNameMap(projects []workspace.Item) map[string]string {
	m := make(map[string]string, len(projects))
	for _, pr := range projects {
		name := strings.TrimSpace(pr.Name)
		if name == "" {
			name = strings.TrimSpace(pr.Title)
		}
		if pr.ID != "" && name != "" {
			m[pr.ID] = name
		}
	}
	return m
}

func openTasksSorted(tasks []workspace.Item, now time.Time) (overdue []workspace.Item, dueToday []workspace.Item, upcoming []workspace.Item) {
	todayEnd := time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 59, 0, now.Location())
	for _, t := range tasks {
		if t.Status == "done" || t.Status == "archived" || t.Status == "canceled" {
			continue
		}
		if t.Due != "" {
			if dt, err := time.Parse(time.RFC3339, t.Due); err == nil {
				localDue := dt.In(now.Location())
				if localDue.Before(now) {
					overdue = append(overdue, t)
					continue
				}
				if !localDue.After(todayEnd) {
					dueToday = append(dueToday, t)
					continue
				}
			}
		}
		if t.Scheduled != "" {
			if st, err := time.Parse(time.RFC3339, t.Scheduled); err == nil {
				if !st.In(now.Location()).After(todayEnd) {
					dueToday = append(dueToday, t)
					continue
				}
			}
		}
		upcoming = append(upcoming, t)
	}
	sortByDue := func(list []workspace.Item) {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Urgent != list[j].Urgent {
				return list[i].Urgent
			}
			di, dj := list[i].Due, list[j].Due
			if di == "" && dj != "" {
				return false
			}
			if di != "" && dj == "" {
				return true
			}
			if ti, err1 := time.Parse(time.RFC3339, di); err1 == nil {
				if tj, err2 := time.Parse(time.RFC3339, dj); err2 == nil {
					if !ti.Equal(tj) {
						return ti.Before(tj)
					}
					return list[i].ID < list[j].ID
				}
			}
			return di < dj
		})
	}
	sortByDue(overdue)
	sortByDue(dueToday)
	sortByDue(upcoming)
	return overdue, dueToday, upcoming
}

func formatEventTimeRange(startRaw, endRaw string, allDay bool, loc *time.Location) string {
	st, err := time.Parse(time.RFC3339, startRaw)
	if err != nil {
		return clip(startRaw, 16)
	}
	localStart := st.In(loc)
	if allDay {
		return "全天"
	}
	out := localStart.Format("15:04")
	if et, err2 := time.Parse(time.RFC3339, endRaw); err2 == nil {
		localEnd := et.In(loc)
		if localEnd.After(localStart) {
			if localEnd.Format("2006-01-02") == localStart.Format("2006-01-02") {
				out += "–" + localEnd.Format("15:04")
			} else if localEnd.Sub(localStart) <= 24*time.Hour {
				out += "–次日 " + localEnd.Format("15:04")
			}
		}
	}
	return out
}

func formatEventStart(raw string, allDay bool, loc *time.Location) string {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		if allDay {
			return t.In(loc).Format("01-02 全天")
		}
		return t.In(loc).Format("01-02 15:04")
	}
	return clip(raw, 16)
}

func shortDueLabel(raw string, loc *time.Location) string {
	if raw == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.In(loc).Format("01-02 15:04")
	}
	return clip(raw, 16)
}

func (p *poller) renderTodayCard(ctx context.Context) (string, [][]button, error) {
	snap, err := p.store.Snapshot(ctx, p.scope)
	if err != nil {
		return "", nil, err
	}
	loc := loadLocation(snap.Settings.Timezone)
	now := time.Now().In(loc)
	overdue, dueToday, upcoming := openTasksSorted(snap.Tasks, now)
	projects := projectNameMap(snap.Projects)

	var sections []string
	sections = append(sections, fmt.Sprintf("📋 <b>今日简报 · %s</b>", formatZHDate(now)))

	var actionTasks []workspace.Item
	if len(overdue) > 0 {
		var blk []string
		blk = append(blk, fmt.Sprintf("🔴 <b>已逾期（%d）</b>", len(overdue)))
		for i, t := range overdue {
			if i >= 4 {
				blk = append(blk, fmt.Sprintf("<i>… 还有 %d 项逾期</i>", len(overdue)-i))
				break
			}
			mark := "•"
			if t.Urgent {
				mark = "🔥"
			}
			dueStr := shortDueLabel(t.Due, loc)
			proj := ""
			if pn := projects[t.ProjectID]; pn != "" {
				proj = " <i>[" + html.EscapeString(clip(pn, 18)) + "]</i>"
			}
			blk = append(blk, fmt.Sprintf("%s %s <code>%s</code>%s", mark, html.EscapeString(clip(t.Title, 80)), html.EscapeString(dueStr), proj))
			if len(actionTasks) < 3 {
				actionTasks = append(actionTasks, t)
			}
		}
		sections = append(sections, tghtml.Blockquote(strings.Join(blk, "\n")))
	}

	if len(dueToday) > 0 {
		var blk []string
		blk = append(blk, fmt.Sprintf("📌 <b>今日安排（%d）</b>", len(dueToday)))
		for i, t := range dueToday {
			if i >= 5 {
				blk = append(blk, fmt.Sprintf("<i>… 还有 %d 项</i>", len(dueToday)-i))
				break
			}
			mark := "○"
			if t.Urgent {
				mark = "🔥"
			}
			meta := ""
			if due := shortDueLabel(t.Due, loc); due != "" {
				meta = " <code>" + html.EscapeString(due) + "</code>"
			}
			proj := ""
			if pn := projects[t.ProjectID]; pn != "" {
				proj = " <i>[" + html.EscapeString(clip(pn, 18)) + "]</i>"
			}
			blk = append(blk, fmt.Sprintf("%s %s%s%s", mark, html.EscapeString(clip(t.Title, 80)), meta, proj))
			if len(actionTasks) < 3 {
				actionTasks = append(actionTasks, t)
			}
		}
		sections = append(sections, tghtml.Blockquote(strings.Join(blk, "\n")))
	}

	if len(overdue) == 0 && len(dueToday) == 0 {
		var blk []string
		blk = append(blk, fmt.Sprintf("✨ <b>今天没有逾期或到期事项</b>（总待办 %d 项）", len(upcoming)))
		for i, t := range upcoming {
			if i >= 3 {
				break
			}
			blk = append(blk, fmt.Sprintf("○ %s", html.EscapeString(clip(t.Title, 80))))
			actionTasks = append(actionTasks, t)
		}
		sections = append(sections, tghtml.Blockquote(strings.Join(blk, "\n")))
	}

	var rows [][]button
	// Optional Phase 5 calendar & proactive suggestions.
	if p5, ok := p.store.(workspace.Phase5Store); ok {
		if sugs, serr := p5.ListSuggestions(ctx, p.scope, "active"); serr == nil && len(sugs) > 0 {
			var blk []string
			blk = append(blk, fmt.Sprintf("✨ <b>主动建议（%d）</b>", len(sugs)))
			for i, sug := range sugs {
				if i >= 3 {
					break
				}
				line := "• " + html.EscapeString(clip(sug.Title, 110))
				if reason := strings.TrimSpace(sug.Reason); reason != "" {
					line += "\n  <i>" + html.EscapeString(clip(reason, 100)) + "</i>"
				}
				blk = append(blk, line)
			}
			sections = append(sections, tghtml.AutoBlockquote(strings.Join(blk, "\n"), 4, 240))
			top := sugs[0]
			if top.ID != "" && len(top.ID) <= 48 {
				rows = append(rows, []button{
					{Text: "✓ 采纳建议", Data: "sug:ok:" + top.ID},
					{Text: "✕ 忽略", Data: "sug:no:" + top.ID},
				})
			}
		}
		dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).UTC()
		if calView, cerr := p5.ListCalendarView(ctx, p.scope, dayStart, dayStart.Add(48*time.Hour)); cerr == nil {
			if len(calView.Conflicts) > 0 {
				var blk []string
				blk = append(blk, fmt.Sprintf("⚠️ <b>发现 %d 处日历冲突</b>", len(calView.Conflicts)))
				for i, cf := range calView.Conflicts {
					if i >= 2 {
						break
					}
					blk = append(blk, "• "+html.EscapeString(clip(cf.Summary, 110)))
				}
				sections = append(sections, tghtml.Blockquote(strings.Join(blk, "\n")))
			}
			if len(calView.Events) > 0 {
				var blk []string
				blk = append(blk, fmt.Sprintf("🗓 <b>近 48 小时日程（%d）</b>", len(calView.Events)))
				for i, ev := range calView.Events {
					if i >= 4 {
						blk = append(blk, fmt.Sprintf("<i>… 还有 %d 条日程</i>", len(calView.Events)-i))
						break
					}
					when := formatEventStart(ev.StartsAt, ev.AllDay, loc)
					locStr := ""
					if strings.TrimSpace(ev.Location) != "" {
						locStr = " · 📍" + html.EscapeString(clip(ev.Location, 24))
					}
					blk = append(blk, fmt.Sprintf("• <code>%s</code> %s%s", html.EscapeString(when), html.EscapeString(clip(ev.Title, 64)), locStr))
				}
				sections = append(sections, tghtml.AutoBlockquote(strings.Join(blk, "\n"), 4, 260))
			}
		}
	}

	for _, t := range actionTasks {
		if len(t.ID) <= 44 {
			rows = append(rows, []button{
				{Text: "✓ " + clip(t.Title, 22), Data: "done:" + t.ID + ":today"},
				{Text: "+1天", Data: "defer:" + t.ID + ":today"},
			})
		}
	}
	rows = append(rows, dashboardNavRow("today"))
	return tghtml.ClipHTML(strings.Join(sections, "\n\n"), tghtml.SafeChunkUTF16), rows, nil
}

func (p *poller) renderInboxCard(ctx context.Context) (string, [][]button, error) {
	snap, err := p.store.Snapshot(ctx, p.scope)
	if err != nil {
		return "", nil, err
	}
	loc := loadLocation(snap.Settings.Timezone)
	now := time.Now().In(loc)
	overdue, dueToday, upcoming := openTasksSorted(snap.Tasks, now)
	allOpen := make([]workspace.Item, 0, len(overdue)+len(dueToday)+len(upcoming))
	allOpen = append(allOpen, overdue...)
	allOpen = append(allOpen, dueToday...)
	allOpen = append(allOpen, upcoming...)
	projects := projectNameMap(snap.Projects)

	header := fmt.Sprintf("✅ <b>待办箱（未完成 %d · 想法 %d）</b>", len(allOpen), len(snap.Ideas))

	var rows [][]button
	var body string
	if len(allOpen) == 0 {
		body = tghtml.Blockquote("🎉 全部清空！发 <code>/todo 事项</code> 可 0-Token 秒速添加。")
	} else {
		var lines []string
		for i, t := range allOpen {
			if i >= 6 {
				lines = append(lines, fmt.Sprintf("<i>… 还有 %d 项待办</i>", len(allOpen)-i))
				break
			}
			mark := "○"
			if t.Urgent {
				mark = "🔥"
			} else if i < len(overdue) {
				mark = "🔴"
			}
			duePart := ""
			if due := shortDueLabel(t.Due, loc); due != "" {
				duePart = " <code>" + html.EscapeString(due) + "</code>"
			}
			proj := ""
			if pn := projects[t.ProjectID]; pn != "" {
				proj = " <i>[" + html.EscapeString(clip(pn, 18)) + "]</i>"
			}
			lines = append(lines, fmt.Sprintf("%s <b>%d.</b> %s%s%s", mark, i+1, html.EscapeString(clip(t.Title, 80)), duePart, proj))
			if i < 4 && len(t.ID) <= 44 {
				rows = append(rows, []button{
					{Text: fmt.Sprintf("✓ #%d %s", i+1, clip(t.Title, 16)), Data: "done:" + t.ID + ":inbox"},
					{Text: "+1天", Data: "defer:" + t.ID + ":inbox"},
				})
			}
		}
		body = tghtml.AutoBlockquote(strings.Join(lines, "\n"), 8, 600)
	}
	rows = append(rows, dashboardNavRow("inbox"))
	return tghtml.ClipHTML(header+"\n\n"+body, tghtml.SafeChunkUTF16), rows, nil
}

func (p *poller) renderCalendarCard(ctx context.Context) (string, [][]button, error) {
	snap, err := p.store.Snapshot(ctx, p.scope)
	if err != nil {
		return "", nil, err
	}
	loc := loadLocation(snap.Settings.Timezone)
	now := time.Now().In(loc)

	var sections []string
	sections = append(sections, "🗓 <b>未来 7 天日历与冲突雷达</b>")

	p5, ok := p.store.(workspace.Phase5Store)
	if !ok {
		sections = append(sections, tghtml.Blockquote("当前实例未启用日历模块。"))
		return strings.Join(sections, "\n\n"), [][]button{dashboardNavRow("cal")}, nil
	}

	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).UTC()
	view, err := p5.ListCalendarView(ctx, p.scope, from, from.AddDate(0, 0, 7))
	if err != nil {
		return "", nil, err
	}

	if len(view.Conflicts) > 0 {
		var blk []string
		blk = append(blk, fmt.Sprintf("⚠️ <b>冲突警报（%d）</b>", len(view.Conflicts)))
		for i, cf := range view.Conflicts {
			if i >= 4 {
				blk = append(blk, fmt.Sprintf("<i>… 还有 %d 处冲突</i>", len(view.Conflicts)-i))
				break
			}
			blk = append(blk, "• "+html.EscapeString(clip(cf.Summary, 120)))
		}
		sections = append(sections, tghtml.Blockquote(strings.Join(blk, "\n")))
	}

	if len(view.Events) == 0 {
		sections = append(sections, tghtml.Blockquote("未来 7 天暂无日历日程。\n💡 可直接把 <code>.ics</code> 课表文件发给我，或在 Web 接入页连接 Google 日历。"))
	} else {
		// Group events cleanly by local calendar date.
		type dayGroup struct {
			key   string
			label string
			lines []string
		}
		var groups []dayGroup
		byKey := map[string]int{}
		shown := 0
		for _, ev := range view.Events {
			if shown >= 12 {
				break
			}
			dayKey := "other"
			dayLabel := "日程"
			if st, err := time.Parse(time.RFC3339, ev.StartsAt); err == nil {
				local := st.In(loc)
				dayKey = local.Format("2006-01-02")
				dayLabel = relativeDayHeading(local, now)
			}
			idx, exists := byKey[dayKey]
			if !exists {
				idx = len(groups)
				byKey[dayKey] = idx
				groups = append(groups, dayGroup{key: dayKey, label: dayLabel})
			}
			when := formatEventTimeRange(ev.StartsAt, ev.EndsAt, ev.AllDay, loc)
			locStr := ""
			if strings.TrimSpace(ev.Location) != "" {
				locStr = " · 📍" + html.EscapeString(clip(ev.Location, 28))
			}
			groups[idx].lines = append(groups[idx].lines, fmt.Sprintf("• <code>%s</code> %s%s", html.EscapeString(when), html.EscapeString(clip(ev.Title, 64)), locStr))
			shown++
		}
		var blk []string
		for gi, g := range groups {
			if gi > 0 {
				blk = append(blk, "")
			}
			blk = append(blk, "📅 <b>"+html.EscapeString(g.label)+"</b>")
			blk = append(blk, g.lines...)
		}
		if len(view.Events) > shown {
			blk = append(blk, fmt.Sprintf("<i>… 还有 %d 条日程</i>", len(view.Events)-shown))
		}
		sections = append(sections, tghtml.AutoBlockquote(strings.Join(blk, "\n"), 10, 520))
	}
	return tghtml.ClipHTML(strings.Join(sections, "\n\n"), tghtml.SafeChunkUTF16), [][]button{dashboardNavRow("cal")}, nil
}
