package connectors

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

const (
	xScopes                     = "tweet.read users.read like.read bookmark.read offline.access"
	DefaultXSyncIntervalMinutes = 1440  // 24 hours
	MinXSyncIntervalMinutes     = 60    // 1 hour
	MaxXSyncIntervalMinutes     = 10080 // 7 days
	xUserCacheMaxEntries        = 2000
	xUserCacheTTL               = 30 * 24 * time.Hour
	xTweetFields                = "created_at,author_id,conversation_id,referenced_tweets,entities,note_tweet,attachments"
	xMediaFields                = "type,url,preview_image_url,alt_text"
	xPostExpansions             = "referenced_tweets.id,attachments.media_keys"
)

var (
	ErrXBusy         = errors.New("x_sync_running")
	ErrXDisconnected = errors.New("x_not_connected")
	ErrXCredentials  = errors.New("x_invalid_credentials")
	ErrXRateLimit    = errors.New("x_rate_limited")
	xHandle          = regexp.MustCompile(`^[A-Za-z0-9_]{1,15}$`)
)

type XPreferences struct {
	SyncPosts           bool `json:"syncPosts"`
	SyncBookmarks       bool `json:"syncBookmarks"`
	SyncLikes           bool `json:"syncLikes"`
	AutoSync            bool `json:"autoSync"`
	SyncIntervalMinutes int  `json:"syncIntervalMinutes"`
	MaxResults          int  `json:"maxResults"`
}

type XConfigInput struct {
	ClientID            string `json:"clientId"`
	ClientSecret        string `json:"clientSecret"`
	AccessToken         string `json:"accessToken"`
	BearerToken         string `json:"bearerToken"`
	Username            string `json:"username"`
	UseEnvToken         bool   `json:"useEnvToken"`
	SyncPosts           *bool  `json:"syncPosts"`
	SyncBookmarks       *bool  `json:"syncBookmarks"`
	SyncLikes           *bool  `json:"syncLikes"`
	AutoSync            *bool  `json:"autoSync"`
	SyncIntervalMinutes int    `json:"syncIntervalMinutes"`
	MaxResults          int    `json:"maxResults"`
}

type XAccountSummary struct {
	Streams          []string             `json:"streams"`
	UserID           string               `json:"userId"`
	Username         string               `json:"username"`
	Mode             string               `json:"mode"`
	LastSyncAt       time.Time            `json:"lastSyncAt,omitzero"`
	NextSyncAt       time.Time            `json:"nextSyncAt,omitzero"`
	Imported         int                  `json:"imported"`
	LastError        string               `json:"lastError,omitempty"`
	RateLimitedUntil map[string]time.Time `json:"rateLimitedUntil,omitempty"`
}

type XStatus struct {
	XPreferences
	Configured       bool              `json:"configured"`
	ClientConfigured bool              `json:"clientConfigured"`
	TokenConfigured  bool              `json:"tokenConfigured"`
	EnvToken         bool              `json:"envToken"`
	Connected        bool              `json:"connected"`
	RedirectURI      string            `json:"redirectUri"`
	Accounts         []XAccountSummary `json:"accounts"`
}

type xToken struct {
	Access  string    `json:"access_token"`
	Refresh string    `json:"refresh_token,omitempty"`
	Seconds int       `json:"expires_in,omitempty"`
	Expires time.Time `json:"expires,omitzero"`
	Scope   string    `json:"scope,omitempty"`
}

type xCachedUser struct {
	Username  string    `json:"username"`
	Name      string    `json:"name,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitzero"`
}

// The API can return a minimum page larger than the remaining allowance.
// Retry that page without counting committed rows as overlap.
type xCursor struct {
	Token       string
	Consumed    []string
	Overlap     int
	PendingHead string `json:"PendingHead,omitempty"`
}

type xAccount struct {
	XAccountSummary
	Token   xToken
	SinceID string
	// Resume a capped incremental window before committing its high-water mark.
	UntilID, Newest            string
	BookmarkCursor, LikeCursor xCursor
	BookmarkHead               string    `json:"BookmarkHead,omitempty"`
	LikeHead                   string    `json:"LikeHead,omitempty"`
	LastAttemptAt              time.Time `json:"LastAttemptAt,omitzero"`
}

type xOwner struct {
	XPreferences
	ClientID, ClientSecret string
	Accounts               map[string]*xAccount
	UserCache              map[string]xCachedUser `json:"userCache,omitempty"`
}

type XDueSync struct {
	OwnerID   string
	AccountID string
}

type xPending struct {
	owner, redirect, verifier, clientID string
	expires                             time.Time
}

type XProgress struct {
	Running    bool   `json:"running"`
	Account    string `json:"account,omitempty"`
	Stream     string `json:"stream,omitempty"`
	Listed     int    `json:"listed"`
	Imported   int    `json:"imported"`
	Duplicates int    `json:"duplicates"`
	Deferred   int    `json:"deferred"`
	Failed     int    `json:"failed"`
}

// XManager serializes changes per owner, including rotating refresh grants.
// File and progress reads never wait on network I/O.
type XManager struct {
	Path, BaseURL string
	HTTP          *http.Client
	mu            sync.Mutex
	pending       map[string]xPending
	progress      map[string]XProgress
	busy          map[string]bool
}

func NewXManager(path string) *XManager {
	if path == "" {
		path = strings.TrimSpace(os.Getenv("PCAS_X_OAUTH_FILE"))
	}
	if path == "" {
		path = "data/x-oauth.json"
	}
	return &XManager{
		Path: path, BaseURL: "https://api.x.com/2", HTTP: safeHTTPClient(20 * time.Second),
		pending: map[string]xPending{}, progress: map[string]XProgress{}, busy: map[string]bool{},
	}
}

