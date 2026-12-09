package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/telegram/tghtml"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestSecretaryReplyRendersMarkdownAndCollapsibleQuotes(t *testing.T) {
	at := time.Now().UTC().Format(time.RFC3339)
	proj := "期末复习"
	turn := workspace.SecretaryTurn{
		Reply: "### 调研结论\n这是 **重点**，参见 `config.json` 和 [文档](https://example.com/guide)。\n\n> 摘录：保持每周复盘。",
		Receipts: []workspace.DeskReceipt{
			{Op: "create_task", Text: "已建：提交报告", Status: "done", Undoable: true, ActionID: strPtr("11111111-1111-4111-8111-111111111111")},
			{Op: "remind", Text: "时间已过，未设提醒", Status: "skipped"},
		},
		Cards: []workspace.DeskCard{
			{Kind: "sources", Items: []workspace.DeskSourceItem{
				{MemoryID: "m1", Text: "去年在成都说过想去宽窄巷子逛逛", At: &at},
				{MemoryID: "m2", Text: "偏好燕麦拿铁少冰", At: &at},
			}},
			{Kind: "links", Items: []workspace.DeskLinkItem{
				{URL: "https://github.com/soaringjerry/PCAS", Host: "github.com"},
			}},
			{Kind: "timeline", Title: "历史轨迹", Items: []workspace.DeskTimelineItem{
				{At: &at, Text: "原计划周五出发", Status: "dropped", Mentions: []workspace.MemoryMention{{Name: "张三", Role: "person"}}},
			}},
			{Kind: "tasks", Items: []workspace.DeskTaskItem{
				{ThingID: "t1", Title: "提交报告", Due: &at, Project: &proj, Status: "doing"},
			}},
		},
		Ask: &workspace.DeskAsk{Question: "要同步发给导师吗？", Options: []string{"好的", "先不用"}},
	}

	chunks, rows := formatChunks(turn, "🎤 听到：帮我查一下成都的计划", "Asia/Shanghai")
	if len(chunks) != 1 {
		t.Fatalf("expected compact turn in 1 chunk, got %d", len(chunks))
	}
	got := chunks[0]
	wants := []string{
		"<blockquote>🎤 <b>听到</b>：帮我查一下成都的计划</blockquote>",
		"<b>调研结论</b>",
		"<b>重点</b>",
		"<code>config.json</code>",
		`<a href="https://example.com/guide">文档</a>`,
		"<blockquote>摘录：保持每周复盘。</blockquote>",
		"📋 <b>执行回执</b>",
		"✓ 已建：提交报告",
		"· 时间已过，未设提醒",
		"<blockquote expandable>📎 <b>依据 2 条记录</b>",
		"去年在成都说过想去宽窄巷子逛逛",
		"🔗 <b>参考链接</b>",
		`<a href="https://github.com/soaringjerry/PCAS">github.com/soaringjerry/PCAS</a>`,
		"🕰 <b>历史轨迹</b>",
		"<s>原计划周五出发</s>",
		"已取消",
		"张三",
		"📌 <b>相关待办</b>",
		"🔵 <b>提交报告</b>",
		"[期末复习]",
		"❓ <b>要同步发给导师吗？</b>",
	}
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	// 1 undo row + 1 compact 2-column option row.
	if len(rows) != 2 || len(rows[0]) != 1 || !strings.HasPrefix(rows[0][0].Text, "↩️ 撤销") {
		t.Fatalf("unexpected undo row: %+v", rows)
	}
	if len(rows[1]) != 2 || rows[1][0].Data != "a:0" || rows[1][1].Data != "a:1" {
		t.Fatalf("expected short options packed into 2-column row, got %+v", rows[1])
	}
}

