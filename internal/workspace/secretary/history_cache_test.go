package secretary

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestComposeExtendsCacheThroughMaskedTurnsBeforeRecentItems(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789012"
	turns := []workspace.SecretaryTurn{
		{Text: "第一问" + id, Reply: "第一答", Receipts: []workspace.DeskReceipt{{Text: "回执" + id, Undone: true}}},
		{Text: "第二问", Reply: "旧回答", Outdated: true},
		{Text: "第三问", Reply: "第三答"},
	}
	view := WorkspaceView{Location: time.UTC, Tasks: []workspace.Item{{Title: "任务" + id}}}
	history := []HistoryTurn{
		{Text: turns[0].Text, Reply: turns[0].Reply, Receipts: []HistoryReceipt{{Text: turns[0].Receipts[0].Text, Undone: true}}},
		{Text: turns[1].Text, Reply: turns[1].Reply, Outdated: true},
		{Text: turns[2].Text, Reply: turns[2].Reply},
	}
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	req := workspace.DeskTurnRequest{Text: "继续"}
	recall := func(context.Context, memory.Scope, memory.RecallRequest) (memory.RecallResult, error) {
		return memory.RecallResult{}, nil
	}
	var previous, middle string
	for n := 0; n <= len(turns); n++ {
		view.History = history[:n]
		var prefix string
		for _, status := range []string{"open", "done"} {
			view.Recent = []workspace.Item{{Title: "事项" + id, Status: status}}
			c := Context{History: turns[:n], Tasks: view.Tasks, Recent: view.Recent}
			input, _, err := Compose(t.Context(), &reviewUnit{}, req, &c, recall, now)
			if err != nil {
				t.Fatal(err)
			}
			// Compare the split assembly with the public, unsplit workspace
			// rendering and the unchanged content between it and the request.
			full, _ := RenderWorkspace(view)
			end := RenderRequest(Request{Text: req.Text, Now: now, Location: time.UTC, RecentTopic: buildRecentTopicCue(c.History, now)})
			if n == 0 && status == "open" {
				middle = strings.TrimSuffix(strings.TrimPrefix(input, HideIdentifiers(full)), end)
			}
			if input != HideIdentifiers(full+middle+end) || strings.Contains(input, id) {
				t.Fatalf("turns %d, status %s: rendered input changed", n, status)
			}
			boundary := "用户所在城市："
			if want := strings.Index(input, boundary); want != c.CachePrefixBytes {
				t.Fatalf("turns %d: cache ends at %d, want %d", n, c.CachePrefixBytes, want)
			}
			got := input[:c.CachePrefixBytes]
			if !strings.HasPrefix(got, previous) || n > 0 && len(got) <= len(previous) {
				t.Fatalf("turns %d: cache prefix did not grow by appending turns", n)
			}
			if prefix != "" && got != prefix {
				t.Fatalf("turns %d: recent item status changed the prefix", n)
			}
			prefix = got
		}
		previous = prefix
	}
}

func TestMaskedSectionRangesCoverInputAndEndEachRetainedTurn(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789012"
	c := Context{History: []workspace.SecretaryTurn{{Text: id, Reply: "first"}, {Text: "next", Reply: "second"}}}
	unit := anchoredReview{&reviewUnit{}}
	unit.use.Ready = true
	unit.use.Handover = workspace.Handover{Body: "example " + id}
	prompt, _, err := Compose(t.Context(), unit, workspace.DeskTurnRequest{Text: "继续"}, &c, func(context.Context, memory.Scope, memory.RecallRequest) (memory.RecallResult, error) {
		return memory.RecallResult{}, nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	end := 0
	keys := []string{"anchor_static", "owner_rules", "handover", "deadlines", "directory", "history", "snapshot", "dynamic", "request"}
	if len(c.PromptSections) != len(keys) {
		t.Fatal(c.PromptSections)
	}
	for i, span := range c.PromptSections {
		if span.Key != keys[i] || span.Start != end || span.End < span.Start || span.End > len(prompt) {
			t.Fatal(span)
		}
		end = span.End
	}
	if end != len(prompt) || strings.Contains(prompt, id) || c.HistoryPrefixBytes != c.CachePrefixBytes || len(c.HistoryTurnOffsets) != 2 {
		t.Fatal(c.PromptSections)
	}
	history := prompt[c.StaticPrefixBytes:c.HistoryPrefixBytes]
	if !strings.HasSuffix(history[:c.HistoryTurnOffsets[0]], "first\n") || c.HistoryTurnOffsets[1] != len(history) {
		t.Fatal(history, c.HistoryTurnOffsets)
	}
}
