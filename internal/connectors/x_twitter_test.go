package connectors

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

type xTransport func(*http.Request) *http.Response

func (f xTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }
func xResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}
func xTestManager(t *testing.T, fn xTransport) *XManager {
	t.Helper()
	for _, k := range []string{"PCAS_X_CLIENT_ID", "PCAS_X_CLIENT_SECRET", "PCAS_X_BEARER_TOKEN"} {
		t.Setenv(k, "")
	}
	t.Setenv("PCAS_X_OAUTH_FILE", filepath.Join(t.TempDir(), "x-oauth.json"))
	m := NewXManager("")
	m.HTTP = &http.Client{Transport: fn}
	return m
}

func TestXPKCEAndRotatingGrantPersistBeforeUse(t *testing.T) {
	for _, secret := range []string{"", "private-secret"} {
		t.Run("secret="+strconv.FormatBool(secret != ""), func(t *testing.T) {
			ctx := t.Context()
			var challenge string
			var m *XManager
			entered, release := make(chan struct{}), make(chan struct{})
			m = xTestManager(t, func(r *http.Request) *http.Response {
				switch r.URL.Path {
				case "/2/oauth2/token":
					if err := r.ParseForm(); err != nil {
						t.Error(err)
					}
					id, password, ok := r.BasicAuth()
					if secret != "" && (!ok || id != "client" || password != secret || r.Form.Has("client_id")) || secret == "" && (ok || r.Form.Get("client_id") != "client") {
						t.Error("wrong client authentication")
					}
					if r.Form.Get("grant_type") == "authorization_code" {
						hash := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
						if challenge != base64.RawURLEncoding.EncodeToString(hash[:]) || r.Form.Get("code") != "ok" {
							t.Error("invalid verifier")
						}
						return xResponse(200, `{"access_token":"first","refresh_token":"rotate-once","expires_in":1}`)
					}
					if r.Form.Get("refresh_token") != "rotate-once" {
						t.Error("wrong rotating grant")
					}
					close(entered)
					<-release
					return xResponse(200, `{"access_token":"second","refresh_token":"new-grant","expires_in":3600}`)
				case "/2/users/me":
					if r.Header.Get("Authorization") == "Bearer second" {
						raw, err := os.ReadFile(m.Path)
						if err != nil || !strings.Contains(string(raw), "new-grant") || strings.Contains(string(raw), "rotate-once") {
							t.Error("grant not rotated before use")
						}
					}
					return xResponse(200, `{"data":{"id":"7","username":"alice"}}`)
				}
				t.Errorf("unexpected endpoint %s", r.URL.Path)
				return xResponse(500, "")
			})
			if err := m.SaveConfig(ctx, "owner", XConfigInput{ClientID: "client", ClientSecret: secret}); err != nil {
				t.Fatal(err)
			}
			auth, state, err := m.BeginAuth("owner", "https://pcas.test/callback")
			if err != nil {
				t.Fatal(err)
			}
			uri, err := url.Parse(auth)
			if err != nil {
				t.Fatal(err)
			}
			q := uri.Query()
			challenge = q.Get("code_challenge")
			if uri.Host != "x.com" || q.Get("code_challenge_method") != "S256" || q.Get("scope") != xScopes || q.Get("state") != state || challenge == "" {
				t.Fatal("incorrect consent URL")
			}
			if err = m.CompleteAuth(ctx, state, "ok"); err != nil {
				t.Fatal(err)
			}
			if err = m.CompleteAuth(ctx, state, "ok"); err == nil {
				t.Fatal("state replay")
			}
			done := make(chan error, 1)
			go func() { _, err := m.Probe(ctx, "owner", "7"); done <- err }()
			select {
			case <-entered:
			case err := <-done:
				t.Fatalf("missing refresh %v", err)
			case <-time.After(3 * time.Second):
				t.Fatal("timeout")
			}
			_, err = m.Probe(ctx, "owner", "7")
			close(release)
			if !errors.Is(err, ErrXBusy) {
				t.Error("did not fence parallel refresh")
			}
			if err = <-done; err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(m.Path)
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatal("wrong credential permissions")
			}
			v, err := m.Status("owner", "")
			b, _ := json.Marshal(v)
			if err != nil || !v.Connected || strings.Contains(string(b), "new-grant") || strings.Contains(string(b), "second") || strings.Contains(string(b), "private-secret") {
				t.Fatal("unsafe status")
			}
		})
	}
}

type xRecords struct {
	known map[string]bool
	rows  []Record
	fail  bool
}

