package telegram

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestFormatCardsAndLimits(t *testing.T) {
	at := "2026-10-01T07:00:00Z"
	id := "11111111-1111-4111-8111-111111111111"
	turn := workspace.SecretaryTurn{Reply: strings.Repeat("文字", 5000), Receipts: []workspace.DeskReceipt{
		{Text: "跳过", Status: "skipped"}, {ActionID: &id, Text: "已经撤销", Undoable: true, Undone: true},
	}, Cards: []workspace.DeskCard{
		{Kind: "sources", Items: []workspace.DeskSourceItem{{MemoryID: id}, {MemoryID: id}}},
		{Kind: "links", Items: []workspace.DeskLinkItem{{Host: "example.com"}}},
		{Kind: "timeline", Items: []workspace.DeskTimelineItem{{At: &at, Text: "过去的计划"}}},
		{Kind: "tasks", Items: []workspace.DeskTaskItem{{Due: &at, Title: "开会"}}},
		{Kind: "unknown", Items: "ignored"},
	}, Ask: &workspace.DeskAsk{Question: "选哪个？", Options: []string{"一", "二"}}}
	text, rows := format(turn, "", "Asia/Shanghai")
	for _, want := range []string{"· 跳过", "（已撤销）", "依据 2 条记录", "example.com", "<code>10-01 15:00</code> 过去的计划", "<b>开会</b> · <code>10-01 15:00</code>", "❓ <b>选哪个？</b>"} {
		if !strings.Contains(text, want) {
			t.Fatal("missing", want, text)
		}
	}
	// Short options ("一", "二") are packed cleanly into one 2-column row.
	if len(rows) != 1 || len(rows[0]) != 2 || rows[0][1].Data != "a:1" || utf8.RuneCountInString(text) > 4096 {
		t.Fatal(rows)
	}
	turn.Cards = []workspace.DeskCard{{Kind: "tasks", Items: []workspace.DeskTaskItem{{Title: strings.Repeat("📚", 10000)}}}}
	text, _ = format(turn, strings.Repeat("🎤", 5000), "")
	if utf8.RuneCountInString(text) > 4096 || !utf8.ValidString(text) || !strings.HasSuffix(text, "❓ <b>选哪个？</b>") {
		t.Fatal("bad truncation", text)
	}
}

// A hand-off says who has the work and that the result will follow, instead
// of the whole brief cut off mid-sentence; a link is the address, not a host.
func TestFormatHandOffAndLinks(t *testing.T) {
	brief := "交给 ChatGPT 订阅：" + strings.Repeat("深入研究公开仓库，结合此前的讨论，产出中文研究报告。", 20)
	turn := workspace.SecretaryTurn{Reply: "这次深入研究白皮书、架构和代码。", Receipts: []workspace.DeskReceipt{
		{Op: "delegate", Status: "done", Text: brief},
		{Op: "delegate", Status: "skipped", Text: "没有可用的副手"},
	}, Cards: []workspace.DeskCard{{Kind: "links", Items: []workspace.DeskLinkItem{
		{URL: "https://github.com/soaringjerry/PCAS", Host: "github.com"}, {Host: "example.com"},
	}}}}
	text, _ := format(turn, "", "Asia/Shanghai")
	for _, want := range []string{"✓ 交给 ChatGPT 订阅，做完会发到这里", "· 没有可用的副手", "https://github.com/soaringjerry/PCAS", "example.com"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "深入研究公开仓库") || strings.Contains(text, "…") || strings.Contains(text, "\ngithub.com") {
		t.Fatalf("brief or bare host leaked:\n%s", text)
	}
}

func TestFormatTeamSummaryIncludesCollapsibleStepReasons(t *testing.T) {
	turn := workspace.SecretaryTurn{
		Reply:       "已查到最新发货信息。",
		TeamSummary: "🤝 本轮协作：司卷翻看了 1 份原文 · 驿使实时查了 Gmail",
		TeamSteps: []workspace.TeamStep{
			{Round: 1, Role: "archivist", RoleName: "司卷", Tool: "archivist_read_evidence", Reason: "核对原文里的 <运单号> 与商品名", Summary: "翻看了原件《Order #8821》", DurationMS: 64},
			{Round: 1, Role: "scout", RoleName: "驿使", Tool: "scout_check_gmail", Summary: "实时查了 Gmail（命中 1 封）", DurationMS: 310},
		},
	}
	text, _ := format(turn, "", "Asia/Shanghai")
	if !strings.Contains(text, "<blockquote expandable>") {
		t.Fatalf("expected expandable blockquote for team summary, got:\n%s", text)
	}
	if !strings.Contains(text, "<i>↳ 原因：核对原文里的 &lt;运单号&gt; 与商品名</i>") {
		t.Fatalf("expected escaped reason note in team summary, got:\n%s", text)
	}
	if strings.Count(text, "↳ 原因：") != 1 {
		t.Fatalf("expected reason note only on steps with a reason, got:\n%s", text)
	}
}
