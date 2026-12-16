package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type xHTTPWorkspace struct {
	workspace.API
	mgr *connectors.XManager
}

func (w xHTTPWorkspace) XManager() *connectors.XManager { return w.mgr }

type xHTTPStore struct {
	stubGoogleSources
	records []connectors.Record
	query   workspace.ChannelSourceQuery
}

func (s *xHTTPStore) ExistingExternalIDs(context.Context, memory.Scope, string, []string) (map[string]bool, error) {
	return nil, nil
}
func (s *xHTTPStore) IngestConnectorRecord(ctx context.Context, sc memory.Scope, c string, r connectors.Record) (memory.IngestResult, error) {
	if c != "x" || !sc.IsOwner {
		return memory.IngestResult{}, memory.ErrForbidden
	}
	s.records = append(s.records, r)
	return s.Ingest(ctx, sc, memory.IngestRequest{Connector: c, ExternalID: r.ID})
}
func (s *xHTTPStore) ListChannelSources(_ context.Context, _ memory.Scope, q workspace.ChannelSourceQuery) (workspace.ChannelSourcePage, error) {
	s.query = q
	return workspace.ChannelSourcePage{Total: len(s.records)}, nil
}

type xHTTPTransport struct{ calls int }

func (x *xHTTPTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	x.calls++
	var body string
	switch r.URL.Path {
	case "/2/oauth2/token":
		body = `{"access_token":"confidential-access","refresh_token":"secret-refresh","expires_in":3600}`
	case "/2/users/me":
		body = `{"data":{"id":"7","username":"alice"}}`
	case "/2/users/7/bookmarks":
		body = `{"data":[{"id":"80","author_id":"8","text":"bookmark"}]}`
	case "/2/users":
		body = `{"data":[{"id":"8","username":"other","name":"Other"}]}`
	default:
		return nil, memory.ErrInvalid
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestXOAuthRequiresStateCookieAndSyncPreservesRole(t *testing.T) {
	t.Setenv("PCAS_X_CLIENT_ID", "")
	t.Setenv("PCAS_X_CLIENT_SECRET", "")
	t.Setenv("PCAS_X_BEARER_TOKEN", "")
	m := connectors.NewXManager(filepath.Join(t.TempDir(), "state.json"))
	tr := &xHTTPTransport{}
	m.HTTP = &http.Client{Transport: tr}
	store := &xHTTPStore{}
	scope := memory.Scope{OwnerID: memory.NewID(), PrincipalID: "owner", IsOwner: true}
	authn := &scopedAuth{scope}
	mux := New(store, nil, authn, nil, slog.Default(), Options{Workspace: xHTTPWorkspace{mgr: m}, PublicURL: "https://pcas.test"})
	request := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/v1/connectors/x/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer owner")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		for _, private := range []string{"private-secret", "confidential-access", "secret-refresh"} {
			if strings.Contains(w.Body.String(), private) {
				t.Fatal("private credential in response")
			}
		}
		return w
	}
	authn.scope.IsOwner = false
	if w := request("GET", "status", "", nil); w.Code != 403 {
		t.Fatal(w.Code)
	}
	authn.scope.IsOwner = true
	if w := request("PUT", "config", `{"clientId":"id","clientSecret":"private-secret","syncPosts":false,"syncLikes":false,"autoSync":true,"syncIntervalMinutes":360}`, nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"autoSync":true`) || !strings.Contains(w.Body.String(), `"syncIntervalMinutes":360`) {
		t.Fatal(w.Body)
	}
	w := request("POST", "auth-url", "", nil)
	var auth struct{ AuthURL, RedirectURI string }
	if err := json.Unmarshal(w.Body.Bytes(), &auth); err != nil || auth.RedirectURI != "https://pcas.test"+xCallback {
		t.Fatal(auth, err)
	}
	u, err := url.Parse(auth.AuthURL)
	if err != nil {
		t.Fatal(err)
	}
	ck := w.Result().Cookies()[0]
	if !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteLaxMode || ck.Value != u.Query().Get("state") {
		t.Fatal("missing state binding")
	}
	path := "callback?code=test&state=" + ck.Value
	for _, bad := range []*http.Cookie{nil, {Name: xStateCookie, Value: "wrong"}} {
		if w = request("GET", path, "", bad); !strings.Contains(w.Header().Get("Location"), "invalid_state") || tr.calls != 0 {
			t.Fatal("invalid state accepted")
		}
	}
	if w = request("GET", path, "", ck); w.Header().Get("Location") != "/inputs?x=connected" {
		t.Fatal(w.Header())
	}
	if w = request("POST", "test", `{"account":"7"}`, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "alice") {
		t.Fatal(w.Body)
	}
	if w = request("POST", "sync", "", nil); w.Code != 200 || len(store.records) != 1 || store.records[0].Role != "x_reference" {
		t.Fatal(w.Body, store.records)
	}
	if w = request("GET", "sync-progress", "", nil); !strings.Contains(w.Body.String(), `"imported":1`) {
		t.Fatal(w.Body)
	}
	if w = request("GET", "items?q=book&limit=12&account=alice&cursor=next", "", nil); w.Code != 200 || store.query != (workspace.ChannelSourceQuery{Connector: "x", Q: "book", Limit: 12, Account: "alice", Cursor: "next"}) {
		t.Fatal(store.query)
	}
	if w = request("DELETE", "connection", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"configured":false`) {
		t.Fatal(w.Body)
	}
}
