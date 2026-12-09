package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"sort"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/notify"
	"github.com/soaringjerry/PCAS/internal/telegram/tghtml"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// Optional capabilities discovered dynamically from store (*app.Application / *postgres.Store).
type commandExecutor interface {
	Execute(context.Context, memory.Scope, workspace.Command) (workspace.State, error)
}

type memoryRecaller interface {
	Recall(context.Context, memory.Scope, memory.RecallRequest) (memory.RecallResult, error)
}

type memoryExpander interface {
	Expand(context.Context, memory.Scope, memory.ExpandRequest) (memory.ExpandResult, error)
}

type sourceIngester interface {
	Ingest(context.Context, memory.Scope, memory.IngestRequest) (memory.IngestResult, error)
}

var superBotCommands = []botCommand{
	{Command: "today", Description: "📋 今日简报、逾期事项与主动建议（0 Token）"},
	{Command: "inbox", Description: "✅ 待办箱：点按钮直接完成或延后"},
	{Command: "todo", Description: "⚡ 速记待办（用法：/todo 事项标题）"},
	{Command: "idea", Description: "💡 速记想法（用法：/idea 灵感内容）"},
	{Command: "cal", Description: "🗓 未来 7 天日历与冲突雷达"},
	{Command: "mem", Description: "🔍 检索个人记忆（用法：/mem 关键词）"},
	{Command: "runs", Description: "🤖 查看副手运行进度与结果"},
	{Command: "status", Description: "📊 工作区概览与今日预算消耗"},
	{Command: "new", Description: "🆕 开启一段新的秘书对话"},
	{Command: "help", Description: "🧭 功能菜单与快捷入口"},
}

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

func parseCommand(text string) (cmd string, arg string, ok bool) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") {
		return "", "", false
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return "", "", false
	}
	head := strings.TrimPrefix(fields[0], "/")
	if idx := strings.IndexByte(head, '@'); idx >= 0 {
		head = head[:idx]
	}
	head = strings.ToLower(strings.TrimSpace(head))
	if head == "" {
		return "", "", false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, fields[0]))
	return head, rest, true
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

func dashboardNavRow(active string) []button {
	items := []struct {
		key   string
		label string
	}{
		{"today", "📋 今日"},
		{"inbox", "✅ 待办"},
		{"cal", "🗓 日历"},
		{"runs", "🤖 副手"},
		{"status", "📊 状态"},
	}
	var row []button
	for _, it := range items {
		label := it.label
		if it.key == active {
			label = "·" + label + "·"
		}
		row = append(row, button{Text: label, Data: "cmd:" + it.key})
	}
	return row
}

// handleCommand processes 0-LLM instant slash commands. Returns handled=true if
// the message was fully handled without invoking DeskTurn.
func (p *poller) handleCommand(ctx context.Context, c notify.Credentials, m *message) (bool, error) {
	cmd, arg, ok := parseCommand(m.Text)
	if !ok {
		return false, nil
	}
	switch cmd {
	case "new":
		c.TelegramConversation = requestID(botChat(c), fmt.Sprintf("new:%d", m.ID))
		if err := p.settings.UpdateTelegramProgress(c.TelegramToken, c.TelegramChatID, c.TelegramOffset, c.TelegramConversation); err != nil {
			return true, err
		}
		_, err := p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, m.ID,
			"🆕 <b>已开始新对话</b>\n<i>之前的上下文不会混入接下来的交流。</i>",
			nil,
		)
		return true, err

	case "start", "help", "menu":
		htmlText, rows := renderHelpCard()
		_, err := p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, m.ID, htmlText, rows)
		return true, err

	case "today", "t":
		htmlText, rows, err := p.renderTodayCard(ctx)
		if err != nil {
			return true, err
		}
		_, err = p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, m.ID, htmlText, rows)
		return true, err

	case "inbox", "tasks", "list":
		htmlText, rows, err := p.renderInboxCard(ctx)
		if err != nil {
			return true, err
		}
		_, err = p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, m.ID, htmlText, rows)
		return true, err

	case "todo", "add":
		if strings.TrimSpace(arg) == "" {
			_, err := p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, m.ID,
				"⚡ <b>0-Token 速记待办</b>\n"+tghtml.Blockquote("用法：<code>/todo 明天交算法实验报告</code>\n也可直接发自然语言，让秘书帮你识别截止时间与归属项目。"),
				[][]button{dashboardNavRow("")},
			)
			return true, err
		}
		return true, p.execQuickTodo(ctx, c, m, arg)

	case "idea":
		if strings.TrimSpace(arg) == "" {
			_, err := p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, m.ID,
				"💡 <b>0-Token 速记想法</b>\n"+tghtml.Blockquote("用法：<code>/idea 用图谱把课程作业按学期自动分组</code>"),
				[][]button{dashboardNavRow("")},
			)
			return true, err
		}
		return true, p.execQuickIdea(ctx, c, m, arg)

	case "cal", "schedule":
		htmlText, rows, err := p.renderCalendarCard(ctx)
		if err != nil {
			return true, err
		}
		_, err = p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, m.ID, htmlText, rows)
		return true, err

	case "mem", "search", "recall":
		if strings.TrimSpace(arg) == "" {
			_, err := p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, m.ID,
				"🔍 <b>检索个人记忆</b>\n"+tghtml.Blockquote("用法：<code>/mem SCI1000</code> 或 <code>/mem 咖啡偏好</code>"),
				[][]button{dashboardNavRow("")},
			)
			return true, err
		}
		return true, p.execMemorySearch(ctx, c, m.ID, arg)

	case "runs":
		htmlText, rows, err := p.renderRunsCard(ctx)
		if err != nil {
			return true, err
		}
		_, err = p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, m.ID, htmlText, rows)
		return true, err

	case "status":
		htmlText, rows, err := p.renderStatusCard(ctx)
		if err != nil {
			return true, err
		}
		_, err = p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, m.ID, htmlText, rows)
		return true, err
	}
	return false, nil
}

