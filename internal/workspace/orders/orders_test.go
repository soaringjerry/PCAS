package orders

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
)

func TestBuildOrdersComputesStepperCustomBadgesAndDeduplicatedCacheReceipt(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	projID := string(memory.NewID())
	taskID := string(memory.NewID())
	reqID := string(memory.NewID())
	turnID := string(memory.NewID())
	call1 := string(memory.NewID())
	call2 := string(memory.NewID())
	actID := string(memory.NewID())
	dur1, dur2 := int64(820), int64(410)

	raw := RawData{
		Turns: []RawTurn{{
			ID:        turnID,
			RequestID: reqID,
			ThingID:   taskID,
			Question:  "帮我把 CS101 作业截止改到周五并查一下历史笔记",
			Answer:    "已经改到周五，并找到 2 条相关笔记。",
			CreatedAt: now,
		}},
		Calls: []RawCall{
			{
				ID: call1, ExecutionID: reqID, RootExecutionID: reqID,
				Function: "secretary", Stage: "reader", Provider: "openai-api", Model: "gpt-6.1-sol",
				Outcome: "returned", DurationMS: &dur2,
				InputTokens: 10000, CachedInputTokens: 8000, OutputTokens: 300, Cost: 0.04, CacheSavings: 0.06,
				UsageID: string(memory.NewID()), HasPayload: true, At: now.Add(time.Second),
			},
			{
				ID: call2, ExecutionID: reqID, RootExecutionID: reqID,
				Function: "secretary", Stage: "answer", Provider: "openai-api", Model: "gpt-6.1-sol",
				Outcome: "returned", DurationMS: &dur1,
				InputTokens: 10000, CachedInputTokens: 9000, OutputTokens: 500, Cost: 0.03, CacheSavings: 0.07,
				UsageID: string(memory.NewID()), HasPayload: true, At: now.Add(2 * time.Second),
			},
		},
		Actions: []RawAction{{
			ID: actID, TurnID: turnID, Source: "desk", Summary: "修改了「CS101 作业」截止时间",
			CreatedAt: now.Add(3 * time.Second), ItemIDs: []string{taskID},
		}},
		Items: map[string]RawShopMeta{
			projID: {ID: projID, Title: "CS101", Kind: "project", AreaName: "学业"},
			taskID: {ID: taskID, Title: "CS101 作业", Kind: "task", ProjectID: projID},
		},
		Overrides: map[string]roles.StoredOverride{
			"secretary":      {RoleKey: "secretary", CustomName: "知微", CustomTitle: "首席总管", BadgeColor: "#1d4ed8"},
			"shop:" + projID: {RoleKey: "shop:" + projID, CustomName: "CS101 掌柜"},
		},
	}

	res := BuildOrders(raw, Filter{Limit: 20})
	if len(res.Orders) != 1 {
		t.Fatalf("expected 1 order, got %d", len(res.Orders))
	}
	ord := res.Orders[0]
	if ord.Status != "delivered" || ord.ShopID != projID || ord.ShopName != "CS101" || ord.AreaName != "学业" {
		t.Fatalf("unexpected order metadata: %+v", ord)
	}
	if ord.FrontDoor.Name != "知微" || ord.Shopkeeper == nil || ord.Shopkeeper.Name != "CS101 掌柜" {
		t.Fatalf("custom badges not applied: front=%+v shopkeeper=%+v", ord.FrontDoor, ord.Shopkeeper)
	}
	if ord.Receipt.Calls != 2 || ord.Receipt.TotalInputTokens != 20000 || ord.Receipt.CachedInputTokens != 17000 {
		t.Fatalf("unexpected receipt tokens: %+v", ord.Receipt)
	}
	if math.Abs(ord.Receipt.CacheHitRatePct-85.0) > 1e-6 || math.Abs(ord.Receipt.CacheSavings-0.13) > 1e-6 || math.Abs(ord.Receipt.GrossCost-0.20) > 1e-6 {
		t.Fatalf("unexpected receipt savings/hit-rate: %+v", ord.Receipt)
	}
	if len(ord.Stepper) != 4 || ord.Stepper[3].State != "done" {
		t.Fatalf("unexpected stepper: %+v", ord.Stepper)
	}
}