func (m *XManager) readLocked() (map[string]*xOwner, error) {
	f := map[string]*xOwner{}
	b, err := os.ReadFile(m.Path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	if info, err := os.Lstat(m.Path); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return nil, errors.New("X credentials require a regular file with mode 0600")
	}
	if err = json.Unmarshal(b, &f); err != nil || f == nil {
		return nil, errors.New("invalid X state")
	}
	for _, o := range f {
		if o == nil || o.Accounts == nil || o.MaxResults < 1 || o.MaxResults > 1000 {
			return nil, errors.New("invalid X owner")
		}
		if o.SyncIntervalMinutes == 0 {
			o.SyncIntervalMinutes = DefaultXSyncIntervalMinutes
		}
		if o.SyncIntervalMinutes < MinXSyncIntervalMinutes || o.SyncIntervalMinutes > MaxXSyncIntervalMinutes {
			return nil, errors.New("invalid X owner")
		}
		if o.UserCache == nil {
			o.UserCache = map[string]xCachedUser{}
		}
		for _, a := range o.Accounts {
			if a == nil {
				return nil, errors.New("invalid X account")
			}
		}
	}
	return f, nil
}

func (m *XManager) owner(id string) (*xOwner, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := m.readLocked()
	if err != nil {
		return nil, err
	}
	if o := f[id]; o != nil {
		return o, nil
	}
	return &xOwner{
		XPreferences: XPreferences{
			SyncPosts:           true,
			SyncBookmarks:       true,
			SyncLikes:           true,
			AutoSync:            false,
			SyncIntervalMinutes: DefaultXSyncIntervalMinutes,
			MaxResults:          100,
		},
		Accounts:  map[string]*xAccount{},
		UserCache: map[string]xCachedUser{},
	}, nil
}

func (m *XManager) save(id string, o *xOwner) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := m.readLocked()
	if err != nil {
		return err
	}
	if o == nil {
		delete(f, id)
	} else {
		f[id] = o
	}
	dir := filepath.Dir(m.Path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".x-oauth-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err = tmp.Chmod(0600); err != nil {
		return err
	}
	if err = json.NewEncoder(tmp).Encode(f); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), m.Path)
}

func (m *XManager) acquire(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy[id] {
		return false
	}
	m.busy[id] = true
	return true
}
func (m *XManager) release(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.busy, id)
}

func (o *xOwner) credentials() (string, string) {
	if o.ClientID != "" {
		return o.ClientID, o.ClientSecret
	}
	return strings.TrimSpace(os.Getenv("PCAS_X_CLIENT_ID")), strings.TrimSpace(os.Getenv("PCAS_X_CLIENT_SECRET"))
}

func (o *xOwner) effectiveIntervalMinutes() int {
	if o.SyncIntervalMinutes < MinXSyncIntervalMinutes {
		return DefaultXSyncIntervalMinutes
	}
	if o.SyncIntervalMinutes > MaxXSyncIntervalMinutes {
		return MaxXSyncIntervalMinutes
	}
	return o.SyncIntervalMinutes
}

func (o *xOwner) accountHasEnabledStream(a *xAccount) bool {
	enabled := map[string]bool{"posts": o.SyncPosts, "likes": o.SyncLikes, "bookmarks": o.SyncBookmarks}
	for _, s := range a.availableStreams() {
		if enabled[s] {
			return true
		}
	}
	return false
}

func (o *xOwner) nextAutoSyncAt(a *xAccount, now time.Time) time.Time {
	if !o.AutoSync || !o.accountHasEnabledStream(a) {
		return time.Time{}
	}
	interval := time.Duration(o.effectiveIntervalMinutes()) * time.Minute
	var next time.Time
	if !a.LastSyncAt.IsZero() {
		next = a.LastSyncAt.Add(interval)
	}
	if a.LastAttemptAt.After(a.LastSyncAt) {
		retryAt := a.LastAttemptAt.Add(min(interval, time.Hour))
		if retryAt.After(next) {
			next = retryAt
		}
	}
	if next.IsZero() {
		return now.UTC()
	}
	return next.UTC()
}

func (o *xOwner) cacheUsers(users []xUser, now time.Time) {
	if len(users) == 0 {
		return
	}
	if o.UserCache == nil {
		o.UserCache = map[string]xCachedUser{}
	}
	for _, u := range users {
		if u.ID == "" || u.Username == "" {
			continue
		}
		o.UserCache[u.ID] = xCachedUser{Username: u.Username, Name: u.Name, UpdatedAt: now}
	}
	if len(o.UserCache) <= xUserCacheMaxEntries {
		return
	}
	type entry struct {
		id string
		at time.Time
	}
	all := make([]entry, 0, len(o.UserCache))
	for id, u := range o.UserCache {
		all = append(all, entry{id: id, at: u.UpdatedAt})
	}
	slices.SortFunc(all, func(a, b entry) int {
		if a.at.Before(b.at) {
			return -1
		}
		if a.at.After(b.at) {
			return 1
		}
		return strings.Compare(a.id, b.id)
	})
	for _, e := range all[:len(all)-xUserCacheMaxEntries] {
		delete(o.UserCache, e.id)
	}
}

func (m *XManager) Status(id, redirect string) (XStatus, error) {
	o, err := m.owner(id)
	if err != nil {
		return XStatus{}, err
	}
	client, _ := o.credentials()
	env := strings.TrimSpace(os.Getenv("PCAS_X_BEARER_TOKEN")) != ""
	now := time.Now().UTC()
	v := XStatus{
		XPreferences: o.XPreferences, ClientConfigured: client != "", TokenConfigured: env || len(o.Accounts) > 0,
		EnvToken: env, Connected: len(o.Accounts) > 0, RedirectURI: redirect, Accounts: []XAccountSummary{},
	}
	v.Configured = v.ClientConfigured || v.TokenConfigured
	for _, a := range o.Accounts {
		for k, until := range a.RateLimitedUntil {
			if !until.After(now) {
				delete(a.RateLimitedUntil, k)
			}
		}
		summary := a.XAccountSummary
		summary.Streams = a.availableStreams()
		summary.NextSyncAt = o.nextAutoSyncAt(a, now)
		v.Accounts = append(v.Accounts, summary)
	}
	slices.SortFunc(v.Accounts, func(a, b XAccountSummary) int { return strings.Compare(a.Username, b.Username) })
	return v, nil
}