// handleActionCallback handles stateless interactive inline buttons (cmd:*, done:*,
// defer:*, sug:ok:*, sug:no:*) and updates the card in place like a mini-app.
func (p *poller) handleActionCallback(ctx context.Context, c notify.Credentials, q *callback) (bool, error) {
	data := strings.TrimSpace(q.Data)
	switch {
	case strings.HasPrefix(data, "cmd:"):
		target := strings.TrimPrefix(data, "cmd:")
		var htmlText string
		var rows [][]button
		var err error
		switch target {
		case "today":
			htmlText, rows, err = p.renderTodayCard(ctx)
		case "inbox":
			htmlText, rows, err = p.renderInboxCard(ctx)
		case "cal":
			htmlText, rows, err = p.renderCalendarCard(ctx)
		case "runs":
			htmlText, rows, err = p.renderRunsCard(ctx)
		case "status":
			htmlText, rows, err = p.renderStatusCard(ctx)
		case "help":
			htmlText, rows = renderHelpCard()
		case "new":
			c.TelegramConversation = requestID(botChat(c), fmt.Sprintf("new:cb:%d", q.Message.ID))
			if uerr := p.settings.UpdateTelegramProgress(c.TelegramToken, c.TelegramChatID, c.TelegramOffset, c.TelegramConversation); uerr != nil {
				return true, uerr
			}
			_ = p.api.answer(ctx, c.TelegramToken, q.ID, "已开始新对话")
			_, err = p.api.sendHTML(ctx, c.TelegramToken, c.TelegramChatID,
				"🆕 <b>已开始新对话</b>\n<i>之前的上下文不会混入接下来的交流。</i>", nil)
			return true, err
		default:
			return true, p.api.answer(ctx, c.TelegramToken, q.ID, "未知操作")
		}
		if err != nil {
			_ = p.api.answer(ctx, c.TelegramToken, q.ID, "暂时无法读取，请稍后重试")
			return true, nil
		}
		_ = p.api.answer(ctx, c.TelegramToken, q.ID, "已更新")
		if err := p.api.editMessage(ctx, c.TelegramToken, c.TelegramChatID, q.Message.ID, htmlText, "HTML", rows); err != nil {
			_, _ = p.api.sendHTML(ctx, c.TelegramToken, c.TelegramChatID, htmlText, rows)
		}
		return true, nil

	case strings.HasPrefix(data, "done:"):
		parts := strings.Split(data, ":")
		if len(parts) < 2 {
			return true, p.api.answer(ctx, c.TelegramToken, q.ID, "无效的任务按钮")
		}
		taskID := parts[1]
		view := "inbox"
		if len(parts) >= 3 && parts[2] != "" {
			view = parts[2]
		}
		exec, ok := p.store.(commandExecutor)
		if !ok {
			return true, p.api.answer(ctx, c.TelegramToken, q.ID, "当前环境暂不支持快捷操作")
		}
		snap, err := p.store.Snapshot(ctx, p.scope)
		if err != nil {
			return true, p.api.answer(ctx, c.TelegramToken, q.ID, "读取工作区失败")
		}
		if _, err := exec.Execute(ctx, p.scope, workspace.Command{
			RequestID:        requestID(botChat(c), "done:"+taskID+":"+q.ID),
			ExpectedRevision: snap.Revision,
			Type:             "setTaskStatus",
			ID:               taskID,
			Status:           "done",
		}); err != nil {
			return true, p.api.answer(ctx, c.TelegramToken, q.ID, "任务可能已完成或已变更")
		}
		_ = p.api.answer(ctx, c.TelegramToken, q.ID, "✅ 已标记完成")
		p.refreshCardInPlace(ctx, c, q.Message.ID, view)
		return true, nil

	case strings.HasPrefix(data, "defer:"):
		parts := strings.Split(data, ":")
		if len(parts) < 2 {
			return true, p.api.answer(ctx, c.TelegramToken, q.ID, "无效的延后按钮")
		}
		taskID := parts[1]
		view := "inbox"
		if len(parts) >= 3 && parts[2] != "" {
			view = parts[2]
		}
		exec, ok := p.store.(commandExecutor)
		if !ok {
			return true, p.api.answer(ctx, c.TelegramToken, q.ID, "当前环境暂不支持快捷操作")
		}
		snap, err := p.store.Snapshot(ctx, p.scope)
		if err != nil {
			return true, p.api.answer(ctx, c.TelegramToken, q.ID, "读取工作区失败")
		}
		if _, err := exec.Execute(ctx, p.scope, workspace.Command{
			RequestID:        requestID(botChat(c), "defer:"+taskID+":"+q.ID),
			ExpectedRevision: snap.Revision,
			Type:             "deferTask",
			ID:               taskID,
			Days:             1,
		}); err != nil {
			return true, p.api.answer(ctx, c.TelegramToken, q.ID, "延后失败，请稍后重试")
		}
		_ = p.api.answer(ctx, c.TelegramToken, q.ID, "⏭ 已延后 1 天")
		p.refreshCardInPlace(ctx, c, q.Message.ID, view)
		return true, nil

	case strings.HasPrefix(data, "sug:"):
		parts := strings.Split(data, ":")
		if len(parts) != 3 {
			return true, p.api.answer(ctx, c.TelegramToken, q.ID, "无效的建议按钮")
		}
		action, sugID := parts[1], parts[2]
		status := "dismissed"
		toast := "已忽略建议"
		if action == "ok" {
			status = "accepted"
			toast = "✅ 已采纳建议"
		}
		if p5, ok := p.store.(workspace.Phase5Store); ok {
			_, _ = p5.SetSuggestionStatus(ctx, p.scope, sugID, status)
		}
		_ = p.api.answer(ctx, c.TelegramToken, q.ID, toast)
		p.refreshCardInPlace(ctx, c, q.Message.ID, "today")
		return true, nil
	}
	return false, nil
}

