package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
)

type backfillSources struct{ stubGoogleSources }

func (*backfillSources) ExistingExternalIDs(context.Context, memory.Scope, string, []string) (map[string]bool, error) {
	return map[string]bool{"gmail:known": true}, nil
}

func (s *backfillSources) Ingest(ctx context.Context, scope memory.Scope, req memory.IngestRequest) (memory.IngestResult, error) {
	if req.ExternalID == "gmail:blocked" {
		return memory.IngestResult{}, memory.ErrBlocked
	}
	return s.stubGoogleSources.Ingest(ctx, scope, req)
}

func TestGmailBackfillResumesAfterRestartAndConservesEveryListedMessage(t *testing.T) {
	scope := memory.Scope{OwnerID: memory.NewID(), IsOwner: true}
	owner := string(scope.OwnerID)
	path := filepath.Join(t.TempDir(), "google-oauth.json")
	account := connectors.GoogleAccount{Email: "owner@example.org", AccessToken: "test", ExpiresAt: time.Now().Add(time.Hour), MaxResults: 5, GmailQuery: "newer_than:30d -category:promotions -category:social"}
	raw, err := json.Marshal(map[string]any{"accounts": map[string]connectors.GoogleAccount{owner: account}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}

	var lists []string
	interrupt := false
	respond := func(r *http.Request) (int, string) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected Gmail write: %s", r.Method)
		}
		switch filepath.Base(r.URL.Path) {
		case "messages":
			q := r.URL.Query()
			if q.Get("q") == connectors.FullBackfillGmailQuery {
				lists = append(lists, "history:"+q.Get("pageToken"))
				switch q.Get("pageToken") {
				case "":
					return 200, `{"messages":[{"id":"known"},{"id":"sale"},{"id":"domain"},{"id":"blocked"},{"id":"gone"}],"nextPageToken":"next+page"}`
				case "next+page":
					if interrupt {
						return 403, ""
					}
					return 200, `{"messages":[{"id":"quota"},{"id":"partner"},{"id":"domain"}]}`
				}
			} else if q.Get("q") == connectors.DefaultGmailQuery && !strings.Contains(q.Get("q"), "-category:") && q.Get("pageToken") == "" {
				lists = append(lists, "newest")
				return 200, `{"messages":[{"id":"new"}]}`
			}
			t.Errorf("unexpected search %v", q)
		case "sale":
			return 200, `{"id":"sale","payload":{"headers":[{"name":"List-Unsubscribe","value":"<mailto:leave@example.org>"}]},"snippet":"Flash sale"}`
		case "domain":
			return 200, `{"id":"domain","labelIds":["CATEGORY_PROMOTIONS"],"snippet":"Your GoDaddy domain expires soon"}`
		case "blocked":
			return 200, `{"id":"blocked","snippet":"private"}`
		case "gone":
			return 404, ""
		case "quota":
			return 200, `{"id":"quota","labelIds":["CATEGORY_SOCIAL"],"snippet":"Speechmatics credits running low"}`
		case "partner":
			return 200, `{"id":"partner","payload":{"headers":[{"name":"Precedence","value":"bulk"}]},"snippet":"Business partnership"}`
		case "new":
			return 200, `{"id":"new","labelIds":["CATEGORY_PROMOTIONS"],"snippet":"Invoice"}`
		default:
			t.Errorf("unexpected detail request %v", r.URL)
		}
		return 400, ""
	}
	transport := gmailTransport(func(w http.ResponseWriter, r *http.Request) {
		status, body := respond(r)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	})
	server := &Server{sources: &backfillSources{}}
	restart := func() {
		server.options.Google = connectors.NewGoogleGmailManager(path)
		server.options.Google.HTTP.Transport = transport
	}
	restart()
	check := func(listed, imported, duplicates, filtered, failed int, token string, complete bool) {
		t.Helper()
		view, err := server.options.Google.Status(owner, "")
		if err != nil {
			t.Fatal(err)
		}
		if !view.FullBackfill || view.BackfillPageToken != token || (view.BackfillCompletedAt != "") != complete ||
			view.BackfillListed != listed || view.BackfillImported != imported || view.BackfillDuplicates != duplicates ||
			view.BackfillFilteredNoise != filtered || view.BackfillFailed != failed ||
			view.BackfillListed != view.BackfillImported+view.BackfillDuplicates+view.BackfillFilteredNoise+view.BackfillFailed ||
			view.Accounts[0].GmailBackfill != view.GmailBackfill {
			t.Fatalf("bad ledger: %+v", view)
		}
	}
	post := func(body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		server.handleGoogleSync(rec, httptest.NewRequest("POST", "/v1/connectors/google/sync", strings.NewReader(body)), scope)
		if rec.Code != 200 {
			t.Fatal(rec.Code, rec.Body.String())
		}
	}
	post(`{"backfill":true,"pageToken":"untrusted","query":"in:inbox"}`)
	restart()
	check(5, 1, 1, 1, 2, "next+page", false)
	if due := server.options.Google.DueAutoSyncAccounts(time.Now().Add(time.Hour)); len(due) != 1 || due[0].Email != account.Email {
		t.Fatalf("missing next tick: %+v", due)
	}
	interrupt = true
	if _, status, _, _ := server.executeGoogleSync(t.Context(), scope, googleSyncRequest{}); status != http.StatusBadGateway {
		t.Fatal(status)
	}
	check(5, 1, 1, 1, 2, "next+page", false)
	interrupt = false
	if out, status, _, _ := server.executeGoogleSync(t.Context(), scope, googleSyncRequest{Account: account.Email, automatic: true}); status != 200 || !out.Backfill {
		t.Fatalf("%d %+v", status, out)
	}
	check(8, 3, 2, 1, 2, "", true)
	post("{}")
	check(8, 3, 2, 1, 2, "", true)
	post(`{"resetBackfill":true}`)
	check(5, 0, 2, 1, 2, "next+page", false)
	if got := strings.Join(lists, ","); got != "history:,history:next+page,newest,history:next+page,newest,history:" {
		t.Fatalf("unexpected sequence %s", got)
	}
}
