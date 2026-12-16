package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// GmailFetchOptions configures paginated, incremental Gmail retrieval.
type GmailFetchOptions struct {
	FullBackfill   bool
	Query          string
	MaxResults     int
	PageToken      string
	AccountEmail   string
	SkipIDs        map[string]bool
	FilterExisting func(ctx context.Context, externalIDs []string) (map[string]bool, error)
	OnProgress     func(phase string, listed, skipped, fetched, errs, totalEstimate int)
}

// GmailFetchResult reports both newly fetched emails and pagination/dedup/error counters.
type GmailFetchResult struct {
	Emails             []ParsedEmail
	Records            []Record
	Attachments        map[string][]GmailAttachmentRef
	ListedIDs          []string
	TotalListed        int
	SkippedExisting    int
	SkippedNoise       int
	FoldedCI           int
	FetchErrors        int
	NextPageToken      string
	HasMore            bool
	ResultSizeEstimate int
	Gaps               []string
}

// FetchGmailMessages reads matching messages from Gmail REST API v1 and converts
// each into a structured ParsedEmail and canonical connector Record.
func (m *GoogleGmailManager) FetchGmailMessages(ctx context.Context, accessToken, query string, maxResults int) ([]ParsedEmail, []Record, error) {
	res, err := m.FetchGmailMessagesPaged(ctx, accessToken, GmailFetchOptions{
		Query:      query,
		MaxResults: maxResults,
	})
	if err != nil {
		return nil, nil, err
	}
	return res.Emails, res.Records, nil
}

