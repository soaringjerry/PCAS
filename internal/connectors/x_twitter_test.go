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
		if path == "/2/users" {
			if r.URL.Query().Get("ids") != "8" {
				t.Errorf("unexpected user lookup %s", r.URL.RawQuery)
			}
			return xResponse(200, `{"data":[{"id":"8","username":"other","name":"Author"}]}`)
		}
		q := r.URL.Query()
		if q.Get("tweet.fields") == "" {
			t.Error("missing tweet.fields")
		}
		if q.Has("user.fields") || strings.Contains(q.Get("expansions"), "author_id") {
			t.Errorf("unexpected user expansion on %s: %s", path, r.URL.RawQuery)
		}
		if path == "/2/users/7/tweets" {
			if q.Get("expansions") == "" || q.Get("media.fields") == "" {
				t.Error("missing post expansions", q)
			}
			switch calls[path] {
			case 1:
				return xResponse(200, `{"data":[{"id":"9","author_id":"7","conversation_id":"2","text":"short","created_at":"2026-12-01T00:00:00Z","note_tweet":{"text":"long text https://t.co/Q","entities":{"urls":[{"url":"https://t.co/Q","expanded_url":"https://example.com/long"}]}},"attachments":{"media_keys":["pic"]},"referenced_tweets":[{"type":"replied_to","id":"2"}]}],"includes":{"media":[{"media_key":"pic","alt_text":"sunset","type":"photo"}],"tweets":[{"id":"2","author_id":"8","text":"parent"}]},"meta":{"next_token":"pg2"}}`)
			case 2:
				if q.Get("pagination_token") != "pg2" {
					t.Error("no page token")
				}
				return xResponse(200, `{"data":[{"id":"8","author_id":"7","referenced_tweets":[{"type":"retweeted","id":"4"}]}],"includes":{"tweets":[{"id":"4","author_id":"8","text":"original"}]}}`)
			default:
				if q.Get("since_id") != "9" {
					t.Error("wrong cursor", q)
				}
				return xResponse(200, `{"data":[]}`)
			}
		}
		if q.Has("since_id") || q.Has("pagination_token") || q.Has("expansions") || q.Has("media.fields") {
			t.Errorf("unexpected reaction query on %s: %s", path, r.URL.RawQuery)
		}
		return xResponse(200, `{"data":[{"id":"4","author_id":"8","text":"original"},{"id":"3"},{"id":"2"},{"id":"1"}],"meta":{"next_token":"should-stop"}}`)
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
	if _, err = m.Sync(t.Context(), scope, s, "", "", 0); err != nil || calls["/2/users/7/tweets"] != 3 || calls["/2/users/7/bookmarks"] != 1 || calls["/2/users/7/liked_tweets"] != 1 || calls["/2/users"] != 1 {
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

func TestXReactionsProbeWithoutExpansionsHydrateNewOnlyAndCacheAuthors(t *testing.T) {
	scope := memory.Scope{OwnerID: memory.NewID(), IsOwner: true, PrincipalID: "owner"}
	id := string(scope.OwnerID)
	phase := 1
	var reqs []string
	m := xTestManager(t, func(r *http.Request) *http.Response {
		path := r.URL.Path
		q := r.URL.Query()
		reqs = append(reqs, path+"?"+r.URL.RawQuery)
		switch path {
		case "/2/users/me":
			return xResponse(200, `{"data":{"id":"7","username":"me"}}`)
		case "/2/users/7/bookmarks":
			if q.Has("expansions") || q.Has("user.fields") || q.Has("media.fields") {
				t.Errorf("bookmark probe requested expansions: %s", r.URL.RawQuery)
			}
			switch phase {
			case 1:
				return xResponse(200, `{"data":[{"id":"b2","author_id":"8","text":"old bookmark 2"},{"id":"b1","author_id":"8","text":"old bookmark 1"}]}`)
			case 2:
				if q.Get("max_results") != "1" {
					t.Errorf("expected idle bookmark probe max_results=1, got %s", q.Get("max_results"))
				}
				return xResponse(200, `{"data":[{"id":"b2","author_id":"8","text":"old bookmark 2"}],"meta":{"next_token":"more-b"}}`)
			default:
				if q.Get("pagination_token") == "" {
					if q.Get("max_results") != "1" {
						t.Errorf("expected bookmark head probe max_results=1, got %s", q.Get("max_results"))
					}
					return xResponse(200, `{"data":[{"id":"b3","author_id":"10","text":"new quoted bookmark","attachments":{"media_keys":["m1"]},"referenced_tweets":[{"type":"quoted","id":"q1"}]}],"meta":{"next_token":"b-pg2"}}`)
				}
				if q.Get("max_results") != "5" {
					t.Errorf("expected bookmark escalation max_results=5, got %s", q.Get("max_results"))
				}
				return xResponse(200, `{"data":[{"id":"b2","author_id":"8","text":"old bookmark 2"},{"id":"b1","author_id":"8","text":"old bookmark 1"}]}`)
			}
		case "/2/users/7/liked_tweets":
			if q.Has("expansions") || q.Has("user.fields") || q.Has("media.fields") {
				t.Errorf("like probe requested expansions: %s", r.URL.RawQuery)
			}
			switch phase {
			case 1:
				return xResponse(200, `{"data":[{"id":"l3","author_id":"8","text":"old like 3"},{"id":"l2","author_id":"8","text":"old like 2"},{"id":"l1","author_id":"8","text":"old like 1"}]}`)
			case 2:
				if q.Get("max_results") != "5" {
					t.Errorf("expected idle like probe max_results=5, got %s", q.Get("max_results"))
				}
				return xResponse(200, `{"data":[{"id":"l3","author_id":"8","text":"old like 3"},{"id":"l2","author_id":"8","text":"old like 2"},{"id":"l1","author_id":"8","text":"old like 1"}],"meta":{"next_token":"more-l"}}`)
			default:
				if q.Get("max_results") != "5" {
					t.Errorf("expected incremental like probe max_results=5, got %s", q.Get("max_results"))
				}
				return xResponse(200, `{"data":[{"id":"l4","author_id":"8","text":"new plain like"},{"id":"l3","author_id":"8","text":"old like 3"},{"id":"l2","author_id":"8","text":"old like 2"},{"id":"l1","author_id":"8","text":"old like 1"}],"meta":{"next_token":"should-not-page"}}`)
			}
		case "/2/tweets":
			if q.Get("ids") != "b3" {
				t.Errorf("expected only tweet with refs/media hydrated, got %s", q.Get("ids"))
			}
			if q.Has("user.fields") || strings.Contains(q.Get("expansions"), "author_id") {
				t.Errorf("hydrate requested user expansion: %s", r.URL.RawQuery)
			}
			return xResponse(200, `{"data":[{"id":"b3","author_id":"10","text":"new quoted bookmark","attachments":{"media_keys":["m1"]},"referenced_tweets":[{"type":"quoted","id":"q1"}]}],"includes":{"tweets":[{"id":"q1","author_id":"11","text":"quoted body"}],"media":[{"media_key":"m1","type":"photo","url":"https://img.example/1.jpg","alt_text":"diagram"}]}}`)
		case "/2/users":
			switch q.Get("ids") {
			case "8":
				return xResponse(200, `{"data":[{"id":"8","username":"cached_author","name":"Cached"}]}`)
			case "10,11":
				return xResponse(200, `{"data":[{"id":"10","username":"new_author","name":"New"},{"id":"11","username":"quoted_author","name":"Quoted"}]}`)
			default:
				t.Errorf("unexpected /2/users lookup: %s", q.Get("ids"))
				return xResponse(500, "")
			}
		}
		t.Errorf("unexpected path %s", path)
		return xResponse(500, "")
	})
	no := false
	if err := m.SaveConfig(t.Context(), id, XConfigInput{AccessToken: "tok", SyncPosts: &no}); err != nil {
		t.Fatal(err)
	}
	store := &xRecords{known: map[string]bool{}}
	syncAndRemember := func() XProgress {
		t.Helper()
		before := len(store.rows)
		p, err := m.Sync(t.Context(), scope, store, "", "all", 0)
		if err != nil || p.Failed != 0 || p.Deferred != 0 {
			t.Fatalf("phase %d: %+v %v", phase, p, err)
		}
		for _, r := range store.rows[before:] {
			store.known[r.ID] = true
		}
		return p
	}

	// Phase 1: initial sync establishes BookmarkHead="b2", LikeHead="l3", and caches author 8.
	if p := syncAndRemember(); p.Imported != 5 {
		t.Fatalf("phase 1: %+v", p)
	}

	// Phase 2: idle sync makes 1 bookmark probe (max_results=1), 1 like probe (max_results=5),
	// zero /2/tweets calls, and zero /2/users calls.
	phase = 2
	reqs = nil
	if p := syncAndRemember(); p.Imported != 0 || p.Duplicates != 2 {
		t.Fatalf("phase 2: %+v", p)
	}
	if len(reqs) != 2 {
		t.Fatalf("expected exactly 2 idle probe requests, got %d: %v", len(reqs), reqs)
	}

	// Phase 3: 1 new bookmark with quote+media (authors 10, 11) + 1 plain new like (cached author 8).
	phase = 3
	reqs = nil
	if p := syncAndRemember(); p.Imported != 2 {
		t.Fatalf("phase 3: %+v", p)
	}
	tweetCalls, userCalls := 0, 0
	for _, r := range reqs {
		if strings.HasPrefix(r, "/2/tweets?") {
			tweetCalls++
		}
		if strings.HasPrefix(r, "/2/users?") {
			userCalls++
		}
	}
	if tweetCalls != 1 || userCalls != 1 {
		t.Fatalf("expected 1 /2/tweets and 1 /2/users call, got tweets=%d users=%d reqs=%v", tweetCalls, userCalls, reqs)
	}
	newBookmark := store.rows[len(store.rows)-2]
	newLike := store.rows[len(store.rows)-1]
	for _, want := range []string{"@new_author (New)", "quoted body", "@quoted_author (Quoted)", "diagram"} {
		if !strings.Contains(newBookmark.Text, want) {
			t.Fatalf("hydrated bookmark missing %q: %s", want, newBookmark.Text)
		}
	}
	if !strings.Contains(newLike.Text, "@cached_author (Cached)") {
		t.Fatalf("cached author missing on plain like: %s", newLike.Text)
	}
}

func TestXAutoSyncDefaultsOffAndRespectsIntervalAndLegacyState(t *testing.T) {
	scope := memory.Scope{OwnerID: memory.NewID(), IsOwner: true, PrincipalID: "owner"}
	id := string(scope.OwnerID)
	failNext := false
	m := xTestManager(t, func(r *http.Request) *http.Response {
		if r.URL.Path == "/2/users/me" {
			return xResponse(200, `{"data":{"id":"7","username":"me"}}`)
		}
		if failNext {
			return xResponse(500, "")
		}
		return xResponse(200, `{"data":[]}`)
	})

	// Legacy state file without autoSync or syncIntervalMinutes loads safely with autoSync=false, interval=1440.
	legacy := `{"` + id + `":{"syncPosts":true,"syncBookmarks":true,"syncLikes":true,"maxResults":100,"Accounts":{"7":{"userId":"7","username":"me","mode":"oauth","Token":{"access_token":"tok","expires":"2099-01-01T00:00:00Z"}}}}}`
	if err := os.WriteFile(m.Path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	st, err := m.Status(id, "")
	if err != nil || st.AutoSync || st.SyncIntervalMinutes != DefaultXSyncIntervalMinutes || !st.Accounts[0].NextSyncAt.IsZero() {
		t.Fatalf("unexpected legacy status: %+v %v", st, err)
	}
	due, err := m.DueAutoSync(time.Now().UTC())
	if err != nil || len(due) != 0 {
		t.Fatalf("expected no due sync when autoSync disabled, got %+v %v", due, err)
	}

	// Reject out-of-range sync intervals.
	if err = m.SaveConfig(t.Context(), id, XConfigInput{SyncIntervalMinutes: 30}); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for 30m interval, got %v", err)
	}

	// Enable auto-sync with 6-hour interval.
	yes := true
	if err = m.SaveConfig(t.Context(), id, XConfigInput{AutoSync: &yes, SyncIntervalMinutes: 360}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	due, err = m.DueAutoSync(now)
	if err != nil || len(due) != 1 || due[0].OwnerID != id || due[0].AccountID != "7" {
		t.Fatalf("expected account due before first sync, got %+v %v", due, err)
	}

	// Successful sync defers next auto-sync by the configured interval.
	if p, err := m.Sync(t.Context(), scope, &xRecords{}, "7", "posts", 0); err != nil || p.Failed != 0 {
		t.Fatalf("sync failed: %+v %v", p, err)
	}
	st, err = m.Status(id, "")
	if err != nil || !st.AutoSync || st.SyncIntervalMinutes != 360 || st.Accounts[0].NextSyncAt.IsZero() {
		t.Fatalf("unexpected enabled status: %+v %v", st, err)
	}
	if due, _ = m.DueAutoSync(time.Now().UTC().Add(3 * time.Hour)); len(due) != 0 {
		t.Fatalf("account should not be due at +3h: %+v", due)
	}
	if due, _ = m.DueAutoSync(time.Now().UTC().Add(7 * time.Hour)); len(due) != 1 {
		t.Fatalf("account should be due at +7h: %+v", due)
	}

	// A failed attempt backs off for 1 hour rather than retrying immediately.
	o, err := m.owner(id)
	if err != nil {
		t.Fatal(err)
	}
	o.Accounts["7"].LastSyncAt = time.Now().UTC().Add(-8 * time.Hour)
	if err = m.save(id, o); err != nil {
		t.Fatal(err)
	}
	failNext = true
	if p, err := m.Sync(t.Context(), scope, &xRecords{}, "7", "posts", 0); err != nil || p.Failed != 1 {
		t.Fatalf("expected 1 failed stream: %+v %v", p, err)
	}
	if due, _ = m.DueAutoSync(time.Now().UTC().Add(15 * time.Minute)); len(due) != 0 {
		t.Fatalf("failed attempt should back off for 1h: %+v", due)
	}
	if due, _ = m.DueAutoSync(time.Now().UTC().Add(65 * time.Minute)); len(due) != 1 {
		t.Fatalf("failed attempt should retry after 1h: %+v", due)
	}
}
