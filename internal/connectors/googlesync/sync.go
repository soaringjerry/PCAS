package googlesync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// Service coordinates account sync and ingestion for manual and scheduled requests.
type Service struct {
	Google      *connectors.GoogleGmailManager
	Workspace   workspace.API
	Sources     memory.Sources
	Attachments memory.Attachments
	Connectors  connectors.API
}

// Failure is the stable code reported to the caller and scheduler. An empty code means success.
type Failure string

const (
	AlreadyRunning     Failure = "google_sync_already_running"
	NotConnected       Failure = "google_not_connected"
	NotConfigured      Failure = "google_oauth_not_configured"
	RefreshFailed      Failure = "google_token_refresh_failed"
	BackfillSaveFailed Failure = "gmail_backfill_save_failed"
	FetchFailed        Failure = "gmail_fetch_failed"
	SaveFailed         Failure = "gmail_sync_save_failed"
	Interrupted        Failure = "gmail_sync_interrupted"
)

type Request struct {
	BackfillWindowDays  int   `json:"backfillWindowDays"`
	BackfillMaxImports  *int  `json:"backfillMaxImports,omitempty"`
	BackfillAttachments *bool `json:"backfillAttachments,omitempty"`
	Backfill            bool  `json:"backfill,omitempty"`
	ResetBackfill       bool  `json:"resetBackfill,omitempty"`
	Automatic           bool  `json:"-"`

	Account          string   `json:"account,omitempty"`
	Query            string   `json:"query,omitempty"`
	MaxResults       int      `json:"maxResults,omitempty"`
	PageToken        string   `json:"pageToken,omitempty"`
	SyncCalendar     *bool    `json:"syncCalendar,omitempty"`
	CalendarIDs      []string `json:"calendarIds,omitempty"`
	SyncAttachments  *bool    `json:"syncAttachments,omitempty"`
	AutoCreateStudio *bool    `json:"autoCreateStudio,omitempty"`
}

type EmailBrief struct {
	SourceID            string   `json:"sourceId,omitempty"`
	ExternalID          string   `json:"externalId"`
	Title               string   `json:"title"`
	From                string   `json:"from,omitempty"`
	Date                string   `json:"date"`
	Status              string   `json:"status"` // imported, duplicate, failed, blocked
	Attachments         []string `json:"attachments,omitempty"`
	AttachmentsImported int      `json:"attachmentsImported,omitempty"`
	ProposalDetected    bool     `json:"proposalDetected,omitempty"`
}

type Outcome struct {
	Backfill            bool                        `json:"backfill"`
	FilteredNoise       int                         `json:"filteredNoise"`
	Account             string                      `json:"account,omitempty"`
	Fetched             int                         `json:"fetched"`
	Listed              int                         `json:"listed"`
	Imported            int                         `json:"imported"`
	Duplicates          int                         `json:"duplicates"`
	SkippedExisting     int                         `json:"skippedExisting"`
	Failed              int                         `json:"failed"`
	Blocked             int                         `json:"blocked"`
	AttachmentsImported int                         `json:"attachmentsImported"`
	StudiosCreated      int                         `json:"studiosCreated"`
	CalendarEvents      int                         `json:"calendarEvents"`
	CalendarWarning     string                      `json:"calendarWarning,omitempty"`
	HasMore             bool                        `json:"hasMore"`
	NextPageToken       string                      `json:"nextPageToken,omitempty"`
	ResultSizeEstimate  int                         `json:"resultSizeEstimate,omitempty"`
	DurationMs          int64                       `json:"durationMs"`
	Gaps                []string                    `json:"gaps,omitempty"`
	Items               []EmailBrief                `json:"items,omitempty"`
	Proposals           []connectors.StudioProposal `json:"proposals,omitempty"`
}

