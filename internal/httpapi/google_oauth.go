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
	"strconv"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

const googleStateCookie = "pcas_google_oauth_state"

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
	state := strings.TrimSpace(q.Get("state"))
	http.SetCookie(w, &http.Cookie{
		Name:     googleStateCookie,
		Path:     "/v1/connectors/google/callback",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1,
	})
	if ck, err := r.Cookie(googleStateCookie); err != nil || ck.Value == "" || subtle.ConstantTimeCompare([]byte(ck.Value), []byte(state)) != 1 {
		http.Redirect(w, r, "/inputs?tab=connectors&google=error&reason=invalid_state", http.StatusFound)
		return
	}
	if errCode := strings.TrimSpace(q.Get("error")); errCode != "" {
		http.Redirect(w, r, "/inputs?tab=connectors&google=error&reason="+url.QueryEscape(errCode), http.StatusFound)
		return
	}
	code := strings.TrimSpace(q.Get("code"))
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
	acc.MarkSelectedCalendars(cals)
	writeJSON(w, http.StatusOK, map[string]any{"items": cals})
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
