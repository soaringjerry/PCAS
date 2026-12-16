package telegram

import (
	"context"
	"fmt"
	"html"
	"sort"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/notify"
	"github.com/soaringjerry/PCAS/internal/telegram/tghtml"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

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
			if !p.asyncTurns {
				c.TelegramConversation = requestID(botChat(c), fmt.Sprintf("new:cb:%d", q.Message.ID))
				if uerr := p.settings.UpdateTelegramProgress(c.TelegramToken, c.TelegramChatID, c.TelegramOffset, c.TelegramConversation); uerr != nil {
					return true, uerr
				}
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
