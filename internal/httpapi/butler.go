package httpapi

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/butler"
)

const (
	senderBase     = "/v1/connectors/google-sender"
	senderCallback = senderBase + "/callback"
	senderCookie   = "pcas_google_sender_state"
	butlerBase     = "/v1/workspace/butler/actions"
)

func (s *Server) butlerRoutes(mux *http.ServeMux) {
	if s.options.GoogleSender == nil {
		s.options.GoogleSender = connectors.NewGoogleSenderManager("")
	}
	if s.options.Butler.Sender == nil {
		s.options.Butler.Sender = s.options.GoogleSender
	}
	owner := func(pattern string, fn endpoint) {
		mux.HandleFunc(pattern, s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			fn(w, r, scope)
		}))
	}
	owner("GET "+senderBase+"/status", s.senderSettings)
	owner("PUT "+senderBase+"/config", s.senderSettings)
	owner("POST "+senderBase+"/auth-url", s.senderSettings)
	owner("POST "+senderBase+"/disconnect", s.senderSettings)
	owner("DELETE "+senderBase+"/disconnect", s.senderSettings)
	mux.HandleFunc("GET "+senderCallback, s.senderCallback)
	owner("GET "+butlerBase, s.butlerActions)
	owner("POST "+butlerBase+"/patrol", s.butlerActions)
	owner("POST "+butlerBase+"/{id}/{operation}", s.butlerActions)
}

func (s *Server) senderSettings(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	m := s.options.GoogleSender
	owner := string(scope.OwnerID)
	redirect := strings.TrimSuffix(s.googleRedirectURI(r), "/v1/connectors/google/callback") + senderCallback
	var err error
	switch r.URL.Path {
	case senderBase + "/config":
		var in struct {
			ClientID     string `json:"clientId"`
			ClientSecret string `json:"clientSecret"`
		}
		if !decode(w, r, &in) {
			return
		}
		err = m.SaveConfig(owner, in.ClientID, in.ClientSecret)
	case senderBase + "/disconnect":
		err = m.Disconnect(owner)
	case senderBase + "/auth-url":
		var auth, state string
		auth, state, err = m.BeginAuth(owner, redirect)
		if err == nil {
			http.SetCookie(w, &http.Cookie{Name: senderCookie, Value: state, Path: senderCallback, HttpOnly: true, Secure: strings.HasPrefix(redirect, "https://"), MaxAge: 600, SameSite: http.SameSiteLaxMode})
			writeJSON(w, 200, map[string]string{"authUrl": auth, "redirectUri": redirect})
			return
		}
	}
	if errors.Is(err, connectors.ErrGoogleNotConfigured) {
		writeJSON(w, 400, map[string]string{"error": "sender_not_configured"})
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	status, err := m.Status(owner, redirect)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, status)
}

func (s *Server) senderCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	q := r.URL.Query()
	ck, err := r.Cookie(senderCookie)
	state := q.Get("state")
	if err != nil || state == "" || subtle.ConstantTimeCompare([]byte(ck.Value), []byte(state)) != 1 {
		s.fail(w, memory.ErrForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: senderCookie, Path: senderCallback, HttpOnly: true, MaxAge: -1, SameSite: http.SameSiteLaxMode})
	if q.Get("error") != "" || s.options.GoogleSender.CompleteAuth(r.Context(), state, q.Get("code")) != nil {
		writeJSON(w, 400, map[string]string{"error": "sender_authorization_failed"})
		return
	}
	http.Redirect(w, r, "/inputs?googleSender=connected", http.StatusFound)
}

func (s *Server) butlerActions(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	review := s.options.Butler
	if r.URL.Path == butlerBase+"/patrol" {
		if s.options.Patrol.Store == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		n, err := s.options.Patrol.Schedule(r.Context(), scope)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]int{"queued": n})
		return
	}
	if review.Store == nil {
		s.fail(w, memory.ErrUnavailable)
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		list, err := review.Store.ListButler(r.Context(), scope)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"actions": list})
		return
	}
	op := map[string]string{"approve": "ok", "edit": "ed", "ignore": "ig", "task": "td", "handled": "done"}[r.PathValue("operation")]
	id := r.PathValue("id")
	if op == "" || !memory.ID(id).Valid() {
		s.fail(w, memory.ErrInvalid)
		return
	}
	var in struct {
		Revision int    `json:"revision"`
		Token    string `json:"callbackToken"`
		Body     string `json:"draftBody,omitempty"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Revision <= 0 || len(in.Token) != 32 || op != "ed" && in.Body != "" {
		s.fail(w, memory.ErrInvalid)
		return
	}
	a, err := review.Act(r.Context(), scope, butler.Key{ID: id, Token: in.Token, Revision: in.Revision}, op, in.Body)
	switch {
	case errors.Is(err, butler.ErrVaultOutboundBlocked):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": butler.ErrVaultOutboundBlocked.Error()})
	case errors.Is(err, connectors.ErrGoogleNotConnected):
		writeJSON(w, 409, map[string]string{"error": "gmail_send_authorization_required", "authUrlEndpoint": senderBase + "/auth-url"})
	case errors.Is(err, connectors.ErrSendUncertain):
		writeJSON(w, 502, map[string]string{"error": "send_uncertain"})
	case err != nil && a.State == butler.Failed:
		writeJSON(w, 502, map[string]string{"error": "send_failed"})
	case err != nil:
		s.fail(w, err)
	default:
		writeJSON(w, 200, a)
	}
}
