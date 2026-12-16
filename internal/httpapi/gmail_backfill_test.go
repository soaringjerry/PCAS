package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/connectors/googlesync"
	"github.com/soaringjerry/PCAS/internal/memory"
)

type backfillSources struct {
	stubGoogleSources
	afterImport func()
}

func (*backfillSources) ExistingExternalIDs(context.Context, memory.Scope, string, []string) (map[string]bool, error) {
	return map[string]bool{"gmail:known": true}, nil
}

func (s *backfillSources) Ingest(ctx context.Context, scope memory.Scope, req memory.IngestRequest) (memory.IngestResult, error) {
	if req.ExternalID == "gmail:blocked" {
		return memory.IngestResult{}, memory.ErrBlocked
	}
	res, err := s.stubGoogleSources.Ingest(ctx, scope, req)
	if s.afterImport != nil {
		s.afterImport()
	}
	return res, err
}

func gmailBackfillMailbox(t *testing.T, account connectors.GoogleAccount) (memory.Scope, string) {
	t.Helper()
	scope := memory.Scope{OwnerID: memory.NewID(), IsOwner: true}
	account.Email, account.AccessToken, account.ExpiresAt = "owner@example.org", "test", time.Now().Add(time.Hour)
	path := filepath.Join(t.TempDir(), "google-oauth.json")
	raw, err := json.Marshal(map[string]any{"accounts": map[string]connectors.GoogleAccount{string(scope.OwnerID): account}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return scope, path
}

func TestGmailBackfillResumesAfterRestartAndConservesEveryListedMessage(t *testing.T) {
	scope, path := gmailBackfillMailbox(t, connectors.GoogleAccount{
		MaxResults: 5, GmailQuery: "newer_than:30d -category:promotions -category:social",
	})
	owner := string(scope.OwnerID)
	var lists []string
	interrupt := false
	respond := func(r *http.Request) (int, string) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected Gmail write: %s", r.Method)
		}
		switch filepath.Base(r.URL.Path) {
		case "messages":
			q := r.URL.Query()
			if q.Get("q") == "newer_than:365d -in:spam -in:trash" {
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
	if due := server.options.Google.DueAutoSyncAccounts(time.Now().Add(time.Hour)); len(due) != 1 || due[0].Email != "owner@example.org" {
		t.Fatalf("missing next tick: %+v", due)
	}
	interrupt = true
	if _, status, _, _ := server.executeGoogleSync(t.Context(), scope, googlesync.Request{}); status != http.StatusBadGateway {
		t.Fatal(status)
	}
	check(5, 1, 1, 1, 2, "next+page", false)
	interrupt = false
	if out, status, _, _ := server.executeGoogleSync(t.Context(), scope, googlesync.Request{Account: "owner@example.org", Automatic: true}); status != 200 || !out.Backfill {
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

func TestGmailBackfillCapPausesHistoryButKeepsNewMailAndResumesAtSavedPage(t *testing.T) {
	acc := connectors.GoogleAccount{FullBackfill: true}
	acc.BackfillListed, acc.BackfillImported, acc.BackfillPageToken = 298, 298, "history"
	scope, path := gmailBackfillMailbox(t, acc)
	s := &Server{sources: &backfillSources{}}
	s.options.Google = connectors.NewGoogleGmailManager(path)
	var lists []string
	s.options.Google.HTTP.Transport = gmailTransport(func(w http.ResponseWriter, r *http.Request) {
		id := filepath.Base(r.URL.Path)
		if id != "messages" {
			fmt.Fprintf(w, `{"id":%q,"snippet":"Invoice"}`, id)
			return
		}
		q := r.URL.Query()
		lists = append(lists, q.Get("q")+"|"+q.Get("pageToken")+"|"+q.Get("maxResults"))
		switch q.Get("pageToken") {
		case "history":
			io.WriteString(w, `{"messages":[{"id":"a"},{"id":"b"}],"nextPageToken":"resume"}`)
		case "resume":
			io.WriteString(w, `{"messages":[{"id":"c"}],"nextPageToken":"later"}`)
		default:
			io.WriteString(w, `{"messages":[{"id":"new"}]}`)
		}
	})
	run := func(in googlesync.Request, history bool, count int, token string, paused bool) connectors.GoogleStatusView {
		t.Helper()
		out, status, code, _ := s.executeGoogleSync(t.Context(), scope, in)
		if status != 200 || out.Backfill != history || out.Listed != out.Imported+out.Duplicates+out.FilteredNoise+out.Failed {
			t.Fatalf("sync %d %s: %+v", status, code, out)
		}
		view, err := s.options.Google.Status(string(scope.OwnerID), "")
		if err != nil || view.BackfillImported != count || view.BackfillPageToken != token ||
			view.BackfillListed != count+view.BackfillDuplicates+view.BackfillFilteredNoise+view.BackfillFailed ||
			view.BackfillCapReached != paused || view.Accounts[0].BackfillCapReached != paused {
			t.Fatalf("ledger: %+v %v", view, err)
		}
		return view
	}
	run(googlesync.Request{MaxResults: 1000}, true, 300, "resume", true)
	if v := run(googlesync.Request{Automatic: true}, false, 300, "resume", true); v.LastSyncImported != 1 {
		t.Fatal("paused history blocked new mail")
	}
	run(googlesync.Request{Backfill: true, BackfillWindowDays: -1, BackfillMaxImports: new(300)}, false, 300, "resume", true)
	if v := run(googlesync.Request{Backfill: true, BackfillMaxImports: new(301)}, true, 301, "later", true); v.BackfillMaxImports != 301 {
		t.Fatal("raised cap was not saved")
	}
	run(googlesync.Request{ResetBackfill: true, BackfillWindowDays: -1}, true, 0, "", false)
	want := []string{
		"newer_than:365d -in:spam -in:trash|history|2",
		"newer_than:30d -in:spam -in:trash||100",
		"newer_than:30d -in:spam -in:trash||100",
		"newer_than:365d -in:spam -in:trash|resume|1",
		"-in:spam -in:trash||100",
	}
	if !slices.Equal(lists, want) {
		t.Fatalf("queries: %q, want %q", lists, want)
	}
}

type gmailAttachmentRecorder struct {
	memory.Attachments
	googlesync.DerivedAttachmentIngester
	imported []string
}

func (a *gmailAttachmentRecorder) IngestDerivedAttachment(_ context.Context, _ memory.Scope, req memory.IngestRequest, _ memory.Ref, _ io.Reader) (memory.IngestResult, error) {
	a.imported = append(a.imported, req.ExternalID)
	return memory.IngestResult{}, nil
}

func TestGmailBackfillSkipsOldAttachmentDownloadsUnlessEnabled(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		allowOld, syncAttachments bool
		want                      []string
	}{
		{"defaults", false, true, []string{"recent"}},
		{"include old", true, true, []string{"old", "recent"}},
		{"attachments disabled", true, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope, path := gmailBackfillMailbox(t, connectors.GoogleAccount{FullBackfill: true, BackfillAttachments: tc.allowOld})
			s := &Server{sources: &backfillSources{}}
			atts := &gmailAttachmentRecorder{}
			s.options.Attachments = atts
			s.options.Google = connectors.NewGoogleGmailManager(path)
			var downloads []string
			s.options.Google.HTTP.Transport = gmailTransport(func(w http.ResponseWriter, r *http.Request) {
				id := filepath.Base(r.URL.Path)
				switch {
				case id == "messages":
					io.WriteString(w, `{"messages":[{"id":"old"},{"id":"recent"}]}`)
				case strings.Contains(r.URL.Path, "/attachments/"):
					downloads = append(downloads, id)
					io.WriteString(w, `{"data":"YWJj"}`)
				default:
					age := 29
					if id == "old" {
						age = 31
					}
					fmt.Fprintf(w, `{"id":%q,"internalDate":"%d","snippet":"Invoice","payload":{"parts":[{"filename":"invoice.pdf","mimeType":"application/pdf","body":{"attachmentId":%q}}]}}`, id, time.Now().AddDate(0, 0, -age).UnixMilli(), id)
				}
			})
			out, status, _, _ := s.executeGoogleSync(t.Context(), scope, googlesync.Request{SyncAttachments: &tc.syncAttachments})
			slices.Sort(downloads)
			if status != 200 || out.Imported != 2 || !slices.Equal(downloads, tc.want) || len(atts.imported) != len(tc.want) || out.AttachmentsImported != len(tc.want) {
				t.Fatalf("downloads %v, ingested %v, outcome %+v", downloads, atts.imported, out)
			}
			for _, item := range out.Items {
				if !slices.Equal(item.Attachments, []string{"invoice.pdf"}) {
					t.Fatalf("lost filename: %+v", item)
				}
			}
		})
	}
}

func TestInterruptedGmailBackfillCountsCommittedImportsBeforePageReplay(t *testing.T) {
	acc := connectors.GoogleAccount{FullBackfill: true, BackfillMaxImports: 2}
	acc.BackfillPageToken = "retry"
	scope, path := gmailBackfillMailbox(t, acc)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := &Server{sources: &backfillSources{afterImport: cancel}}
	s.options.Google = connectors.NewGoogleGmailManager(path)
	s.options.Google.HTTP.Transport = gmailTransport(func(w http.ResponseWriter, r *http.Request) {
		id := filepath.Base(r.URL.Path)
		if id == "messages" {
			io.WriteString(w, `{"messages":[{"id":"first"},{"id":"second"}]}`)
			return
		}
		fmt.Fprintf(w, `{"id":%q,"snippet":"Invoice"}`, id)
	})
	if _, status, code, _ := s.executeGoogleSync(ctx, scope, googlesync.Request{}); status != http.StatusGatewayTimeout {
		t.Fatalf("expected interruption, got %d %s", status, code)
	}
	view, err := s.options.Google.Status(string(scope.OwnerID), "")
	if err != nil || view.BackfillImported != 1 || view.BackfillFailed != 1 || view.BackfillListed != 2 ||
		view.BackfillPageToken != "retry" || view.BackfillCompletedAt != "" {
		t.Fatalf("lost partial progress: %+v %v", view, err)
	}
}

func TestGmailConfigDistinguishesOmittedPreferencesFromExplicitDefaults(t *testing.T) {
	scope, path := gmailBackfillMailbox(t, connectors.GoogleAccount{})
	s := &Server{}
	s.options.Google = connectors.NewGoogleGmailManager(path)
	save := func(body string) connectors.GoogleStatusView {
		t.Helper()
		r := httptest.NewRequest("PUT", "/v1/connectors/google/config", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.handleGoogleConfig(w, r, scope)
		var v connectors.GoogleStatusView
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatalf("save: %d %s", w.Code, w.Body)
		}
		return v
	}
	save(`{"fullBackfill":true,"backfillWindowDays":-1,"backfillMaxImports":9999,"backfillAttachments":true}`)
	v := save(`{"autoSync":false}`)
	if !v.FullBackfill || v.BackfillWindowDays != -1 || v.BackfillMaxImports != 5000 || !v.BackfillAttachments {
		t.Fatalf("partial update changed history: %+v", v)
	}
	v = save(`{"backfillWindowDays":0,"backfillMaxImports":0,"backfillAttachments":false}`)
	if v.BackfillWindowDays != 365 || v.BackfillMaxImports != 300 || v.BackfillAttachments {
		t.Fatalf("defaults were not restored: %+v", v)
	}
}
