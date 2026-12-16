package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors/googlesync"
	"github.com/soaringjerry/PCAS/internal/memory"
)

func googleSyncService(sources memory.Sources, opts Options) googlesync.Service {
	return googlesync.Service{
		Google: opts.Google, Workspace: opts.Workspace, Sources: sources,
		Attachments: opts.Attachments, Connectors: opts.Connectors,
	}
}

func (s *Server) handleGoogleSync(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	var in googlesync.Request
	if !decodeOptionalJSON(w, r, &in) {
		return
	}

	// Syncing up to 1,000 Gmail messages + attachments can exceed the default 25s read/30s write timeout.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Minute)
	defer cancel()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3 * time.Minute))

	outcome, statusCode, errCode, errMsg := s.executeGoogleSync(ctx, scope, in)
	if statusCode != http.StatusOK {
		resp := map[string]any{
			"error":   errCode,
			"message": errMsg,
		}
		if statusCode == http.StatusConflict {
			resp["progress"] = s.options.Google.GetSyncProgress(string(scope.OwnerID))
		}
		writeJSON(w, statusCode, resp)
		return
	}
	statusView, _ := s.options.Google.Status(string(scope.OwnerID), s.googleRedirectURI(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"account":             outcome.Account,
		"backfill":            outcome.Backfill,
		"filteredNoise":       outcome.FilteredNoise,
		"fetched":             outcome.Fetched,
		"listed":              outcome.Listed,
		"imported":            outcome.Imported,
		"duplicates":          outcome.Duplicates,
		"skippedExisting":     outcome.SkippedExisting,
		"failed":              outcome.Failed,
		"blocked":             outcome.Blocked,
		"attachmentsImported": outcome.AttachmentsImported,
		"studiosCreated":      outcome.StudiosCreated,
		"calendarEvents":      outcome.CalendarEvents,
		"calendarWarning":     outcome.CalendarWarning,
		"hasMore":             outcome.HasMore,
		"nextPageToken":       outcome.NextPageToken,
		"resultSizeEstimate":  outcome.ResultSizeEstimate,
		"durationMs":          outcome.DurationMs,
		"gaps":                outcome.Gaps,
		"items":               outcome.Items,
		"proposals":           outcome.Proposals,
		"status":              statusView,
	})
}

func (s *Server) executeGoogleSync(ctx context.Context, scope memory.Scope, in googlesync.Request) (googlesync.Outcome, int, string, string) {
	out, code := googleSyncService(s.sources, s.options).Sync(ctx, scope, in)
	switch code {
	case "":
		return out, http.StatusOK, "", ""
	case googlesync.AlreadyRunning:
		return out, http.StatusConflict, string(code), "Gmail 正在后台同步中，请稍候查看实时进度"
	case googlesync.NotConnected:
		return out, http.StatusBadRequest, string(code), "尚未连接 Google 账号，请先点击「使用 Google 登录并连接 Gmail」"
	case googlesync.NotConfigured:
		return out, http.StatusBadRequest, string(code), "Google OAuth 凭据未配置"
	case googlesync.RefreshFailed:
		return out, http.StatusBadGateway, string(code), "刷新 Google 授权失败，请尝试重新点击「使用 Google 登录」重新授权"
	case googlesync.BackfillSaveFailed:
		return out, http.StatusInternalServerError, string(code), "无法保存 Gmail 补捞设置"
	case googlesync.FetchFailed:
		return out, http.StatusBadGateway, string(code), "读取 Gmail 邮件失败，请检查网络连接或确认已开启 Gmail API 权限"
	case googlesync.SaveFailed:
		return out, http.StatusInternalServerError, string(code), "保存 Gmail 同步进度失败，请刷新后重试"
	case googlesync.Interrupted:
		return out, http.StatusGatewayTimeout, string(code), "同步中断，已保留上次进度"
	default:
		return out, http.StatusInternalServerError, string(code), ""
	}
}

// RunGoogleAutoSync runs a background scheduler in `pcas serve` that periodically
// syncs every connected Gmail account with AutoSync enabled when its NextSyncAt is due.
func RunGoogleAutoSync(ctx context.Context, sources memory.Sources, opts Options, logger *slog.Logger) {
	googleSyncService(sources, opts).Run(ctx, logger)
}
