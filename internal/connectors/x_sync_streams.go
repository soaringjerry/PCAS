package connectors

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/soaringjerry/PCAS/internal/memory"
)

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