func TestBuildOrdersHandles500OrderStressAndFiltering(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	raw := RawData{Items: map[string]RawShopMeta{}, Overrides: map[string]roles.StoredOverride{}}
	for i := 0; i < 500; i++ {
		id := string(memory.NewID())
		st := "done"
		if i%10 == 0 {
			st = "running"
		} else if i%15 == 0 {
			st = "failed"
		}
		raw.Runs = append(raw.Runs, RawRun{
			ID:        id,
			Kind:      "plan",
			Status:    st,
			Prompt:    fmt.Sprintf("压测订单 %d", i),
			CreatedAt: now.Add(time.Duration(i) * time.Second),
		})
	}
	res := BuildOrders(raw, Filter{Status: "working", Limit: 50})
	if len(res.Orders) != 50 || res.Summary.ActiveOrders != 50 {
		t.Fatalf("expected 50 working orders, got len=%d active=%d", len(res.Orders), res.Summary.ActiveOrders)
	}
}

func TestBuildShopsGroupsByAreaAndComputesHealth(t *testing.T) {
	now := time.Now().UTC()
	areaID := string(memory.NewID())
	p1, p2, p3 := string(memory.NewID()), string(memory.NewID()), string(memory.NewID())
	res := BuildShops(RawShopsData{
		Shops: []RawShopRow{
			{ID: p1, Name: "算法课", Status: "active", AreaID: areaID, AreaName: "学业", OpenTasks: 4, OverdueTasks: 1, EstimatedHours: 10, UpdatedAt: now},
			{ID: p2, Name: "编译课", Status: "active", AreaID: areaID, AreaName: "学业", OpenTasks: 2, DueIn7Days: 1, EstimatedHours: 6, UpdatedAt: now},
			{ID: p3, Name: "搬家杂事", Status: "active", OpenTasks: 1, UpdatedAt: now},
		},
		Overrides: map[string]roles.StoredOverride{
			"area:" + areaID: {RoleKey: "area:" + areaID, CustomName: "学业总司"},
		},
	})
	if res.TotalShops != 3 || len(res.Areas) != 2 {
		t.Fatalf("unexpected shops response: %+v", res)
	}
	if res.Areas[0].Name != "学业" || res.Areas[0].Manager.Name != "学业总司" || res.Areas[0].Health != "critical" {
		t.Fatalf("unexpected primary area: %+v", res.Areas[0])
	}
	if res.Areas[1].ID != "unassigned" || len(res.Areas[1].Shops) != 1 {
		t.Fatalf("expected unassigned group last, got %+v", res.Areas[1])
	}
}

func TestBuildOrdersMapsSpecialistStageAndToolLoopCounts(t *testing.T) {
	now := time.Date(2026, 12, 10, 10, 20, 0, 0, time.UTC)
	reqID := string(memory.NewID())
	turnID := string(memory.NewID())
	dur1, dur2 := int64(4200), int64(2100)
	res := BuildOrders(RawData{
		Turns: []RawTurn{{
			ID: turnID, RequestID: reqID, Question: "我坐过 AirAsia 去哪里？", Answer: "去过吉隆坡。", CreatedAt: now,
		}},
		Calls: []RawCall{
			{
				ID: string(memory.NewID()), ExecutionID: reqID, RootExecutionID: reqID,
				Function: "secretary", Stage: "answer", Provider: "gemini-4-neon", Model: "gemini-4-neon",
				Outcome: "returned", DurationMS: &dur1, ToolCalls: 3, ToolRounds: 2, At: now.Add(time.Second),
			},
			{
				ID: string(memory.NewID()), ExecutionID: reqID, RootExecutionID: reqID,
				Function: "specialist", Stage: "specialist:archivist", Provider: "chatgpt", Model: "gpt-6.1-sol",
				Outcome: "returned", DurationMS: &dur2, At: now.Add(2 * time.Second),
			},
		},
		Items:     map[string]RawShopMeta{},
		Overrides: map[string]roles.StoredOverride{},
	}, Filter{Limit: 10})
	if len(res.Orders) != 1 || len(res.Orders[0].Hops) != 2 {
		t.Fatalf("unexpected orders/hops: %+v", res.Orders)
	}
	h0, h1 := res.Orders[0].Hops[0], res.Orders[0].Hops[1]
	if h0.ToolCalls != 3 || h0.ToolRounds != 2 {
		t.Fatalf("expected tool counts preserved on hop 0, got %+v", h0)
	}
	if h1.Role.Key != "archivist" || h1.Label != "司卷档案深度检索与研判" || h1.Model != "gpt-6.1-sol" {
		t.Fatalf("expected specialist:archivist hop mapped to archivist role, got %+v", h1)
	}
}
