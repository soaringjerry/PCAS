package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