func TestLongSecretaryReplySplitsAcrossMultipleBalancedHTMLChunks(t *testing.T) {
	p, s, b := fixture(t)
	longStore := &longReplyStore{
		fakeStore: s,
		reply:     strings.Repeat("## 章节\n这是一段包含 **重点内容** 与 `code` 的详细回答，用来测试分段投递。\n\n", 120),
	}
	p.store = longStore
	b.enqueue(textUpdate(77, "给我写一份超详细的分析"))
	step(t, p)

	sent := b.of("sendMessage")
	if len(sent) < 2 {
		t.Fatalf("expected multi-chunk delivery for long reply, got %d messages", len(sent))
	}
	// First chunk must thread onto the user's message via reply_parameters.
	rp := decode[replyParameters](sent[0].body["reply_parameters"])
	if rp.MessageID != 77 || !rp.AllowSendingWithoutReply {
		t.Fatalf("expected first chunk reply_parameters to thread message 77, got %+v", rp)
	}
	for i, call := range sent {
		txt := decode[string](call.body["text"])
		pm := decode[string](call.body["parse_mode"])
		if pm != "HTML" {
			t.Errorf("chunk #%d expected parse_mode=HTML, got %q", i, pm)
		}
		if !utf8.ValidString(txt) || tghtml.VisibleUTF16Len(txt) > tghtml.MaxMessageUTF16 || utf8.RuneCountInString(txt) > tghtml.MaxMessageUTF16 {
			t.Errorf("chunk #%d exceeded limits: visible=%d runes=%d", i, tghtml.VisibleUTF16Len(txt), utf8.RuneCountInString(txt))
		}
		// Only the final chunk carries the inline undo buttons.
		kb := decode[keyboard](call.body["reply_markup"])
		if i < len(sent)-1 && len(kb.Rows) != 0 {
			t.Errorf("intermediate chunk #%d should not attach buttons", i)
		}
		if i == len(sent)-1 && (len(kb.Rows) != 1 || !strings.HasPrefix(kb.Rows[0][0].Data, "u:")) {
			t.Errorf("final chunk missing undo button: %+v", kb.Rows)
		}
	}
	// Receipt binding must point to the final chunk's message_id so Undo works!
	finalMsgID := int64(100 + len(sent))
	actionID := *s.turns[0].Receipts[0].ActionID
	b.enqueue(callbackUpdate(78, "u:"+actionID, finalMsgID))
	step(t, p)
	if len(s.undoIDs) != 1 || s.undoIDs[0] != actionID {
		t.Fatalf("undo callback on final chunk failed: undoIDs=%v", s.undoIDs)
	}
}

func TestInboundPartialTextQuoteTakesPriorityOverFullRepliedMessage(t *testing.T) {
	m := &message{
		ID:   20,
		Chat: chat{ID: 123, Type: "private"},
		Text: "把这个改成周四下午",
		ReplyTo: &replyMessage{
			ID:   19,
			Text: "整条很长的原始消息：先讨论预算，再讨论周一的排期，最后确认周五三点提交设计稿。",
		},
		Quote: &textQuote{
			Text:     "周五三点提交设计稿",
			Position: 28,
			IsManual: true,
		},
	}
	got := enrichMessageContext(m, m.Text)
	if !strings.Contains(got, "[回复引用：「周五三点提交设计稿」]") {
		t.Fatalf("expected exact highlighted TextQuote, got:\n%s", got)
	}
	if strings.Contains(got, "先讨论预算") {
		t.Fatalf("full message leaked when manual partial TextQuote was provided:\n%s", got)
	}
}

