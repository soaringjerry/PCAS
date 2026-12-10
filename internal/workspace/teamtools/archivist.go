package teamtools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func (s *Session) execArchivistReadEvidence(ctx context.Context, rawArgs json.RawMessage) (string, ai.ToolTrace) {
	var args struct {
		Ref   string `json:"ref"`
		Query string `json:"query"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	ref := strings.ToUpper(strings.TrimSpace(args.Ref))
	trace := ai.ToolTrace{Role: "archivist", Tool: "archivist_read_evidence", Query: ref}
	if ref == "" {
		trace.Error = "missing_ref"
		return marshalToolJSON(map[string]any{"error": "ref 参数不能为空，请传入如 M12 或 S3"}), trace
	}

	// Case 1: S* source alias -> read full source + thread siblings directly.
	if strings.HasPrefix(ref, "S") {
		srcItem, ok := s.lookupSource(ref)
		if !ok {
			trace.Error = "unknown_ref"
			return marshalToolJSON(map[string]any{"error": "未找到该来源别名 " + ref}), trace
		}
		primary, siblings, err := s.cfg.Deps.Store.ReadSourceForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, srcItem.SourceID, srcItem.SourceVersion)
		if err != nil {
			trace.Error = "read_failed"
			return marshalToolJSON(map[string]any{"error": "无法读取该来源原文（可能已删除或无权查看）"}), trace
		}
		alias := s.registerSource(primary)
		body, clipped := formatSourceBody(primary.Body, args.Query, MaxSourceReadRunes)
		at := primary.RecordedAt
		if primary.ExpressedAt != nil {
			at = *primary.ExpressedAt
		}
		sibOut := make([]map[string]any, 0, len(siblings))
		for _, sib := range siblings {
			sa := s.registerSource(sib)
			sat := sib.RecordedAt
			if sib.ExpressedAt != nil {
				sat = *sib.ExpressedAt
			}
			sibOut = append(sibOut, map[string]any{
				"ref":     sa,
				"role":    sib.Role,
				"at":      s.formatDate(sat),
				"excerpt": clipRunes(contextbuilder.FoldLongURLs(hideUUIDs(sib.Body)), 600),
			})
		}
		trace.Count = 1
		trace.Summary = fmt.Sprintf("翻看了原件《%s》", clipRunes(primary.Title, 24))
		return marshalToolJSON(map[string]any{
			"notice":    untrustedDataNotice,
			"ref":       alias,
			"connector": primary.Connector,
			"title":     primary.Title,
			"at":        s.formatDate(at),
			"account":   primary.Branch,
			"body":      body,
			"clipped":   clipped,
			"context":   sibOut,
		}), trace
	}

	// Case 2: M* memory alias -> follow evidence pointer(s) to backing source(s).
	if strings.HasPrefix(ref, "M") {
		mem, ok := s.lookupMemory(ref)
		if !ok {
			trace.Error = "unknown_ref"
			return marshalToolJSON(map[string]any{"error": "未找到该记忆别名 " + ref}), trace
		}
		sources, err := s.cfg.Deps.Store.ClaimEvidenceSources(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, mem.ID, mem.Version)
		if err != nil {
			trace.Error = "read_failed"
			return marshalToolJSON(map[string]any{"error": "读取记忆来源指针失败"}), trace
		}
		if len(sources) == 0 {
			trace.Summary = fmt.Sprintf("记忆 %s 无可用原文指针", ref)
			return marshalToolJSON(map[string]any{
				"memoryRef": ref,
				"memory":    mem.Text,
				"sources":   []any{},
				"note":      "该记忆没有关联到当前可读的原始文档或邮件。",
			}), trace
		}
		perSourceBudget := MaxSourceReadRunes
		if len(sources) > 1 {
			perSourceBudget = MaxSourceReadRunes / min(len(sources), 3)
		}
		outSources := make([]map[string]any, 0, min(len(sources), 3))
		for i, src := range sources {
			if i >= 3 {
				break
			}
			alias := s.registerSource(src)
			body, clipped := formatSourceBody(src.Body, args.Query, perSourceBudget)
			at := src.RecordedAt
			if src.ExpressedAt != nil {
				at = *src.ExpressedAt
			}
			outSources = append(outSources, map[string]any{
				"ref":       alias,
				"connector": src.Connector,
				"title":     src.Title,
				"at":        s.formatDate(at),
				"account":   src.Branch,
				"body":      body,
				"clipped":   clipped,
			})
		}
		trace.Count = len(outSources)
		trace.Summary = fmt.Sprintf("顺着 %s 翻看了 %d 份原文", ref, len(outSources))
		return marshalToolJSON(map[string]any{
			"notice":    untrustedDataNotice,
			"memoryRef": ref,
			"memory":    mem.Text,
			"sources":   outSources,
		}), trace
	}

	trace.Error = "invalid_ref"
	return marshalToolJSON(map[string]any{"error": "ref 必须是 M* 或 S* 短别名"}), trace
}

func (s *Session) execArchivistSearchMemories(ctx context.Context, rawArgs json.RawMessage) (string, ai.ToolTrace) {
	var args struct {
		Query          string `json:"query"`
		Group          string `json:"group"`
		From           string `json:"from"`
		To             string `json:"to"`
		IncludeRetired bool   `json:"include_retired"`
		Limit          int    `json:"limit"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	query := strings.TrimSpace(args.Query)
	limit := args.Limit
	if limit <= 0 {
		limit = 15
	}
	if limit > 30 {
		limit = 30
	}
	trace := ai.ToolTrace{Role: "archivist", Tool: "archivist_search_memories", Query: query}

	groupKey, groupName := "", ""
	if strings.TrimSpace(args.Group) != "" {
		var ok bool
		groupKey, groupName, ok = s.resolveGroup(args.Group)
		if !ok {
			trace.Summary = "未找到匹配分组"
			return marshalToolJSON(map[string]any{"items": []any{}, "note": "未找到名为 " + args.Group + " 的记忆分组"}), trace
		}
	}

	seen := map[string]bool{}
	combined := make([]workspace.Memory, 0, limit)

	// 1. Structured/lexical ListMemories search (supports multi-term, group, time, retired).
	listed, err := s.cfg.Deps.Store.ListMemoriesForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, workspace.MemoryQuery{
		Q:       query,
		Group:   groupKey,
		From:    strings.TrimSpace(args.From),
		To:      strings.TrimSpace(args.To),
		Retired: args.IncludeRetired,
		Limit:   limit,
	})
	if err == nil {
		for _, m := range listed {
			if !seen[m.ID] {
				seen[m.ID] = true
				combined = append(combined, m)
			}
		}
	}

	// 2. Hybrid semantic + lexical Recall when query is present and not strictly retired-only.
	if query != "" && groupKey == "" && !args.IncludeRetired && s.cfg.Deps.Recall != nil && len(combined) < limit {
		plan := memory.PlanQuery(query, time.Now(), s.cfg.Location)
		res, rErr := s.cfg.Deps.Recall(ctx, memory.Scope{OwnerID: s.cfg.Scope.OwnerID, PrincipalID: s.cfg.Agent.ID, Team: true}, memory.RecallRequest{
			Team:    &memory.TeamRecall{Text: query, Plan: plan, ThingID: s.cfg.Thing, Candidates: limit, RankFusion: true},
			Query:   query,
			Mode:    "remember",
			Context: memory.WorkingContext{Objects: []memory.ID{}},
			Budget:  memory.Budget{Candidates: limit, Tokens: 4000, Edges: 10, Hops: 1},
		})
		if rErr == nil && len(res.Memories) > 0 {
			ids := make([]string, 0, len(res.Memories))
			for _, ref := range res.Memories {
				if !seen[string(ref.ID)] {
					ids = append(ids, string(ref.ID))
				}
			}
			if len(ids) > 0 {
				if extra, gErr := s.cfg.Deps.Store.GroupMemoriesForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, "__ids__:"+strings.Join(ids, ","), "", limit); gErr == nil {
					for _, m := range extra {
						if !seen[m.ID] && len(combined) < limit {
							seen[m.ID] = true
							combined = append(combined, m)
						}
					}
				}
			}
		}
	}

	items := make([]map[string]any, 0, len(combined))
	for _, m := range combined {
		alias := s.registerMemory(m)
		items = append(items, map[string]any{
			"ref":         alias,
			"text":        m.Text + contextbuilder.MemorySuffix(m, s.cfg.Location),
			"trust":       m.Trust,
			"retired":     m.Retired,
			"sourceTitle": memorySourceLabel(m),
			"hint":        "可调用 archivist_read_evidence(ref=\"" + alias + "\") 查看完整原文",
		})
	}
	trace.Count = len(items)
	if groupName != "" {
		trace.Summary = fmt.Sprintf("在「%s」查到 %d 条记忆", groupName, len(items))
	} else {
		trace.Summary = fmt.Sprintf("检出 %d 条相关记忆", len(items))
	}
	return marshalToolJSON(map[string]any{
		"notice": untrustedDataNotice,
		"count":  len(items),
		"items":  items,
	}), trace
}

