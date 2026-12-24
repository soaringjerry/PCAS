package teamtools

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

func (s *Session) execArchivistReadEvidence(ctx context.Context, rawArgs json.RawMessage) (string, ai.ToolTrace) {
	var args struct {
		Ref   string `json:"ref"`
		Query string `json:"query"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	rawRef := strings.TrimSpace(args.Ref)
	ref := strings.ToUpper(rawRef)
	trace := ai.ToolTrace{Role: "archivist", Tool: "archivist_read_evidence", Query: rawRef}
	if ref == "" {
		trace.Error = "missing_ref"
		trace.ErrorDetail = "缺少 ref 参数（需传 M*、S* 或任务单指针）"
		return marshalToolJSON(map[string]any{"error": "ref 参数不能为空，请传入如 M12、S3 或 req=<ID>"}), trace
	}

	// Support Deputy slim turn pointers: "req=<uuid>" or "[Turn#1 / req=<uuid>]".
	if idx := strings.Index(strings.ToLower(rawRef), "req="); idx >= 0 {
		reqPart := rawRef[idx+4:]
		if cut := strings.IndexAny(reqPart, "] \t|)"); cut >= 0 {
			reqPart = reqPart[:cut]
		}
		reqPart = strings.TrimSpace(reqPart)
		q, a, at, err := s.cfg.Deps.Store.ReadTurnForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, reqPart)
		if err != nil {
			s.failTrace(ctx, &trace, "read_failed", err)
			return marshalToolJSON(map[string]any{"error": "无法读取该关联对话（可能已删除或无权查看）"}), trace
		}
		trace.Count = 1
		trace.Summary = "翻看了关联对话原话"
		return marshalToolJSON(map[string]any{
			"notice":   untrustedDataNotice,
			"pointer":  "req=" + reqPart,
			"at":       s.formatDate(at),
			"question": clipRunes(hideUUIDs(q), MaxSourceReadRunes/2),
			"answer":   clipRunes(hideUUIDs(a), MaxSourceReadRunes/2),
		}), trace
	}

	// Support Deputy brief source citations: "source:<uuid>@<ver>" or "source:<uuid>".
	if strings.HasPrefix(strings.ToLower(rawRef), "source:") {
		spec := strings.TrimSpace(rawRef[len("source:"):])
		if cut := strings.IndexAny(spec, " /]"); cut >= 0 {
			spec = spec[:cut]
		}
		srcID, srcVer := spec, 0
		if idPart, verPart, ok := strings.Cut(spec, "@"); ok {
			srcID = idPart
			fmt.Sscanf(verPart, "%d", &srcVer)
		}
		if memory.ID(srcID).Valid() {
			primary, siblings, err := s.cfg.Deps.Store.ReadSourceForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, srcID, srcVer)
			if err != nil {
				s.failTrace(ctx, &trace, "read_failed", err)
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
	}

	// Support Deputy brief memory citations: "<uuid>@<ver>" or "<uuid>".
	{
		spec := strings.Trim(rawRef, "[]")
		if cut := strings.IndexAny(spec, " /"); cut >= 0 {
			spec = spec[:cut]
		}
		claimID, claimVer := spec, 0
		if idPart, verPart, ok := strings.Cut(spec, "@"); ok {
			claimID = idPart
			fmt.Sscanf(verPart, "%d", &claimVer)
		}
		if memory.ID(claimID).Valid() {
			sources, err := s.cfg.Deps.Store.ClaimEvidenceSources(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, claimID, claimVer)
			if err != nil {
				s.failTrace(ctx, &trace, "read_failed", err)
				return marshalToolJSON(map[string]any{"error": "读取记忆来源指针失败"}), trace
			}
			outSources := make([]map[string]any, 0, min(len(sources), 3))
			perSourceBudget := MaxSourceReadRunes / max(1, min(len(sources), 3))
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
			trace.Summary = fmt.Sprintf("翻看了 %d 份关联原文", len(outSources))
			return marshalToolJSON(map[string]any{
				"notice":  untrustedDataNotice,
				"sources": outSources,
			}), trace
		}
	}

	// Case 1: S* source alias -> read full source + thread siblings directly.
	if strings.HasPrefix(ref, "S") {
		srcItem, ok := s.lookupSource(ref)
		if !ok {
			trace.Error = "unknown_ref"
			trace.ErrorDetail = "当前上下文中未找到来源别名 " + ref
			return marshalToolJSON(map[string]any{"error": "未找到该来源别名 " + ref}), trace
		}
		primary, siblings, err := s.cfg.Deps.Store.ReadSourceForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, srcItem.SourceID, srcItem.SourceVersion)
		if err != nil {
			s.failTrace(ctx, &trace, "read_failed", err)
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
			trace.ErrorDetail = "当前上下文中未找到记忆别名 " + ref
			return marshalToolJSON(map[string]any{"error": "未找到该记忆别名 " + ref}), trace
		}
		sources, err := s.cfg.Deps.Store.ClaimEvidenceSources(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, mem.ID, mem.Version)
		if err != nil {
			s.failTrace(ctx, &trace, "read_failed", err)
			return marshalToolJSON(map[string]any{"error": "读取记忆来源指针失败"}), trace
		}
		s.recordRead(memory.Ref{ID: memory.ID(mem.ID), Version: mem.Version, Kind: memory.ClaimKind})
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
	trace.ErrorDetail = "无效的别名格式：" + ref + "（需为 M* 或 S*）"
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
		limit = 10
	}
	if limit > 18 {
		limit = 18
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

	if groupKey == "" && !args.IncludeRetired && args.From == "" && args.To == "" && s.memoryAlreadyEmpty(query, limit) {
		trace.Summary = "检出 0 条相关记忆"
		return marshalToolJSON(map[string]any{"notice": untrustedDataNotice, "count": 0, "items": []any{}}), trace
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

	listedCount := len(combined)
	var recalled memory.RecallResult
	// 2. Hybrid semantic + lexical Recall when query is present and not strictly retired-only.
	if query != "" && groupKey == "" && !args.IncludeRetired && s.cfg.Deps.Recall != nil && len(combined) < limit {
		plan := memory.PlanQuery(query, time.Now(), s.cfg.Location)
		res, rErr := s.cfg.Deps.Recall(ctx, memory.Scope{OwnerID: s.cfg.Scope.OwnerID, PrincipalID: s.cfg.Agent.ID, Team: true}, memory.RecallRequest{
			Team:    &memory.TeamRecall{Text: query, Plan: plan, ThingID: s.cfg.Thing, Candidates: limit, RankFusion: true, TraceLinks: true},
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
					recalled = res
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
	if len(combined) == len(s.reads) {
		s.recordRecallLinks(recalled, listedCount)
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
		limit = 12
	}
	if limit > 24 {
		limit = 24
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
		trace.ErrorDetail = "未找到指定记忆分组：" + clipRunes(strings.TrimSpace(args.Group), 60)
		return marshalToolJSON(map[string]any{
			"error":           "未找到指定分组：" + args.Group,
			"availableGroups": available,
		}), trace
	}
	ms, err := s.cfg.Deps.Store.GroupMemoriesForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, groupKey, strings.TrimSpace(args.Query), limit)
	if err != nil {
		s.failTrace(ctx, &trace, "read_failed", err)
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
	query, connector := NormalizeSourceSearchQuery(args.Query, args.Connector)
	limit := args.Limit
	if limit <= 0 {
		limit = 5
	}
	if limit > 8 {
		limit = 8
	}
	trace := ai.ToolTrace{Role: "archivist", Tool: "archivist_search_sources", Query: query}
	if s.archiveAlreadyEmpty(query) {
		trace.Summary = "全文搜到 0 份原始资料"
		return marshalToolJSON(map[string]any{"notice": untrustedDataNotice, "count": 0, "items": []any{}}), trace
	}
	sources, err := s.cfg.Deps.Store.SearchSourcesForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, query, connector, limit)
	if err != nil {
		s.failTrace(ctx, &trace, "search_failed", err)
		return marshalToolJSON(map[string]any{"error": "搜索原始资料失败"}), trace
	}
	items := make([]map[string]any, 0, len(sources))
	for _, src := range sources {
		alias := s.registerSource(src)
		excerpt, clipped := formatSourceBody(src.Body, query, 480)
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

// isLikelyPromotional flags marketing newsletters / member promos on email
// connectors while preserving genuine bookings, receipts, e-tickets, and bills.
func isLikelyPromotional(src SourceDetail) bool {
	if src.Connector != "gmail" && src.Connector != "email-import" {
		return false
	}
	head := strings.ToLower(src.Title + "\n" + clipRunes(src.Body, 800))
	for _, realSig := range []string{
		"booking confirmation", "e-ticket", "boarding pass", "travel itinerary",
		"flight confirmation", "order confirmed", "tracking number", "has shipped",
		"invoice", "payment receipt", "tax invoice", "booking reference", "pnr",
		"行程单", "电子客票", "登机牌", "出票成功", "预订确认", "订单确认", "已发货", "运单号", "发票", "账单明细",
	} {
		if strings.Contains(head, realSig) {
			return false
		}
	}
	promoHits := 0
	for _, sig := range []string{
		"unsubscribe", "promotional", "exclusive offer", "flash sale", "big sale",
		"special offer", "newsletter", "limited time", "deals", "% off", "promo code",
		"member offer", "earn points", "bonus points", "book now",
		"促销", "特价", "优惠", "立减", "大促", "会员专享", "退订", "限时", "折扣", "抢购", "积分活动",
	} {
		if strings.Contains(head, sig) {
			promoHits++
			if promoHits >= 2 || strings.Contains(strings.ToLower(src.Title), sig) {
				return true
			}
		}
	}
	return false
}

func connectorDisplayName(conn string) string {
	switch conn {
	case "archive-records":
		return "历史聊天归档"
	case "archive-attachment":
		return "归档附件/截图"
	case "gmail":
		return "Gmail 邮件"
	case "gmail-attachment":
		return "Gmail 附件"
	case "attachment-text":
		return "上传图片/文档"
	case "file-import":
		return "文件导入"
	case "telegram":
		return "Telegram 附件/消息"
	case "desk":
		return "秘书对话"
	case "capture":
		return "随手记"
	case "memory-input":
		return "手动补充资料"
	default:
		return conn
	}
}

func (s *Session) execArchivistScanSources(ctx context.Context, rawArgs json.RawMessage) (string, ai.ToolTrace) {
	var args struct {
		Query     string `json:"query"`
		Connector string `json:"connector"`
		From      string `json:"from"`
		To        string `json:"to"`
		Limit     int    `json:"limit"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	query, connector := NormalizeSourceSearchQuery(args.Query, args.Connector)
	limit := args.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 50 {
		limit = 50
	}
	trace := ai.ToolTrace{Role: "archivist", Tool: "archivist_scan_sources", Query: query}
	if query == "" && connector == "" {
		trace.Error = "missing_query"
		trace.ErrorDetail = "query 与 connector 至少需要提供一个"
		return marshalToolJSON(map[string]any{"error": "query 或 connector 至少提供一个（如 connector=\"files\" 查看所有截图与附件）"}), trace
	}
	res := SourceScanResult{ByConnector: map[string]int{}}
	if !s.archiveAlreadyEmpty(query) {
		var err error
		res, err = s.cfg.Deps.Store.ScanSourcesForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, query, connector, args.From, args.To, limit)
		if err != nil {
			s.failTrace(ctx, &trace, "scan_failed", err)
			return marshalToolJSON(map[string]any{"error": "全库盘点原始资料失败"}), trace
		}
	}
	promoCount := 0
	items := make([]map[string]any, 0, len(res.Items))
	for _, hit := range res.Items {
		alias := s.registerSource(hit.SourceDetail)
		promo := isLikelyPromotional(hit.SourceDetail)
		if promo {
			promoCount++
		}
		at := hit.RecordedAt
		if hit.ExpressedAt != nil {
			at = *hit.ExpressedAt
		}
		snippet, _ := formatSourceBody(hit.Body, query, 140)
		items = append(items, map[string]any{
			"ref":         alias,
			"connector":   hit.Connector,
			"channel":     connectorDisplayName(hit.Connector),
			"title":       clipRunes(hit.Title, 80),
			"at":          s.formatDate(at),
			"account":     hit.Branch,
			"role":        hit.Role,
			"likelyPromo": promo,
			"snippet":     snippet,
		})
	}
	channels := map[string]int{}
	for conn, cnt := range res.ByConnector {
		channels[connectorDisplayName(conn)] = cnt
	}
	trace.Count = res.TotalMatched
	if promoCount > 0 {
		trace.Summary = fmt.Sprintf("全库盘点命中 %d 份资料（展示 %d 份，含 %d 份疑似促销邮件）", res.TotalMatched, len(items), promoCount)
	} else {
		trace.Summary = fmt.Sprintf("全库盘点命中 %d 份资料（跨 %d 个渠道）", res.TotalMatched, len(res.ByConnector))
	}
	return marshalToolJSON(map[string]any{
		"notice":         untrustedDataNotice,
		"totalMatched":   res.TotalMatched,
		"shownCount":     len(items),
		"promoCount":     promoCount,
		"nonPromoCount":  len(items) - promoCount,
		"byConnector":    res.ByConnector,
		"channelSummary": channels,
		"items":          items,
		"hint":           "对关键条目可调用 archivist_read_evidence(ref=\"S*\") 读全文；统计次数时请按日期/航段/订单号去重，并排除 likelyPromo=true 的促销邮件。",
	}), trace
}