func (m *XManager) SaveConfig(ctx context.Context, id string, in XConfigInput) error {
	if !m.acquire(id) {
		return ErrXBusy
	}
	defer m.release(id)
	o, err := m.owner(id)
	if err != nil {
		return err
	}
	if cid := strings.TrimSpace(in.ClientID); cid != "" && cid != o.ClientID {
		if old, _ := o.credentials(); old != cid {
			for _, a := range o.Accounts {
				if a.Mode == "oauth" {
					return ErrXCredentials
				}
			}
			o.ClientID, o.ClientSecret = cid, ""
		}
	}
	if secret := strings.TrimSpace(in.ClientSecret); secret != "" {
		o.ClientID, _ = o.credentials()
		if o.ClientID == "" {
			return ErrXCredentials
		}
		o.ClientSecret = secret
	}
	if in.SyncPosts != nil {
		o.SyncPosts = *in.SyncPosts
	}
	if in.SyncBookmarks != nil {
		o.SyncBookmarks = *in.SyncBookmarks
	}
	if in.SyncLikes != nil {
		o.SyncLikes = *in.SyncLikes
	}
	if in.AutoSync != nil {
		o.AutoSync = *in.AutoSync
	}
	if in.SyncIntervalMinutes != 0 {
		if in.SyncIntervalMinutes < MinXSyncIntervalMinutes || in.SyncIntervalMinutes > MaxXSyncIntervalMinutes {
			return memory.ErrInvalid
		}
		o.SyncIntervalMinutes = in.SyncIntervalMinutes
	}
	if in.MaxResults != 0 {
		if in.MaxResults < 1 || in.MaxResults > 1000 {
			return memory.ErrInvalid
		}
		o.MaxResults = in.MaxResults
	}
	token := strings.TrimSpace(in.AccessToken)
	if token == "" {
		token = strings.TrimSpace(in.BearerToken)
	}
	if token == "" && (in.UseEnvToken || in.Username != "") {
		token = strings.TrimSpace(os.Getenv("PCAS_X_BEARER_TOKEN"))
		if token == "" {
			return ErrXCredentials
		}
	}
	if token != "" {
		u, err := m.lookup(ctx, token, "me", nil)
		mode := "user"
		if errors.Is(err, ErrXCredentials) {
			name := strings.TrimPrefix(strings.TrimSpace(in.Username), "@")
			if !xHandle.MatchString(name) {
				return ErrXCredentials
			}
			u, err = m.lookup(ctx, token, "by/username/"+name, nil)
			mode = "app"
		}
		if err != nil {
			return err
		}
		o.bind(u, mode, xToken{Access: token})
	}
	return m.save(id, o)
}

func (o *xOwner) bind(u xUser, mode string, t xToken) {
	a := o.Accounts[u.ID]
	if a == nil {
		a = &xAccount{}
		o.Accounts[u.ID] = a
	}
	a.UserID, a.Username, a.Mode, a.Token = u.ID, u.Username, mode, t
	a.LastError = ""
	o.cacheUsers([]xUser{u}, time.Now().UTC())
}

func (m *XManager) Disconnect(id, account string) error {
	if !m.acquire(id) {
		return ErrXBusy
	}
	defer m.release(id)
	o, err := m.owner(id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	for k, p := range m.pending {
		if p.owner == id {
			delete(m.pending, k)
		}
	}
	delete(m.progress, id)
	m.mu.Unlock()
	if account == "" {
		return m.save(id, nil)
	}
	if o.Accounts[account] == nil {
		return ErrXDisconnected
	}
	delete(o.Accounts, account)
	return m.save(id, o)
}

func (m *XManager) BeginAuth(id, redirect string) (string, string, error) {
	if !m.acquire(id) {
		return "", "", ErrXBusy
	}
	defer m.release(id)
	o, err := m.owner(id)
	if err != nil {
		return "", "", err
	}
	cid, _ := o.credentials()
	if cid == "" {
		return "", "", ErrXCredentials
	}
	state, err := randomURLToken(24)
	if err != nil {
		return "", "", err
	}
	verifier, err := randomURLToken(32)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id": {cid}, "redirect_uri": {redirect}, "response_type": {"code"},
		"scope": {xScopes}, "state": {state}, "code_challenge_method": {"S256"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])},
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, p := range m.pending {
		if time.Now().After(p.expires) {
			delete(m.pending, k)
		}
	}
	if len(m.pending) >= 256 {
		return "", "", ErrXBusy
	}
	m.pending[state] = xPending{id, redirect, verifier, cid, time.Now().Add(15 * time.Minute)}
	return "https://x.com/i/oauth2/authorize?" + q.Encode(), state, nil
}

func (m *XManager) CompleteAuth(ctx context.Context, state, code string) error {
	m.mu.Lock()
	p, ok := m.pending[state]
	delete(m.pending, state)
	m.mu.Unlock()
	if !ok || time.Now().After(p.expires) || code == "" {
		return ErrXCredentials
	}
	if !m.acquire(p.owner) {
		return ErrXBusy
	}
	defer m.release(p.owner)
	o, err := m.owner(p.owner)
	if err != nil {
		return err
	}
	if cid, _ := o.credentials(); cid != p.clientID {
		return ErrXCredentials
	}
	t, err := m.exchange(ctx, o, url.Values{"grant_type": {"authorization_code"}, "redirect_uri": {p.redirect}, "code": {code}, "code_verifier": {p.verifier}}, nil)
	if err != nil {
		return err
	}
	u, err := m.lookup(ctx, t.Access, "me", nil)
	if err != nil {
		return err
	}
	o.bind(u, "oauth", t)
	return m.save(p.owner, o)
}