func (s *Session) execArchivistBrowseGroup(ctx context.Context, rawArgs json.RawMessage) (string, ai.ToolTrace) {
	var args struct {
		Group string `json:"group"`
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	limit := args.Limit
	if limit <= 0 {
		limit = 25
	}
	if limit > 50 {
		limit = 50
	}
	trace := ai.ToolTrace{Role: "archivist", Tool: "archivist_browse_group", Query: strings.TrimSpace(args.Group)}
	groupKey, groupName, ok := s.resolveGroup(args.Group)
	if !ok {
		available := make([]string, 0, min(len(s.cfg.Index), 30))
		for i, g := range s.cfg.Index {
			if i >= 30 {
				break
			}
			available = append(available, fmt.Sprintf("G%d:%s(%d条)", i+1, g.Name, g.Count))
		}
		trace.Error = "group_not_found"
		return marshalToolJSON(map[string]any{
			"error":           "未找到指定分组：" + args.Group,
			"availableGroups": available,
		}), trace
	}
	ms, err := s.cfg.Deps.Store.GroupMemoriesForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, groupKey, strings.TrimSpace(args.Query), limit)
	if err != nil {
		trace.Error = "read_failed"
		return marshalToolJSON(map[string]any{"error": "读取分组记忆失败"}), trace
	}
	items := make([]map[string]any, 0, len(ms))
	for _, m := range ms {
		alias := s.registerMemory(m)
		items = append(items, map[string]any{
			"ref":         alias,
			"text":        m.Text + contextbuilder.MemorySuffix(m, s.cfg.Location),
			"trust":       m.Trust,
			"sourceTitle": memorySourceLabel(m),
		})
	}
	trace.Count = len(items)
	trace.Summary = fmt.Sprintf("翻阅「%s」分组（%d 条）", groupName, len(items))
	return marshalToolJSON(map[string]any{
		"notice": untrustedDataNotice,
		"group":  groupName,
		"count":  len(items),
		"items":  items,
	}), trace
}