func (p *poller) refreshCardInPlace(ctx context.Context, c notify.Credentials, messageID int64, view string) {
	var htmlText string
	var rows [][]button
	var err error
	switch view {
	case "today":
		htmlText, rows, err = p.renderTodayCard(ctx)
	default:
		htmlText, rows, err = p.renderInboxCard(ctx)
	}
	if err == nil {
		_ = p.api.editMessage(ctx, c.TelegramToken, c.TelegramChatID, messageID, htmlText, "HTML", rows)
	}
}

func renderHelpCard() (string, [][]button) {
	commandsBlock := tghtml.Blockquote(strings.Join([]string{
		"<b>⚡ 0-Token 极速指令（秒回不花钱）</b>",
		"• /today — 今日简报、逾期提醒、主动建议与日历冲突",
		"• /inbox — 待办箱（点按钮原地完成 / 延后 +1 天）",
		"• /todo <code>事项</code> — 秒速新增一条待办",
		"• /idea <code>灵感</code> — 秒速记录一个想法",
		"• /cal — 未来 7 天日程与冲突雷达",
		"• /mem <code>关键词</code> — 检索个人结构化记忆",
		"• /runs — 查看副手运行进度与折叠结果",
		"• /status — 工作区脉搏与今日模型预算拆分",
		"• /new — 开启一段新对话",
	}, "\n"))
	multimodalBlock := tghtml.Blockquote(strings.Join([]string{
		"<b>🎙️ 多模态与精准引用</b>",
		"• 直接发文字、语音、图片或 PDF → 交给秘书处理并入库",
		"• <b>划词局部引用 / 左滑回复 / 转发消息</b> → 精准带入引用原话与来源",
		"• <b>发送 Telegram 定位</b> → 0-Token 地理围栏签到与到达建议",
		"• <b>直接发 .ics / .eml 文件</b> → 自动导入日历冲突雷达 / 检测作业",
	}, "\n"))
	text := "🧭 <b>PCAS 随身秘书 · 超级控制中心</b>\n\n" + commandsBlock + "\n\n" + multimodalBlock
	rows := [][]button{
		{
			{Text: "📋 今日简报", Data: "cmd:today"},
			{Text: "✅ 待办箱", Data: "cmd:inbox"},
		},
		{
			{Text: "🗓 7天日程", Data: "cmd:cal"},
			{Text: "🤖 副手进度", Data: "cmd:runs"},
			{Text: "📊 状态", Data: "cmd:status"},
		},
		{
			{Text: "🆕 新对话", Data: "cmd:new"},
		},
	}
	return text, rows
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

func runStatusLabel(status string) (icon, label string) {
	switch status {
	case "running":
		return "⏳", "运行中"
	case "queued", "pending":
		return "🕒", "排队中"
	case "done", "completed", "succeeded":
		return "✅", "已完成"
	case "failed", "error":
		return "⚠️", "失败"
	case "canceled", "cancelled":
		return "⏹", "已取消"
	default:
		if status == "" {
			return "•", "未知"
		}
		return "•", status
	}
}

func (p *poller) renderRunsCard(ctx context.Context) (string, [][]button, error) {
	snap, err := p.store.Snapshot(ctx, p.scope)
	if err != nil {
		return "", nil, err
	}
	var sections []string
	sections = append(sections, fmt.Sprintf("🤖 <b>副手运行进度（共 %d 条记录）</b>", len(snap.Runs)))

	if len(snap.Runs) == 0 {
		sections = append(sections, tghtml.Blockquote("目前还没有副手任务。直接发消息说「帮我深入调研…」，秘书就会自动委派副手并在完成后推送给你。"))
		return strings.Join(sections, "\n\n"), [][]button{dashboardNavRow("runs")}, nil
	}

	// Show active runs first, then newest.
	runs := make([]workspace.Run, len(snap.Runs))
	copy(runs, snap.Runs)
	sort.SliceStable(runs, func(i, j int) bool {
		active := func(s string) bool { return s == "running" || s == "queued" || s == "pending" }
		ai, aj := active(runs[i].Status), active(runs[j].Status)
		if ai != aj {
			return ai
		}
		if runs[i].CreatedAt != runs[j].CreatedAt {
			return runs[i].CreatedAt > runs[j].CreatedAt
		}
		return runs[i].ID > runs[j].ID
	})

	for i, r := range runs {
		if i >= 5 {
			sections = append(sections, fmt.Sprintf("<i>… 还有 %d 条历史记录</i>", len(runs)-i))
			break
		}
		icon, label := runStatusLabel(r.Status)
		title := strings.TrimSpace(r.Prompt)
		if title == "" {
			title = strings.TrimSpace(r.Brief)
		}
		if title == "" {
			title = r.Kind
		}
		head := fmt.Sprintf("%s <b>%s</b> · %s", icon, html.EscapeString(label), html.EscapeString(clip(title, 80)))
		if out := strings.TrimSpace(r.Output); out != "" {
			preview := tghtml.MarkdownToHTML(clip(out, 500))
			sections = append(sections, tghtml.AutoBlockquote(head+"\n"+preview, 3, 180))
		} else if errMsg := strings.TrimSpace(r.Error); errMsg != "" {
			sections = append(sections, tghtml.Blockquote(head+"\n<i>"+html.EscapeString(clip(errMsg, 140))+"</i>"))
		} else {
			sections = append(sections, tghtml.Blockquote(head))
		}
	}
	return tghtml.ClipHTML(strings.Join(sections, "\n\n"), tghtml.SafeChunkUTF16), [][]button{dashboardNavRow("runs")}, nil
}

func (p *poller) renderStatusCard(ctx context.Context) (string, [][]button, error) {
	snap, err := p.store.Snapshot(ctx, p.scope)
	if err != nil {
		return "", nil, err
	}
	loc := loadLocation(snap.Settings.Timezone)
	now := time.Now().In(loc)
	overdue, dueToday, upcoming := openTasksSorted(snap.Tasks, now)
	openTotal := len(overdue) + len(dueToday) + len(upcoming)

	budget := snap.Settings.DailyBudget
	spent := snap.BudgetUsage
	pct := 0
	if budget > 0 {
		pct = int((spent / budget) * 100)
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
	}
	filled := pct / 10
	if filled < 0 {
		filled = 0
	}
	if filled > 10 {
		filled = 10
	}
	bar := strings.Repeat("█", filled) + strings.Repeat("░", 10-filled)

	runningRuns := 0
	for _, r := range snap.Runs {
		if r.Status == "running" || r.Status == "queued" {
			runningRuns++
		}
	}

	overview := []string{
		fmt.Sprintf("• 待办事项：<b>%d</b>（逾期 <b>%d</b> · 今日 <b>%d</b>）", openTotal, len(overdue), len(dueToday)),
		fmt.Sprintf("• 想法 / 项目：<b>%d</b> 想法 · <b>%d</b> 项目", len(snap.Ideas), len(snap.Projects)),
		fmt.Sprintf("• 长期记忆总量：<b>%d</b> 条", snap.MemoryTotal),
		fmt.Sprintf("• 副手状态：<b>%d</b> 运行中 · 历史 <b>%d</b> 次", runningRuns, len(snap.Runs)),
		fmt.Sprintf("• 时区：<code>%s</code>", html.EscapeString(loc.String())),
	}

	var budgetLines []string
	if budget > 0 {
		budgetLines = append(budgetLines, fmt.Sprintf("💰 <b>今日预算</b>：<code>%s</code> <b>$%.2f</b> / $%.2f (%d%%)", bar, spent, budget, pct))
	} else {
		budgetLines = append(budgetLines, fmt.Sprintf("💰 <b>今日模型消耗</b>：<b>$%.2f</b>", spent))
	}
	if bd := snap.BudgetBreakdown; bd != nil {
		var parts []string
		if bd.APISettled > 0 {
			parts = append(parts, fmt.Sprintf("API $%.2f", bd.APISettled))
		}
		if bd.SubscriptionEst > 0 {
			parts = append(parts, fmt.Sprintf("订阅折算 $%.2f", bd.SubscriptionEst))
		}
		if bd.Held > 0 {
			parts = append(parts, fmt.Sprintf("预留 $%.2f", bd.Held))
		}
		if bd.CacheSavings > 0 {
			parts = append(parts, fmt.Sprintf("缓存已省 $%.2f", bd.CacheSavings))
		}
		if len(parts) > 0 {
			budgetLines = append(budgetLines, "<i>"+strings.Join(parts, " · ")+"</i>")
		}
	}

	text := "📊 <b>PCAS 工作区脉搏</b>\n\n" +
		tghtml.Blockquote(strings.Join(overview, "\n")) + "\n\n" +
		tghtml.Blockquote(strings.Join(budgetLines, "\n"))
	return text, [][]button{dashboardNavRow("status")}, nil
}

func (p *poller) execQuickTodo(ctx context.Context, c notify.Credentials, m *message, title string) error {
	exec, ok := p.store.(commandExecutor)
	if !ok {
		return p.sayReply(ctx, c, m.ID, "当前环境暂不支持快捷创建待办，请直接发普通文字给秘书。")
	}
	snap, err := p.store.Snapshot(ctx, p.scope)
	if err != nil {
		return err
	}
	taskID := string(memory.NewID())
	_, err = exec.Execute(ctx, p.scope, workspace.Command{
		RequestID:        requestID(botChat(c), fmt.Sprintf("todo:%d", m.ID)),
		ExpectedRevision: snap.Revision,
		Type:             "addTask",
		ID:               taskID,
		Title:            clip(strings.TrimSpace(title), 200),
	})
	if err != nil {
		return p.sayReply(ctx, c, m.ID, "创建待办失败，请稍后重试。")
	}
	htmlText := "⚡ <b>已添加待办（0 Token）</b>\n" + tghtml.Blockquote("○ "+html.EscapeString(clip(title, 180)))
	rows := [][]button{
		{
			{Text: "✓ 标为完成", Data: "done:" + taskID + ":inbox"},
			{Text: "+1天延后", Data: "defer:" + taskID + ":inbox"},
			{Text: "✅ 待办箱", Data: "cmd:inbox"},
		},
	}
	_, err = p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, m.ID, htmlText, rows)
	return err
}

