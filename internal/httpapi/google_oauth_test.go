package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
)

type stubGoogleSources struct {
	seen map[string]memory.ID
}

func (s *stubGoogleSources) Ingest(_ context.Context, _ memory.Scope, in memory.IngestRequest) (memory.IngestResult, error) {
	if s.seen == nil {
		s.seen = map[string]memory.ID{}
	}
	key := in.Connector + "::" + in.ExternalID
	if id, exists := s.seen[key]; exists {
		return memory.IngestResult{Ref: memory.Ref{ID: id}, Duplicate: true}, nil
	}
	id := memory.NewID()
	s.seen[key] = id
	return memory.IngestResult{Ref: memory.Ref{ID: id}, Duplicate: false}, nil
}

func (s *stubGoogleSources) GetSource(context.Context, memory.Scope, memory.ID, int) (memory.SourceResult, error) {
	return memory.SourceResult{}, memory.ErrNotFound
}

// Exercise the Gmail HTTP contract in process without a TCP listener.
type gmailTransport http.HandlerFunc

func (f gmailTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	f(w, r)
	return w.Result(), nil
}

func TestGoogleOAuthAndGmailSyncHTTPRoutes(t *testing.T) {
	t.Setenv("PCAS_GOOGLE_CLIENT_ID", "")
	t.Setenv("PCAS_GOOGLE_CLIENT_SECRET", "")

	bodyB64 := base64.RawURLEncoding.EncodeToString([]byte("Please submit STAT202 Assignment 2 within 5 days (1500 words)."))
	mockGoogle := gmailTransport(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "ya29.http-test",
				"refresh_token": "1//http-refresh",
				"expires_in":    3600,
				"scope":         "https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/gmail.readonly",
			})
		case "/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]string{"email": "user@gmail.example"})
		case "/gmail/v1/users/me/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"messages": []map[string]string{{"id": "gm-101", "threadId": "th-101"}},
			})
		case "/gmail/v1/users/me/messages/gm-101":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "gm-101",
				"threadId": "th-101",
				"payload": map[string]any{
					"mimeType": "text/plain",
					"headers": []map[string]string{
						{"name": "Subject", "value": "STAT202 Assignment 2 due in 5 days"},
						{"name": "From", "value": "lecturer@uni.edu"},
						{"name": "Date", "value": time.Now().UTC().Format(time.RFC1123Z)},
					},
					"body": map[string]string{"data": bodyB64},
				},
			})
		case "/revoke":
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	})

	mgr := connectors.NewGoogleGmailManager(filepath.Join(t.TempDir(), "google-oauth.json"))
	mgr.HTTP.Transport = mockGoogle
	mgr.TokenURL = "https://google.test/token"
	mgr.RevokeURL = "https://google.test/revoke"
	mgr.UserInfoURL = "https://google.test/userinfo"

	ownerID := memory.NewID()
	const testToken = "test-secret-token-1234567890123456"
	creds, err := LoadCredentials(testToken, ownerID, "")
	if err != nil {
		t.Fatalf("LoadCredentials: %v", err)
	}
	sources := &stubGoogleSources{}
	handler := New(
		sources,
		nil,
		creds,
		func(context.Context) error { return nil },
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		Options{
			Google:    mgr,
			PublicURL: "https://pcas.local",
		},
	)

	doReq := func(method, path string, body any, auth bool, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		var buf io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			buf = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, path, buf)
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if auth {
			req.Header.Set("Authorization", "Bearer "+testToken)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Status starts unconfigured with derived PublicURL redirectUri.
	rec := doReq(http.MethodGet, "/v1/connectors/google/status", nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status GET got %d: %s", rec.Code, rec.Body.String())
	}
	var st connectors.GoogleStatusView
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st.Configured || st.RedirectURI != "https://pcas.local/v1/connectors/google/callback" {
		t.Fatalf("unexpected initial status: %+v", st)
	}

	// 2. Save OAuth credentials via PUT /config; verify response never leaks secret.
	rec = doReq(http.MethodPut, "/v1/connectors/google/config", map[string]any{
		"clientId":     "my-client.apps.googleusercontent.com",
		"clientSecret": "super-secret-value",
	}, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("config PUT got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "super-secret-value") {
		t.Fatalf("client secret leaked in HTTP response!")
	}

	// 3. Request auth URL.
	rec = doReq(http.MethodPost, "/v1/connectors/google/auth-url", map[string]any{"includeCalendar": false}, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth-url POST got %d: %s", rec.Code, rec.Body.String())
	}
	var authResp struct {
		AuthURL string `json:"authUrl"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &authResp)
	parsedURL, _ := url.Parse(authResp.AuthURL)
	state := parsedURL.Query().Get("state")
	if state == "" {
		t.Fatalf("missing state in authUrl: %s", authResp.AuthURL)
	}

	// 4. Complete OAuth via public callback route (no Bearer header, verified by CSRF state).
	callback := "/v1/connectors/google/callback?state=" + url.QueryEscape(state) + "&code=ok-code"
	missing := doReq(http.MethodGet, callback, nil, false)
	if missing.Code != http.StatusFound || missing.Header().Get("Location") != "/inputs?tab=connectors&google=error&reason=invalid_state" {
		t.Fatalf("callback without state cookie: %d %q", missing.Code, missing.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	cbRec := doReq(http.MethodGet, callback, nil, false, cookies...)
	if cbRec.Code != http.StatusFound || cbRec.Header().Get("Location") != "/inputs?tab=connectors&google=connected" {
		t.Fatalf("unexpected callback redirect: code=%d loc=%q", cbRec.Code, cbRec.Header().Get("Location"))
	}

	// Replaying the same state must fail cleanly.
	cbReplay := doReq(http.MethodGet, callback, nil, false, cookies...)
	if cbReplay.Code != http.StatusFound || !strings.Contains(cbReplay.Header().Get("Location"), "google=error") {
		t.Fatalf("expected error redirect on state replay, got code=%d loc=%q", cbReplay.Code, cbReplay.Header().Get("Location"))
	}

	// 5. Sync Gmail twice: first imports 1 email + detects assignment proposal; second skips duplicate.
	sync1 := doReq(http.MethodPost, "/v1/connectors/google/sync", map[string]any{}, true)
	if sync1.Code != http.StatusOK {
		t.Fatalf("sync1 got %d: %s", sync1.Code, sync1.Body.String())
	}
	var res1 struct {
		Fetched    int                         `json:"fetched"`
		Imported   int                         `json:"imported"`
		Duplicates int                         `json:"duplicates"`
		Proposals  []connectors.StudioProposal `json:"proposals"`
		Status     connectors.GoogleStatusView `json:"status"`
	}
	_ = json.Unmarshal(sync1.Body.Bytes(), &res1)
	if res1.Fetched != 1 || res1.Imported != 1 || res1.Duplicates != 0 || len(res1.Proposals) != 1 || res1.Status.Email != "user@gmail.example" {
		t.Fatalf("unexpected sync1 response: %+v", res1)
	}

	sync2 := doReq(http.MethodPost, "/v1/connectors/google/sync", map[string]any{}, true)
	if sync2.Code != http.StatusOK {
		t.Fatalf("sync2 got %d: %s", sync2.Code, sync2.Body.String())
	}
	var res2 struct {
		Imported   int `json:"imported"`
		Duplicates int `json:"duplicates"`
	}
	_ = json.Unmarshal(sync2.Body.Bytes(), &res2)
	if res2.Imported != 0 || res2.Duplicates != 1 {
		t.Fatalf("expected idempotent dedup on second sync, got %+v", res2)
	}

	// 6. Disconnect clears connected status.
	disc := doReq(http.MethodDelete, "/v1/connectors/google/connection", nil, true)
	if disc.Code != http.StatusOK {
		t.Fatalf("disconnect got %d: %s", disc.Code, disc.Body.String())
	}
	var stAfter connectors.GoogleStatusView
	_ = json.Unmarshal(disc.Body.Bytes(), &stAfter)
	if stAfter.Connected {
		t.Fatalf("expected connected=false after DELETE /connection")
	}
}