// FetchGmailMessagesPaged paginates Gmail list API via nextPageToken up to MaxResults (up to 1000),
// pre-filters already-imported message IDs to skip redundant format=full calls, fetches new emails
// concurrently with retry, and tracks every fetch error transparently.
func (m *GoogleGmailManager) FetchGmailMessagesPaged(ctx context.Context, accessToken string, opts GmailFetchOptions) (GmailFetchResult, error) {
	query := strings.TrimSpace(opts.Query)
	if query == "" {
		query = DefaultGmailQuery
		if opts.FullBackfill {
			query = GoogleAccount{}.BackfillQuery()
		}
	}
	limit := ClampGmailMaxResults(opts.MaxResults)
	notify := func(phase string, listed, skipped, fetched, errs, est int) {
		if opts.OnProgress != nil {
			opts.OnProgress(phase, listed, skipped, fetched, errs, est)
		}
	}

	type msgStub struct {
		ID       string `json:"id"`
		ThreadID string `json:"threadId"`
	}
	var stubs []msgStub
	seenStub := map[string]bool{}
	pageToken := strings.TrimSpace(opts.PageToken)
	seenPages := map[string]bool{}
	resultEstimate := 0

	for len(stubs) < limit {
		seenPages[pageToken] = true
		remaining := limit - len(stubs)
		perPage := 100
		if remaining < perPage {
			perPage = remaining
		}
		listURL := fmt.Sprintf("%s/gmail/v1/users/me/messages?maxResults=%d&q=%s",
			m.gmailBase(), perPage, url.QueryEscape(query))
		if pageToken != "" {
			listURL += "&pageToken=" + url.QueryEscape(pageToken)
		}
		body, status, err := m.doGoogleGetWithRetry(ctx, accessToken, listURL, 4<<20)
		if err != nil {
			if status > 0 {
				return GmailFetchResult{}, fmt.Errorf("gmail_list_failed: status=%d", status)
			}
			return GmailFetchResult{}, err
		}
		var page struct {
			Messages           []msgStub `json:"messages"`
			NextPageToken      string    `json:"nextPageToken"`
			ResultSizeEstimate int       `json:"resultSizeEstimate"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return GmailFetchResult{}, err
		}
		if resultEstimate == 0 && page.ResultSizeEstimate > 0 {
			resultEstimate = page.ResultSizeEstimate
		}
		for _, st := range page.Messages {
			if st.ID == "" || seenStub[st.ID] {
				continue
			}
			seenStub[st.ID] = true
			stubs = append(stubs, st)
			if len(stubs) >= limit {
				break
			}
		}
		pageToken = strings.TrimSpace(page.NextPageToken)
		if pageToken != "" && seenPages[pageToken] {
			return GmailFetchResult{}, errors.New("gmail_repeated_page_token")
		}
		notify("listing", len(stubs), 0, 0, 0, resultEstimate)
		if pageToken == "" || len(page.Messages) == 0 {
			break
		}
	}

	out := GmailFetchResult{
		Attachments:        map[string][]GmailAttachmentRef{},
		ListedIDs:          make([]string, 0, len(stubs)),
		TotalListed:        len(stubs),
		NextPageToken:      pageToken,
		HasMore:            pageToken != "",
		ResultSizeEstimate: resultEstimate,
	}
	if len(stubs) == 0 {
		return out, nil
	}

	for _, st := range stubs {
		out.ListedIDs = append(out.ListedIDs, "gmail:"+st.ID)
	}

	skipSet := map[string]bool{}
	for k, v := range opts.SkipIDs {
		if v {
			skipSet[k] = true
		}
	}
	if opts.FilterExisting != nil {
		notify("deduping", len(stubs), 0, 0, 0, resultEstimate)
		if existing, err := opts.FilterExisting(ctx, out.ListedIDs); err == nil {
			for k, v := range existing {
				if v {
					skipSet[k] = true
				}
			}
		}
	}

	toFetch := make([]msgStub, 0, len(stubs))
	for _, st := range stubs {
		if skipSet["gmail:"+st.ID] {
			out.SkippedExisting++
			continue
		}
		toFetch = append(toFetch, st)
	}
	notify("fetching", len(stubs), out.SkippedExisting, 0, 0, resultEstimate)
	if len(toFetch) == 0 {
		return out, nil
	}

	type fetchedItem struct {
		ok          bool
		noise       bool
		errMsg      string
		parsed      ParsedEmail
		rec         Record
		attachments []GmailAttachmentRef
	}
	results := make([]fetchedItem, len(toFetch))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	var fetchedCount atomic.Int64
	var errCount atomic.Int64

	for i, stub := range toFetch {
		wg.Add(1)
		go func(idx int, msgID string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = fetchedItem{errMsg: fmt.Sprintf("gmail %s: cancelled", msgID)}
				errCount.Add(1)
				return
			}
			msgURL := fmt.Sprintf("%s/gmail/v1/users/me/messages/%s?format=full", m.gmailBase(), url.PathEscape(msgID))
			body, status, err := m.doGoogleGetWithRetry(ctx, accessToken, msgURL, 8<<20)
			if err != nil {
				ec := int(errCount.Add(1))
				if status > 0 {
					results[idx] = fetchedItem{errMsg: fmt.Sprintf("gmail %s: http %d", msgID, status)}
				} else {
					results[idx] = fetchedItem{errMsg: fmt.Sprintf("gmail %s: %v", msgID, err)}
				}
				notify("fetching", len(stubs), out.SkippedExisting, int(fetchedCount.Load()), ec, resultEstimate)
				return
			}
			var gm gmailMessageResp
			if err := json.Unmarshal(body, &gm); err != nil {
				ec := int(errCount.Add(1))
				results[idx] = fetchedItem{errMsg: fmt.Sprintf("gmail %s: decode failed", msgID)}
				notify("fetching", len(stubs), out.SkippedExisting, int(fetchedCount.Load()), ec, resultEstimate)
				return
			}
			parsed, rec, atts, isNoise := gmailRespToParsedWithAccountChecked(gm, opts.AccountEmail, opts.FullBackfill)
			if isNoise {
				results[idx] = fetchedItem{noise: true}
			} else {
				results[idx] = fetchedItem{ok: true, parsed: parsed, rec: rec, attachments: atts}
			}
			fc := int(fetchedCount.Add(1))
			if fc == len(toFetch) || fc%5 == 0 {
				notify("fetching", len(stubs), out.SkippedExisting, fc, int(errCount.Load()), resultEstimate)
			}
		}(i, stub.ID)
	}
	wg.Wait()

	out.Emails = make([]ParsedEmail, 0, len(results))
	out.Records = make([]Record, 0, len(results))
	for _, r := range results {
		if r.noise {
			out.SkippedNoise++
			continue
		}
		if r.ok {
			out.Emails = append(out.Emails, r.parsed)
			out.Records = append(out.Records, r.rec)
			if len(r.attachments) > 0 {
				out.Attachments[r.rec.ID] = r.attachments
			}
		} else if r.errMsg != "" {
			out.FetchErrors++
			if len(out.Gaps) < 20 {
				out.Gaps = append(out.Gaps, r.errMsg)
			}
		}
	}
	out.Emails, out.Records, out.FoldedCI = FoldCIMachineEmails(out.Emails, out.Records)
	if out.FetchErrors > 20 {
		out.Gaps = append(out.Gaps, fmt.Sprintf("...and %d more message fetch errors", out.FetchErrors-20))
	}
	return out, nil
}

// TryBeginSync acquires an exclusive sync slot for ownerID and initializes live progress.
func (m *GoogleGmailManager) TryBeginSync(ownerID, accountEmail string) (func(), bool) {
	m.progressMu.Lock()
	defer m.progressMu.Unlock()
	if m.activeSync == nil {
		m.activeSync = map[string]bool{}
	}
	if m.progress == nil {
		m.progress = map[string]GmailSyncProgress{}
	}
	if m.activeSync[ownerID] {
		return nil, false
	}
	m.activeSync[ownerID] = true
	now := time.Now().UTC().Format(time.RFC3339)
	m.progress[ownerID] = GmailSyncProgress{
		Running:      true,
		AccountEmail: accountEmail,
		Phase:        "listing",
		StartedAt:    now,
		UpdatedAt:    now,
		Message:      "正在连接 Gmail 并扫描邮件列表…",
	}
	return func() {
		m.progressMu.Lock()
		delete(m.activeSync, ownerID)
		p := m.progress[ownerID]
		p.Running = false
		p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		m.progress[ownerID] = p
		m.progressMu.Unlock()
	}, true
}

// UpdateSyncProgress updates the in-memory live progress snapshot for ownerID.
func (m *GoogleGmailManager) UpdateSyncProgress(ownerID string, fn func(*GmailSyncProgress)) {
	m.progressMu.Lock()
	defer m.progressMu.Unlock()
	if m.progress == nil {
		m.progress = map[string]GmailSyncProgress{}
	}
	p := m.progress[ownerID]
	fn(&p)
	p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.progress[ownerID] = p
}

// GetSyncProgress returns the latest live progress snapshot for ownerID.
func (m *GoogleGmailManager) GetSyncProgress(ownerID string) GmailSyncProgress {
	m.progressMu.Lock()
	defer m.progressMu.Unlock()
	if m.progress == nil {
		return GmailSyncProgress{}
	}
	return m.progress[ownerID]
}

func (m *GoogleGmailManager) gmailBase() string {
	if m.GmailBase != "" {
		return strings.TrimRight(m.GmailBase, "/")
	}
	return googleDefaultGmail
}