func (p *poller) execQuickIdea(ctx context.Context, c notify.Credentials, m *message, text string) error {
	exec, ok := p.store.(commandExecutor)
	if !ok {
		return p.sayReply(ctx, c, m.ID, "当前环境暂不支持快捷记录想法，请直接发普通文字给秘书。")
	}
	snap, err := p.store.Snapshot(ctx, p.scope)
	if err != nil {
		return err
	}
	ideaID := string(memory.NewID())
	_, err = exec.Execute(ctx, p.scope, workspace.Command{
		RequestID:        requestID(botChat(c), fmt.Sprintf("idea:%d", m.ID)),
		ExpectedRevision: snap.Revision,
		Type:             "addIdea",
		ID:               ideaID,
		Title:            clip(strings.TrimSpace(text), 120),
		Text:             strings.TrimSpace(text),
	})
	if err != nil {
		return p.sayReply(ctx, c, m.ID, "记录想法失败，请稍后重试。")
	}
	htmlText := "💡 <b>已记录想法（0 Token）</b>\n" + tghtml.Blockquote(html.EscapeString(clip(text, 300)))
	_, err = p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, m.ID, htmlText, [][]button{dashboardNavRow("")})
	return err
}

func memoryNatureLabel(nature string) string {
	switch strings.ToLower(strings.TrimSpace(nature)) {
	case "fact":
		return "事实"
	case "preference":
		return "偏好"
	case "plan":
		return "计划"
	case "decision":
		return "决定"
	case "intention":
		return "意图"
	case "idea":
		return "想法"
	case "event":
		return "事件"
	case "rule":
		return "要求"
	case "opinion":
		return "观点"
	default:
		return "记忆"
	}
}