func (s Service) Sync(ctx context.Context, scope memory.Scope, in Request) (Outcome, Failure) {
	started := time.Now()
	ownerID := string(scope.OwnerID)

	release, acquired := s.Google.TryBeginSync(ownerID, strings.TrimSpace(in.Account))
	if !acquired {
		return Outcome{}, AlreadyRunning
	}
	defer release()

	accessToken, acc, err := s.Google.ValidAccessTokenForAccount(ctx, ownerID, in.Account)
	if err != nil {
		switch {
		case errors.Is(err, connectors.ErrGoogleNotConnected):
			return Outcome{}, NotConnected
		case errors.Is(err, connectors.ErrGoogleNotConfigured):
			return Outcome{}, NotConfigured
		default:
			s.Google.RecordAccountSyncStats(ownerID, in.Account, connectors.GoogleSyncStats{
				DurationMs: time.Since(started).Milliseconds(),
				Error:      "token_refresh_failed",
			})
			return Outcome{}, RefreshFailed
		}
	}

	// A stale start or a different window must not bypass a paused cursor.
	raisesCap := in.BackfillMaxImports != nil && min(*in.BackfillMaxImports, connectors.MaxGmailBackfillMaxImports) > acc.BackfillImported
	paused := acc.BackfillCapReached() && !in.ResetBackfill && !raisesCap
	if !paused && (in.ResetBackfill || (in.Backfill && !acc.FullBackfill) || in.BackfillWindowDays != 0 ||
		in.BackfillMaxImports != nil || in.BackfillAttachments != nil) {
		patch := connectors.GoogleConfigInput{
			Account: acc.Email, ResetBackfill: in.ResetBackfill, BackfillWindowDays: in.BackfillWindowDays,
		}
		if in.Backfill || in.ResetBackfill {
			patch.FullBackfill = new(true)
		}
		if in.BackfillMaxImports != nil {
			patch.BackfillMaxImports = connectors.ClampGmailBackfillMaxImports(*in.BackfillMaxImports)
		}
		if in.BackfillAttachments != nil {
			patch.BackfillAttachments, patch.BackfillAttachmentsSet = *in.BackfillAttachments, true
		}
		if _, err := s.Google.SaveConfig(ownerID, "", patch); err != nil {
			return Outcome{}, BackfillSaveFailed
		}
		acc.ApplyBackfillConfig(patch)
	}
	backfill := acc.FullBackfill && acc.BackfillCompletedAt == "" && !acc.BackfillCapReached()
	if !backfill && in.Backfill {
		in.Query, in.PageToken = "", ""
	}
	if backfill && in.Automatic && acc.BackfillPageToken != "" {
		// Keep new mail current during long sweeps. The first history page
		// already starts at the newest message. Sync calendars only once.
		fresh := in
		noCalendar := false
		fresh.SyncCalendar = &noCalendar
		fresh.MaxResults = min(acc.EffectiveMaxResults(), connectors.DefaultGmailMaxResults)
		if out, failure := s.syncBatch(ctx, scope, fresh, accessToken, acc, false, started); failure != "" {
			return out, failure
		}
	}
	return s.syncBatch(ctx, scope, in, accessToken, acc, backfill, started)
}

