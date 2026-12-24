package teamtools

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

type fakeDiaryStore struct {
	*fakeToolsStore
	entries []selfmemory.SelfMemory
	card    selfmemory.StateCard
	lastQ   selfmemory.Query
}

func (f *fakeDiaryStore) SearchSelfMemories(_ context.Context, _ memory.Scope, q selfmemory.Query) ([]selfmemory.SelfMemory, error) {
	f.lastQ = q
	var out []selfmemory.SelfMemory
	for _, e := range f.entries {
		if q.Kind != "" && e.Kind != q.Kind {
			continue
		}
		if q.Text != "" && !strings.Contains(strings.ToLower(e.Text+e.Lesson), strings.ToLower(q.Text)) {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func (f *fakeDiaryStore) GetStateCard(_ context.Context, _ memory.Scope) (selfmemory.StateCard, error) {
	return f.card, nil
}

func TestSelfReadDiaryUsesSelfAliasesAndNeverPollutesOwnerMaps(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	store := &fakeDiaryStore{
		fakeToolsStore: &fakeToolsStore{},
		entries: []selfmemory.SelfMemory{
			{
				ID:            memory.NewID(),
				Version:       4,
				Kind:          selfmemory.FeedbackTaste,
				Text:          "主人更喜欢结论放第一句，不要写客套开场",
				DraftExcerpt:  "您好，以下是我们的建议方案……",
				OwnerRevision: "直接用方案 B，原因有三点。",
				Lesson:        "直给判断，省掉客套",
				CreatedAt:     now,
			},
			{
				ID:        memory.NewID(),
				Kind:      selfmemory.CuriosityNote,
				Text:      "看到一篇讲半精度向量索引的文章",
				SourceURL: "https://example.com/halfvec",
				Sanitized: true,
				CreatedAt: now,
			},
		},
		card: selfmemory.StateCard{
			Mood:          "平静专注",
			BucketSummary: "今天把记忆隔离理顺了。",
		},
	}
	sent := map[string]workspace.Memory{}
	sources := map[string]workspace.DeskSourceItem{}
	sess := NewSession(SessionConfig{
		Deps:    Dependencies{Store: store},
		Scope:   memory.Scope{OwnerID: memory.NewID(), PrincipalID: "owner", IsOwner: true},
		Sent:    sent,
		Sources: sources,
	})

	tools := sess.Tools()
	if !slices.ContainsFunc(tools, func(d ai.ToolDef) bool { return d.Name == "self_read_diary" }) {
		t.Fatalf("expected self_read_diary tool to be registered")
	}

	raw, tr := sess.Execute(t.Context(), ai.ToolCall{
		Name:      "self_read_diary",
		Arguments: json.RawMessage(`{"kind":"feedback_taste","query":"结论","reason":"核对主人的表达与改稿口味"}`),
	})
	if tr.Error != "" || tr.Count != 1 {
		t.Fatalf("unexpected trace: %+v raw=%s", tr, raw)
	}
	expected := memory.Ref{ID: store.entries[0].ID, Version: 4, Kind: memory.ClaimKind}
	if tr.MemoryRefs != nil || !slices.Equal(tr.DiaryRefs, []memory.Ref{expected}) {
		t.Fatal("expected a separate versioned diary receipt")
	}
	wire, err := json.Marshal(tr)
	public := string(wire) + raw + sess.FindingsContext()
	if err != nil || strings.Contains(public, string(expected.ID)) || strings.Contains(public, "diaryRefs") {
		t.Fatal("private diary receipt escaped tool trace", err)
	}
	if len(sent) != 0 || len(sources) != 0 {
		t.Fatalf("self_read_diary must never pollute owner M*/S* maps: sent=%v sources=%v", sent, sources)
	}
	var parsed struct {
		Box    string `json:"box"`
		Notice string `json:"notice"`
		Items  []struct {
			Alias  string `json:"alias"`
			Kind   string `json:"kind"`
			Lesson string `json:"lesson"`
		} `json:"items"`
		StateCard struct {
			Mood string `json:"mood"`
		} `json:"stateCard"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if parsed.Box != selfmemory.SelfMemoryBoxHeading {
		t.Fatalf("unexpected box heading: %q", parsed.Box)
	}
	if len(parsed.Items) != 1 || parsed.Items[0].Alias != "SELF1" || parsed.Items[0].Lesson != "直给判断，省掉客套" {
		t.Fatalf("unexpected items: %+v", parsed.Items)
	}
	if parsed.StateCard.Mood != "平静专注" {
		t.Fatalf("expected stateCard mood, got %+v", parsed.StateCard)
	}
	if !strings.Contains(parsed.Notice, "SELF*") || !strings.Contains(parsed.Notice, "close_date") {
		t.Fatalf("expected alias guardrail in notice: %q", parsed.Notice)
	}
}
