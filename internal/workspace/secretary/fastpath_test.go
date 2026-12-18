package secretary

import (
	"context"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestCasualDetectorRejectsAmbiguousOrScopedMessages(t *testing.T) {
	c := Context{Projects: []workspace.Item{{Title: "Orchid"}}, Tasks: []workspace.Item{{Title: "订单核对"}}}
	c.Use.Index = []workspace.StatusCardRef{{Name: "Cedar"}}
	for _, text := range []string{"笑死我了，主要的区别在于你拉的好不好听。", "开四天会麻了", "早安"} {
		c.Plan = memory.PlanQuery(text, time.Now(), time.UTC)
		if !IsCasualFastPath(workspace.DeskTurnRequest{Text: text}, &c) {
			t.Fatal(text)
		}
	}
	for _, text := range []string{"继续", "刚才那个", "早安？", "哈哈你还记得吗", "哈哈去查一下", "哈哈 orchid", "Cedar麻了", "哈哈订单核对", "哈哈昨天", "哈哈一百元", "哈哈a@example.org", "几点了", "我说过什么", "哈哈开会安排"} {
		c.Plan = memory.PlanQuery(text, time.Now(), time.UTC)
		if IsCasualFastPath(workspace.DeskTurnRequest{Text: text}, &c) {
			t.Fatal(text)
		}
	}
	c.Plan = memory.QueryPlan{}
	thing := "id"
	for _, req := range []workspace.DeskTurnRequest{{Text: "早安", ThingID: &thing}, {Text: "早安", Attachments: []memory.Ref{{}}}, {Text: "早安", SmokeID: "smoke"}} {
		if IsCasualFastPath(req, &c) {
			t.Fatal(req)
		}
	}
}

func TestComposeCasualFastPathSkipsRecallAndPreservesExactPrefix(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	turns := []workspace.SecretaryTurn{{Text: "之前聊的话题", Reply: "好的"}}
	makeUnit := func() *reviewUnit {
		u := &reviewUnit{}
		u.use.Ready = true
		u.use.Handover = workspace.Handover{Body: "主人固定交接信息"}
		return u
	}
	recallCalls := 0
	recall := func(context.Context, memory.Scope, memory.RecallRequest) (memory.RecallResult, error) {
		recallCalls++
		return memory.RecallResult{}, nil
	}

	// Normal turn runs recall.
	normalCtx := Context{History: turns}
	normalPrompt, _, err := Compose(t.Context(), makeUnit(), workspace.DeskTurnRequest{Text: "帮我查一下今天的会议安排"}, &normalCtx, recall, now)
	if err != nil {
		t.Fatal(err)
	}
	if recallCalls != 1 {
		t.Fatalf("expected normal turn to call recall once, got %d", recallCalls)
	}

	// Casual banter skips recall and keeps static + history prefix byte-identical.
	casualCtx := Context{History: turns}
	casualPrompt, _, err := Compose(t.Context(), makeUnit(), workspace.DeskTurnRequest{Text: "开四天会麻了"}, &casualCtx, recall, now)
	if err != nil {
		t.Fatal(err)
	}
	if recallCalls != 1 {
		t.Fatalf("expected casual fast-path to skip recall, got %d total calls", recallCalls)
	}
	if casualCtx.StaticPrefixBytes != normalCtx.StaticPrefixBytes || casualCtx.HistoryPrefixBytes != normalCtx.HistoryPrefixBytes {
		t.Fatalf("prefix bytes diverged: casual=(%d,%d) normal=(%d,%d)", casualCtx.StaticPrefixBytes, casualCtx.HistoryPrefixBytes, normalCtx.StaticPrefixBytes, normalCtx.HistoryPrefixBytes)
	}
	if casualPrompt[:casualCtx.CachePrefixBytes] != normalPrompt[:normalCtx.CachePrefixBytes] {
		t.Fatal("casual fast-path altered the cached prefix bytes")
	}
}
