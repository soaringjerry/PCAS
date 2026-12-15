package httpapi

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

const googleStateCookie = "pcas_google_oauth_state"

type existingExternalIDsReader interface {
	ExistingExternalIDs(context.Context, memory.Scope, string, []string) (map[string]bool, error)
}

type connectorRecordIngester interface {
	IngestConnectorRecord(context.Context, memory.Scope, string, connectors.Record) (memory.IngestResult, error)
}

type derivedAttachmentIngester interface {
	IngestDerivedAttachment(context.Context, memory.Scope, memory.IngestRequest, memory.Ref, io.Reader) (memory.IngestResult, error)
	IngestDerivedText(context.Context, memory.Scope, memory.IngestRequest, memory.Ref) (memory.IngestResult, error)
}

type channelSourcesReader interface {
	ListChannelSources(context.Context, memory.Scope, workspace.ChannelSourceQuery) (workspace.ChannelSourcePage, error)
}

func (s *Server) googleOAuthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/connectors/google/status", s.authorize(s.handleGoogleStatus))
	mux.HandleFunc("PUT /v1/connectors/google/config", s.authorize(s.handleGoogleConfig))
	mux.HandleFunc("POST /v1/connectors/google/auth-url", s.authorize(s.handleGoogleAuthURL))
	mux.HandleFunc("GET /v1/connectors/google/callback", s.handleGoogleCallback)
	mux.HandleFunc("POST /v1/connectors/google/sync", s.authorize(s.handleGoogleSync))
	mux.HandleFunc("GET /v1/connectors/google/sync-progress", s.authorize(s.handleGoogleSyncProgress))
	mux.HandleFunc("GET /v1/connectors/google/messages", s.authorize(s.handleGoogleMessages))
	mux.HandleFunc("GET /v1/connectors/google/calendars", s.authorize(s.handleGoogleCalendars))
	mux.HandleFunc("DELETE /v1/connectors/google/connection", s.authorize(s.handleGoogleDisconnect))
}

func (s *Server) googleRedirectURI(r *http.Request) string {
	if pub := strings.TrimSpace(s.options.PublicURL); pub != "" {
		return strings.TrimRight(pub, "/") + "/v1/connectors/google/callback"
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host := strings.TrimSpace(r.Host)
	if host == "" || strings.ContainsAny(host, " /\r\n@") {
		host = "localhost:8080"
	}
	return fmt.Sprintf("%s://%s/v1/connectors/google/callback", scheme, host)
}

func decodeOptionalJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if r.Body == nil {
		return true
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return false
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return true
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return false
	}
	return true
}

func (s *Server) findExistingExternalIDs(ctx context.Context, scope memory.Scope, connector string, ids []string) (map[string]bool, error) {
	for _, cand := range []any{s.options.Connectors, s.options.Workspace, s.sources} {
		if r, ok := cand.(existingExternalIDsReader); ok {
			return r.ExistingExternalIDs(ctx, scope, connector, ids)
		}
	}
	return nil, nil
}

func (s *Server) ingestConnectorRecord(ctx context.Context, scope memory.Scope, connector string, rec connectors.Record) (memory.IngestResult, error) {
	for _, cand := range []any{s.options.Connectors, s.options.Workspace, s.sources} {
		if ing, ok := cand.(connectorRecordIngester); ok {
			return ing.IngestConnectorRecord(ctx, scope, connector, rec)
		}
	}
	return s.sources.Ingest(ctx, scope, memory.IngestRequest{
		Connector:       connector,
		ExternalID:      rec.ID,
		ExternalVersion: rec.Version,
		Title:           rec.Title,
		Text:            rec.Text,
		MediaType:       rec.MediaType,
		ExpressedAt:     rec.ExpressedAt,
	})
}

func (s *Server) findDerivedIngester() (derivedAttachmentIngester, bool) {
	for _, cand := range []any{s.options.Attachments, s.options.Connectors, s.options.Workspace} {
		if ing, ok := cand.(derivedAttachmentIngester); ok {
			return ing, true
		}
	}
	return nil, false
}

