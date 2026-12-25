package teamtools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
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
	// Falls back to permission-checked permanent short_id lookup for cross-turn pointers.
	if strings.HasPrefix(ref, "S") {
		var primary SourceDetail
		var siblings []SourceDetail
		var err error
		if srcItem, ok := s.lookupSource(ref); ok {
			primary, siblings, err = s.cfg.Deps.Store.ReadSourceForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, srcItem.SourceID, srcItem.SourceVersion)
		} else if resolver, ok := s.cfg.Deps.Store.(PointerResolver); ok {
			if ptrKind, shortID, parsed := memory.ParsePointer(ref); parsed && ptrKind == memory.SourceKind {
				primary, siblings, err = resolver.ResolveSourceByShortID(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, shortID)
			} else {
				trace.Error = "unknown_ref"
				trace.ErrorDetail = "当前上下文中未找到来源别名 " + ref
				return marshalToolJSON(map[string]any{"error": "未找到该来源别名 " + ref}), trace
			}
		} else {
			trace.Error = "unknown_ref"
			trace.ErrorDetail = "当前上下文中未找到来源别名 " + ref
			return marshalToolJSON(map[string]any{"error": "未找到该来源别名 " + ref}), trace
		}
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
	// Falls back to permission-checked permanent short_id lookup for cross-turn pointers.
	if strings.HasPrefix(ref, "M") {
		mem, ok := s.lookupMemory(ref)
		if !ok {
			if resolver, canResolve := s.cfg.Deps.Store.(PointerResolver); canResolve {
				if ptrKind, shortID, parsed := memory.ParsePointer(ref); parsed && ptrKind == memory.ClaimKind {
					resolved, err := resolver.ResolveMemoryByShortID(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, shortID)
					if err == nil {
						mem = resolved
						ref = s.registerMemory(resolved)
						ok = true
					}
				}
			}
		}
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