func (s *xRecords) ExistingExternalIDs(_ context.Context, _ memory.Scope, connector string, _ []string) (map[string]bool, error) {
	if connector != "x" {
		return nil, errors.New("wrong connector")
	}
	return s.known, nil
}
func (s *xRecords) IngestConnectorRecord(_ context.Context, _ memory.Scope, connector string, r Record) (memory.IngestResult, error) {
	if connector != "x" || s.fail {
		return memory.IngestResult{}, errors.New("ingest failed")
	}
	s.rows = append(s.rows, r)
	return memory.IngestResult{}, nil
}

func TestXSyncSeparatesReferencesExpandsContextAndStopsAtOverlap(t *testing.T) {
	scope := memory.Scope{OwnerID: memory.NewID(), IsOwner: true, PrincipalID: "owner"}
	calls := map[string]int{}
	m := xTestManager(t, func(r *http.Request) *http.Response {
		path := r.URL.Path
		calls[path]++
		if r.Header.Get("Authorization") != "Bearer direct" {
			t.Error("missing token")
		}
		if path == "/2/users/me" {
			return xResponse(200, `{"data":{"id":"7","username":"me"}}`)
		}
		q := r.URL.Query()
		for _, k := range []string{"tweet.fields", "expansions", "user.fields", "media.fields"} {
			if q.Get(k) == "" {
				t.Error("missing expansion", k)
			}
		}
		if path == "/2/users/7/tweets" {
			switch calls[path] {
			case 1:
				return xResponse(200, `{"data":[{"id":"9","author_id":"7","conversation_id":"2","text":"short","created_at":"2026-12-01T00:00:00Z","note_tweet":{"text":"long text https://t.co/Q","entities":{"urls":[{"url":"https://t.co/Q","expanded_url":"https://example.com/long"}]}},"attachments":{"media_keys":["pic"]},"referenced_tweets":[{"type":"replied_to","id":"2"}]}],"includes":{"media":[{"media_key":"pic","alt_text":"sunset","type":"photo"}],"users":[{"id":"8","username":"other","name":"Author"}],"tweets":[{"id":"2","author_id":"8","text":"parent"}]},"meta":{"next_token":"pg2"}}`)
			case 2:
				if q.Get("pagination_token") != "pg2" {
					t.Error("no page token")
				}
				return xResponse(200, `{"data":[{"id":"8","author_id":"7","referenced_tweets":[{"type":"retweeted","id":"4"}]}],"includes":{"tweets":[{"id":"4","author_id":"8","text":"original"}],"users":[{"id":"8","username":"other","name":"Author"}]}}`)
			default:
				if q.Get("since_id") != "9" {
					t.Error("wrong cursor", q)
				}
				return xResponse(200, `{"data":[]}`)
			}
		}
		if q.Has("since_id") || q.Has("pagination_token") {
			t.Error("overlap stop missing")
		}
		return xResponse(200, `{"data":[{"id":"4","author_id":"8","text":"original"},{"id":"3"},{"id":"2"},{"id":"1"}],"includes":{"users":[{"id":"8","username":"other","name":"Author"}]},"meta":{"next_token":"should-stop"}}`)
	})
	no := false
	id := string(scope.OwnerID)
	if err := m.SaveConfig(t.Context(), id, XConfigInput{AccessToken: "direct"}); err != nil {
		t.Fatal(err)
	}
	s := &xRecords{known: map[string]bool{}}
	for _, prefix := range []string{"x:like:7:", "x:bookmark:7:"} {
		for _, key := range []string{"1", "2", "3"} {
			s.known[prefix+key] = true
		}
	}
	p, err := m.Sync(t.Context(), scope, s, "", "all", 0)
	if err != nil || p.Listed != 10 || p.Imported != 5 || p.Duplicates != 6 || p.Failed != 0 {
		t.Fatalf("%+v %v", p, err)
	}
	for i, key := range []string{"x:reference:7:2", "x:post:9", "x:retweet:7:8", "x:bookmark:7:4", "x:like:7:4"} {
		r := s.rows[i]
		if r.ID != key || r.Branch != "me" {
			t.Fatal(r)
		}
		if strings.TrimSpace(r.EpisodeTitle) == "" || r.EpisodeTitle != r.Title {
			t.Fatalf("%s: episode title %q, record title %q", key, r.EpisodeTitle, r.Title)
		}
		if i == 0 {
			if r.Role != "x_reference" || !strings.Contains(r.Text, "parent") || r.ConversationID != "x-conv:2" {
				t.Fatal(r)
			}
		} else if i == 1 {
			if strings.Contains(r.Text, "parent") || r.Role != "user" || r.ConversationID != "x-conv:2" || r.ExpressedAt == nil || r.ParentID != "2" || !strings.HasPrefix(r.Title, "X 推文 (@me):") {
				t.Fatal(r)
			}
			for _, part := range []string{"long text https://example.com/long", "sunset", "@other", "https://x.com/i/status/2"} {
				if !strings.Contains(r.Text, part) {
					t.Fatal(r)
				}
			}
		} else if r.Role != "x_reference" || !strings.Contains(r.Text, "原作者 @other (Author)") || !strings.Contains(r.Text, "original") {
			t.Fatal(r)
		}
	}
	if err = m.SaveConfig(t.Context(), id, XConfigInput{SyncBookmarks: &no, SyncLikes: &no}); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Sync(t.Context(), scope, s, "", "", 0); err != nil || calls["/2/users/7/tweets"] != 3 || calls["/2/users/7/bookmarks"] != 1 || calls["/2/users/7/liked_tweets"] != 1 {
		t.Fatal(calls, err)
	}
}