func (p *poller) execMemorySearch(ctx context.Context, c notify.Credentials, replyToID int64, query string) error {
	rec, ok := p.store.(memoryRecaller)
	if !ok {
		return p.sayReply(ctx, c, replyToID, "当前环境暂不支持直接记忆检索，请直接发消息问秘书。")
	}
	stopTyping := p.api.startTyping(ctx, c.TelegramToken, c.TelegramChatID)
	res, err := rec.Recall(ctx, p.scope, memory.RecallRequest{
		Query: strings.TrimSpace(query),
		Mode:  memory.Remember,
		Budget: memory.Budget{
			Candidates: 8,
			Edges:      12,
		},
	})
	stopTyping()
	if err != nil {
		return p.sayReply(ctx, c, replyToID, "记忆检索暂时不可用，请稍后重试。")
	}

	header := fmt.Sprintf("🔍 <b>记忆检索：「%s」</b>", html.EscapeString(clip(query, 60)))
	var blocks []string

	shown := 0
	if exp, ok := p.store.(memoryExpander); ok && len(res.Memories) > 0 {
		refs := res.Memories
		if len(refs) > 6 {
			refs = refs[:6]
		}
		if expanded, eerr := exp.Expand(ctx, p.scope, memory.ExpandRequest{
			Refs:   refs,
			Budget: memory.Budget{Candidates: 6},
		}); eerr == nil && len(expanded.Claims) > 0 {
			entityNames := make(map[memory.ID]string, len(expanded.Entities))
			for _, ent := range expanded.Entities {
				if strings.TrimSpace(ent.Name) != "" {
					entityNames[ent.ID] = strings.TrimSpace(ent.Name)
				}
			}
			var lines []string
			for i, cl := range expanded.Claims {
				if i >= 6 {
					break
				}
				valStr := formatClaimValue(cl.Value)
				subj := entityNames[cl.SubjectID]
				var body string
				switch {
				case subj != "" && cl.Predicate != "" && valStr != "":
					body = fmt.Sprintf("%s · %s：%s", subj, cl.Predicate, valStr)
				case cl.Predicate != "" && valStr != "":
					body = fmt.Sprintf("%s：%s", cl.Predicate, valStr)
				case valStr != "":
					body = valStr
				default:
					body = cl.Predicate
				}
				lines = append(lines, fmt.Sprintf("• <code>%s</code> %s", html.EscapeString(memoryNatureLabel(cl.Nature)), html.EscapeString(clip(body, 180))))
				shown++
			}
			if len(lines) > 0 {
				blocks = append(blocks, tghtml.AutoBlockquote(strings.Join(lines, "\n"), 5, 320))
			}
		}
	}

	if shown == 0 && len(res.Excerpts) > 0 {
		var lines []string
		for i, ex := range res.Excerpts {
			if i >= 5 {
				break
			}
			title := strings.TrimSpace(ex.Title)
			if title != "" {
				title = "<b>" + html.EscapeString(clip(title, 48)) + "</b>："
			}
			lines = append(lines, "• "+title+html.EscapeString(clip(singleLine(ex.Text), 160)))
			shown++
		}
		if len(lines) > 0 {
			blocks = append(blocks, tghtml.AutoBlockquote(strings.Join(lines, "\n"), 5, 320))
		}
	}

	if shown == 0 && strings.TrimSpace(res.Summary) != "" {
		blocks = append(blocks, tghtml.AutoBlockquote(tghtml.MarkdownToHTML(clip(res.Summary, 600)), 5, 320))
		shown++
	}
	if shown == 0 {
		blocks = append(blocks, tghtml.Blockquote("没有找到高度相关的记忆记录，可以换个关键词，或直接用自然语言问秘书。"))
	}
	full := header + "\n\n" + strings.Join(blocks, "\n\n")
	_, err = p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, replyToID, tghtml.ClipHTML(full, tghtml.SafeChunkUTF16), [][]button{dashboardNavRow("")})
	return err
}

