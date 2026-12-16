package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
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

// handleCommand processes 0-LLM instant slash commands. Returns handled=true if
// the message was fully handled without invoking DeskTurn.
func (p *poller) handleCommand(ctx context.Context, c notify.Credentials, m *message) (bool, error) {
	cmd, arg, ok := parseCommand(m.Text)
	if !ok {
		return false, nil
	}
	switch cmd {
	case "new":
		if !p.asyncTurns {
			c.TelegramConversation = requestID(botChat(c), fmt.Sprintf("new:%d", m.ID))
			if err := p.settings.UpdateTelegramProgress(c.TelegramToken, c.TelegramChatID, c.TelegramOffset, c.TelegramConversation); err != nil {
				return true, err
			}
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
				"🔍 <b>检索个人记忆</b>\n"+tghtml.Blockquote("用法：<code>/mem CS101</code> 或 <code>/mem 咖啡偏好</code>"),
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