func (s *Server) findChannelReader() (channelSourcesReader, bool) {
	for _, cand := range []any{s.options.Workspace, s.options.Connectors, s.sources} {
		if r, ok := cand.(channelSourcesReader); ok {
			return r, true
		}
	}
	return nil, false
}

func (s *Server) handleGoogleStatus(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	view, err := s.options.Google.Status(string(scope.OwnerID), s.googleRedirectURI(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleGoogleConfig(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	// Keep omitted preferences intact on partial updates, including when a
	// user explicitly restores a default value or turns off old attachments.
	var patch struct {
		connectors.GoogleConfigInput
		Window      *int  `json:"backfillWindowDays"`
		Cap         *int  `json:"backfillMaxImports"`
		Attachments *bool `json:"backfillAttachments"`
	}
	if !decode(w, r, &patch) {
		return
	}
	in := patch.GoogleConfigInput
	if patch.Window != nil {
		in.BackfillWindowDays = connectors.ClampGmailBackfillWindowDays(*patch.Window)
	}
	if patch.Cap != nil {
		in.BackfillMaxImports = connectors.ClampGmailBackfillMaxImports(*patch.Cap)
	}
	if patch.Attachments != nil {
		in.BackfillAttachments, in.BackfillAttachmentsSet = *patch.Attachments, true
	}
	view, err := s.options.Google.SaveConfig(string(scope.OwnerID), s.googleRedirectURI(r), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleGoogleAuthURL(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	var in struct {
		IncludeCalendar *bool `json:"includeCalendar,omitempty"`
		AddAccount      bool  `json:"addAccount,omitempty"`
	}
	if !decodeOptionalJSON(w, r, &in) {
		return
	}
	redirectURI := s.googleRedirectURI(r)
	includeCal := false
	if in.IncludeCalendar != nil {
		includeCal = *in.IncludeCalendar
	} else if st, err := s.options.Google.Status(string(scope.OwnerID), redirectURI); err == nil {
		includeCal = st.SyncCalendar
	}
	authURL, state, err := s.options.Google.BeginAuthWithOptions(string(scope.OwnerID), redirectURI, connectors.GoogleAuthOptions{
		IncludeCalendar: includeCal,
		AddAccount:      in.AddAccount,
	})
	if err != nil {
		if errors.Is(err, connectors.ErrGoogleNotConfigured) {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error":   "google_oauth_not_configured",
				"message": "请先配置 Google OAuth Client ID 与 Client Secret（可在页面填写或设置环境变量 PCAS_GOOGLE_CLIENT_ID / PCAS_GOOGLE_CLIENT_SECRET）",
			})
			return
		}
		s.fail(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     googleStateCookie,
		Value:    state,
		Path:     "/v1/connectors/google/callback",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(redirectURI, "https://"),
		MaxAge:   900,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"authUrl":     authURL,
		"redirectUri": redirectURI,
	})
}

func (s *Server) handleGoogleCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	q := r.URL.Query()
	if errCode := strings.TrimSpace(q.Get("error")); errCode != "" {
		http.Redirect(w, r, "/inputs?tab=connectors&google=error&reason="+url.QueryEscape(errCode), http.StatusFound)
		return
	}
	state := strings.TrimSpace(q.Get("state"))
	code := strings.TrimSpace(q.Get("code"))
	// If the browser carries our short-lived OAuth state-binding cookie, enforce constant-time match (anti-Login-CSRF).
	if ck, err := r.Cookie(googleStateCookie); err == nil && ck.Value != "" {
		http.SetCookie(w, &http.Cookie{
			Name:     googleStateCookie,
			Value:    "",
			Path:     "/v1/connectors/google/callback",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})
		if subtle.ConstantTimeCompare([]byte(ck.Value), []byte(state)) != 1 {
			http.Redirect(w, r, "/inputs?tab=connectors&google=error&reason=invalid_state", http.StatusFound)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	if _, _, err := s.options.Google.CompleteAuth(ctx, state, code); err != nil {
		reason := "oauth_exchange_failed"
		if errors.Is(err, connectors.ErrGoogleInvalidState) {
			reason = "invalid_state"
		} else if errors.Is(err, connectors.ErrGoogleNotConfigured) {
			reason = "not_configured"
		}
		http.Redirect(w, r, "/inputs?tab=connectors&google=error&reason="+url.QueryEscape(reason), http.StatusFound)
		return
	}
	http.Redirect(w, r, "/inputs?tab=connectors&google=connected", http.StatusFound)
}

func (s *Server) handleGoogleSyncProgress(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	writeJSON(w, http.StatusOK, s.options.Google.GetSyncProgress(string(scope.OwnerID)))
}

func (s *Server) handleGoogleMessages(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	reader, ok := s.findChannelReader()
	if !ok {
		writeJSON(w, http.StatusOK, workspace.ChannelSourcePage{Items: []workspace.ChannelSourceItem{}})
		return
	}
	q := r.URL.Query()
	limit := 30
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	page, err := reader.ListChannelSources(r.Context(), scope, workspace.ChannelSourceQuery{
		Connector: "gmail",
		Account:   strings.TrimSpace(q.Get("account")),
		Q:         strings.TrimSpace(q.Get("q")),
		Status:    strings.TrimSpace(q.Get("status")),
		Cursor:    strings.TrimSpace(q.Get("cursor")),
		Limit:     limit,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleGoogleCalendars(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	ownerID := string(scope.OwnerID)
	account := strings.TrimSpace(r.URL.Query().Get("account"))
	accessToken, acc, err := s.options.Google.ValidAccessTokenForAccount(r.Context(), ownerID, account)
	if err != nil {
		switch {
		case errors.Is(err, connectors.ErrGoogleNotConnected):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "google_not_connected", "message": "尚未连接 Google 账号"})
		case errors.Is(err, connectors.ErrGoogleNotConfigured):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "google_oauth_not_configured", "message": "Google OAuth 未配置"})
		default:
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "google_token_refresh_failed", "message": "刷新 Google 授权失败"})
		}
		return
	}
	cals, err := s.options.Google.ListGoogleCalendars(r.Context(), accessToken)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error":   "google_calendar_list_failed",
			"message": "获取 Google 日历列表失败，请确认已勾选「同步 Google 日历」并完成授权",
		})
		return
	}
	selected := map[string]bool{}
	for _, id := range acc.CalendarIDs {
		selected[id] = true
	}
	for i := range cals {
		if len(selected) == 0 {
			cals[i].Selected = cals[i].Primary
		} else {
			cals[i].Selected = selected[cals[i].ID] || (cals[i].Primary && selected["primary"])
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": cals})
}

type googleSyncRequest struct {
	BackfillWindowDays  int   `json:"backfillWindowDays"`
	BackfillMaxImports  *int  `json:"backfillMaxImports,omitempty"`
	BackfillAttachments *bool `json:"backfillAttachments,omitempty"`
	Backfill            bool  `json:"backfill,omitempty"`
	ResetBackfill       bool  `json:"resetBackfill,omitempty"`
	automatic           bool

	Account          string   `json:"account,omitempty"`
	Query            string   `json:"query,omitempty"`
	MaxResults       int      `json:"maxResults,omitempty"`
	PageToken        string   `json:"pageToken,omitempty"`
	SyncCalendar     *bool    `json:"syncCalendar,omitempty"`
	CalendarIDs      []string `json:"calendarIds,omitempty"`
	SyncAttachments  *bool    `json:"syncAttachments,omitempty"`
	AutoCreateStudio *bool    `json:"autoCreateStudio,omitempty"`
}

type syncedEmailBrief struct {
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

type googleSyncOutcome struct {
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
	Items               []syncedEmailBrief          `json:"items,omitempty"`
	Proposals           []connectors.StudioProposal `json:"proposals,omitempty"`
}

func (s *Server) handleGoogleSync(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	var in googleSyncRequest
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

func (s *Server) executeGoogleSync(ctx context.Context, scope memory.Scope, in googleSyncRequest) (googleSyncOutcome, int, string, string) {
	started := time.Now()
	ownerID := string(scope.OwnerID)

	release, acquired := s.options.Google.TryBeginSync(ownerID, strings.TrimSpace(in.Account))
	if !acquired {
		return googleSyncOutcome{}, http.StatusConflict, "google_sync_already_running", "Gmail 正在后台同步中，请稍候查看实时进度"
	}
	defer release()

	accessToken, acc, err := s.options.Google.ValidAccessTokenForAccount(ctx, ownerID, in.Account)
	if err != nil {
		switch {
		case errors.Is(err, connectors.ErrGoogleNotConnected):
			return googleSyncOutcome{}, http.StatusBadRequest, "google_not_connected", "尚未连接 Google 账号，请先点击「使用 Google 登录并连接 Gmail」"
		case errors.Is(err, connectors.ErrGoogleNotConfigured):
			return googleSyncOutcome{}, http.StatusBadRequest, "google_oauth_not_configured", "Google OAuth 凭据未配置"
		default:
			s.options.Google.RecordAccountSyncStats(ownerID, in.Account, connectors.GoogleSyncStats{
				DurationMs: time.Since(started).Milliseconds(),
				Error:      "token_refresh_failed",
			})
			return googleSyncOutcome{}, http.StatusBadGateway, "google_token_refresh_failed", "刷新 Google 授权失败，请尝试重新点击「使用 Google 登录」重新授权"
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
		if _, err := s.options.Google.SaveConfig(ownerID, "", patch); err != nil {
			return googleSyncOutcome{}, http.StatusInternalServerError, "gmail_backfill_save_failed", "无法保存 Gmail 补捞设置"
		}
		acc.ApplyBackfillConfig(patch)
	}
	backfill := acc.FullBackfill && acc.BackfillCompletedAt == "" && !acc.BackfillCapReached()
	if !backfill && in.Backfill {
		in.Query, in.PageToken = "", ""
	}
	if backfill && in.automatic && acc.BackfillPageToken != "" {
		// Keep new mail current during long sweeps. The first history page
		// already starts at the newest message. Sync calendars only once.
		fresh := in
		noCalendar := false
		fresh.SyncCalendar = &noCalendar
		fresh.MaxResults = min(acc.EffectiveMaxResults(), connectors.DefaultGmailMaxResults)
		if out, status, code, msg := s.syncGoogleBatch(ctx, scope, fresh, accessToken, acc, false, started); status != http.StatusOK {
			return out, status, code, msg
		}
	}
	return s.syncGoogleBatch(ctx, scope, in, accessToken, acc, backfill, started)
}

func (s *Server) syncGoogleBatch(ctx context.Context, scope memory.Scope, in googleSyncRequest, accessToken string, acc connectors.GoogleAccount, backfill bool, started time.Time) (googleSyncOutcome, int, string, string) {
	ownerID := string(scope.OwnerID)
	accountEmail := acc.Email
	s.options.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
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

	fetchRes, err := s.options.Google.FetchGmailMessagesPaged(ctx, accessToken, connectors.GmailFetchOptions{
		FullBackfill: acc.FullBackfill,
		Query:        query,
		MaxResults:   maxResults,
		PageToken:    in.PageToken,
		AccountEmail: accountEmail,
		FilterExisting: func(fctx context.Context, externalIDs []string) (map[string]bool, error) {
			return s.findExistingExternalIDs(fctx, scope, "gmail", externalIDs)
		},
		OnProgress: func(phase string, listed, skipped, fetched, errs, est int) {
			s.options.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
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
		s.options.Google.RecordAccountSyncStats(ownerID, accountEmail, connectors.GoogleSyncStats{
			DurationMs: time.Since(started).Milliseconds(),
			Error:      "gmail_fetch_failed",
		})
		s.options.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
			p.Phase = "error"
			p.Message = "读取 Gmail 邮件失败"
		})
		return googleSyncOutcome{}, http.StatusBadGateway, "gmail_fetch_failed", "读取 Gmail 邮件失败，请检查网络连接或确认已开启 Gmail API 权限"
	}

	s.options.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
		p.Phase = "ingesting"
		p.Message = fmt.Sprintf("正在入库 %d 封新邮件并关联线程记忆…", len(fetchRes.Records))
	})

	imported := 0
	duplicates := fetchRes.SkippedExisting
	if backfill {
		duplicates += fetchRes.FoldedCI
	}
	failed := fetchRes.FetchErrors
	blocked := 0
	attachmentsImported := 0
	studiosCreated := 0
	calendarImported := 0
	now := time.Now().UTC()
	var proposals []connectors.StudioProposal
	gaps := append([]string{}, fetchRes.Gaps...)
	items := make([]syncedEmailBrief, 0, min(len(fetchRes.Records), 100))
	derivedIng, hasDerived := s.findDerivedIngester()
	p5, hasP5 := s.phase5Store()

	const maxAttachmentsPerSync = 50
	for i, rec := range fetchRes.Records {
		if ctx.Err() != nil {
			failed += len(fetchRes.Records) - i
			break
		}
		parsed := fetchRes.Emails[i]
		brief := syncedEmailBrief{
			ExternalID:  rec.ID,
			Title:       rec.Title,
			From:        parsed.From,
			Date:        parsed.Date.UTC().Format(time.RFC3339),
			Attachments: parsed.Attachments,
		}
		srcRes, ierr := s.ingestConnectorRecord(ctx, scope, "gmail", rec)
		if errors.Is(ierr, memory.ErrBlocked) {
			blocked++
			if backfill {
				failed++
			}
			brief.Status = "blocked"
			if len(items) < 100 {
				items = append(items, brief)
			}
			continue
		}
		if ierr != nil {
			failed++
			brief.Status = "failed"
			if len(gaps) < 25 {
				gaps = append(gaps, fmt.Sprintf("ingest %s: %v", rec.ID, ierr))
			}
			if len(items) < 100 {
				items = append(items, brief)
			}
			continue
		}
		brief.SourceID = string(srcRes.ID)
		if srcRes.Duplicate {
			duplicates++
			brief.Status = "duplicate"
			if len(items) < 100 {
				items = append(items, brief)
			}
			continue
		}
		imported++
		brief.Status = "imported"

		// Download & ingest supported attachments (PDF, images, audio, ICS, text/md/csv).
		skipHistorical := backfill && !acc.BackfillAttachments && connectors.HistoricalEmail(parsed.Date, now)
		if syncAtt && !skipHistorical && attachmentsImported < maxAttachmentsPerSync {
			atts := fetchRes.Attachments[rec.ID]
			perEmail := 0
			for _, att := range atts {
				if perEmail >= 5 || attachmentsImported >= maxAttachmentsPerSync {
					break
				}
				rawAtt, aerr := s.options.Google.FetchGmailAttachment(ctx, accessToken, att.MessageID, att.AttachmentID)
				if aerr != nil {
					if len(gaps) < 25 {
						gaps = append(gaps, fmt.Sprintf("attachment %s: download failed", att.Filename))
					}
					continue
				}
				perEmail++
				attKind, normMime := classifyGmailAttachment(att.Filename, att.MimeType)
				switch attKind {
				case "ics":
					if hasP5 {
						if evs, _, perr := connectors.ParseICS(rawAtt, "UTC"); perr == nil && len(evs) > 0 {
							if n, uerr := p5.UpsertCalendarEvents(ctx, scope, "", evs); uerr == nil {
								calendarImported += n
								attachmentsImported++
								brief.AttachmentsImported++
							}
						}
					}
				case "text":
					if hasDerived {
						textBody := strings.TrimSpace(string(rawAtt))
						if len([]rune(textBody)) > 30000 {
							textBody = string([]rune(textBody)[:30000])
						}
						if textBody != "" {
							_, derr := derivedIng.IngestDerivedText(ctx, scope, memory.IngestRequest{
								Connector:       "gmail-attachment",
								ExternalID:      fmt.Sprintf("%s:att:%s", rec.ID, att.AttachmentID),
								ExternalVersion: "1",
								Title:           fmt.Sprintf("%s · %s", rec.Title, att.Filename),
								Text:            textBody,
								MediaType:       normMime,
								ExpressedAt:     rec.ExpressedAt,
							}, srcRes.Ref)
							if derr == nil {
								attachmentsImported++
								brief.AttachmentsImported++
							}
						}
					}
				case "binary":
					if hasDerived {
						_, derr := derivedIng.IngestDerivedAttachment(ctx, scope, memory.IngestRequest{
							Connector:       "gmail-attachment",
							ExternalID:      fmt.Sprintf("%s:att:%s", rec.ID, att.AttachmentID),
							ExternalVersion: "1",
							Title:           fmt.Sprintf("%s · %s", rec.Title, att.Filename),
							MediaType:       normMime,
							ExpressedAt:     rec.ExpressedAt,
						}, srcRes.Ref, bytes.NewReader(rawAtt))
						if derr == nil {
							attachmentsImported++
							brief.AttachmentsImported++
						}
					}
				}
			}
		}

		proposal := connectors.AnalyzeEmailForStudio(parsed, now)
		if proposal.Detected {
			brief.ProposalDetected = true
			proposals = append(proposals, proposal)
			if autoStudio && s.options.Workspace != nil {
				if _, _, _, cerr := s.createStudioFromEmailProposal(ctx, scope, parsed, string(srcRes.ID), proposal); cerr == nil {
					studiosCreated++
				}
			} else if hasP5 {
				startHint := ""
				if proposal.StartDate != "" {
					startHint = fmt.Sprintf("，建议最晚 %s 开始", proposal.StartDate)
				}
				_, _ = p5.CreateSuggestion(ctx, scope, workspace.ProactiveSuggestion{
					Kind:      "assignment",
					Title:     fmt.Sprintf("Gmail 发现作业/项目邮件《%s》%s", proposal.ProjectTitle, startHint),
					Reason:    proposal.Reason,
					SourceID:  string(srcRes.ID),
					DedupeKey: "assignment:" + parsed.MessageID,
					Meta: map[string]any{
						"startDate":      proposal.StartDate,
						"estimatedHours": proposal.EstimatedHours,
						"materials":      proposal.Materials,
					},
				})
			}
		}

		if len(items) < 100 {
			items = append(items, brief)
		}
		if (i+1)%5 == 0 || i+1 == len(fetchRes.Records) {
			s.options.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
				p.Imported = imported
				p.Duplicates = duplicates
				p.Attachments = attachmentsImported
				p.Errors = failed
			})
		}
	}

	interrupted := ctx.Err() != nil
	durationMs := time.Since(started).Milliseconds()
	syncErrSummary := ""
	if interrupted {
		syncErrSummary = "gmail_sync_interrupted"
	} else if failed > 0 && imported == 0 && duplicates == 0 {
		syncErrSummary = fmt.Sprintf("%d_messages_failed", failed)
	}
	stats := connectors.GoogleSyncStats{
		FilteredNoise: fetchRes.SkippedNoise,
		Fetched:       fetchRes.TotalListed,
		Imported:      imported,
		Duplicates:    duplicates,
		Failed:        failed,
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
	if err := s.options.Google.RecordAccountSyncStats(ownerID, accountEmail, stats); err != nil {
		s.options.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
			p.Phase, p.Message = "error", "保存 Gmail 同步进度失败"
		})
		return googleSyncOutcome{}, http.StatusInternalServerError, "gmail_sync_save_failed", "保存 Gmail 同步进度失败，请刷新后重试"
	}
	if interrupted {
		s.options.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
			p.Phase, p.Message = "error", "同步中断，已保留上次进度"
		})
		return googleSyncOutcome{}, http.StatusGatewayTimeout, "gmail_sync_interrupted", "同步中断，已保留上次进度"
	}
	calendarWarning := ""
	if syncCal && hasP5 {
		s.options.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
			p.Phase = "calendar"
			p.Message = "正在同步 Google 日历日程…"
		})
		calEvents, cerr := s.options.Google.FetchGoogleCalendarEventsForCalendars(ctx, accessToken, calIDs, 60)
		if cerr != nil {
			calendarWarning = "未授予 Google 日历权限或读取失败，请勾选日历并重新登录授权"
		} else if len(calEvents) > 0 {
			if n, uerr := p5.UpsertCalendarEvents(ctx, scope, "", calEvents); uerr == nil {
				calendarImported += n
			}
		}
	}

	s.options.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
		p.Phase = "done"
		p.Listed = fetchRes.TotalListed
		p.Skipped = fetchRes.SkippedExisting
		p.Fetched = len(fetchRes.Records)
		p.Imported = imported
		p.Duplicates = duplicates
		p.Attachments = attachmentsImported
		p.Errors = failed
		p.Message = fmt.Sprintf("同步完成：新增 %d 封，跳过重复 %d 封", imported, duplicates)
	})

	return googleSyncOutcome{
		Backfill:            backfill,
		FilteredNoise:       fetchRes.SkippedNoise,
		Account:             accountEmail,
		Fetched:             fetchRes.TotalListed,
		Listed:              fetchRes.TotalListed,
		Imported:            imported,
		Duplicates:          duplicates,
		SkippedExisting:     fetchRes.SkippedExisting,
		Failed:              failed,
		Blocked:             blocked,
		AttachmentsImported: attachmentsImported,
		StudiosCreated:      studiosCreated,
		CalendarEvents:      calendarImported,
		CalendarWarning:     calendarWarning,
		HasMore:             fetchRes.HasMore,
		NextPageToken:       fetchRes.NextPageToken,
		ResultSizeEstimate:  fetchRes.ResultSizeEstimate,
		DurationMs:          durationMs,
		Gaps:                gaps,
		Items:               items,
		Proposals:           proposals,
	}, http.StatusOK, "", ""
}