func formatClaimValue(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	return trimmed
}

// enrichMessageContext prepends reply-to quote (preferring Telegram Replies 2.0
// partial TextQuote when the user highlighted a specific passage) or forward
// origin metadata when present, preserving exact user text for ordinary messages.
func enrichMessageContext(m *message, text string) string {
	if m == nil || strings.TrimSpace(text) == "" {
		return text
	}
	var prefixes []string
	quoted := ""
	if m.Quote != nil && strings.TrimSpace(m.Quote.Text) != "" {
		quoted = strings.TrimSpace(m.Quote.Text)
	} else if m.ReplyTo != nil {
		quoted = strings.TrimSpace(m.ReplyTo.Text)
		if quoted == "" {
			quoted = strings.TrimSpace(m.ReplyTo.Caption)
		}
	}
	if quoted != "" {
		prefixes = append(prefixes, fmt.Sprintf("[回复引用：「%s」]", clip(singleLine(quoted), 280)))
	}
	if sender := forwardSenderLabel(m); sender != "" {
		prefixes = append(prefixes, fmt.Sprintf("[转发自 %s]", clip(sender, 80)))
	}
	if len(prefixes) == 0 {
		return text
	}
	return strings.Join(prefixes, "\n") + "\n" + text
}

func forwardSenderLabel(m *message) string {
	if m.ForwardOrigin != nil {
		if m.ForwardOrigin.SenderUser != nil {
			if name := formatTGUser(m.ForwardOrigin.SenderUser); name != "" {
				return name
			}
		}
		if strings.TrimSpace(m.ForwardOrigin.SenderUserName) != "" {
			return strings.TrimSpace(m.ForwardOrigin.SenderUserName)
		}
		if m.ForwardOrigin.Chat != nil && strings.TrimSpace(m.ForwardOrigin.Chat.Title) != "" {
			return strings.TrimSpace(m.ForwardOrigin.Chat.Title)
		}
		if m.ForwardOrigin.SenderChat != nil && strings.TrimSpace(m.ForwardOrigin.SenderChat.Title) != "" {
			return strings.TrimSpace(m.ForwardOrigin.SenderChat.Title)
		}
	}
	if m.ForwardFrom != nil {
		if name := formatTGUser(m.ForwardFrom); name != "" {
			return name
		}
	}
	return strings.TrimSpace(m.ForwardSenderName)
}

