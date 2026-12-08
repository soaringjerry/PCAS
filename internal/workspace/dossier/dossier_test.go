package dossier

import (
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/orders"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
)

func TestBuildDossierPopulatesAllSixElementsCleanly(t *testing.T) {
	now := time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)
	due := now.Add(-2 * time.Hour)
	hours := 6.5
	projID := string(memory.NewID())
	itemID := string(memory.NewID())
	actID := string(memory.NewID())

	d := BuildDossier(RawDossierData{
		ItemID:             itemID,
		Kind:               "task",
		Title:              "提交 CS101 实验报告",
		Status:             "doing",
		Notes:              "重点补充基准测试图表",
		Urgent:             true,
		CreatedAt:          now.Add(-48 * time.Hour),
		UpdatedAt:          now.Add(-1 * time.Hour),
		DueAt:              &due,
		StartDate:          "2026-12-06",
		EstimatedHours:     &hours,
		OwedTo:             "Prof. Zhang",
		WaitingFor:         "Alice",
		ChecklistDone:      2,
		ChecklistTotal:     3,
		ShopID:             projID,
		ShopName:           "CS101",
		AreaName:           "学业",
		Places:             []string{"悉尼图书馆", "悉尼图书馆", "工程楼 402"},
		ActiveGeofence:     "悉尼图书馆",
		People:             []string{"Alice", "Bob"},
		OriginTurnQuestion: "明天要交 CS101 报告，提醒我找 Alice 核对数据",
		HandoverConclusion: "核心算法已完成，待补齐测试图表",
		Documents:          []DocRef{{ID: string(memory.NewID()), Title: "实验报告草稿", Version: 2}},
		DocVersions:        []RawDocVersion{{DocID: string(memory.NewID()), Title: "实验报告草稿", Version: 2, Author: "deputy", WrittenAt: now.Add(-30 * time.Minute)}},
		Actions:            []orders.RawAction{{ID: actID, Source: "desk", Summary: "创建了待办：提交 CS101 实验报告", CreatedAt: now.Add(-48 * time.Hour)}},
		Overrides: map[string]roles.StoredOverride{
			"secretary":      {RoleKey: "secretary", CustomName: "知微"},
			"shop:" + projID: {RoleKey: "shop:" + projID, CustomName: "CS101 掌柜"},
		},
	}, time.UTC, now)

	if !d.When.Overdue || !d.When.Urgent || !strings.Contains(d.When.Summary, "已超期") {
		t.Fatalf("unexpected When: %+v", d.When)
	}
	if d.Where.ShopName != "CS101" || len(d.Where.Places) != 2 || d.Where.ActiveGeofence != "悉尼图书馆" {
		t.Fatalf("unexpected Where: %+v", d.Where)
	}
	if len(d.Who.RealPeople) != 3 || d.Shopkeeper == nil || d.Shopkeeper.Name != "CS101 掌柜" {
		t.Fatalf("unexpected Who: %+v", d.Who)
	}
	if !strings.Contains(d.Origin.Summary, "CS101 报告") {
		t.Fatalf("unexpected Origin: %+v", d.Origin)
	}
	if len(d.Journey) != 2 || d.Journey[0].Kind != "action" || d.Journey[1].Kind != "document" {
		t.Fatalf("unexpected Journey ordering: %+v", d.Journey)
	}
	if d.Outcome.UndoableActionID != actID || d.Outcome.ChecklistDone != 2 || d.Outcome.ChecklistTotal != 3 {
		t.Fatalf("unexpected Outcome: %+v", d.Outcome)
	}
}

func TestBuildDossierSelectsNewestUndoableActionRegardlessOfInputOrder(t *testing.T) {
	now := time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)
	olderID := string(memory.NewID())
	newerID := string(memory.NewID())
	undoneNewestID := string(memory.NewID())
	undoneAt := now.Add(-1 * time.Minute)

	d := BuildDossier(RawDossierData{
		ItemID:    string(memory.NewID()),
		Kind:      "task",
		Title:     "逆序撤销测试",
		Status:    "todo",
		CreatedAt: now.Add(-3 * time.Hour),
		UpdatedAt: now,
		// Deliberately pass actions in ascending order with a newer undone action at the end.
		Actions: []orders.RawAction{
			{ID: olderID, Source: "desk", Summary: "第一步", CreatedAt: now.Add(-2 * time.Hour)},
			{ID: newerID, Source: "desk", Summary: "第二步", CreatedAt: now.Add(-1 * time.Hour)},
			{ID: undoneNewestID, Source: "desk", Summary: "第三步(已撤销)", CreatedAt: now.Add(-5 * time.Minute), UndoneAt: &undoneAt},
		},
	}, time.UTC, now)

	if d.Outcome.UndoableActionID != newerID {
		t.Fatalf("expected newest undoable action %s, got %s", newerID, d.Outcome.UndoableActionID)
	}
}
