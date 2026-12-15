package connectors

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestGmailBackfillRescuesBusinessAndOperationalMailBeforeFilteringBulk(t *testing.T) {
	bulk := EmailSignals{Labels: []string{"CATEGORY_PROMOTIONS"}, ListUnsubscribe: "<mailto:leave@example.org>", Precedence: "bulk"}
	for _, em := range []ParsedEmail{
		{From: "GoDaddy", Subject: "Your domain is expiring"},
		{From: "Speechmatics", Subject: "Heads up", BodyText: "Your API credits are running low"},
		{From: "OpenRouter", Subject: "Balance alert"},
		{From: "Cloudflare", Subject: "SSL certificate renewal"},
		{From: "Stripe", Subject: "Payment failed"},
		{From: "GitHub", Subject: "New sign-in detected"},
		{Subject: "Tax receipt for order #123"},
		{Attachments: []string{"invoice-123.pdf"}},
		{Subject: "订阅即将到期，请及时续费"},
		{Subject: "账户余额不足，API 配额已用尽"},
		{Subject: "发票与退款"},
		{Subject: "Partnership opportunity"},
		{Subject: "A quick question", BodyText: "We would like to collaborate with your team."},
		{Subject: "学术合作邀请"},
		{Subject: "Re: Friday"},
	} {
		if got := ClassifyEmailValue(em, bulk); got != EmailHighValue {
			t.Errorf("lost %+v: %v", em, got)
		}
	}
	for _, signals := range []EmailSignals{{Precedence: "BULK"}, {Labels: []string{"CATEGORY_SOCIAL"}}, {Labels: []string{"CATEGORY_PROMOTIONS"}}, {ListUnsubscribe: "<https://example.org>"}} {
		em := ParsedEmail{From: "news@example.org", Subject: "Weekend sale, 40% off", BodyText: "Order now! Offer expires tonight. Manage your subscription. 取消订阅"}
		if ClassifyEmailValue(em, signals) != EmailBulkNoise {
			t.Errorf("kept marketing with %+v", signals)
		}
		signals.InReplyTo = "<original>"
		if ClassifyEmailValue(em, signals) == EmailBulkNoise {
			t.Error("discarded a direct reply")
		}
	}
	human := ParsedEmail{From: "Alice <alice@studio.example>", Subject: "A quick question"}
	if ClassifyEmailValue(human, EmailSignals{Labels: bulk.Labels}) == EmailBulkNoise {
		t.Error("lost human mail on Gmail category alone")
	}
}

func TestGmailPaginationFiltersBulkOnlyWithBackfillEnabled(t *testing.T) {
	m := NewGoogleGmailManager(filepath.Join(t.TempDir(), "google-oauth.json"))
	m.HTTP.Transport = xTransport(func(r *http.Request) *http.Response {
		switch r.URL.Path {
		case "/gmail/v1/users/me/messages":
			return xResponse(200, `{"messages":[{"id":"sale"},{"id":"quota"}]}`)
		case "/gmail/v1/users/me/messages/sale":
			return xResponse(200, `{"id":"sale","labelIds":["CATEGORY_PROMOTIONS"],"snippet":"Flash sale!"}`)
		default:
			return xResponse(200, `{"id":"quota","labelIds":["CATEGORY_SOCIAL"],"snippet":"API quota exceeded","payload":{"headers":[{"name":"List-Unsubscribe","value":"mailto:leave@example.org"}]}}`)
		}
	})
	for _, enabled := range []bool{false, true} {
		res, err := m.FetchGmailMessagesPaged(t.Context(), "token", GmailFetchOptions{FullBackfill: enabled})
		if err != nil || res.TotalListed != 2 || len(res.Records)+res.SkippedNoise != 2 ||
			enabled && (res.SkippedNoise != 1 || res.Records[0].ID != "gmail:quota") || !enabled && res.SkippedNoise != 0 {
			t.Fatalf("enabled=%t: %+v %v", enabled, res, err)
		}
	}
}

func TestBackfillToggleResetsOnlySelectedMailboxAndIgnoresClientCounters(t *testing.T) {
	m := NewGoogleGmailManager(filepath.Join(t.TempDir(), "google-oauth.json"))
	primary := GoogleAccount{Email: "main@example.org", FullBackfill: true}
	primary.BackfillPageToken = "main-page"
	extra := GoogleAccount{Email: "other@example.org"}
	extra.BackfillListed, extra.BackfillCompletedAt = 12, "old"
	if err := m.writeFileLocked(googleOAuthFile{
		Accounts:      map[string]GoogleAccount{"o": primary},
		ExtraAccounts: map[string][]GoogleAccount{"o": {extra}},
	}); err != nil {
		t.Fatal(err)
	}
	on := true
	in := GoogleConfigInput{Account: extra.Email, FullBackfill: &on}
	in.BackfillListed, in.BackfillPageToken = 999, "forged"
	view, err := m.SaveConfig("o", "", in)
	if err != nil || view.BackfillPageToken != "main-page" || !view.Accounts[1].FullBackfill || view.Accounts[1].GmailBackfill != (GmailBackfill{}) {
		t.Fatalf("wrong reset: %+v %v", view, err)
	}
	if err := m.RecordAccountSyncStats("o", extra.Email, GoogleSyncStats{Backfill: &GmailBackfill{}, Fetched: 1, Imported: 1, NextPageToken: "resume"}); err != nil {
		t.Fatal(err)
	}
	view, err = m.SaveConfig("o", "", in)
	if err != nil || view.Accounts[1].BackfillPageToken != "resume" {
		t.Fatalf("lost cursor: %+v %v", view, err)
	}
	in.ResetBackfill = true
	if _, err := m.SaveConfig("o", "", in); err != nil {
		t.Fatal(err)
	}
	if err := m.RecordAccountSyncStats("o", extra.Email, GoogleSyncStats{Backfill: &view.Accounts[1].GmailBackfill}); err == nil {
		t.Fatal("stale batch overwrote reset")
	}
}

