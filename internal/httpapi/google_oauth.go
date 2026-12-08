package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

const googleStateCookie = "pcas_google_oauth_state"

func (s *Server) googleOAuthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/connectors/google/status", s.authorize(s.handleGoogleStatus))
	mux.HandleFunc("PUT /v1/connectors/google/config", s.authorize(s.handleGoogleConfig))
	mux.HandleFunc("POST /v1/connectors/google/auth-url", s.authorize(s.handleGoogleAuthURL))
	mux.HandleFunc("GET /v1/connectors/google/callback", s.handleGoogleCallback)
	mux.HandleFunc("POST /v1/connectors/google/sync", s.authorize(s.handleGoogleSync))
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
	var in connectors.GoogleConfigInput
	if !decode(w, r, &in) {
		return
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
	authURL, state, err := s.options.Google.BeginAuth(string(scope.OwnerID), redirectURI, includeCal)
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

func (s *Server) handleGoogleSync(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	var in struct {
		Query            string `json:"query,omitempty"`
		MaxResults       int    `json:"maxResults,omitempty"`
		SyncCalendar     *bool  `json:"syncCalendar,omitempty"`
		AutoCreateStudio *bool  `json:"autoCreateStudio,omitempty"`
	}
	if !decodeOptionalJSON(w, r, &in) {
		return
	}

	ownerID := string(scope.OwnerID)
	accessToken, acc, err := s.options.Google.ValidAccessToken(r.Context(), ownerID)
	if err != nil {
		switch {
		case errors.Is(err, connectors.ErrGoogleNotConnected):
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error":   "google_not_connected",
				"message": "尚未连接 Google 账号，请先点击「使用 Google 登录并连接 Gmail」",
			})
		case errors.Is(err, connectors.ErrGoogleNotConfigured):
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error":   "google_oauth_not_configured",
				"message": "Google OAuth 凭据未配置",
			})
		default:
			s.options.Google.RecordSyncResult(ownerID, 0, "token_refresh_failed")
			writeJSON(w, http.StatusBadGateway, map[string]string{
				"error":   "google_token_refresh_failed",
				"message": "刷新 Google 授权失败，请尝试重新点击「使用 Google 登录」重新授权",
			})
		}
		return
	}

	query := strings.TrimSpace(in.Query)
	if query == "" {
		query = strings.TrimSpace(acc.GmailQuery)
	}
	if query == "" {
		query = connectors.DefaultGmailQuery
	}
	maxResults := in.MaxResults
	if maxResults <= 0 {
		maxResults = 20
	}
	if maxResults > 50 {
		maxResults = 50
	}
	syncCal := acc.SyncCalendar
	if in.SyncCalendar != nil {
		syncCal = *in.SyncCalendar
	}
	autoStudio := acc.AutoCreateStudio
	if in.AutoCreateStudio != nil {
		autoStudio = *in.AutoCreateStudio
	}

	emails, records, err := s.options.Google.FetchGmailMessages(r.Context(), accessToken, query, maxResults)
	if err != nil {
		s.options.Google.RecordSyncResult(ownerID, 0, "gmail_fetch_failed")
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error":   "gmail_fetch_failed",
			"message": "读取 Gmail 邮件失败，请检查网络连接或确认已开启 Gmail API 权限",
		})
		return
	}

	imported := 0
	duplicates := 0
	studiosCreated := 0
	now := time.Now().UTC()
	var proposals []connectors.StudioProposal

	for i, rec := range records {
		parsed := emails[i]
		srcRes, ierr := s.sources.Ingest(r.Context(), scope, memory.IngestRequest{
			Connector:   "gmail",
			ExternalID:  rec.ID,
			Title:       rec.Title,
			Text:        rec.Text,
			MediaType:   rec.MediaType,
			ExpressedAt: rec.ExpressedAt,
		})
		if ierr != nil {
			continue
		}
		if srcRes.Duplicate {
			duplicates++
			continue
		}
		imported++

		proposal := connectors.AnalyzeEmailForStudio(parsed, now)
		if proposal.Detected {
			proposals = append(proposals, proposal)
			if autoStudio && s.options.Workspace != nil {
				if _, _, _, cerr := s.createStudioFromEmailProposal(r.Context(), scope, parsed, string(srcRes.ID), proposal); cerr == nil {
					studiosCreated++
				}
			} else if p5, ok := s.phase5Store(); ok {
				startHint := ""
				if proposal.StartDate != "" {
					startHint = fmt.Sprintf("，建议最晚 %s 开始", proposal.StartDate)
				}
				_, _ = p5.CreateSuggestion(r.Context(), scope, workspace.ProactiveSuggestion{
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
	}

	calendarImported := 0
	calendarWarning := ""
	if syncCal {
		if p5, ok := s.phase5Store(); ok {
			calEvents, cerr := s.options.Google.FetchGoogleCalendarEvents(r.Context(), accessToken, 30)
			if cerr != nil {
				calendarWarning = "未授予 Google 日历权限或读取失败，请勾选日历并重新登录授权"
			} else if len(calEvents) > 0 {
				if n, uerr := p5.UpsertCalendarEvents(r.Context(), scope, "", calEvents); uerr == nil {
					calendarImported = n
				}
			}
		}
	}

	s.options.Google.RecordSyncResult(ownerID, imported, "")
	statusView, _ := s.options.Google.Status(ownerID, s.googleRedirectURI(r))

	writeJSON(w, http.StatusOK, map[string]any{
		"fetched":         len(records),
		"imported":        imported,
		"duplicates":      duplicates,
		"studiosCreated":  studiosCreated,
		"calendarEvents":  calendarImported,
		"calendarWarning": calendarWarning,
		"proposals":       proposals,
		"status":          statusView,
	})
}

func (s *Server) handleGoogleDisconnect(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	if err := s.options.Google.Disconnect(r.Context(), string(scope.OwnerID)); err != nil {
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
