package teamtools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

// SelfDiaryReader is an optional Store capability granting read-only access
// to the companion's own autobiographical memories (memory_origin='system_self')
// and thin mood/concerns state card. Returned aliases are strictly SELF1..SELFN
// and never enter the owner's M*/S* fact alias maps.
type SelfDiaryReader interface {
	SearchSelfMemories(ctx context.Context, scope memory.Scope, q selfmemory.Query) ([]selfmemory.SelfMemory, error)
	GetStateCard(ctx context.Context, scope memory.Scope) (selfmemory.StateCard, error)
}

func (s *Session) selfDiaryAllowed() bool {
	if s == nil || !s.cfg.Scope.IsOwner {
		return false
	}
	if s.cfg.Agent.MemoryInitialized && len(s.cfg.Agent.MemoryKinds) == 0 {
		return false
	}
	return true
}

func (s *Session) execSelfReadDiary(ctx context.Context, rawArgs json.RawMessage) (string, ai.ToolTrace) {
	var args struct {
		Query  string `json:"query"`
		Kind   string `json:"kind"`
		Limit  int    `json:"limit"`
		Reason string `json:"reason"`
	}
	if len(rawArgs) > 0 && json.Unmarshal(rawArgs, &args) != nil {
		return marshalToolJSON(map[string]any{"error": "invalid_arguments"}), ai.ToolTrace{
			Role:  "secretary",
			Tool:  "self_read_diary",
			Error: "invalid_arguments",
		}
	}
	query := strings.TrimSpace(args.Query)
	kind := selfmemory.SelfKind(strings.TrimSpace(args.Kind))
	limit := args.Limit
	if limit <= 0 {
		limit = 6
	}
	if limit > 12 {
		limit = 12
	}
	trace := ai.ToolTrace{
		Role:   "secretary",
		Tool:   "self_read_diary",
		Reason: extractCallReason(rawArgs),
		Query:  clipRunes(query, 60),
	}
	if kind != "" && !kind.Valid() {
		trace.Error = "invalid_kind"
		trace.ErrorDetail = "不支持的日记类别：" + clipRunes(string(kind), 32)
		return marshalToolJSON(map[string]any{"error": "不支持的 kind，可用 shared_experience / feedback_taste / independent_view / dream_journal / curiosity_note"}), trace
	}
	reader, ok := s.cfg.Deps.Store.(SelfDiaryReader)
	if !ok {
		trace.Error = "unavailable"
		trace.ErrorDetail = "当前存储未启用自我记忆查询"
		return marshalToolJSON(map[string]any{"error": "当前未启用自我日记查询"}), trace
	}
	if !s.selfDiaryAllowed() {
		trace.Error = "forbidden"
		trace.ErrorDetail = "当前会话或受限模型无权翻阅个人日记"
		return marshalToolJSON(map[string]any{"error": "当前会话或受限模型无权翻阅个人日记"}), trace
	}

	entries, err := reader.SearchSelfMemories(ctx, s.cfg.Scope, selfmemory.Query{
		Text:  query,
		Kind:  kind,
		Limit: limit,
	})
	if err != nil {
		s.failTrace(ctx, &trace, "read_failed", err)
		return marshalToolJSON(map[string]any{"error": "翻阅个人日记失败"}), trace
	}

	type diaryRow struct {
		Alias         string `json:"alias"`
		Kind          string `json:"kind"`
		Text          string `json:"text"`
		DraftExcerpt  string `json:"draftExcerpt,omitempty"`
		OwnerRevision string `json:"ownerRevision,omitempty"`
		Lesson        string `json:"lesson,omitempty"`
		SourceTitle   string `json:"sourceTitle,omitempty"`
		SourceURL     string `json:"sourceUrl,omitempty"`
		Date          string `json:"date"`
	}
	items := make([]diaryRow, 0, len(entries))
	// A non-nil empty vector attests to a completed read with no hits.
	// Incomplete provenance invalidates the entire read for later inspection.
	trace.DiaryRefs = make([]memory.Ref, len(entries))
	for i, entry := range entries {
		if !entry.ID.Valid() || entry.Version < 1 || !entry.Kind.Valid() {
			trace.DiaryRefs = nil
		} else if trace.DiaryRefs != nil {
			trace.DiaryRefs[i] = memory.Ref{ID: entry.ID, Version: entry.Version, Kind: memory.ClaimKind}
		}
		items = append(items, diaryRow{
			Alias:         fmt.Sprintf("SELF%d", i+1),
			Kind:          string(entry.Kind),
			Text:          clipRunes(hideUUIDs(entry.Text), 420),
			DraftExcerpt:  clipRunes(hideUUIDs(entry.DraftExcerpt), 160),
			OwnerRevision: clipRunes(hideUUIDs(entry.OwnerRevision), 160),
			Lesson:        clipRunes(hideUUIDs(entry.Lesson), 180),
			SourceTitle:   clipRunes(hideUUIDs(entry.SourceTitle), 100),
			SourceURL:     entry.SourceURL,
			Date:          entry.CreatedAt.In(s.cfg.Location).Format("2006-01-02"),
		})
	}

	payload := map[string]any{
		"box":    selfmemory.SelfMemoryBoxHeading,
		"notice": "以上仅为我的第一人称自我记忆（SELF*），严禁填进 used 或 close_date，也不得当成主人客观事实 M*。",
		"count":  len(items),
		"items":  items,
	}
	if card, err := reader.GetStateCard(ctx, s.cfg.Scope); err == nil {
		if summary := strings.TrimSpace(card.BucketSummary); summary != "" || strings.TrimSpace(card.Mood) != "" {
			payload["stateCard"] = map[string]any{
				"mood":          clipRunes(card.Mood, 120),
				"bucketSummary": clipRunes(summary, 360),
				"recentSpark":   clipRunes(card.RecentSpark, 160),
			}
		}
	}
	trace.Count = len(items)
	if len(items) == 0 {
		trace.Summary = "翻看个人日记，暂无匹配记录"
	} else {
		trace.Summary = fmt.Sprintf("翻看了 %d 条个人日记", len(items))
	}
	return marshalToolJSON(payload), trace
}
