package connectors

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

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
