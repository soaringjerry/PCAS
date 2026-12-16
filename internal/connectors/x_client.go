package connectors

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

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