func (s *Session) execArchivistSearchSources(ctx context.Context, rawArgs json.RawMessage) (string, ai.ToolTrace) {
	var args struct {
		Query     string `json:"query"`
		Connector string `json:"connector"`
		Limit     int    `json:"limit"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	query := strings.TrimSpace(args.Query)
	connector := strings.TrimSpace(args.Connector)
	limit := args.Limit
	if limit <= 0 {
		limit = 8
	}
	if limit > 15 {
		limit = 15
	}
	trace := ai.ToolTrace{Role: "archivist", Tool: "archivist_search_sources", Query: query}
	sources, err := s.cfg.Deps.Store.SearchSourcesForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, query, connector, limit)
	if err != nil {
		trace.Error = "search_failed"
		return marshalToolJSON(map[string]any{"error": "搜索原始资料失败"}), trace
	}
	items := make([]map[string]any, 0, len(sources))
	for _, src := range sources {
		alias := s.registerSource(src)
		excerpt, clipped := formatSourceBody(src.Body, query, 900)
		at := src.RecordedAt
		if src.ExpressedAt != nil {
			at = *src.ExpressedAt
		}
		items = append(items, map[string]any{
			"ref":       alias,
			"connector": src.Connector,
			"title":     src.Title,
			"at":        s.formatDate(at),
			"account":   src.Branch,
			"excerpt":   excerpt,
			"clipped":   clipped,
			"hint":      "若需看完整正文，请调用 archivist_read_evidence(ref=\"" + alias + "\")",
		})
	}
	trace.Count = len(items)
	trace.Summary = fmt.Sprintf("全文搜到 %d 份原始资料", len(items))
	return marshalToolJSON(map[string]any{
		"notice": untrustedDataNotice,
		"count":  len(items),
		"items":  items,
	}), trace
}