func TestOldAssignmentsDoNotCreateStudios(t *testing.T) {
	now := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	em := ParsedEmail{Subject: "COMP3121 Assignment", Date: now.AddDate(-1, 0, 0)}
	if AnalyzeEmailForStudio(em, now).Detected {
		t.Fatal("old assignment proposed a project")
	}
}

func TestGmailBackfillPreservesAccountFiltersExceptCategoryExclusions(t *testing.T) {
	acc := GoogleAccount{FullBackfill: true, GmailQuery: "newer_than:90d -category:promotions -category:social"}
	if query := acc.IncrementalQuery(""); query != "newer_than:90d" {
		t.Errorf("saved filter: %q", query)
	}
	if query := acc.IncrementalQuery("in:inbox -CATEGORY:Promotions"); query != "in:inbox" {
		t.Errorf("manual filter: %q", query)
	}
	acc.FullBackfill = false
	if query := acc.IncrementalQuery(""); query != acc.GmailQuery {
		t.Errorf("unexpected change to custom search: %q", query)
	}
}

func TestGmailBackfillBoundsUnlessAllTimeExplicitlySelected(t *testing.T) {
	for days, query := range map[int]string{
		0:    "newer_than:365d -in:spam -in:trash",
		-2:   "newer_than:365d -in:spam -in:trash",
		-1:   "-in:spam -in:trash",
		1:    "newer_than:30d -in:spam -in:trash",
		180:  "newer_than:180d -in:spam -in:trash",
		9999: "newer_than:3650d -in:spam -in:trash",
	} {
		if got := (GoogleAccount{BackfillWindowDays: days}).BackfillQuery(); got != query {
			t.Errorf("window %d: got %q, want %q", days, got, query)
		}
	}
	for limit, want := range map[int]int{-1: 300, 0: 300, 1: 1, 1000: 1000, 5001: 5000} {
		if got := (GoogleAccount{BackfillMaxImports: limit}).EffectiveBackfillMaxImports(); got != want {
			t.Errorf("cap %d: got %d, want %d", limit, got, want)
		}
	}
}

func TestBackfillWindowChangeResetsOnlyTheAffectedQuery(t *testing.T) {
	m := NewGoogleGmailManager(filepath.Join(t.TempDir(), "google-oauth.json"))
	acc := GoogleAccount{Email: "one@example.org", FullBackfill: true}
	acc.BackfillListed, acc.BackfillImported, acc.BackfillPageToken = 300, 300, "next"
	if err := m.writeFileLocked(googleOAuthFile{Accounts: map[string]GoogleAccount{"o": acc}}); err != nil {
		t.Fatal(err)
	}
	view, err := m.SaveConfig("o", "", GoogleConfigInput{BackfillWindowDays: 365})
	if err != nil || !view.BackfillCapReached || !view.Accounts[0].BackfillCapReached || view.BackfillMaxImports != 300 ||
		view.BackfillAttachments || view.GmailBackfill != acc.GmailBackfill {
		t.Fatalf("expected paused defaults: %+v %v", view, err)
	}
	view, err = m.SaveConfig("o", "", GoogleConfigInput{BackfillMaxImports: 600, BackfillAttachments: true})
	if err != nil || view.BackfillCapReached || !view.BackfillAttachments || view.GmailBackfill != acc.GmailBackfill {
		t.Fatalf("changing cap or attachments lost progress: %+v %v", view, err)
	}
	view, err = m.SaveConfig("o", "", GoogleConfigInput{BackfillWindowDays: -1})
	if err != nil || view.GmailBackfill != (GmailBackfill{}) || view.BackfillWindowDays != -1 ||
		view.Accounts[0].BackfillWindowDays != -1 || view.Accounts[0].BackfillMaxImports != 600 || !view.Accounts[0].BackfillAttachments {
		t.Fatalf("window change: %+v %v", view, err)
	}
	if err := m.RecordAccountSyncStats("o", acc.Email, GoogleSyncStats{Backfill: &GmailBackfill{}, BackfillWindowDays: 365, NextPageToken: "stale"}); err == nil {
		t.Fatal("first page from an obsolete query advanced the new cursor")
	}
}

func TestLegacyAllTimeCursorCannotResumeUnderDefaultWindow(t *testing.T) {
	var acc GoogleAccount
	if err := json.Unmarshal([]byte(`{"fullBackfill":true,"backfillPageToken":"old","backfillListed":300,"backfillImported":300}`), &acc); err != nil {
		t.Fatal(err)
	}
	if acc.BackfillPageToken != "" || !acc.BackfillCapReached() || acc.EffectiveBackfillWindowDays() != 365 {
		t.Fatalf("unsafe upgrade: %+v", acc)
	}
}
