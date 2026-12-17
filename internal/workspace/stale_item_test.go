package workspace

import (
	"testing"
	"time"
)

func TestStaleReviewStartsAfterFourteenDaysWithoutFuturePlans(t *testing.T) {
	now := time.Date(2032, 1, 20, 12, 0, 0, 0, time.UTC)
	boundary := now.Add(-14 * 24 * time.Hour)
	future := now.Add(time.Hour).Format(time.RFC3339)
	for _, tc := range []struct {
		kind, status string
		want         bool
	}{
		{"task", "todo", true}, {"task", "waiting", true}, {"task", "doing", true}, {"task", "done", false}, {"task", "cancelled", false},
		{"idea", "active", true}, {"idea", "shelved", true}, {"idea", "awakened", false}, {"idea", "dropped", false}, {"idea", "promoted", false}, {"project", "active", false},
	} {
		item := Item{Kind: tc.kind, Status: tc.status, UpdatedAt: boundary.Format(time.RFC3339)}
		if item.IsStale(now) != tc.want || item.IsStale(now.Add(-time.Nanosecond)) {
			t.Fatal(item)
		}
	}
	for _, item := range []Item{
		{Kind: "task", Due: future}, {Kind: "task", Scheduled: future}, {Kind: "task", Urgent: true},
		{Kind: "task", Triggers: []Trigger{{Active: true, NextAt: future}}},
		{Kind: "idea", Wake: &Wake{SnoozedUntil: future}},
		{Kind: "idea", Conditions: []Condition{{Kind: "time", DueAt: future}}},
	} {
		item.Status = map[string]string{"task": "todo", "idea": "shelved"}[item.Kind]
		item.UpdatedAt = boundary.Format(time.RFC3339)
		if item.IsStale(now) {
			t.Fatal(item)
		}
	}
}