func (m *XManager) exchange(ctx context.Context, o *xOwner, form url.Values, a *xAccount) (xToken, error) {
	var t xToken
	cid, secret := o.credentials()
	if cid == "" {
		return t, ErrXCredentials
	}
	if secret == "" {
		form.Set("client_id", cid)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.BaseURL+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return t, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if secret != "" {
		req.SetBasicAuth(cid, secret)
	}
	if err = m.do(req, a, "token", &t); err != nil {
		return t, err
	}
	if t.Access == "" {
		return t, ErrXCredentials
	}
	t.Expires = time.Now().Add(time.Duration(t.Seconds) * time.Second)
	return t, nil
}

// Caller owns the owner's exclusive lease. Persist the rotated grant before
// using the new access token, including on a connectivity probe.
func (m *XManager) refresh(ctx context.Context, id string, o *xOwner, a *xAccount) error {
	if a.Mode != "oauth" || time.Until(a.Token.Expires) > 5*time.Minute {
		return nil
	}
	if a.Token.Refresh == "" {
		return ErrXCredentials
	}
	t, err := m.exchange(ctx, o, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {a.Token.Refresh}}, a)
	if err != nil {
		return err
	}
	if t.Scope == "" {
		t.Scope = a.Token.Scope
	}
	a.Token = t
	return m.save(id, o)
}

func (m *XManager) do(req *http.Request, a *xAccount, key string, out any) error {
	if a != nil && time.Now().Before(a.RateLimitedUntil[key]) {
		return ErrXRateLimit
	}
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if a != nil && (resp.StatusCode == 429 || resp.Header.Get("X-Rate-Limit-Remaining") == "0") {
		reset, _ := strconv.ParseInt(resp.Header.Get("X-Rate-Limit-Reset"), 10, 64)
		until := time.Unix(reset, 0).UTC()
		if !until.After(time.Now()) {
			until = time.Now().UTC().Add(15 * time.Minute)
		}
		if a.RateLimitedUntil == nil {
			a.RateLimitedUntil = map[string]time.Time{}
		}
		a.RateLimitedUntil[key] = until
	}
	switch resp.StatusCode {
	case 401, 403:
		return ErrXCredentials
	case 429:
		return ErrXRateLimit
	case 200:
		return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
	default:
		return fmt.Errorf("X HTTP %d", resp.StatusCode)
	}
}

type xUser struct{ ID, Username, Name string }

