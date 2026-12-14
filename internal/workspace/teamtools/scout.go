package teamtools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/connectors"
)

func (s *Session) execScoutCheckGmail(ctx context.Context, rawArgs json.RawMessage) (string, ai.ToolTrace) {
	var args struct {
		Query      string `json:"query"`
		SyncNow    bool   `json:"sync_now"`
		MaxResults int    `json:"max_results"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	query := strings.TrimSpace(args.Query)
	maxRes := args.MaxResults
	if maxRes <= 0 {
		maxRes = 10
	}
	if maxRes > LiveGmailMaxMessages {
		maxRes = LiveGmailMaxMessages
	}
	trace := ai.ToolTrace{Role: "scout", Tool: "scout_check_gmail", Query: query}

	// Step 1: Always check local already-synced Gmail sources first (instant).
	localHits, _ := s.cfg.Deps.Store.SearchSourcesForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, query, "gmail", maxRes)

	liveImported := 0
	liveFetched := 0
	liveChecked := false
	liveError := ""
	connectedAccounts := []string{}
	lastSyncSummary := ""

	if gm := s.cfg.Deps.Google; gm != nil {
		connectedAccounts = gm.ConnectedAccountEmails(string(s.cfg.Scope.OwnerID))
		if status, err := gm.Status(string(s.cfg.Scope.OwnerID), ""); err == nil && status.LastSyncAt != "" {
			lastSyncSummary = status.LastSyncAt
		}
		// Trigger bounded read-only live Gmail API fetch when requested OR when
		// local search returned zero hits and live Gmail is allowed.
		shouldLiveFetch := s.cfg.AllowLiveGmail && len(connectedAccounts) > 0 && (args.SyncNow || len(localHits) == 0)
		if shouldLiveFetch {
			liveChecked = true
			liveCtx, cancel := context.WithTimeout(ctx, LiveGmailTimeout)
			defer cancel()

			gmailQuery := query
			if gmailQuery == "" {
				gmailQuery = "newer_than:14d"
			}
			for _, acctEmail := range connectedAccounts {
				if liveCtx.Err() != nil {
					break
				}
				token, _, tokErr := gm.ValidAccessTokenForAccount(liveCtx, string(s.cfg.Scope.OwnerID), acctEmail)
				if tokErr != nil {
					liveError = "Gmail 授权令牌刷新失败，请到接入设置检查连接"
					slog.WarnContext(ctx, "scout gmail token refresh failed", "error", formatToolErrorDetail(tokErr))
					continue
				}
				existingFn := func(fctx context.Context, ids []string) (map[string]bool, error) {
					return s.cfg.Deps.Store.ExistingExternalIDs(fctx, s.cfg.Scope, "gmail", ids)
				}
				fetched, fErr := gm.FetchGmailMessagesPaged(liveCtx, token, connectors.GmailFetchOptions{
					Query:          gmailQuery,
					MaxResults:     maxRes,
					AccountEmail:   acctEmail,
					FilterExisting: existingFn,
				})
				if fErr != nil {
					liveError = "实时连线 Gmail 超时或受限，已保留本地已同步邮件结果"
					slog.WarnContext(ctx, "scout gmail live fetch failed", "error", formatToolErrorDetail(fErr))
					continue
				}
				liveFetched += fetched.TotalListed
				for _, rec := range fetched.Records {
					if liveCtx.Err() != nil {
						break
					}
					if res, ingErr := s.cfg.Deps.Store.IngestConnectorRecord(liveCtx, s.cfg.Scope, "gmail", rec); ingErr == nil && !res.Duplicate {
						liveImported++
						s.mu.Lock()
						s.archiveGeneration++
						s.emptyArchives = nil
						s.mu.Unlock()
					}
				}
			}
			// Re-query local sources after live ingest so brand-new emails appear with S* aliases.
			if liveImported > 0 || len(localHits) == 0 {
				if refreshed, err := s.cfg.Deps.Store.SearchSourcesForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, query, "gmail", maxRes); err == nil {
					localHits = refreshed
				}
				if len(localHits) == 0 && query != "" {
					if recent, err := s.cfg.Deps.Store.SearchSourcesForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, "", "gmail", min(maxRes, 10)); err == nil {
						localHits = recent
					}
				}
			}
		}
	}

	items := make([]map[string]any, 0, len(localHits))
	for _, src := range localHits {
		alias := s.registerSource(src)
		excerpt, clipped := formatSourceBody(src.Body, query, 1000)
		at := src.RecordedAt
		if src.ExpressedAt != nil {
			at = *src.ExpressedAt
		}
		items = append(items, map[string]any{
			"ref":     alias,
			"title":   src.Title,
			"at":      s.formatDate(at),
			"account": src.Branch,
			"excerpt": excerpt,
			"clipped": clipped,
		})
	}
	trace.Count = len(items)
	switch {
	case liveChecked && liveImported > 0:
		trace.Summary = fmt.Sprintf("实时查了 Gmail（新入库 %d 封，命中 %d 封）", liveImported, len(items))
	case liveChecked:
		trace.Summary = fmt.Sprintf("实时查了 Gmail（命中 %d 封）", len(items))
	default:
		trace.Summary = fmt.Sprintf("查了已同步 Gmail（命中 %d 封）", len(items))
	}
	return marshalToolJSON(map[string]any{
		"notice":            untrustedDataNotice,
		"gmailConnected":    len(connectedAccounts) > 0,
		"accountsCount":     len(connectedAccounts),
		"lastSyncAt":        lastSyncSummary,
		"liveChecked":       liveChecked,
		"liveListed":        liveFetched,
		"liveNewlyImported": liveImported,
		"liveError":         liveError,
		"count":             len(items),
		"emails":            items,
		"hint":              "对任意邮件可调用 archivist_read_evidence(ref=\"S*\") 查看完整正文与商品明细。",
	}), trace
}

func (s *Session) execScoutWebSearch(ctx context.Context, rawArgs json.RawMessage) (string, ai.ToolTrace) {
	var args struct {
		Query string `json:"query"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	query := strings.TrimSpace(args.Query)
	trace := ai.ToolTrace{Role: "scout", Tool: "scout_web_search", Query: query}
	if query == "" {
		trace.Error = "missing_query"
		trace.ErrorDetail = "搜索关键词 query 不能为空"
		return marshalToolJSON(map[string]any{"error": "query 不能为空"}), trace
	}
	if s.cfg.Deps.WebSearch == nil {
		trace.Error = "unavailable"
		trace.ErrorDetail = "尚未配置外部联网搜索引擎"
		return marshalToolJSON(map[string]any{"error": "尚未配置外部联网搜索引擎"}), trace
	}
	hits, err := s.cfg.Deps.WebSearch(ctx, query, 5)
	if err != nil {
		s.failTrace(ctx, &trace, "search_failed", err)
		return marshalToolJSON(map[string]any{"query": query, "error": "联网搜索暂时失败", "hits": []any{}}), trace
	}
	outHits := make([]map[string]any, 0, len(hits))
	for _, h := range hits {
		outHits = append(outHits, map[string]any{
			"title":   clipRunes(h.Title, 140),
			"url":     strings.TrimSpace(h.URL),
			"source":  h.Source,
			"snippet": clipRunes(h.Snippet, 400),
		})
	}
	trace.Count = len(outHits)
	trace.Summary = fmt.Sprintf("联网检索到 %d 条公开结果", len(outHits))
	return marshalToolJSON(map[string]any{
		"notice": untrustedDataNotice,
		"query":  query,
		"count":  len(outHits),
		"hits":   outHits,
	}), trace
}

func (s *Session) execScoutFetchWebpage(ctx context.Context, rawArgs json.RawMessage) (string, ai.ToolTrace) {
	var args struct {
		URL   string `json:"url"`
		Query string `json:"query"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	rawURL := strings.TrimSpace(args.URL)
	trace := ai.ToolTrace{Role: "scout", Tool: "scout_fetch_webpage", Query: clipRunes(rawURL, 72)}
	if rawURL == "" {
		trace.Error = "missing_url"
		trace.ErrorDetail = "网址 url 不能为空"
		return marshalToolJSON(map[string]any{"error": "url 不能为空，请传入完整的 http:// 或 https:// 公开网址"}), trace
	}
	page, err := connectors.FetchPublicWebpage(ctx, rawURL, 6000)
	if err != nil {
		s.failTrace(ctx, &trace, "fetch_failed", err)
		return marshalToolJSON(map[string]any{"url": rawURL, "error": "无法读取该公开网页（可能不可达、受防爬限制或属于受限内网地址）"}), trace
	}
	body, clipped := formatSourceBody(page.Text, args.Query, 4200)
	trace.Count = 1
	if page.Title != "" {
		trace.Summary = fmt.Sprintf("实时读取了网页《%s》", clipRunes(page.Title, 28))
	} else {
		trace.Summary = "实时读取了公开网页"
	}
	return marshalToolJSON(map[string]any{
		"notice":     untrustedDataNotice,
		"liveNotice": "以上为实时读取的当前网页内容，不等同于历史快照或历史截图；回答时请向用户标明为实时读取。",
		"url":        page.URL,
		"finalUrl":   page.FinalURL,
		"title":      page.Title,
		"content":    body,
		"clipped":    clipped || page.Truncated,
	}), trace
}
