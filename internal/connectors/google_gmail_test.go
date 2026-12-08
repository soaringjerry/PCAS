package connectors

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestGoogleGmailOAuthPKCERefreshFetchAndDisconnect(t *testing.T) {
	t.Setenv("PCAS_GOOGLE_CLIENT_ID", "")
	t.Setenv("PCAS_GOOGLE_CLIENT_SECRET", "")

	var lastChallenge string
	var refreshCalls atomic.Int32
	var revokeCalls atomic.Int32

	plainBody := base64.RawURLEncoding.EncodeToString([]byte("Hello class,\n\nCOMP3121 Assignment 3 is due in 6 days. Please write a 1800 words report."))
	htmlBody := base64.RawURLEncoding.EncodeToString([]byte("<html><body><p>Welcome to <b>PCAS</b> weekly digest.</p></body></html>"))

	mockGoogle := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/token":
			_ = r.ParseForm()
			grant := r.FormValue("grant_type")
			if r.FormValue("client_id") != "test-client-id.apps.googleusercontent.com" || r.FormValue("client_secret") != "test-secret-xyz" {
				http.Error(w, "bad_client", http.StatusUnauthorized)
				return
			}
			if grant == "authorization_code" {
				verifier := r.FormValue("code_verifier")
				sum := sha256.Sum256([]byte(verifier))
				gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
				if gotChallenge != lastChallenge {
					http.Error(w, "pkce_mismatch", http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  "ya29.initial-token",
					"refresh_token": "1//refresh-token-abc",
					"expires_in":    1, // force near-expiry so ValidAccessToken exercises refresh!
					"scope":         googleScopeEmail + " " + googleScopeGmailRO + " " + googleScopeCalRO,
				})
				return
			}
			if grant == "refresh_token" {
				if r.FormValue("refresh_token") != "1//refresh-token-abc" {
					http.Error(w, "bad_refresh", http.StatusBadRequest)
					return
				}
				refreshCalls.Add(1)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token": "ya29.refreshed-token",
					"expires_in":   3600,
				})
				return
			}
			http.Error(w, "unsupported_grant", http.StatusBadRequest)

		case r.Method == http.MethodGet && r.URL.Path == "/userinfo":
			if r.Header.Get("Authorization") != "Bearer ya29.initial-token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"email": "student@gmail.com"})

		case r.Method == http.MethodGet && r.URL.Path == "/gmail/v1/users/me/messages":
			if r.Header.Get("Authorization") != "Bearer ya29.refreshed-token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"messages": []map[string]string{
					{"id": "msg-assign-1", "threadId": "thr-1"},
					{"id": "msg-html-2", "threadId": "thr-2"},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/gmail/v1/users/me/messages/msg-assign-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "msg-assign-1",
				"threadId": "thr-1",
				"payload": map[string]any{
					"mimeType": "multipart/mixed",
					"headers": []map[string]string{
						{"name": "Subject", "value": "COMP3121 Assignment 3 — due in 6 days"},
						{"name": "From", "value": "prof@university.edu"},
						{"name": "To", "value": "student@gmail.com"},
						{"name": "Date", "value": "Mon, 07 Dec 2026 09:30:00 +0000"},
					},
					"parts": []map[string]any{
						{"mimeType": "text/plain", "body": map[string]string{"data": plainBody}},
						{"mimeType": "application/pdf", "filename": "Assignment3_Spec.pdf", "body": map[string]string{}},
					},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/gmail/v1/users/me/messages/msg-html-2":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "msg-html-2",
				"threadId": "thr-2",
				"payload": map[string]any{
					"mimeType": "text/html",
					"headers": []map[string]string{
						{"name": "Subject", "value": "Weekly Digest"},
						{"name": "From", "value": "news@example.com"},
						{"name": "Date", "value": "Mon, 07 Dec 2026 11:00:00 +0000"},
					},
					"body": map[string]string{"data": htmlBody},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/calendar/v3/calendars/primary/events":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"id":       "ev-lec-1",
						"summary":  "COMP3121 Tutorial",
						"location": "Mathews 102",
						"status":   "confirmed",
						"start":    map[string]string{"dateTime": "2026-12-09T02:00:00Z"},
						"end":      map[string]string{"dateTime": "2026-12-09T03:00:00Z"},
					},
					{
						"id":      "ev-all-day",
						"summary": "Final Exam Period",
						"status":  "confirmed",
						"start":   map[string]string{"date": "2026-12-15"},
						"end":     map[string]string{"date": "2026-12-16"},
					},
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/revoke":
			revokeCalls.Add(1)
			w.WriteHeader(http.StatusOK)

		default:
			http.NotFound(w, r)
		}
	}))
	defer mockGoogle.Close()

	cfgPath := filepath.Join(t.TempDir(), "google-oauth.json")
	mgr := NewGoogleGmailManager(cfgPath)
	mgr.AuthURL = mockGoogle.URL + "/auth"
	mgr.TokenURL = mockGoogle.URL + "/token"
	mgr.RevokeURL = mockGoogle.URL + "/revoke"
	mgr.UserInfoURL = mockGoogle.URL + "/userinfo"
	mgr.GmailBase = mockGoogle.URL
	mgr.CalBase = mockGoogle.URL

	ownerID := "owner-1"
	redirectURI := "https://pcas.example.com/v1/connectors/google/callback"

	// 1. Save OAuth credentials & preferences; verify 0600 permissions.
	syncCal := true
	autoStudio := true
	st, err := mgr.SaveConfig(ownerID, redirectURI, GoogleConfigInput{
		ClientID:         "test-client-id.apps.googleusercontent.com",
		ClientSecret:     "test-secret-xyz",
		SyncCalendar:     &syncCal,
		AutoCreateStudio: &autoStudio,
	})
	if err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}
	if !st.Configured || !st.SecretConfigured || st.Connected {
		t.Fatalf("unexpected status after SaveConfig: %+v", st)
	}
	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("expected persisted file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected 0600 permissions on google-oauth.json, got %o", perm)
	}

	// 2. BeginAuth generates PKCE S256 challenge + CSRF state.
	authURL, state, err := mgr.BeginAuth(ownerID, redirectURI, true)
	if err != nil {
		t.Fatalf("BeginAuth failed: %v", err)
	}
	parsedAuth, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("invalid authURL: %v", err)
	}
	q := parsedAuth.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("access_type") != "offline" || q.Get("prompt") != "consent" {
		t.Fatalf("missing required OAuth2/PKCE params: %s", authURL)
	}
	if !strings.Contains(q.Get("scope"), googleScopeGmailRO) || !strings.Contains(q.Get("scope"), googleScopeCalRO) {
		t.Fatalf("expected gmail + calendar readonly scopes, got %q", q.Get("scope"))
	}
	lastChallenge = q.Get("code_challenge")

	// 3. CompleteAuth exchanges code + PKCE verifier, fetches email, and rejects state replay.
	gotOwner, gotEmail, err := mgr.CompleteAuth(context.Background(), state, "auth-code-123")
	if err != nil {
		t.Fatalf("CompleteAuth failed: %v", err)
	}
	if gotOwner != ownerID || gotEmail != "student@gmail.com" {
		t.Fatalf("unexpected CompleteAuth result: owner=%q email=%q", gotOwner, gotEmail)
	}
	if _, _, err := mgr.CompleteAuth(context.Background(), state, "auth-code-123"); err != ErrGoogleInvalidState {
		t.Fatalf("expected ErrGoogleInvalidState on state replay, got %v", err)
	}

	// 4. ValidAccessToken automatically refreshes near-expired access token.
	tok, acc, err := mgr.ValidAccessToken(context.Background(), ownerID)
	if err != nil {
		t.Fatalf("ValidAccessToken failed: %v", err)
	}
	if tok != "ya29.refreshed-token" || refreshCalls.Load() != 1 || acc.Email != "student@gmail.com" {
		t.Fatalf("expected refreshed token (calls=%d), got tok=%q email=%q", refreshCalls.Load(), tok, acc.Email)
	}

	// 5. FetchGmailMessages decodes multipart MIME, HTML fallback, and attachments.
	emails, recs, err := mgr.FetchGmailMessages(context.Background(), tok, DefaultGmailQuery, 10)
	if err != nil {
		t.Fatalf("FetchGmailMessages failed: %v", err)
	}
	if len(emails) != 2 || len(recs) != 2 {
		t.Fatalf("expected 2 emails/records, got %d/%d", len(emails), len(recs))
	}
	if recs[0].ID != "gmail:msg-assign-1" || len(emails[0].Attachments) != 1 || emails[0].Attachments[0] != "Assignment3_Spec.pdf" {
		t.Fatalf("unexpected first email: rec=%+v parsed=%+v", recs[0], emails[0])
	}
	prop := AnalyzeEmailForStudio(emails[0], time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC))
	if !prop.Detected {
		t.Fatalf("expected assignment email to trigger Studio proposal, got %+v", prop)
	}
	if !strings.Contains(emails[1].BodyText, "Welcome to PCAS weekly digest") {
		t.Fatalf("expected HTML fallback body text, got %q", emails[1].BodyText)
	}

	// 6. FetchGoogleCalendarEvents parses both timed and all-day events.
	calEvents, err := mgr.FetchGoogleCalendarEvents(context.Background(), tok, 30)
	if err != nil {
		t.Fatalf("FetchGoogleCalendarEvents failed: %v", err)
	}
	if len(calEvents) != 2 || calEvents[0].UID != "gcal:ev-lec-1" || !calEvents[1].AllDay {
		t.Fatalf("unexpected calendar events: %+v", calEvents)
	}

	// 7. Disconnect revokes token and clears connection while keeping OAuth client configured.
	if err := mgr.Disconnect(context.Background(), ownerID); err != nil {
		t.Fatalf("Disconnect failed: %v", err)
	}
	if revokeCalls.Load() != 1 {
		t.Fatalf("expected 1 revoke call, got %d", revokeCalls.Load())
	}
	stAfter, err := mgr.Status(ownerID, redirectURI)
	if err != nil {
		t.Fatalf("Status after Disconnect failed: %v", err)
	}
	if stAfter.Connected || !stAfter.Configured {
		t.Fatalf("expected configured=true connected=false after Disconnect, got %+v", stAfter)
	}
}