func (m *XManager) lookup(ctx context.Context, token, path string, a *xAccount) (xUser, error) {
	var out struct{ Data xUser }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.BaseURL+"/users/"+path, nil)
	if err != nil {
		return xUser{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if err = m.do(req, a, "identity", &out); err != nil {
		return xUser{}, err
	}
	if out.Data.ID == "" || !xHandle.MatchString(out.Data.Username) {
		return xUser{}, ErrXCredentials
	}
	return out.Data, nil
}

func (m *XManager) Probe(ctx context.Context, id, account string) (XAccountSummary, error) {
	if !m.acquire(id) {
		return XAccountSummary{}, ErrXBusy
	}
	defer m.release(id)
	o, err := m.owner(id)
	if err != nil {
		return XAccountSummary{}, err
	}
	if account == "" {
		for k := range o.Accounts {
			account = k
			break
		}
	}
	a := o.Accounts[account]
	if a == nil {
		return XAccountSummary{}, ErrXDisconnected
	}
	if err = m.refresh(ctx, id, o, a); err == nil {
		path := "me"
		if a.Mode == "app" {
			path = "by/username/" + a.Username
		}
		var u xUser
		u, err = m.lookup(ctx, a.Token.Access, path, a)
		if err == nil {
			if u.ID != a.UserID {
				return XAccountSummary{}, ErrXCredentials
			}
			a.Username = u.Username
			o.cacheUsers([]xUser{u}, time.Now().UTC())
		}
	}
	if saveErr := m.save(id, o); saveErr != nil {
		return XAccountSummary{}, saveErr
	}
	a.XAccountSummary.Streams = a.availableStreams()
	return a.XAccountSummary, err
}

type xEntities struct {
	URLs []struct {
		URL      string
		Expanded string `json:"expanded_url"`
	} `json:"urls"`
}
type xTweet struct {
	ID, Text     string
	Author       string     `json:"author_id"`
	Conversation string     `json:"conversation_id"`
	Created      *time.Time `json:"created_at"`
	Entities     xEntities
	Note         struct {
		Text     string
		Entities xEntities
	} `json:"note_tweet"`
	Refs        []struct{ ID, Type string } `json:"referenced_tweets"`
	Attachments struct {
		Keys []string `json:"media_keys"`
	}
}
type xPage struct {
	Data     []xTweet
	Includes struct {
		Users  []xUser
		Tweets []xTweet
		Media  []struct {
			Key       string `json:"media_key"`
			Type, URL string
			Preview   string `json:"preview_image_url"`
			Alt       string `json:"alt_text"`
		}
	}
	Meta struct {
		Next string `json:"next_token"`
	}
	Errors []json.RawMessage
}

func (t xTweet) body() string {
	text := t.Text
	if strings.TrimSpace(t.Note.Text) != "" {
		text = t.Note.Text
	}
	for _, e := range []xEntities{t.Note.Entities, t.Entities} {
		for _, link := range e.URLs {
			if link.URL != "" && link.Expanded != "" {
				text = strings.ReplaceAll(text, link.URL, link.Expanded)
			}
		}
	}
	return CleanEmailBodyURLs(strings.TrimSpace(text))
}

func (p *xPage) author(id string, a *xAccount) xUser {
	for _, u := range p.Includes.Users {
		if u.ID == id {
			return u
		}
	}
	if id == a.UserID {
		return xUser{ID: id, Username: a.Username}
	}
	return xUser{ID: id, Username: "未知作者"}
}

func (p *xPage) record(a *xAccount, t xTweet, stream string) Record {
	kind, label := "post", "推文"
	switch stream {
	case "bookmarks":
		kind, label = "bookmark", "收藏"
	case "likes":
		kind, label = "like", "点赞"
	}
	original := t
	parentID := ""
	for _, ref := range t.Refs {
		if ref.Type == "replied_to" {
			parentID = ref.ID
		}
		if ref.Type != "retweeted" || stream == "reference" {
			continue
		}
		if kind == "post" {
			kind, label = "retweet", "转推"
		}
		original.Author = ""
		original.ID = ref.ID
		for _, quoted := range p.Includes.Tweets {
			if quoted.ID == ref.ID {
				original = quoted
				break
			}
		}
	}
	author := p.author(original.Author, a)
	conv := t.Conversation
	if conv == "" {
		conv = t.ID
	}
	r := Record{
		ID: "x:" + kind + ":" + a.UserID + ":" + t.ID, Version: "1", MediaType: "text/plain",
		ExpressedAt: t.Created, ConversationID: "x-conv:" + conv, ParentID: parentID,
		Branch: a.Username, Role: "x_reference",
	}
	if kind == "post" && a.Mode != "app" && a.UserID != "" && t.Author == a.UserID && stream == "posts" {
		r.ID = "x:post:" + t.ID
		r.Role = "user"
	} else if kind == "post" {
		label = "公开推文"
		r.ID = "x:reference:" + a.UserID + ":" + t.ID
	}
	body := original.body()
	r.Title = fmt.Sprintf("X %s (@%s): %.72s", label, author.Username, strings.Join(strings.Fields(body), " "))
	r.EpisodeTitle = r.Title
	var b strings.Builder
	fmt.Fprintf(&b, "【X %s · 原作者 @%s", label, author.Username)
	if author.Name != "" {
		fmt.Fprintf(&b, " (%s)", author.Name)
	}
	b.WriteString("】\n")
	if original.Created != nil {
		fmt.Fprintf(&b, "发布时间：%s\n", original.Created.UTC().Format(time.RFC3339))
	}
	fmt.Fprintf(&b, "%s\nhttps://x.com/i/status/%s", body, original.ID)
	for _, media := range p.Includes.Media {
		if !slices.Contains(original.Attachments.Keys, media.Key) {
			continue
		}
		link := media.URL
		if link == "" {
			link = media.Preview
		}
		fmt.Fprintf(&b, "\n媒体 · %s %s %s", media.Type, media.Alt, link)
	}
	for _, ref := range original.Refs {
		if ref.Type != "quoted" && ref.Type != "replied_to" {
			continue
		}
		for _, q := range p.Includes.Tweets {
			if q.ID != ref.ID {
				continue
			}
			u := p.author(q.Author, a)
			if r.Role == "user" {
				fmt.Fprintf(&b, "\n关联原帖：https://x.com/i/status/%s (@%s)", q.ID, u.Username)
				continue
			}
			relation := "引用"
			if ref.Type == "replied_to" {
				relation = "回复"
			}
			fmt.Fprintf(&b, "\n\n【%s的原帖 · @%s (%s)】\n%s\nhttps://x.com/i/status/%s", relation, u.Username, u.Name, q.body(), q.ID)
		}
	}
	r.Text = b.String()
	return r
}

// XStore is implemented by both the owner store and the permission-scoped
// team tool adapter. Raw ingestion without source_contexts is not sufficient.
type XStore interface {
	ExistingExternalIDs(context.Context, memory.Scope, string, []string) (map[string]bool, error)
	IngestConnectorRecord(context.Context, memory.Scope, string, Record) (memory.IngestResult, error)
}

func (m *XManager) Progress(id string) XProgress {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.progress[id]
}
func (m *XManager) report(id string, p XProgress) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.progress[id] = p
}

