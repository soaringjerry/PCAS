package secretary

import (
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