func formatTGUser(u *tgUser) string {
	if u == nil {
		return ""
	}
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if name != "" {
		return name
	}
	if u.Username != "" {
		return "@" + u.Username
	}
	return ""
}

// handleLocation records a 0-LLM GPS signal from Telegram's native location pin,
// matches configured geofences, and surfaces proactive arrival suggestions.
func (p *poller) handleLocation(ctx context.Context, c notify.Credentials, m *message) error {
	p5, ok := p.store.(workspace.Phase5Store)
	if !ok {
		return p.sayReply(ctx, c, m.ID, fmt.Sprintf("📍 已收到定位（%.5f, %.5f），当前环境未启用地理围栏模块。", m.Location.Latitude, m.Location.Longitude))
	}
	res, err := p5.RecordSignal(ctx, p.scope, workspace.SignalInput{
		Kind: "location",
		Payload: map[string]any{
			"lat":    m.Location.Latitude,
			"lng":    m.Location.Longitude,
			"source": "telegram",
		},
	})
	if err != nil {
		return p.sayReply(ctx, c, m.ID, "定位记录暂时失败，请稍后重试。")
	}

	var sections []string
	var rows [][]button
	if len(res.MatchedPlaces) > 0 {
		names := make([]string, 0, len(res.MatchedPlaces))
		for _, pl := range res.MatchedPlaces {
			names = append(names, html.EscapeString(pl.Name))
		}
		sections = append(sections, fmt.Sprintf("📍 <b>已签到：%s</b>（0 Token）", strings.Join(names, "、")))
	} else {
		sections = append(sections, fmt.Sprintf("📍 <b>已记录定位信号</b> <code>%.5f, %.5f</code>\n%s",
			m.Location.Latitude, m.Location.Longitude,
			tghtml.Blockquote("未命中已配置的地理围栏，可在 Web「接入 → 常用地点与信号」添加常用地点。")))
	}

	for _, sug := range res.NewSuggestions {
		inner := fmt.Sprintf("✨ <b>%s</b>", html.EscapeString(clip(sug.Title, 140)))
		if reason := strings.TrimSpace(sug.Reason); reason != "" {
			inner += "\n" + html.EscapeString(clip(reason, 220))
		}
		sections = append(sections, tghtml.Blockquote(inner))
		if sug.ID != "" && len(sug.ID) <= 48 {
			rows = append(rows, []button{
				{Text: "✓ 采纳建议", Data: "sug:ok:" + sug.ID},
				{Text: "✕ 忽略", Data: "sug:no:" + sug.ID},
			})
		}
	}
	rows = append(rows, dashboardNavRow("today"))
	_, err = p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, m.ID, tghtml.ClipHTML(strings.Join(sections, "\n\n"), tghtml.SafeChunkUTF16), rows)
	return err
}

