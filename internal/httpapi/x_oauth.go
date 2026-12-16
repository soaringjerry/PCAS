package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

const (
	xCallback    = "/v1/connectors/x/callback"
	xStateCookie = "pcas_x_oauth_state"
)

func (s *Server) xOAuthRoutes(mux *http.ServeMux) {
	owner := func(pattern string, fn endpoint) {
		mux.HandleFunc(pattern, s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			fn(w, r, scope)
		}))
	}
	owner("GET /v1/connectors/x/status", s.xStatus)
	owner("PUT /v1/connectors/x/config", s.xConfig)
	owner("POST /v1/connectors/x/auth-url", s.xAuthURL)
	mux.HandleFunc("GET "+xCallback, s.xCallback)
	owner("POST /v1/connectors/x/test", s.xTest)
	owner("POST /v1/connectors/x/sync", s.xSync)
	owner("GET /v1/connectors/x/sync-progress", func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		writeJSON(w, 200, s.x.Progress(string(scope.OwnerID)))
	})
	owner("GET /v1/connectors/x/items", s.xItems)
	owner("DELETE /v1/connectors/x/connection", func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if err := s.x.Disconnect(string(scope.OwnerID), r.URL.Query().Get("account")); err != nil {
			s.xError(w, err)
			return
		}
		s.xStatus(w, r, scope)
	})
}

func (s *Server) xRedirectURI(r *http.Request) string {
	return strings.TrimSuffix(s.googleRedirectURI(r), "/v1/connectors/google/callback") + xCallback
}

func (s *Server) xError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, connectors.ErrXBusy):
		writeJSON(w, 409, map[string]string{"error": "already_running", "message": "X 正在同步或更新授权，请稍后重试"})
	case errors.Is(err, connectors.ErrXDisconnected):
		writeJSON(w, 400, map[string]string{"error": "x_not_connected", "message": "请先连接 X 账号"})
	case errors.Is(err, connectors.ErrXCredentials):
		writeJSON(w, 400, map[string]string{"error": "x_credentials", "message": "请检查 X 授权或凭据。应用令牌需要填写 @用户名。"})
	case errors.Is(err, connectors.ErrXRateLimit):
		writeJSON(w, 429, map[string]string{"error": "rate_limited"})
	case errors.Is(err, memory.ErrInvalid):
		s.fail(w, err)
	default:
		writeJSON(w, 502, map[string]string{"error": "x_failed", "message": "未能完成 X 操作，请检查服务端配置和网络"})
	}
}

func (s *Server) xStatus(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	v, err := s.x.Status(string(scope.OwnerID), s.xRedirectURI(r))
	if err != nil {
		s.xError(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) xConfig(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	var in connectors.XConfigInput
	if !decode(w, r, &in) {
		return
	}
	if err := s.x.SaveConfig(r.Context(), string(scope.OwnerID), in); err != nil {
		s.xError(w, err)
		return
	}
	s.xStatus(w, r, scope)
}

func (s *Server) xAuthURL(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	redirect := s.xRedirectURI(r)
	auth, state, err := s.x.BeginAuth(string(scope.OwnerID), redirect)
	if err != nil {
		s.xError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: xStateCookie, Value: state, Path: xCallback, MaxAge: 900, HttpOnly: true, Secure: strings.HasPrefix(redirect, "https://"), SameSite: http.SameSiteLaxMode})
	writeJSON(w, 200, map[string]string{"authUrl": auth, "redirectUri": redirect})
}

func (s *Server) xCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	q := r.URL.Query()
	ck, err := r.Cookie(xStateCookie)
	state := q.Get("state")
	if err != nil || state == "" || subtle.ConstantTimeCompare([]byte(ck.Value), []byte(state)) != 1 {
		http.Redirect(w, r, "/inputs?x=error&reason=invalid_state", http.StatusFound)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: xStateCookie, Path: xCallback, MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	if q.Get("error") != "" || s.x.CompleteAuth(ctx, state, q.Get("code")) != nil {
		http.Redirect(w, r, "/inputs?x=error", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/inputs?x=connected", http.StatusFound)
}

type xAccountRequest struct {
	Account string `json:"account"`
}

func (s *Server) xTest(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	var in xAccountRequest
	if !decodeOptionalJSON(w, r, &in) {
		return
	}
	start := time.Now()
	a, err := s.x.Probe(r.Context(), string(scope.OwnerID), in.Account)
	if err != nil {
		s.xError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "username": a.Username, "mode": a.Mode, "latencyMs": time.Since(start).Milliseconds(), "streams": a.Streams})
}

func (s *Server) xSync(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	var in xAccountRequest
	if !decodeOptionalJSON(w, r, &in) {
		return
	}
	for _, candidate := range []any{s.options.Connectors, s.options.Workspace, s.sources} {
		if store, ok := candidate.(connectors.XStore); ok {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Minute)
			defer cancel()
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3 * time.Minute))
			p, err := s.x.Sync(ctx, scope, store, in.Account, "all", 0)
			if err != nil {
				s.xError(w, err)
				return
			}
			writeJSON(w, 200, p)
			return
		}
	}
	s.fail(w, memory.ErrUnavailable)
}

func (s *Server) xItems(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	reader, ok := s.findChannelReader()
	if !ok {
		s.fail(w, memory.ErrUnavailable)
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	page, err := reader.ListChannelSources(r.Context(), scope, workspace.ChannelSourceQuery{Connector: "x", Account: q.Get("account"), Q: q.Get("q"), Cursor: q.Get("cursor"), Status: q.Get("status"), Limit: limit})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, page)
}

func RunXAutoSync(ctx context.Context, m *connectors.XManager, store connectors.XStore, logger *slog.Logger) {
	if m == nil || store == nil {
		return
	}
	startup := time.NewTimer(30 * time.Second)
	select {
	case <-ctx.Done():
		startup.Stop()
		return
	case <-startup.C:
	}
	runDue := func() {
		due, err := m.DueAutoSync(time.Now().UTC())
		if err != nil {
			if logger != nil {
				logger.Warn("cannot read X connections")
			}
			return
		}
		for _, item := range due {
			if ctx.Err() != nil {
				return
			}
			scope := memory.Scope{OwnerID: memory.ID(item.OwnerID), PrincipalID: "x-autosync", IsOwner: true}
			if !scope.Valid() {
				continue
			}
			run, cancel := context.WithTimeout(ctx, 3*time.Minute)
			progress, err := m.Sync(run, scope, store, item.AccountID, "all", 0)
			cancel()
			if logger != nil {
				if err != nil && !errors.Is(err, connectors.ErrXBusy) || progress.Failed > 0 {
					logger.Warn("X auto-sync incomplete", "owner", item.OwnerID, "account", item.AccountID, "listed", progress.Listed, "imported", progress.Imported, "duplicates", progress.Duplicates, "failed", progress.Failed, "deferred", progress.Deferred)
				} else if !errors.Is(err, connectors.ErrXBusy) {
					logger.Info("X auto-sync completed", "owner", item.OwnerID, "account", item.AccountID, "listed", progress.Listed, "imported", progress.Imported, "duplicates", progress.Duplicates, "deferred", progress.Deferred)
				}
			}
		}
	}
	runDue()
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runDue()
		}
	}
}