func (s Service) syncBatch(ctx context.Context, scope memory.Scope, in Request, accessToken string, acc connectors.GoogleAccount, backfill bool, started time.Time) (Outcome, Failure) {
	ownerID := string(scope.OwnerID)
	accountEmail := acc.Email
	s.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
		p.AccountEmail = accountEmail
	})

	query := acc.IncrementalQuery(in.Query)
	maxResults := in.MaxResults
	if maxResults <= 0 {
		maxResults = acc.EffectiveMaxResults()
	}
	maxResults = connectors.ClampGmailMaxResults(maxResults)
	if backfill {
		remaining := acc.EffectiveBackfillMaxImports() - acc.BackfillImported
		if remaining <= 0 {
			// A zero fetch limit would otherwise select the default batch size.
			backfill = false
		} else {
			maxResults = min(maxResults, remaining)
			query, in.PageToken = acc.BackfillQuery(), acc.BackfillPageToken
		}
	}

	syncCal := acc.SyncCalendar
	if in.SyncCalendar != nil {
		syncCal = *in.SyncCalendar
	}
	calIDs := acc.CalendarIDs
	if len(in.CalendarIDs) > 0 {
		calIDs = in.CalendarIDs
	}
	syncAtt := acc.EffectiveSyncAttachments()
	if in.SyncAttachments != nil {
		syncAtt = *in.SyncAttachments
	}
	autoStudio := acc.AutoCreateStudio
	if in.AutoCreateStudio != nil {
		autoStudio = *in.AutoCreateStudio
	}

	fetchRes, err := s.Google.FetchGmailMessagesPaged(ctx, accessToken, connectors.GmailFetchOptions{
		FullBackfill: acc.FullBackfill,
		Query:        query,
		MaxResults:   maxResults,
		PageToken:    in.PageToken,
		AccountEmail: accountEmail,
		FilterExisting: func(fctx context.Context, externalIDs []string) (map[string]bool, error) {
			return s.findExistingExternalIDs(fctx, scope, "gmail", externalIDs)
		},
		OnProgress: func(phase string, listed, skipped, fetched, errs, est int) {
			s.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
				p.Phase = phase
				p.Listed = listed
				p.Skipped = skipped
				p.Fetched = fetched
				p.Errors = errs
				p.TotalEstimate = est
				switch phase {
				case "listing":
					p.Message = fmt.Sprintf("正在分页扫描邮件列表（已发现 %d 封）…", listed)
				case "deduping":
					p.Message = fmt.Sprintf("正在比对本地记录，跳过已同步邮件（共 %d 封候选）…", listed)
				case "fetching":
					p.Message = fmt.Sprintf("正在拉取新邮件正文（%d / %d，已跳过 %d 封旧邮件）…", fetched, listed-skipped, skipped)
				}
			})
		},
	})
	if err != nil {
		s.Google.RecordAccountSyncStats(ownerID, accountEmail, connectors.GoogleSyncStats{
			DurationMs: time.Since(started).Milliseconds(),
			Error:      "gmail_fetch_failed",
		})
		s.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
			p.Phase = "error"
			p.Message = "读取 Gmail 邮件失败"
		})
		return Outcome{}, FetchFailed
	}

	s.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
		p.Phase = "ingesting"
		p.Message = fmt.Sprintf("正在入库 %d 封新邮件并关联线程记忆…", len(fetchRes.Records))
	})

	out := Outcome{
		Backfill:           backfill,
		FilteredNoise:      fetchRes.SkippedNoise,
		Account:            accountEmail,
		Fetched:            fetchRes.TotalListed,
		Listed:             fetchRes.TotalListed,
		SkippedExisting:    fetchRes.SkippedExisting,
		HasMore:            fetchRes.HasMore,
		NextPageToken:      fetchRes.NextPageToken,
		ResultSizeEstimate: fetchRes.ResultSizeEstimate,
	}
	s.ingestMessages(ctx, scope, accessToken, acc, fetchRes, syncAtt, autoStudio, &out)
	interrupted := ctx.Err() != nil
	durationMs := time.Since(started).Milliseconds()
	syncErrSummary := ""
	if interrupted {
		syncErrSummary = "gmail_sync_interrupted"
	} else if out.Failed > 0 && out.Imported == 0 && out.Duplicates == 0 {
		syncErrSummary = fmt.Sprintf("%d_messages_failed", out.Failed)
	}
	stats := connectors.GoogleSyncStats{
		FilteredNoise: fetchRes.SkippedNoise,
		Fetched:       fetchRes.TotalListed,
		Imported:      out.Imported,
		Duplicates:    out.Duplicates,
		Failed:        out.Failed,
		DurationMs:    durationMs,
		Error:         syncErrSummary,
	}
	if backfill {
		stats.Backfill = &acc.GmailBackfill
		stats.BackfillWindowDays = acc.EffectiveBackfillWindowDays()
		stats.NextPageToken = fetchRes.NextPageToken
		// Count committed imports even when a deadline forces a page replay.
		stats.BackfillInterrupted = interrupted
	}
	if err := s.Google.RecordAccountSyncStats(ownerID, accountEmail, stats); err != nil {
		s.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
			p.Phase, p.Message = "error", "保存 Gmail 同步进度失败"
		})
		return Outcome{}, SaveFailed
	}
	if interrupted {
		s.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
			p.Phase, p.Message = "error", "同步中断，已保留上次进度"
		})
		return Outcome{}, Interrupted
	}

	if p5, ok := s.Workspace.(workspace.Phase5Store); syncCal && ok {
		s.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
			p.Phase = "calendar"
			p.Message = "正在同步 Google 日历日程…"
		})
		calEvents, cerr := s.Google.FetchGoogleCalendarEventsForCalendars(ctx, accessToken, calIDs, 60)
		if cerr != nil {
			out.CalendarWarning = "未授予 Google 日历权限或读取失败，请勾选日历并重新登录授权"
		} else if len(calEvents) > 0 {
			if n, uerr := p5.UpsertCalendarEvents(ctx, scope, "", calEvents); uerr == nil {
				out.CalendarEvents += n
			}
		}
	}

	s.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
		p.Phase = "done"
		p.Listed = fetchRes.TotalListed
		p.Skipped = fetchRes.SkippedExisting
		p.Fetched = len(fetchRes.Records)
		p.Imported = out.Imported
		p.Duplicates = out.Duplicates
		p.Attachments = out.AttachmentsImported
		p.Errors = out.Failed
		p.Message = fmt.Sprintf("同步完成：新增 %d 封，跳过重复 %d 封", out.Imported, out.Duplicates)
	})

	out.DurationMs = durationMs
	return out, ""
}

// Run checks all connected accounts for due syncs until the context is cancelled.
func (s Service) Run(ctx context.Context, logger *slog.Logger) {
	if s.Google == nil {
		return
	}

	// Short startup delay so the HTTP listener is immediately responsive on boot.
	startupTimer := time.NewTimer(20 * time.Second)
	select {
	case <-ctx.Done():
		startupTimer.Stop()
		return
	case <-startupTimer.C:
	}

	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()

	runDue := func() {
		due := s.Google.DueAutoSyncAccounts(time.Now().UTC())
		for _, acct := range due {
			if ctx.Err() != nil {
				return
			}
			ownerID := memory.ID(strings.TrimSpace(acct.OwnerID))
			if !ownerID.Valid() {
				continue
			}
			scope := memory.Scope{OwnerID: ownerID, PrincipalID: "google-autosync", IsOwner: true}
			runCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
			out, errCode := s.Sync(runCtx, scope, Request{
				Account:   acct.Email,
				Automatic: true,
			})
			cancel()
			if logger != nil {
				if errCode == "" {
					logger.Info("google auto-sync completed",
						"owner", string(ownerID),
						"backfill", out.Backfill,
						"filtered_noise", out.FilteredNoise,
						"listed", out.Listed,
						"imported", out.Imported,
						"duplicates", out.Duplicates,
						"failed", out.Failed,
						"attachments", out.AttachmentsImported,
						"calendar_events", out.CalendarEvents,
					)
				} else if errCode != AlreadyRunning {
					logger.Warn("google auto-sync failed", "owner", string(ownerID), "error_code", errCode)
				}
			}
		}
	}

	runDue()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runDue()
		}
	}
}