// handleICSDocument parses a .ics calendar file dropped into Telegram directly into
// PCAS Calendar & Conflict Radar with 0 LLM tokens.
func (p *poller) handleICSDocument(ctx context.Context, c notify.Credentials, replyToID int64, data []byte, name string) error {
	p5, ok := p.store.(workspace.Phase5Store)
	if !ok {
		return p.sayReply(ctx, c, replyToID, "当前环境未启用日历导入模块。")
	}
	tz := "UTC"
	if snap, err := p.store.Snapshot(ctx, p.scope); err == nil && strings.TrimSpace(snap.Settings.Timezone) != "" {
		tz = snap.Settings.Timezone
	}
	events, _, err := connectors.ParseICS(data, tz)
	if err != nil || len(events) == 0 {
		return p.sayReply(ctx, c, replyToID, "未能从该 .ics 文件中解析出有效日程，请确认文件内容完整。")
	}
	imported, err := p5.UpsertCalendarEvents(ctx, p.scope, "", events)
	if err != nil {
		return err
	}
	loc := loadLocation(tz)
	now := time.Now().In(loc)
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).UTC()
	var sections []string
	sections = append(sections, fmt.Sprintf("🗓 <b>已导入日历文件</b> <code>%s</code>\n%s",
		html.EscapeString(clip(name, 60)),
		tghtml.Blockquote(fmt.Sprintf("• 写入 <b>%d</b> 条日程（0 Token）", imported))))
	if view, verr := p5.ListCalendarView(ctx, p.scope, from, from.AddDate(0, 0, 14)); verr == nil && len(view.Conflicts) > 0 {
		var blk []string
		blk = append(blk, fmt.Sprintf("⚠️ <b>检测到 %d 处日程冲突</b>", len(view.Conflicts)))
		for i, cf := range view.Conflicts {
			if i >= 3 {
				break
			}
			blk = append(blk, "• "+html.EscapeString(clip(cf.Summary, 120)))
		}
		sections = append(sections, tghtml.Blockquote(strings.Join(blk, "\n")))
	}
	_, err = p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, replyToID, tghtml.ClipHTML(strings.Join(sections, "\n\n"), tghtml.SafeChunkUTF16), [][]button{dashboardNavRow("cal")})
	return err
}

// handleEMLDocument parses a .eml email file dropped into Telegram, ingests it into
// canonical memory sources, and runs 0-LLM assignment/project detection.
func (p *poller) handleEMLDocument(ctx context.Context, c notify.Credentials, replyToID int64, data []byte, name string) error {
	parsed, rec, err := connectors.ParseEmail(data)
	if err != nil {
		return p.sayReply(ctx, c, replyToID, "未能解析该 .eml 邮件文件，请检查格式。")
	}
	var srcID string
	if ing, ok := p.store.(sourceIngester); ok {
		res, ierr := ing.Ingest(ctx, p.scope, memory.IngestRequest{
			Connector:   "telegram-email",
			ExternalID:  rec.ID,
			Title:       rec.Title,
			Text:        rec.Text,
			MediaType:   rec.MediaType,
			ExpressedAt: rec.ExpressedAt,
		})
		if ierr != nil {
			return ierr
		}
		srcID = string(res.ID)
	}
	proposal := connectors.AnalyzeEmailForStudio(parsed, time.Now().UTC())
	var metaLines []string
	metaLines = append(metaLines, fmt.Sprintf("• 主题：%s", html.EscapeString(clip(parsed.Subject, 120))))
	if parsed.From != "" {
		metaLines = append(metaLines, fmt.Sprintf("• 发件人：%s", html.EscapeString(clip(parsed.From, 80))))
	}
	var sections []string
	sections = append(sections, fmt.Sprintf("📧 <b>已归档邮件</b> <code>%s</code>\n%s",
		html.EscapeString(clip(name, 60)),
		tghtml.Blockquote(strings.Join(metaLines, "\n"))))
	var rows [][]button
	if proposal.Detected {
		var pLines []string
		pLines = append(pLines, fmt.Sprintf("✨ <b>检测到作业/项目交付：</b>%s", html.EscapeString(clip(proposal.ProjectTitle, 100))))
		if proposal.DueAt != "" {
			pLines = append(pLines, fmt.Sprintf("• 截止时间：<code>%s</code>", html.EscapeString(clip(proposal.DueAt, 20))))
		}
		if proposal.StartDate != "" {
			pLines = append(pLines, fmt.Sprintf("• 建议最晚开始：<code>%s</code>（估算 %.1fh）", html.EscapeString(proposal.StartDate), proposal.EstimatedHours))
		}
		sections = append(sections, tghtml.Blockquote(strings.Join(pLines, "\n")))
		if p5, ok := p.store.(workspace.Phase5Store); ok {
			if sug, serr := p5.CreateSuggestion(ctx, p.scope, workspace.ProactiveSuggestion{
				Kind:      "assignment",
				Title:     fmt.Sprintf("Telegram 收到作业邮件《%s》", proposal.ProjectTitle),
				Reason:    proposal.Reason,
				SourceID:  srcID,
				DedupeKey: "assignment:" + parsed.MessageID,
			}); serr == nil && sug.ID != "" && len(sug.ID) <= 48 {
				rows = append(rows, []button{
					{Text: "✓ 采纳建议", Data: "sug:ok:" + sug.ID},
					{Text: "✕ 忽略", Data: "sug:no:" + sug.ID},
				})
			}
		}
	}
	rows = append(rows, dashboardNavRow("today"))
	_, err = p.api.sendHTMLReply(ctx, c.TelegramToken, c.TelegramChatID, replyToID, tghtml.ClipHTML(strings.Join(sections, "\n\n"), tghtml.SafeChunkUTF16), rows)
	return err
}
