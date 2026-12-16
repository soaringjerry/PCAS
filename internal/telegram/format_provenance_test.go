package telegram

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/secretary"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

func requireFragments(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestEvidenceShowsChannelsAndCleanEscapedSnippets(t *testing.T) {
	turn := workspace.SecretaryTurn{Cards: []workspace.DeskCard{{Kind: "sources", Items: []workspace.DeskSourceItem{
		{At: strPtr("10-01 15:00"), Connector: "gmail", Label: "Order #8821", Text: "**已发货**\n见 `<单号>`"},
		{Connector: "twitter", Label: "上新", Text: "上新"},
		{Connector: "capture", Label: "秘书原话", Text: "周末取件"},
		{Connector: "desk", Label: "未完成的秘书原话", Text: "等通知"},
		{Connector: "gmail", Label: "A & <B>", Text: "新邮件"},
	}}}}
	got, _ := format(turn, "", "UTC")
	requireFragments(t, got,
		"<blockquote expandable>📎 <b>依据 5 条记录</b> <i>· Gmail / X / 对话</i>\n",
		"• <code>10-01 15:00</code> <i>[Gmail · Order #8821]</i> 已发货 见 &lt;单号&gt;",
		"• <i>[X]</i> 上新", "• <i>[对话]</i> 周末取件", "• <i>[对话]</i> 等通知",
		"[Gmail · A &amp; &lt;B&gt;]")
}

func TestEvidenceKeepsPlainHeaderAndLimitsByRune(t *testing.T) {
	items := []workspace.DeskSourceItem{{Text: "原话"}, {Text: "记得带伞"}}
	turn := workspace.SecretaryTurn{Cards: []workspace.DeskCard{{Kind: "sources", Items: items}}}
	got, _ := format(turn, "", "UTC")
	requireFragments(t, got, "<blockquote expandable>📎 <b>依据 2 条记录</b>\n• 原话\n• 记得带伞")
	items[0].Kind, items[1].Kind = "source", "claim"
	items[1].Label, items[1].Text = strings.Repeat("📦", 29), strings.Repeat("🌱", 131)
	got, _ = format(turn, "", "UTC")
	requireFragments(t, got, "<i>· 原件 / 记忆</i>", "[原件]", "["+strings.Repeat("📦", 27)+"…]</i> "+strings.Repeat("🌱", 129)+"…")
}

func TestTimelineOmitsOnlyPlainDuplicatesOfVisibleEvidence(t *testing.T) {
	items := []workspace.DeskTimelineItem{{Text: "原定  周五出发"}}
	sources := []workspace.DeskSourceItem{{Text: "原定\n周五出发"}}
	turn := workspace.SecretaryTurn{Cards: []workspace.DeskCard{
		{Kind: "timeline", Items: items}, {Kind: "sources", Items: sources},
	}}
	got, _ := format(turn, "", "UTC")
	if strings.Contains(got, "🕰") || strings.Count(got, "原定 周五出发") != 1 {
		t.Fatalf("duplicate timeline remained:\n%s", got)
	}
	turn.Cards[0].Title = "历史轨迹"
	got, _ = format(turn, "", "UTC")
	requireFragments(t, got, "🕰 <b>历史轨迹</b>", "原定 周五出发")
	turn.Cards[0].Title = "相关记录"
	turn.Cards[0].Items = append(items,
		workspace.DeskTimelineItem{Text: items[0].Text, Status: "dropped"},
		workspace.DeskTimelineItem{Text: items[0].Text, Status: "done"},
		workspace.DeskTimelineItem{Text: items[0].Text, Status: "changed"},
		workspace.DeskTimelineItem{Text: items[0].Text, Mentions: []workspace.MemoryMention{{Name: "张三"}}},
		workspace.DeskTimelineItem{Text: "后来改签"})
	got, _ = format(turn, "", "UTC")
	requireFragments(t, got, "🕰 <b>相关记录</b>", "<s>原定 周五出发</s>", "已取消", "✅", "已变更", "张三", "后来改签")
	if strings.Count(got, "原定 周五出发") != 5 {
		t.Fatalf("wrong number of preserved entries:\n%s", got)
	}

	turn.Cards[0].Items = items
	turn.Cards[1].Items = append([]workspace.DeskSourceItem{
		{Text: "一"}, {Text: "二"}, {Text: "三"}, {Text: "四"}, {Text: "五"}, {Text: "六"},
	}, sources...)
	got, _ = format(turn, "", "UTC")
	requireFragments(t, got, "🕰 <b>相关记录</b>", "原定 周五出发", "还有 1 条依据")
}

func TestReferenceLinksSuppressExactAnchorsAndFoldAfterDeduplication(t *testing.T) {
	const inline = "https://example.org/doc?a=1&b=2"
	items := []workspace.DeskLinkItem{
		{URL: inline}, {URL: "https://example.org/doc"}, {URL: " HTTPS://EXAMPLE.ORG/DOC/ "},
		{Host: "archive.org"}, {Host: "ARCHIVE.ORG"},
	}
	turn := workspace.SecretaryTurn{Reply: "[说明](" + inline + ")", Cards: []workspace.DeskCard{{Kind: "links", Items: items}}}
	got, _ := format(turn, "", "UTC")
	requireFragments(t, got, `<a href="https://example.org/doc?a=1&amp;b=2">说明</a>`,
		"<blockquote>🔗 <b>参考链接</b>\n", `<a href="https://example.org/doc">`, "• archive.org")
	if strings.Count(got, "<a href=") != 2 || strings.Count(got, "• ") != 2 {
		t.Fatalf("unexpected duplicate links:\n%s", got)
	}

	turn.Cards[0].Items = append(items, workspace.DeskLinkItem{URL: "https://example.org/news"})
	got, _ = format(turn, "", "UTC")
	requireFragments(t, got, "<blockquote expandable>🔗 <b>参考链接</b>", "example.org/news")
	turn.Cards[0].Items = items[:1]
	got, _ = format(turn, "", "UTC")
	if strings.Contains(got, "参考链接") {
		t.Fatalf("empty reference box:\n%s", got)
	}
	turn.Reply = "`" + inline + "`"
	got, _ = format(turn, "", "UTC")
	requireFragments(t, got, "参考链接", `<a href="https://example.org/doc?a=1&amp;b=2">`)
}

func TestReferencesMatchDeliveredBubbles(t *testing.T) {
	turn := workspace.SecretaryTurn{
		Reply:   "[摘要](https://example.org/summary)",
		Bubbles: []string{"见[原文](https://example.org/source)", "已核对。"},
		Cards: []workspace.DeskCard{{Kind: "links", Items: []workspace.DeskLinkItem{
			{URL: "https://example.org/source"}, {URL: "https://example.org/summary"},
		}}},
	}
	chunks, _ := formatChunks(turn, "", "UTC")
	if len(chunks) != 2 || strings.Contains(chunks[1], "/source") || !strings.Contains(chunks[1], "/summary") {
		t.Fatalf("unexpected bubble references: %q", chunks)
	}
}

func TestSingleRoundCollaborationShowsOnlyDistinctReasonsAndOutcomes(t *testing.T) {
	turn := workspace.SecretaryTurn{
		TeamSummary: "🤝 本轮协作：核对订单",
		TeamSteps: []workspace.TeamStep{
			{Role: "archivist", RoleName: "司卷", Round: 1, Summary: "翻看 2 份原文", DurationMS: 90, Reason: "2 份原文"},
			{Role: "scout", RoleName: "驿使", Round: 1, Summary: "查邮件", DurationMS: 1200, Reason: "查邮件"},
			{Role: "butler", RoleName: "度支", Summary: "核对日程", Reason: "确认 <时间>\n& 地点"},
			{Role: "shopkeeper", RoleName: "掌门", Summary: "查看项目", Error: "internal_failure"},
			{Role: "specialist", RoleName: "🧠 专家", Summary: "会诊"},
		},
	}
	got, _ := format(turn, "", "UTC")
	requireFragments(t, got, "<blockquote expandable><b>🤝 本轮协作：核对订单</b>",
		"• 🗂 <b>司卷</b>：翻看 2 份原文 <i>(90ms)</i>", "• 🔭 <b>驿使</b>：查邮件 <i>(1.2s)</i>",
		"🎩 <b>度支</b>：核对日程\n   <i>↳ 原因：确认 &lt;时间&gt; &amp; 地点</i>",
		"🏪 <b>掌门</b>：查看项目 ⚠️ <i>未跑通</i>")
	if strings.Contains(got, "R1") || strings.Contains(got, "(0ms)") || strings.Contains(got, "internal_failure") ||
		strings.Count(got, "↳ 原因：") != 1 || strings.Count(got, "🧠") != 1 {
		t.Fatalf("noisy single round:\n%s", got)
	}
}

func TestCollaborationGroupsConsecutiveRetriesWithinOneRound(t *testing.T) {
	step := workspace.TeamStep{Role: "specialist", RoleName: "专家", Round: 1, Summary: "复核订单", DurationMS: 400}
	retry, next := step, step
	retry.DurationMS, next.Round = 600, 2
	got := formatTeamSummaryBlock("🤝 本轮协作", []workspace.TeamStep{step, retry, next})
	requireFragments(t, got, "• <code>R1</code> 🧠 <b>专家</b>：复核订单 ×2 <i>(1.0s)</i>",
		"• <code>R2</code> 🧠 <b>专家</b>：复核订单 <i>(400ms)</i>")
	if strings.Count(got, "复核订单") != 2 {
		t.Fatalf("unexpected retry count:\n%s", got)
	}
}

func TestFooterPutsReceiptsAndWorkspaceBeforeEvidenceAndCollaboration(t *testing.T) {
	turn := workspace.SecretaryTurn{
		Reply: "安排好了", TeamSummary: "🤝 本轮协作",
		Receipts: []workspace.DeskReceipt{{Text: "已建任务"}, {Text: "已设提醒"}},
		Cards: []workspace.DeskCard{
			{Kind: "links", Items: []workspace.DeskLinkItem{{Host: "example.org"}}},
			{Kind: "sources", Items: []workspace.DeskSourceItem{{Text: "来源"}}},
			{Kind: "timeline", Items: []workspace.DeskTimelineItem{{Text: "过去的计划"}}},
			{Kind: "tasks", Items: []workspace.DeskTaskItem{{Title: "取件"}}},
		},
	}
	got, _ := format(turn, "", "UTC")
	remaining := got
	for _, title := range []string{"安排好了", "执行回执", "相关待办", "相关记录", "依据", "参考链接", "本轮协作"} {
		var ok bool
		if _, remaining, ok = strings.Cut(remaining, title); !ok {
			t.Fatalf("missing or misplaced %q:\n%s", title, got)
		}
	}
}

type provenanceStore struct {
	teamtools.Store
	secretary.CardUnit
}

func (provenanceStore) Timeline(context.Context, []memory.Ref) (map[string]secretary.TimelineMetadata, error) {
	return map[string]secretary.TimelineMetadata{
		"claim": {Source: secretary.TimelineSource{
			Connector: "gmail", SourceRef: workspace.SourceRef{SourceID: "mail", Label: "订单"},
		}},
	}, nil
}

func (provenanceStore) SearchSourcesForAgent(context.Context, memory.Scope, workspace.Agent, *string, string, string, int) ([]teamtools.SourceDetail, error) {
	return []teamtools.SourceDetail{{ID: "doc", Version: 1, Connector: "upload", Title: "清单", Body: "已寄出"}}, nil
}

func TestSecretaryAndToolCitationsReachTelegramWithTitlesAndDistinctLinks(t *testing.T) {
	store := provenanceStore{}
	sources := map[string]workspace.DeskSourceItem{}
	secretary.RenderExcerpts([]memory.RecallExcerpt{{
		Ref: memory.Ref{ID: "chat", Version: 1}, Connector: "telegram", Title: "群聊", Text: "确认订单",
	}}, time.UTC, sources)
	secretary.RenderEvidence([]contextbuilder.EvidenceGroup{{Window: memory.ConversationResult{
		Title: "出库通知", Messages: []memory.ConversationMessage{
			{Ref: memory.Ref{ID: "anchor", Version: 1}, Text: "即将送达", Anchor: true},
		},
	}}}, nil, time.UTC, sources)
	session := teamtools.NewSession(teamtools.SessionConfig{Sources: sources, Deps: teamtools.Dependencies{Store: store}})
	if _, trace := session.Execute(t.Context(), ai.ToolCall{Name: "archivist_search_sources", Arguments: []byte(`{"query":"寄出"}`)}); trace.Error != "" {
		t.Fatal(trace.Error)
	}
	answer := secretary.Output{
		Used:  []string{"M1", "M2", "S1", "S2", "S3"},
		Links: []string{"https://example.org/A", "https://EXAMPLE.ORG/a", "https://example.org/b", "https://example.org/c"},
	}
	sent := map[string]workspace.Memory{
		"M1": {ID: "claim", Text: "准备发货"},
		"M2": {ID: "other", Text: "签收", Sources: []workspace.SourceRef{{Label: "回执"}}},
	}
	cards, err := secretary.Cards(t.Context(), store, answer, sent, sources, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := format(workspace.SecretaryTurn{Cards: cards}, "", "UTC")
	requireFragments(t, got, "[Gmail · 订单]", "[回执]", "[Telegram · 群聊]", "[原件 · 出库通知]", "[文档 · 清单]",
		"<blockquote expandable>🔗", "example.org/A", "example.org/b", "example.org/c")
}
