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

const xScopes = "tweet.read users.read like.read bookmark.read offline.access"

var (
	ErrXBusy         = errors.New("x_sync_running")
	ErrXDisconnected = errors.New("x_not_connected")
	ErrXCredentials  = errors.New("x_invalid_credentials")
	ErrXRateLimit    = errors.New("x_rate_limited")
	xHandle          = regexp.MustCompile(`^[A-Za-z0-9_]{1,15}$`)
)

type XPreferences struct {
	SyncPosts     bool `json:"syncPosts"`
	SyncBookmarks bool `json:"syncBookmarks"`
	SyncLikes     bool `json:"syncLikes"`
	MaxResults    int  `json:"maxResults"`
}

type XConfigInput struct {
	ClientID      string `json:"clientId"`
	ClientSecret  string `json:"clientSecret"`
	AccessToken   string `json:"accessToken"`
	BearerToken   string `json:"bearerToken"`
	Username      string `json:"username"`
	UseEnvToken   bool   `json:"useEnvToken"`
	SyncPosts     *bool  `json:"syncPosts"`
	SyncBookmarks *bool  `json:"syncBookmarks"`
	SyncLikes     *bool  `json:"syncLikes"`
	MaxResults    int    `json:"maxResults"`
}

type XAccountSummary struct {
	Streams          []string             `json:"streams"`
	UserID           string               `json:"userId"`
	Username         string               `json:"username"`
	Mode             string               `json:"mode"`
	LastSyncAt       time.Time            `json:"lastSyncAt,omitzero"`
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

// The API can return a minimum page larger than the remaining allowance.
// Retry that page without counting committed rows as overlap.
type xCursor struct {
	Token    string
	Consumed []string
	Overlap  int
}

type xAccount struct {
	XAccountSummary
	Token   xToken
	SinceID string
	// Resume a capped incremental window before committing its high-water mark.
	UntilID, Newest            string
	BookmarkCursor, LikeCursor xCursor
}

type xOwner struct {
	XPreferences
	ClientID, ClientSecret string
	Accounts               map[string]*xAccount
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
	return &xOwner{XPreferences: XPreferences{true, true, true, 100}, Accounts: map[string]*xAccount{}}, nil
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

func (m *XManager) Status(id, redirect string) (XStatus, error) {
	o, err := m.owner(id)
	if err != nil {
		return XStatus{}, err
	}
	client, _ := o.credentials()
	env := strings.TrimSpace(os.Getenv("PCAS_X_BEARER_TOKEN")) != ""
	v := XStatus{
		XPreferences: o.XPreferences, ClientConfigured: client != "", TokenConfigured: env || len(o.Accounts) > 0,
		EnvToken: env, Connected: len(o.Accounts) > 0, RedirectURI: redirect, Accounts: []XAccountSummary{},
	}
	v.Configured = v.ClientConfigured || v.TokenConfigured
	for _, a := range o.Accounts {
		for k, until := range a.RateLimitedUntil {
			if !until.After(time.Now()) {
				delete(a.RateLimitedUntil, k)
			}
		}
		a.XAccountSummary.Streams = a.availableStreams()
		v.Accounts = append(v.Accounts, a.XAccountSummary)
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
	if a.Mode != "oauth" || time.Until(a.Token.Expires) > time.Minute {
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
			err = m.syncStream(ctx, scope, store, a, stream, limit, &p)
			if errors.Is(err, ErrXRateLimit) {
				p.Deferred++
			} else if err != nil {
				p.Failed++
			}
		}
		if !attempted {
			continue
		}
		if p.Failed > before.Failed {
			a.LastError = "部分数据同步失败，请检查 X 授权与访问权限"
		} else if p.Deferred == before.Deferred {
			a.LastError = ""
		}
		a.Imported += p.Imported - before.Imported
		if p.Listed != before.Listed || p.Failed == before.Failed && p.Deferred == before.Deferred {
			a.LastSyncAt = time.Now().UTC()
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

func (m *XManager) syncStream(ctx context.Context, scope memory.Scope, store XStore, a *xAccount, stream string, limit int, p *XProgress) error {
	endpoint := map[string]string{"posts": "tweets", "bookmarks": "bookmarks", "likes": "liked_tweets"}[stream]
	q := url.Values{
		"tweet.fields": {"created_at,author_id,conversation_id,in_reply_to_user_id,referenced_tweets,entities,note_tweet,public_metrics"},
		"expansions":   {"author_id,referenced_tweets.id,referenced_tweets.id.author_id,attachments.media_keys"},
		"user.fields":  {"name,username"},
		"media.fields": {"type,url,preview_image_url,alt_text"},
	}
	next, newest := "", ""
	if stream == "posts" && a.SinceID != "" {
		q.Set("since_id", a.SinceID)
		newest = a.Newest
		if a.UntilID != "" {
			q.Set("until_id", a.UntilID)
		}
	}
	var cursor *xCursor
	switch stream {
	case "bookmarks":
		cursor = &a.BookmarkCursor
	case "likes":
		cursor = &a.LikeCursor
	}
	if cursor != nil {
		next = cursor.Token
	}
	for remaining := limit; remaining > 0; {
		if next != "" {
			q.Set("pagination_token", next)
		}
		size := min(100, remaining)
		if stream != "bookmarks" {
			size = max(5, size)
		}
		q.Set("max_results", strconv.Itoa(size))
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
			break
		}
		type entry struct {
			record   Record
			streamID string // Empty for expanded originals.
		}
		records := make([]entry, 0, len(page.Data))
		seen := map[string]bool{}
		ids := make([]string, 0, len(page.Data))
		listed, lastID := 0, ""
		partial := false
		for _, t := range page.Data {
			if cursor != nil && slices.Contains(cursor.Consumed, t.ID) {
				continue
			}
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
			r := page.record(a, t, stream)
			if r.Role == "user" {
				for _, ref := range t.Refs {
					if ref.Type != "quoted" && ref.Type != "replied_to" {
						continue
					}
					for _, q := range page.Includes.Tweets {
						if q.ID == "" || q.ID != ref.ID || seen[q.ID] {
							continue
						}
						seen[q.ID] = true
						related := page.record(a, q, "reference")
						related.ConversationID = r.ConversationID
						records = append(records, entry{record: related})
					}
				}
			}
			records = append(records, entry{record: r, streamID: t.ID})
			listed++
			lastID = t.ID
		}
		for _, item := range records {
			ids = append(ids, item.record.ID)
		}
		known, err := store.ExistingExternalIDs(ctx, scope, "x", ids)
		if err != nil {
			return err
		}
		for _, item := range records {
			r := item.record
			if item.streamID != "" {
				p.Listed++
			}
			if known[r.ID] {
				p.Duplicates++
				if cursor != nil && item.streamID != "" {
					cursor.Consumed = append(cursor.Consumed, item.streamID)
					cursor.Overlap++
					// Three consecutive matches tolerate isolated re-likes and re-bookmarks.
					if cursor.Overlap >= 3 {
						*cursor = xCursor{}
						return nil
					}
				}
				continue
			}
			result, err := store.IngestConnectorRecord(ctx, scope, "x", r)
			if err != nil && !errors.Is(err, memory.ErrBlocked) {
				return err
			}
			if cursor != nil && item.streamID != "" {
				cursor.Consumed = append(cursor.Consumed, item.streamID)
				cursor.Overlap = 0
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
		if cursor != nil {
			if !partial {
				cursor.Token, cursor.Consumed = page.Meta.Next, nil
			}
			if remaining == 0 {
				return nil
			}
		} else if a.SinceID != "" && listed > 0 {
			// Timeline requests can return at least five posts. Resume below
			// the last committed ID, never past an unseen post.
			a.UntilID, a.Newest = lastID, newest
			if remaining == 0 {
				return nil
			}
		}
		next = page.Meta.Next
	}
	if cursor != nil {
		*cursor = xCursor{}
	}
	if stream == "posts" && newest != "" {
		a.SinceID, a.UntilID, a.Newest = newest, "", ""
	}
	return nil
}