func (m *XManager) ConnectedOwners() ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := m.readLocked()
	if err != nil {
		return nil, err
	}
	var ids []string
	for id, o := range f {
		if len(o.Accounts) > 0 {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (m *XManager) DueAutoSync(now time.Time) ([]XDueSync, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := m.readLocked()
	if err != nil {
		return nil, err
	}
	var due []XDueSync
	for ownerID, o := range f {
		if !o.AutoSync || len(o.Accounts) == 0 {
			continue
		}
		for uid, a := range o.Accounts {
			nextAt := o.nextAutoSyncAt(a, now)
			if !nextAt.IsZero() && !now.Before(nextAt) {
				due = append(due, XDueSync{OwnerID: ownerID, AccountID: uid})
			}
		}
	}
	slices.SortFunc(due, func(a, b XDueSync) int {
		if c := strings.Compare(a.OwnerID, b.OwnerID); c != 0 {
			return c
		}
		return strings.Compare(a.AccountID, b.AccountID)
	})
	return due, nil
}

func (a *xAccount) availableStreams() []string {
	streams := []string{"posts"}
	if a.Mode != "app" {
		scopes := strings.Fields(a.Token.Scope)
		if len(scopes) == 0 || slices.Contains(scopes, "bookmark.read") {
			streams = append(streams, "bookmarks")
		}
		if len(scopes) == 0 || slices.Contains(scopes, "like.read") {
			streams = append(streams, "likes")
		}
	}
	return streams
}

func (m *XManager) Sync(ctx context.Context, scope memory.Scope, store XStore, account, filter string, limit int) (XProgress, error) {
	var p XProgress
	if !scope.IsOwner || !scope.Valid() {
		return p, memory.ErrForbidden
	}
	id := string(scope.OwnerID)
	if !m.acquire(id) {
		return p, ErrXBusy
	}
	defer m.release(id)
	o, err := m.owner(id)
	if err != nil {
		return p, err
	}
	if len(o.Accounts) == 0 || account != "" && o.Accounts[account] == nil {
		return p, ErrXDisconnected
	}
	if limit <= 0 || limit > o.MaxResults {
		limit = o.MaxResults
	}
	p.Running = true
	m.report(id, p)
	defer func() { p.Running = false; m.report(id, p) }()
	enabled := map[string]bool{"posts": o.SyncPosts, "likes": o.SyncLikes, "bookmarks": o.SyncBookmarks}
	for uid, a := range o.Accounts {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		if account != "" && uid != account {
			continue
		}
		before := p
		attempted := false
		for _, stream := range a.availableStreams() {
			if !enabled[stream] || filter != "" && filter != "all" && filter != stream {
				continue
			}
			if time.Now().Before(a.RateLimitedUntil[stream]) {
				p.Deferred++
				continue
			}
			if ctx.Err() != nil {
				break
			}
			attempted = true
			p.Account, p.Stream = a.Username, stream
			m.report(id, p)
			if err = m.refresh(ctx, id, o, a); err != nil {
				if errors.Is(err, ErrXRateLimit) {
					p.Deferred++
				} else {
					p.Failed++
				}
				break
			}
			err = m.syncStream(ctx, scope, store, o, a, stream, limit, &p)
			if errors.Is(err, ErrXRateLimit) {
				p.Deferred++
			} else if err != nil {
				p.Failed++
			}
		}
		if !attempted {
			continue
		}
		now := time.Now().UTC()
		a.LastAttemptAt = now
		if p.Failed > before.Failed {
			a.LastError = "部分数据同步失败，请检查 X 授权与访问权限"
		} else if p.Deferred == before.Deferred {
			a.LastError = ""
		}
		a.Imported += p.Imported - before.Imported
		if p.Listed != before.Listed || p.Failed == before.Failed && p.Deferred == before.Deferred {
			a.LastSyncAt = now
		}
		if err = m.save(id, o); err != nil {
			return p, err
		}
		if ctx.Err() != nil {
			return p, ctx.Err()
		}
	}
	p.Running = false
	return p, nil
}

func (m *XManager) syncStream(ctx context.Context, scope memory.Scope, store XStore, o *xOwner, a *xAccount, stream string, limit int, p *XProgress) error {
	if stream == "posts" {
		return m.syncPostsStream(ctx, scope, store, o, a, limit, p)
	}
	return m.syncReactionStream(ctx, scope, store, o, a, stream, limit, p)
}

func (m *XManager) resolveAuthors(ctx context.Context, o *xOwner, a *xAccount, tweets []xTweet, page *xPage) error {
	present := make(map[string]bool, len(page.Includes.Users)+1)
	if a.UserID != "" {
		present[a.UserID] = true
	}
	for _, u := range page.Includes.Users {
		if u.ID != "" {
			present[u.ID] = true
		}
	}
	now := time.Now().UTC()
	need := map[string]bool{}
	collect := func(uid string) {
		if uid == "" || present[uid] || need[uid] {
			return
		}
		if cached, ok := o.UserCache[uid]; ok && cached.Username != "" && !cached.UpdatedAt.IsZero() && now.Sub(cached.UpdatedAt) < xUserCacheTTL {
			page.Includes.Users = append(page.Includes.Users, xUser{ID: uid, Username: cached.Username, Name: cached.Name})
			present[uid] = true
			return
		}
		need[uid] = true
	}
	refIDs := map[string]bool{}
	for _, t := range tweets {
		collect(t.Author)
		for _, ref := range t.Refs {
			if ref.ID != "" {
				refIDs[ref.ID] = true
			}
		}
	}
	for _, q := range page.Includes.Tweets {
		if refIDs[q.ID] {
			collect(q.Author)
			for _, ref := range q.Refs {
				if ref.ID != "" {
					refIDs[ref.ID] = true
				}
			}
		}
	}
	// Pick up authors of tweets referenced by expanded retweet originals.
	for _, q := range page.Includes.Tweets {
		if refIDs[q.ID] {
			collect(q.Author)
		}
	}
	if len(need) == 0 {
		return nil
	}
	missing := make([]string, 0, len(need))
	for uid := range need {
		missing = append(missing, uid)
	}
	slices.Sort(missing)
	for i := 0; i < len(missing); i += 100 {
		chunk := missing[i:min(i+100, len(missing))]
		q := url.Values{
			"ids":         {strings.Join(chunk, ",")},
			"user.fields": {"name,username"},
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.BaseURL+"/users?"+q.Encode(), nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+a.Token.Access)
		var out struct {
			Data []xUser
		}
		if err = m.do(req, a, "users", &out); err != nil {
			return err
		}
		o.cacheUsers(out.Data, now)
		for _, u := range out.Data {
			if u.ID != "" && !present[u.ID] {
				present[u.ID] = true
				page.Includes.Users = append(page.Includes.Users, u)
			}
		}
	}
	return nil
}

func (m *XManager) hydrateTweets(ctx context.Context, a *xAccount, tweets []xTweet, page *xPage) (map[string]xTweet, error) {
	haveTweets := make(map[string]bool, len(page.Includes.Tweets))
	for _, q := range page.Includes.Tweets {
		if q.ID != "" {
			haveTweets[q.ID] = true
		}
	}
	haveMedia := make(map[string]bool, len(page.Includes.Media))
	for _, med := range page.Includes.Media {
		if med.Key != "" {
			haveMedia[med.Key] = true
		}
	}
	haveUsers := make(map[string]bool, len(page.Includes.Users))
	for _, u := range page.Includes.Users {
		if u.ID != "" {
			haveUsers[u.ID] = true
		}
	}
	needSet := map[string]bool{}
	var needIDs []string
	for _, t := range tweets {
		if t.ID == "" || needSet[t.ID] {
			continue
		}
		missing := false
		for _, ref := range t.Refs {
			if ref.ID != "" && !haveTweets[ref.ID] {
				missing = true
				break
			}
		}
		if !missing {
			for _, key := range t.Attachments.Keys {
				if key != "" && !haveMedia[key] {
					missing = true
					break
				}
			}
		}
		if missing {
			needSet[t.ID] = true
			needIDs = append(needIDs, t.ID)
		}
	}
	if len(needIDs) == 0 {
		return nil, nil
	}
	hydrated := make(map[string]xTweet, len(needIDs))
	for i := 0; i < len(needIDs); i += 100 {
		chunk := needIDs[i:min(i+100, len(needIDs))]
		q := url.Values{
			"ids":          {strings.Join(chunk, ",")},
			"tweet.fields": {xTweetFields},
			"expansions":   {xPostExpansions},
			"media.fields": {xMediaFields},
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.BaseURL+"/tweets?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+a.Token.Access)
		var out xPage
		if err = m.do(req, a, "tweets", &out); err != nil {
			return nil, err
		}
		for _, t := range out.Data {
			if t.ID != "" {
				hydrated[t.ID] = t
			}
		}
		for _, qTweet := range out.Includes.Tweets {
			if qTweet.ID != "" && !haveTweets[qTweet.ID] {
				haveTweets[qTweet.ID] = true
				page.Includes.Tweets = append(page.Includes.Tweets, qTweet)
			}
		}
		for _, med := range out.Includes.Media {
			if med.Key != "" && !haveMedia[med.Key] {
				haveMedia[med.Key] = true
				page.Includes.Media = append(page.Includes.Media, med)
			}
		}
		for _, u := range out.Includes.Users {
			if u.ID != "" && !haveUsers[u.ID] {
				haveUsers[u.ID] = true
				page.Includes.Users = append(page.Includes.Users, u)
			}
		}
	}
	return hydrated, nil
}

func reactionPageSize(stream string, incremental, hasHead, resuming bool, consumed, pageIndex, remaining int) int {
	var size int
	switch {
	case consumed > 0:
		size = min(100, remaining+consumed)
	case !incremental:
		size = min(100, remaining)
	case resuming:
		steps := []int{25, 50, 100}
		size = min(steps[min(pageIndex, len(steps)-1)], remaining)
	case stream == "bookmarks":
		if pageIndex == 0 {
			if hasHead {
				size = 1
			} else {
				size = min(3, remaining)
			}
		} else {
			steps := []int{5, 15, 50, 100}
			size = min(steps[min(pageIndex-1, len(steps)-1)], remaining)
		}
	default: // likes: X API requires max_results >= 5
		steps := []int{5, 10, 25, 50, 100}
		size = min(steps[min(pageIndex, len(steps)-1)], remaining)
	}
	if stream == "likes" {
		size = max(5, size)
	} else {
		size = max(1, size)
	}
	return min(100, size)
}

func (m *XManager) syncReactionStream(ctx context.Context, scope memory.Scope, store XStore, o *xOwner, a *xAccount, stream string, limit int, p *XProgress) error {
	endpoint := "bookmarks"
	kind := "bookmark"
	cursor := &a.BookmarkCursor
	headPtr := &a.BookmarkHead
	if stream == "likes" {
		endpoint = "liked_tweets"
		kind = "like"
		cursor = &a.LikeCursor
		headPtr = &a.LikeHead
	}
	recordID := func(tid string) string { return "x:" + kind + ":" + a.UserID + ":" + tid }
	next := cursor.Token
	knownHead := *headPtr
	resuming := cursor.Token != "" || len(cursor.Consumed) > 0
	incremental := knownHead != "" || !a.LastSyncAt.IsZero()
	pageIndex := 0
	for remaining := limit; remaining > 0; {
		q := url.Values{
			"tweet.fields": {xTweetFields},
			"max_results":  {strconv.Itoa(reactionPageSize(stream, incremental, knownHead != "", resuming, len(cursor.Consumed), pageIndex, remaining))},
		}
		if next != "" {
			q.Set("pagination_token", next)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.BaseURL+"/users/"+url.PathEscape(a.UserID)+"/"+endpoint+"?"+q.Encode(), nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+a.Token.Access)
		var page xPage
		if err = m.do(req, a, stream, &page); err != nil {
			return err
		}
		if len(page.Data) == 0 {
			if len(page.Errors) > 0 {
				return errors.New("X stream unavailable")
			}
			if pageIndex == 0 && !resuming {
				*headPtr = ""
			}
			break
		}
		candidates := make([]xTweet, 0, len(page.Data))
		partial := false
		for _, t := range page.Data {
			if slices.Contains(cursor.Consumed, t.ID) {
				continue
			}
			if len(candidates) >= remaining {
				partial = true
				break
			}
			if t.ID == "" {
				return errors.New("missing X post id")
			}
			candidates = append(candidates, t)
		}
		if pageIndex == 0 && !resuming && len(candidates) > 0 {
			cursor.PendingHead = candidates[0].ID
		}
		ids := make([]string, len(candidates))
		for i, t := range candidates {
			ids[i] = recordID(t.ID)
		}
		known, err := store.ExistingExternalIDs(ctx, scope, "x", ids)
		if err != nil {
			return err
		}
		// Head unchanged: stop immediately without expanding details or paging.
		if pageIndex == 0 && !resuming && knownHead != "" && len(candidates) > 0 && candidates[0].ID == knownHead && known[recordID(candidates[0].ID)] {
			p.Listed++
			p.Duplicates++
			m.report(string(scope.OwnerID), *p)
			*cursor = xCursor{}
			return nil
		}
		overlap := cursor.Overlap
		toProcess := make([]xTweet, 0, len(candidates))
		newTweets := make([]xTweet, 0, len(candidates))
		for _, t := range candidates {
			toProcess = append(toProcess, t)
			if known[recordID(t.ID)] {
				overlap++
				if overlap >= 3 {
					break
				}
			} else {
				overlap = 0
				newTweets = append(newTweets, t)
			}
		}
		var hydrated map[string]xTweet
		if len(newTweets) > 0 {
			hydrated, err = m.hydrateTweets(ctx, a, newTweets, &page)
			if err != nil {
				return err
			}
			authorInput := make([]xTweet, len(newTweets))
			for i, t := range newTweets {
				if full, ok := hydrated[t.ID]; ok {
					authorInput[i] = full
				} else {
					authorInput[i] = t
				}
			}
			if err = m.resolveAuthors(ctx, o, a, authorInput, &page); err != nil {
				return err
			}
		}
		for _, t := range toProcess {
			p.Listed++
			if known[recordID(t.ID)] {
				p.Duplicates++
				cursor.Consumed = append(cursor.Consumed, t.ID)
				cursor.Overlap++
				// Three consecutive matches tolerate isolated re-likes and re-bookmarks.
				if cursor.Overlap >= 3 {
					if cursor.PendingHead != "" {
						*headPtr = cursor.PendingHead
					}
					*cursor = xCursor{}
					m.report(string(scope.OwnerID), *p)
					return nil
				}
				continue
			}
			full := t
			if h, ok := hydrated[t.ID]; ok {
				full = h
			}
			r := page.record(a, full, stream)
			result, err := store.IngestConnectorRecord(ctx, scope, "x", r)
			if err != nil && !errors.Is(err, memory.ErrBlocked) {
				return err
			}
			cursor.Consumed = append(cursor.Consumed, t.ID)
			cursor.Overlap = 0
			if result.Duplicate || errors.Is(err, memory.ErrBlocked) {
				p.Duplicates++
			} else {
				p.Imported++
			}
		}
		m.report(string(scope.OwnerID), *p)
		remaining -= len(toProcess)
		if !partial && page.Meta.Next == "" {
			break
		}
		if page.Meta.Next != "" && next == page.Meta.Next {
			return errors.New("X repeated page token")
		}
		if !partial {
			cursor.Token, cursor.Consumed = page.Meta.Next, nil
		}
		if remaining == 0 {
			return nil
		}
		next = page.Meta.Next
		pageIndex++
	}
	if cursor.PendingHead != "" {
		*headPtr = cursor.PendingHead
	}
	*cursor = xCursor{}
	return nil
}

func (m *XManager) syncPostsStream(ctx context.Context, scope memory.Scope, store XStore, o *xOwner, a *xAccount, limit int, p *XProgress) error {
	q := url.Values{
		"tweet.fields": {xTweetFields},
		"expansions":   {xPostExpansions},
		"media.fields": {xMediaFields},
	}
	next, newest := "", ""
	if a.SinceID != "" {
		q.Set("since_id", a.SinceID)
		newest = a.Newest
		if a.UntilID != "" {
			q.Set("until_id", a.UntilID)
		}
	}
	for remaining := limit; remaining > 0; {
		if next != "" {
			q.Set("pagination_token", next)
		}
		size := max(5, min(100, remaining))
		q.Set("max_results", strconv.Itoa(size))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.BaseURL+"/users/"+url.PathEscape(a.UserID)+"/tweets?"+q.Encode(), nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+a.Token.Access)
		var page xPage
		if err = m.do(req, a, "posts", &page); err != nil {
			return err
		}
		if len(page.Data) == 0 {
			if len(page.Errors) > 0 {
				return errors.New("X stream unavailable")
			}
			break
		}
		type pendingItem struct {
			tweet    xTweet
			stream   string
			streamID string
			convID   string
			id       string
		}
		items := make([]pendingItem, 0, len(page.Data))
		seen := map[string]bool{}
		listed, lastID := 0, ""
		partial := false
		for _, t := range page.Data {
			if listed >= remaining {
				partial = true
				break
			}
			if t.ID == "" {
				return errors.New("missing X post id")
			}
			if newest == "" {
				newest = t.ID
			}
			r := page.record(a, t, "posts")
			if r.Role == "user" {
				for _, ref := range t.Refs {
					if ref.Type != "quoted" && ref.Type != "replied_to" {
						continue
					}
					for _, qTweet := range page.Includes.Tweets {
						if qTweet.ID == "" || qTweet.ID != ref.ID || seen[qTweet.ID] {
							continue
						}
						seen[qTweet.ID] = true
						related := page.record(a, qTweet, "reference")
						items = append(items, pendingItem{tweet: qTweet, stream: "reference", convID: r.ConversationID, id: related.ID})
					}
				}
			}
			items = append(items, pendingItem{tweet: t, stream: "posts", streamID: t.ID, id: r.ID})
			listed++
			lastID = t.ID
		}
		ids := make([]string, len(items))
		for i, item := range items {
			ids[i] = item.id
		}
		known, err := store.ExistingExternalIDs(ctx, scope, "x", ids)
		if err != nil {
			return err
		}
		var newTweets []xTweet
		for _, item := range items {
			if !known[item.id] {
				newTweets = append(newTweets, item.tweet)
			}
		}
		if len(newTweets) > 0 {
			if err = m.resolveAuthors(ctx, o, a, newTweets, &page); err != nil {
				return err
			}
		}
		for _, item := range items {
			if item.streamID != "" {
				p.Listed++
			}
			if known[item.id] {
				p.Duplicates++
				continue
			}
			r := page.record(a, item.tweet, item.stream)
			if item.convID != "" {
				r.ConversationID = item.convID
			}
			result, err := store.IngestConnectorRecord(ctx, scope, "x", r)
			if err != nil && !errors.Is(err, memory.ErrBlocked) {
				return err
			}
			if result.Duplicate || errors.Is(err, memory.ErrBlocked) {
				p.Duplicates++
			} else {
				p.Imported++
			}
		}
		m.report(string(scope.OwnerID), *p)
		remaining -= listed
		if !partial && page.Meta.Next == "" {
			break
		}
		if page.Meta.Next != "" && next == page.Meta.Next {
			return errors.New("X repeated page token")
		}
		if a.SinceID != "" && listed > 0 {
			// Timeline requests can return at least five posts. Resume below
			// the last committed ID, never past an unseen post.
			a.UntilID, a.Newest = lastID, newest
			if remaining == 0 {
				return nil
			}
		}
		next = page.Meta.Next
	}
	if newest != "" {
		a.SinceID, a.UntilID, a.Newest = newest, "", ""
	}
	return nil
}