func TestSendHTMLFallsBackOnlyOnParseRejectionAndEditIgnoresNotModified(t *testing.T) {
	p, _, b := fixture(t)
	// Test 1: editMessageText receiving "message is not modified" does not error or duplicate.
	rs := &richFakeStore{
		state: workspace.State{
			Settings:    workspace.Settings{Timezone: "Asia/Shanghai", DailyBudget: 10},
			BudgetUsage: 2.5,
			BudgetBreakdown: &workspace.BudgetBreakdown{
				APISettled:      1.5,
				SubscriptionEst: 1.0,
				CacheSavings:    0.45,
			},
			Runs: []workspace.Run{
				{ID: "r1", Status: "done", Prompt: "总结架构", Output: "## 核心结论\n采用 **单网关** 与 `tghtml` 渲染。\n- 第一条\n- 第二条\n- 第三条"},
			},
		},
		calImported: []connectors.CalendarEvent{
			{UID: "c1", Title: "组会", Location: "301", StartsAt: time.Now().UTC().Add(time.Hour), EndsAt: time.Now().UTC().Add(2 * time.Hour), Status: "confirmed"},
		},
		suggestions: []workspace.ProactiveSuggestion{
			{ID: "s1", Title: "优先看实验报告", Reason: "明天截止"},
			{ID: "s2", Title: "整理周报", Reason: "周五例会"},
		},
	}
	p.store = rs

	b.enqueue(textUpdate(1, "/today"), textUpdate(2, "/cal"), textUpdate(3, "/runs"), textUpdate(4, "/status"))
	step(t, p)

	sent := b.of("sendMessage")
	if len(sent) != 4 {
		t.Fatalf("expected 4 replies, got %d", len(sent))
	}
	// /today has Chinese weekday, blockquote, and multiple suggestions.
	todayText := decode[string](sent[0].body["text"])
	if !strings.Contains(todayText, "周") || !strings.Contains(todayText, "优先看实验报告") || !strings.Contains(todayText, "整理周报") || !strings.Contains(todayText, "<blockquote>") {
		t.Fatalf("unexpected /today HTML:\n%s", todayText)
	}
	// /cal groups by date with time range.
	calText := decode[string](sent[1].body["text"])
	if !strings.Contains(calText, "📅 <b>") || !strings.Contains(calText, "–") {
		t.Fatalf("expected date-grouped /cal with time range, got:\n%s", calText)
	}
	// /runs uses Chinese status label + expandable blockquote preview.
	runsText := decode[string](sent[2].body["text"])
	if !strings.Contains(runsText, "✅ <b>已完成</b>") || !strings.Contains(runsText, "<blockquote expandable>") || !strings.Contains(runsText, "<b>单网关</b>") {
		t.Fatalf("expected rich /runs card, got:\n%s", runsText)
	}
	// /status shows BudgetBreakdown including cache savings.
	statusText := decode[string](sent[3].body["text"])
	if !strings.Contains(statusText, "API $1.50") || !strings.Contains(statusText, "缓存已省 $0.45") {
		t.Fatalf("expected itemized budget breakdown in /status, got:\n%s", statusText)
	}

	// Verify reply_parameters attached to slash command replies.
	if rp := decode[replyParameters](sent[0].body["reply_parameters"]); rp.MessageID != 1 {
		t.Fatalf("expected slash command to thread reply to message 1, got %+v", rp)
	}
}

func TestSendHTMLPlainFallbackOnTelegram400EntityError(t *testing.T) {
	attempts := 0
	var lastBody map[string]json.RawMessage
	srv := newMockBotServer(t, func(method string, body map[string]json.RawMessage) (int, any) {
		if method == "sendMessage" {
			attempts++
			lastBody = body
			if attempts == 1 {
				return 400, map[string]any{"ok": false, "error_code": 400, "description": "Bad Request: can't parse entities: unsupported tag"}
			}
			return 200, map[string]any{"ok": true, "result": map[string]any{"message_id": 55}}
		}
		if method == "editMessageText" {
			return 400, map[string]any{"ok": false, "error_code": 400, "description": "Bad Request: message is not modified"}
		}
		return 200, map[string]any{"ok": true, "result": true}
	})
	api := botAPI{baseURL: srv.URL, client: srv.Client()}

	id, err := api.sendHTMLReply(context.Background(), "tok", "123", 9, "<b>A &amp; B</b>\n<blockquote>引用</blockquote>", nil)
	if err != nil || id != 55 || attempts != 2 {
		t.Fatalf("expected clean plain fallback on 400 parse error: id=%d attempts=%d err=%v", id, attempts, err)
	}
	fallbackText := decode[string](lastBody["text"])
	if strings.Contains(fallbackText, "&amp;") || !strings.Contains(fallbackText, "A & B") || !strings.Contains(fallbackText, "▎ 引用") {
		t.Fatalf("fallback text not properly unescaped/formatted:\n%s", fallbackText)
	}
	if _, hasParseMode := lastBody["parse_mode"]; hasParseMode {
		t.Fatalf("fallback plain send should not include parse_mode")
	}
	// editMessageText "message is not modified" must succeed silently without error.
	if err := api.editMessage(context.Background(), "tok", "123", 55, "<b>same</b>", "HTML", nil); err != nil {
		t.Fatalf("expected message-not-modified to be treated as no-op, got %v", err)
	}
}

type longReplyStore struct {
	*fakeStore
	reply string
}

func (s *longReplyStore) DeskTurn(ctx context.Context, scope memory.Scope, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
	out, err := s.fakeStore.DeskTurn(ctx, scope, in)
	if err == nil {
		out.Turn.Reply = s.reply
		s.fakeStore.turns[len(s.fakeStore.turns)-1].Reply = s.reply
	}
	return out, err
}

func strPtr(s string) *string { return &s }

func newMockBotServer(t *testing.T, fn func(method string, body map[string]json.RawMessage) (int, any)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&body)
		code, payload := fn(filepath.Base(r.URL.Path), body)
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(payload)
	}))
	t.Cleanup(srv.Close)
	return srv
}