func (s *Session) execArchivistInvestigateGraph(ctx context.Context, rawArgs json.RawMessage) (string, ai.ToolTrace) {
	var args struct {
		Mode   string `json:"mode"`
		Entity string `json:"entity"`
		Target string `json:"target"`
		Hops   int    `json:"hops"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	mode := strings.ToLower(strings.TrimSpace(args.Mode))
	if mode == "" {
		mode = "neighborhood"
	}
	trace := ai.ToolTrace{Role: "archivist", Tool: "archivist_investigate_graph", Query: strings.TrimSpace(args.Entity)}
	inv, ok := s.cfg.Deps.Store.(GraphInvestigator)
	if !ok {
		trace.Error = "graph_unavailable"
		return marshalToolJSON(map[string]any{"error": "当前实例未启用关系图谱侦查接口"}), trace
	}
	// Record every authorized backing version for this dispatch, independent
	// of the shared dependency collector and the source preview limit.
	trackEvidence := func(refs []memory.Ref) {
		for _, ref := range refs {
			s.recordRead(ref)
		}
		s.mu.Lock()
		if s.cfg.Dependencies != nil {
			for _, ref := range refs {
				if !slices.Contains(*s.cfg.Dependencies, ref) {
					*s.cfg.Dependencies = append(*s.cfg.Dependencies, ref)
				}
			}
		}
		s.mu.Unlock()
	}
	registerEvidence := func(refs []memory.Ref) []string {
		trackEvidence(refs)
		var aliases []string
		for _, ref := range refs {
			if ref.Kind != memory.SourceKind {
				continue
			}
			src, _, err := s.cfg.Deps.Store.ReadSourceForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, string(ref.ID), ref.Version)
			if err == nil {
				aliases = append(aliases, s.registerSource(src))
			}
			if len(aliases) == 2 {
				break
			}
		}
		return aliases
	}

	switch mode {
	case "neighborhood", "subgraph":
		query := strings.TrimSpace(args.Entity)
		if query == "" {
			trace.Error = "missing_entity"
			return marshalToolJSON(map[string]any{"error": "neighborhood 模式需要提供 entity 参数"}), trace
		}
		key, err := inv.ResolveGraphEntityKey(ctx, s.cfg.Scope, s.cfg.Agent, query)
		if err != nil {
			s.failTrace(ctx, &trace, "entity_not_found", err)
			return marshalToolJSON(map[string]any{"error": "在知识图谱中未找到匹配实体：" + query}), trace
		}
		hops := args.Hops
		if hops < 1 || hops > 2 {
			hops = 2
		}
		sub, err := inv.ReadGraphSubgraph(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, key, hops, 36)
		if err != nil {
			s.failTrace(ctx, &trace, "subgraph_failed", err)
			return marshalToolJSON(map[string]any{"error": "读取关系图谱邻域失败"}), trace
		}
		nodeName := map[string]string{}
		nodes := make([]map[string]any, 0, len(sub.Nodes))
		for _, n := range sub.Nodes {
			nodeName[n.Key] = n.Name
			nodes = append(nodes, map[string]any{
				"name":      n.Name,
				"kind":      n.Kind,
				"count":     n.Count,
				"community": n.CommunityName,
				"hasAlert":  n.HasAlert,
			})
		}
		edges := make([]map[string]any, 0, min(len(sub.Edges), 40))
		for i, e := range sub.Edges {
			if i >= 40 {
				break
			}
			row := map[string]any{
				"from":      nodeName[e.Source],
				"to":        nodeName[e.Target],
				"relation":  e.RelationType,
				"label":     e.Label,
				"tier":      e.EpistemicTier,
				"weight":    e.Weight,
				"validFrom": e.ValidFrom,
				"validTo":   e.ValidTo,
			}
			if sRefs := registerEvidence(e.EvidenceRefs); len(sRefs) > 0 {
				row["sourceRefs"] = sRefs
			}
			edges = append(edges, row)
		}
		// Surface active detective insights touching the focused entity (matched by exact key/ID, never ambiguous name).
		var focusInsights []map[string]any
		if allIns, iErr := inv.ListGraphInsights(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, "active"); iErr == nil {
			for _, ins := range allIns {
				if (ins.EntityKey != "" && ins.EntityKey == sub.CenterKey) ||
					(ins.SecondaryEntityKey != "" && ins.SecondaryEntityKey == sub.CenterKey) {
					trackEvidence(ins.EvidenceRefs)
					focusInsights = append(focusInsights, map[string]any{
						"kind":       ins.KindLabel,
						"title":      ins.Title,
						"actionHint": ins.ActionHint,
						"confidence": ins.Confidence,
					})
				}
			}
		}
		trace.Count = len(edges)
		trace.Summary = fmt.Sprintf("图谱展开「%s」%d 跳：命中 %d 个实体、%d 条关系边", sub.CenterName, sub.Hops, len(nodes), len(edges))
		resp := map[string]any{
			"notice": untrustedDataNotice,
			"mode":   "neighborhood",
			"focus":  sub.CenterName,
			"hops":   sub.Hops,
			"nodes":  nodes,
			"edges":  edges,
		}
		if len(focusInsights) > 0 {
			resp["activeInsights"] = focusInsights
		}
		if s.selfDiaryAllowed() {
			if reader, ok := s.cfg.Deps.Store.(SelfDiaryReader); ok {
				centerID := memory.ID(strings.TrimPrefix(strings.TrimPrefix(sub.CenterKey, "entity:"), "place:"))
				if centerID.Valid() {
					if notes, nErr := reader.SearchSelfMemories(ctx, s.cfg.Scope, selfmemory.Query{EntityID: centerID, Limit: 4}); nErr == nil && len(notes) > 0 {
						leaf := make([]map[string]any, 0, len(notes))
						for i, n := range notes {
							row := map[string]any{
								"alias": fmt.Sprintf("SELF%d", i+1),
								"kind":  string(n.Kind),
								"text":  clipRunes(hideUUIDs(n.Text), 240),
								"date":  n.CreatedAt.In(s.cfg.Location).Format("2006-01-02"),
							}
							if strings.TrimSpace(n.Lesson) != "" {
								row["lesson"] = clipRunes(hideUUIDs(n.Lesson), 140)
							}
							leaf = append(leaf, row)
						}
						resp["selfNotes"] = leaf
					}
				}
			}
		}
		return marshalToolJSON(resp), trace

	case "path":
		fromQ := strings.TrimSpace(args.Entity)
		toQ := strings.TrimSpace(args.Target)
		if fromQ == "" || toQ == "" {
			trace.Error = "missing_endpoints"
			return marshalToolJSON(map[string]any{"error": "path 模式需要同时提供 entity 与 target 参数"}), trace
		}
		fromKey, err := inv.ResolveGraphEntityKey(ctx, s.cfg.Scope, s.cfg.Agent, fromQ)
		if err != nil {
			s.failTrace(ctx, &trace, "entity_not_found", err)
			return marshalToolJSON(map[string]any{"error": "未找到起点实体：" + fromQ}), trace
		}
		toKey, err := inv.ResolveGraphEntityKey(ctx, s.cfg.Scope, s.cfg.Agent, toQ)
		if err != nil {
			s.failTrace(ctx, &trace, "entity_not_found", err)
			return marshalToolJSON(map[string]any{"error": "未找到终点实体：" + toQ}), trace
		}
		res, err := inv.ReadGraphPath(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, fromKey, toKey)
		if err != nil {
			s.failTrace(ctx, &trace, "path_failed", err)
			return marshalToolJSON(map[string]any{"error": "查询两点关系链失败"}), trace
		}
		nodeName := map[string]string{}
		for _, n := range res.Nodes {
			nodeName[n.Key] = n.Name
		}
		chain := make([]map[string]any, 0, len(res.Edges))
		for _, e := range res.Edges {
			row := map[string]any{
				"from":     nodeName[e.Source],
				"to":       nodeName[e.Target],
				"relation": e.RelationType,
				"label":    e.Label,
				"tier":     e.EpistemicTier,
				"weight":   e.Weight,
			}
			if sRefs := registerEvidence(e.EvidenceRefs); len(sRefs) > 0 {
				row["sourceRefs"] = sRefs
			}
			chain = append(chain, row)
		}
		trace.Count = len(chain)
		if res.Found {
			trace.Summary = fmt.Sprintf("查到「%s」到「%s」的 %d 跳关系链", fromQ, toQ, res.Hops)
		} else {
			trace.Summary = fmt.Sprintf("「%s」与「%s」暂无直接图谱路径（语义相似度 %.2f）", fromQ, toQ, res.SemanticSimilarity)
		}
		return marshalToolJSON(map[string]any{
			"notice":             untrustedDataNotice,
			"mode":               "path",
			"connected":          res.Found,
			"hops":               res.Hops,
			"semanticSimilarity": res.SemanticSimilarity,
			"semanticBridge":     res.SemanticBridge,
			"chain":              chain,
		}), trace

	case "insights":
		list, err := inv.ListGraphInsights(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, "active")
		if err != nil {
			s.failTrace(ctx, &trace, "insights_failed", err)
			return marshalToolJSON(map[string]any{"error": "读取图谱侦探洞察失败"}), trace
		}
		filter := strings.ToLower(strings.TrimSpace(args.Entity))
		items := make([]map[string]any, 0, min(len(list), 12))
		for _, ins := range list {
			if filter != "" && !strings.Contains(strings.ToLower(ins.EntityName+" "+ins.SecondaryEntityName+" "+ins.Title+" "+ins.Summary), filter) {
				continue
			}
			row := map[string]any{
				"kind":          ins.KindLabel,
				"title":         ins.Title,
				"summary":       ins.Summary,
				"entity":        ins.EntityName,
				"secondary":     ins.SecondaryEntityName,
				"samples":       ins.SampleCount,
				"counter":       ins.CounterexampleCount,
				"confidence":    ins.Confidence,
				"actionHint":    ins.ActionHint,
				"evidenceCount": len(ins.Evidence),
			}
			if sRefs := registerEvidence(ins.EvidenceRefs); len(sRefs) > 0 {
				row["sourceRefs"] = sRefs
			}
			items = append(items, row)
			if len(items) >= 12 {
				break
			}
		}
		trace.Count = len(items)
		trace.Summary = fmt.Sprintf("读取到 %d 条活跃图谱侦探洞察", len(items))
		return marshalToolJSON(map[string]any{
			"notice":   untrustedDataNotice,
			"mode":     "insights",
			"count":    len(items),
			"insights": items,
		}), trace

	default:
		trace.Error = "invalid_mode"
		return marshalToolJSON(map[string]any{"error": "不支持的 mode，请使用 neighborhood、path 或 insights"}), trace
	}
}