func TestXAppTokenAndEndpointCooldownSurviveRestart(t *testing.T) {
	scope := memory.Scope{OwnerID: memory.NewID(), IsOwner: true, PrincipalID: "owner"}
	id := string(scope.OwnerID)
	calls := 0
	m := xTestManager(t, func(r *http.Request) *http.Response {
		switch r.URL.Path {
		case "/2/users/me":
			return xResponse(403, "")
		case "/2/users/by/username/alice":
			return xResponse(200, `{"data":{"username":"alice","id":"42"}}`)
		case "/2/users/42/tweets":
			calls++
			res := xResponse(429, "")
			res.Header.Set("X-Rate-Limit-Reset", strconv.FormatInt(time.Now().Unix()+3600, 10))
			return res
		default:
			t.Errorf("app-only request to %s", r.URL.Path)
			return xResponse(500, "")
		}
	})
	t.Setenv("PCAS_X_BEARER_TOKEN", "app-only")
	if err := m.SaveConfig(t.Context(), id, XConfigInput{Username: "@alice"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		p, err := m.Sync(t.Context(), scope, &xRecords{}, "", "all", 0)
		if err != nil || p.Deferred != 1 {
			t.Fatal(p, err)
		}
		n := NewXManager(m.Path)
		n.HTTP = m.HTTP
		m = n
	}
	v, err := m.Status(id, "")
	if err != nil || calls != 1 || len(v.Accounts) != 1 || v.Accounts[0].Mode != "app" || !slices.Equal(v.Accounts[0].Streams, []string{"posts"}) || v.Accounts[0].RateLimitedUntil["posts"].Before(time.Now()) {
		t.Fatal(v, calls, err)
	}
	other, _ := m.Status("other", "")
	if other.Connected {
		t.Fatal("account leaked")
	}
	if err = m.Disconnect(id, "42"); err != nil {
		t.Fatal(err)
	}
	v, _ = m.Status(id, "")
	if v.Connected {
		t.Fatal(v)
	}
}

func TestXTimelineResumesAfterIngestFailureAndPartialPage(t *testing.T) {
	scope := memory.Scope{OwnerID: memory.NewID(), PrincipalID: "owner", IsOwner: true}
	calls := 0
	m := xTestManager(t, func(r *http.Request) *http.Response {
		if r.URL.Path == "/2/users/me" {
			return xResponse(200, `{"data":{"id":"7","username":"me"}}`)
		}
		q := r.URL.Query()
		calls++
		switch calls {
		case 1:
			return xResponse(200, `{"data":[{"id":"7","author_id":"7"}]}`)
		case 2, 3:
			if q.Get("since_id") != "7" || q.Has("until_id") {
				t.Error(q)
			}
			return xResponse(200, `{"data":[{"id":"9","author_id":"7"},{"id":"8","author_id":"7"}]}`)
		case 4:
			if q.Get("since_id") != "7" || q.Get("until_id") != "9" {
				t.Error(q)
			}
			return xResponse(200, `{"data":[{"id":"8","author_id":"7"}]}`)
		case 5:
			if q.Get("since_id") != "9" || q.Has("until_id") {
				t.Error(q)
			}
			resp := xResponse(200, `{"data":[]}`)
			resp.Header.Set("X-Rate-Limit-Remaining", "0")
			return resp
		default:
			t.Error("retried during cooldown")
			return xResponse(500, "")
		}
	})
	id := string(scope.OwnerID)
	if err := m.SaveConfig(t.Context(), id, XConfigInput{BearerToken: "user", MaxResults: 1}); err != nil {
		t.Fatal(err)
	}
	s := &xRecords{}
	for i := 1; i <= 6; i++ {
		s.fail = i == 2
		p, err := m.Sync(t.Context(), scope, s, "", "posts", 0)
		if err != nil || (p.Failed > 0) != s.fail || (p.Deferred > 0) != (i == 6) {
			t.Fatalf("%d %+v %v", i, p, err)
		}
	}
	if len(s.rows) != 3 || s.rows[2].ID != "x:post:8" || calls != 5 {
		t.Fatal(s.rows, calls)
	}
}

func TestXMultipleAccountsKeepSeparateTokensOnDisconnect(t *testing.T) {
	m := xTestManager(t, func(r *http.Request) *http.Response {
		switch r.Header.Get("Authorization") {
		case "Bearer one":
			return xResponse(200, `{"data":{"username":"first","id":"1"}}`)
		case "Bearer two":
			return xResponse(200, `{"data":{"username":"second","id":"2"}}`)
		}
		return xResponse(401, "")
	})
	for _, token := range []string{"one", "two"} {
		if err := m.SaveConfig(t.Context(), "a", XConfigInput{AccessToken: token}); err != nil {
			t.Fatal(err)
		}
	}
	v, err := m.Status("a", "")
	if err != nil || len(v.Accounts) != 2 || !v.SyncPosts || !v.SyncLikes || !v.SyncBookmarks {
		t.Fatal(v, err)
	}
	if err = m.Disconnect("a", "1"); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Probe(t.Context(), "a", "1"); !errors.Is(err, ErrXDisconnected) {
		t.Fatal(err)
	}
	if a, err := m.Probe(t.Context(), "a", "2"); err != nil || a.Username != "second" {
		t.Fatal(a, err)
	}
}

func TestPublicTimelineAndQuotedWordsNeverBecomeOwnerStatements(t *testing.T) {
	var page xPage
	if err := json.Unmarshal([]byte(`{"data":[{"id":"3","author_id":"7","text":"My reply","referenced_tweets":[{"type":"quoted","id":"2"}]}],"includes":{"tweets":[{"id":"2","author_id":"8","text":"I promise tomorrow"}]}}`), &page); err != nil {
		t.Fatal(err)
	}
	a := &xAccount{XAccountSummary: XAccountSummary{Mode: "app", UserID: "7"}}
	if r := page.record(a, page.Data[0], "posts"); r.Role != "x_reference" || r.ID != "x:reference:7:3" {
		t.Fatal(r)
	}
	a.Mode = "oauth"
	if r := page.record(a, page.Data[0], "posts"); r.Role != "user" || strings.Contains(r.Text, "I promise") {
		t.Fatal(r)
	}
}

func TestXReactionsResumeAtPageAndWithinPageAcrossRestarts(t *testing.T) {
	scope := memory.Scope{OwnerID: memory.NewID(), IsOwner: true, PrincipalID: "owner"}
	id := string(scope.OwnerID)
	for _, stream := range []string{"bookmarks", "likes"} {
		calls := 0
		m := xTestManager(t, func(r *http.Request) *http.Response {
			if r.URL.Path == "/2/users/me" {
				return xResponse(200, `{"data":{"id":"7","username":"me"}}`)
			}
			calls++
			token := r.URL.Query().Get("pagination_token")
			switch calls {
			case 1, 2:
				if token != "" {
					t.Error(token)
				}
				return xResponse(200, `{"data":[{"id":"6"},{"id":"5"},{"id":"4"},{"id":"3"},{"id":"2"}],"meta":{"next_token":"tail"}}`)
			case 3:
				if token != "tail" {
					t.Error(token)
				}
				return xResponse(429, "")
			case 4:
				if token != "tail" {
					t.Error(token)
				}
				return xResponse(200, `{"data":[{"id":"1"}]}`)
			}
			if token != "" {
				t.Error(token)
			}
			return xResponse(200, `{"data":[]}`)
		})
		if err := m.SaveConfig(t.Context(), id, XConfigInput{AccessToken: "token"}); err != nil {
			t.Fatal(err)
		}
		store := &xRecords{}
		for i, limit := range []int{4, 3, 3, 3} {
			p, err := m.Sync(t.Context(), scope, store, "", stream, limit)
			if err != nil || p.Failed != 0 || (p.Deferred == 1) != (i == 1) {
				t.Fatal(p, err)
			}
			if i == 1 {
				o, err := m.owner(id)
				if err != nil {
					t.Fatal(err)
				}
				delete(o.Accounts["7"].RateLimitedUntil, stream)
				if err = m.save(id, o); err != nil {
					t.Fatal(err)
				}
			}
			n := NewXManager(m.Path)
			n.HTTP = m.HTTP
			m = n
		}
		if calls != 5 || len(store.rows) != 6 {
			t.Fatal(stream, calls, store.rows)
		}
		for i, r := range store.rows {
			if !strings.HasSuffix(r.ID, ":"+strconv.Itoa(6-i)) {
				t.Fatal(r)
			}
		}
	}
}
