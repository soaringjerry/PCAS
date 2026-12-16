package teamtools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
)

func (s *Session) execScoutCheckX(ctx context.Context, raw json.RawMessage) (string, ai.ToolTrace) {
	var args struct {
		Mode       string `json:"mode"`
		Query      string `json:"query"`
		Type       string `json:"type"`
		SyncNow    bool   `json:"sync_now"`
		MaxResults int    `json:"max_results"`
	}
	trace := ai.ToolTrace{Tool: "scout_check_x", Role: "scout"}
	if json.Unmarshal(raw, &args) != nil || (args.Mode != "" && args.Mode != "overview" && args.Mode != "search") || (args.Type != "" && args.Type != "all" && args.Type != "posts" && args.Type != "bookmarks" && args.Type != "likes") {
		trace.Error = "invalid_arguments"
		return marshalToolJSON(map[string]string{"error": trace.Error}), trace
	}
	query := strings.TrimSpace(args.Query)
	trace.Query = query
	limit := args.MaxResults
	if limit <= 0 {
		limit = 6
	}
	limit = min(limit, 12)
	live := "未请求实时同步"
	if args.SyncNow {
		live = "未连接 X，使用本地资料"
		if mgr := s.cfg.Deps.X; mgr != nil && s.cfg.Scope.IsOwner {
			run, cancel := context.WithTimeout(ctx, 15*time.Second)
			progress, err := mgr.Sync(run, s.cfg.Scope, s.cfg.Deps.Store, "", args.Type, 20)
			cancel()
			if progress.Imported > 0 {
				s.invalidateArchive()
			}
			switch {
			case err != nil || progress.Failed > 0:
				live = "实时同步未完成，使用已入库资料"
			case progress.Deferred > 0:
				live = "X 限流，使用已入库资料"
			default:
				live = "已检查启用的数据流"
			}
		}
	}
	if args.Mode == "overview" || args.Mode == "" && query == "" {
		return s.xOverview(ctx, args.Type, live)
	}
	// Query through the agent's visibility filter even after live ingestion.
	// A stream keyword helps the bounded scan rank its rows before the cutoff.
	scanQuery := query
	if marker := map[string]string{"bookmarks": "收藏", "likes": "点赞", "posts": "推文 转推"}[args.Type]; marker != "" {
		scanQuery = marker + " " + query
	}
	hits, err := s.cfg.Deps.Store.ScanSourcesForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, scanQuery, "x", "", "", 60)
	if err != nil {
		s.failTrace(ctx, &trace, "x_search_failed", err)
		return marshalToolJSON(map[string]string{"error": trace.Error}), trace
	}
	items := []map[string]any{}
	remaining := MaxToolOutputBytes - 512
	for _, hit := range hits.Items {
		src := hit.SourceDetail
		kind := "posts"
		if strings.HasPrefix(src.Title, "X 收藏 ") {
			kind = "bookmarks"
		} else if strings.HasPrefix(src.Title, "X 点赞 ") {
			kind = "likes"
		}
		if args.Type != "" && args.Type != "all" && args.Type != kind {
			continue
		}
		if query != "" {
			text := strings.ToLower(src.Title + " " + src.Body)
			match := false
			for _, term := range strings.Fields(strings.ToLower(query)) {
				if strings.Contains(text, term) {
					match = true
					break
				}
			}
			if !match {
				continue
			}
		}
		at := src.RecordedAt
		if src.ExpressedAt != nil {
			at = *src.ExpressedAt
		}
		body, clipped := formatSourceBody(src.Body, query, 360)
		item := map[string]any{"type": kind, "at": s.formatDate(at), "title": hideUUIDs(src.Title), "role": src.Role, "excerpt": body, "clipped": clipped}
		encoded, _ := json.Marshal(item)
		remaining -= len(encoded) + 32
		if remaining < 0 {
			break
		}
		item["ref"] = s.registerSource(src)
		items = append(items, item)
		if len(items) >= limit {
			break
		}
	}
	trace.Count = len(items)
	trace.Summary = fmt.Sprintf("查询 X，返回 %d 条", len(items))
	return marshalToolJSON(map[string]any{"notice": untrustedDataNotice, "sync": live, "count": len(items), "items": items, "scanLimited": hits.TotalMatched > len(hits.Items)}), trace
}