func classifyGmailAttachment(filename, mimeType string) (kind string, normalizedMime string) {
	mt := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	switch {
	case mt == "text/calendar" || ext == ".ics":
		return "ics", "text/calendar"
	case mt == "application/pdf" || ext == ".pdf":
		return "binary", "application/pdf"
	case mt == "image/png" || ext == ".png":
		return "binary", "image/png"
	case mt == "image/jpeg" || mt == "image/jpg" || ext == ".jpg" || ext == ".jpeg":
		return "binary", "image/jpeg"
	case mt == "image/webp" || ext == ".webp":
		return "binary", "image/webp"
	case mt == "image/tiff" || ext == ".tif" || ext == ".tiff":
		return "binary", "image/tiff"
	case mt == "audio/mpeg" || ext == ".mp3":
		return "binary", "audio/mpeg"
	case mt == "audio/wav" || mt == "audio/x-wav" || ext == ".wav":
		return "binary", "audio/wav"
	case mt == "audio/mp4" || mt == "audio/x-m4a" || mt == "audio/m4a" || ext == ".m4a":
		return "binary", "audio/mp4"
	case mt == "audio/ogg" || ext == ".ogg":
		return "binary", "audio/ogg"
	case mt == "text/plain" || mt == "text/markdown" || mt == "text/csv" || ext == ".txt" || ext == ".md" || ext == ".csv":
		if mt == "" || mt == "application/octet-stream" {
			mt = "text/plain"
		}
		return "text", mt
	default:
		return "skip", mt
	}
}

func (s *Server) handleGoogleDisconnect(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	email := strings.TrimSpace(r.URL.Query().Get("email"))
	if err := s.options.Google.DisconnectAccount(r.Context(), string(scope.OwnerID), email); err != nil {
		s.fail(w, err)
		return
	}
	view, err := s.options.Google.Status(string(scope.OwnerID), s.googleRedirectURI(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// RunGoogleAutoSync runs a background scheduler in `pcas serve` that periodically
// syncs every connected Gmail account with AutoSync enabled when its NextSyncAt is due.
func RunGoogleAutoSync(ctx context.Context, sources memory.Sources, opts Options, logger *slog.Logger) {
	if opts.Google == nil {
		return
	}
	srv := &Server{sources: sources, options: opts, logger: logger}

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
		due := opts.Google.DueAutoSyncAccounts(time.Now().UTC())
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
			out, status, errCode, _ := srv.executeGoogleSync(runCtx, scope, googleSyncRequest{
				Account:   acct.Email,
				automatic: true,
			})
			cancel()
			if logger != nil {
				if status == http.StatusOK {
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
				} else if status != http.StatusConflict {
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
