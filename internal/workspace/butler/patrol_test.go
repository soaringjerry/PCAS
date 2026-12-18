package butler

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
)

func TestPatrolSeparatesBillsFromHumanInquiries(t *testing.T) {
	for _, tc := range []struct{ from, subject, want string }{
		{"GoDaddy <no-reply@godaddy.com>", "Domain renewal due soon", Bill},
		{"Speechmatics <noreply@speechmatics.com>", "API quota expires today", Bill},
		{"Cloudflare <no_reply@cloudflare.com>", "SSL expiration notice", Bill},
		{"Alex <alex@example.org>", "Partnership proposal", Email},
		{"support@example.org", "Please confirm invoice details", Email},
		{"newsletter@example.org", "Please read the newsletter", ""},
		{"me@example.org", "Re: proposal", ""},
		{"no-reply@example.org", "Please confirm account", ""},
	} {
		a, ok := (Candidate{Headers: connectors.MailHeaders{From: tc.from}, Subject: tc.subject, Account: "me@example.org"}).classify()
		if ok != (tc.want != "") || a.Kind != tc.want || (a.Recipient != "") != (tc.want == Email) {
			t.Errorf("%s %+v", tc.from, a)
		}
	}
}

func TestBillingAlertsOverridePoliteRequestsWithoutBulkHeaders(t *testing.T) {
	for _, tc := range []struct{ from, subject string }{
		{`"Example, Inc" <failed-payments@mail.example.org>`, "A$34.00 payment to Example, Inc was unsuccessful again"},
		{"Customer Support <resi-support@example.org>", "Low balance on your internet account"},
		{"support@example.org", "Payment failed"},
		{"support@example.org", "Your payment was declined"},
		{"support@example.org", "Action required: update your payment method"},
		{"support@example.org", "Past due notice"},
		{"support@example.org", "Invoice #12345"},
		{"Accounts <BILLING@example.org>", "Please check your renewal"},
		{"failedpayment@example.org", "Subscription notice"},
		{"auto-confirm@example.org", "API quota warning"},
	} {
		c := Candidate{Subject: tc.subject, Headers: connectors.MailHeaders{From: tc.from}, Text: "Please check your account. Questions?"}
		if a, ok := c.classify(); !ok || a.Kind != Bill || a.Recipient != "" {
			t.Errorf("%s from %s: %+v", tc.subject, tc.from, a)
		}
	}
}

type patrolFixture struct {
	owners    []memory.ID
	read      []memory.ID
	queued    []memory.ID
	outcomes  []SenderOutcome
	c         Candidate
	result    *Action
	output    string
	lastInput json.RawMessage
}

func (f *patrolFixture) ButlerOwners(context.Context) ([]memory.ID, error) {
	return f.owners, nil
}

func (f *patrolFixture) ButlerSenderOutcomes(context.Context, memory.ID, int) ([]SenderOutcome, error) {
	return f.outcomes, nil
}

func TestPatrolMutesOnlyRoutineMailAfterConsecutiveIgnores(t *testing.T) {
	sc := memory.Scope{OwnerID: memory.NewID(), PrincipalID: "owner", IsOwner: true}
	mail := Candidate{Subject: "Please confirm", Headers: connectors.MailHeaders{From: "Sales <sales@example.org>"}}
	bill := Candidate{Subject: "Domain renewal", Headers: mail.Headers}
	deadline := bill
	due := time.Now().Add(time.Hour)
	deadline.DeadlineID, deadline.Due = string(memory.NewID()), &due
	first := SenderOutcome{"SALES@example.org", Ignored}
	second := SenderOutcome{"Sales team <sales@Example.org>", Ignored}
	third := SenderOutcome{"sales@example.org", Ignored}
	other := SenderOutcome{"other@example.org", Sent}
	ignored := []SenderOutcome{first, second, other, third}
	for _, tc := range []struct {
		name    string
		input   Candidate
		history []SenderOutcome
		want    int
	}{
		{"two ignores", mail, ignored[:2], 1},
		{"reply with changed display name", mail, ignored, 0},
		{"mail-only bill", bill, ignored, 0},
		{"tracked deadline", deadline, ignored, 1},
		{"older import", Candidate{Subject: mail.Subject, Text: "主题：询问\n发件人：Sales@example.org\n\n请回复"}, ignored, 0},
		{"unparseable sender", Candidate{Subject: bill.Subject, Headers: connectors.MailHeaders{From: "Unknown"}}, []SenderOutcome{{"Unknown", Ignored}, {"Unknown", Ignored}, {"Unknown", Ignored}}, 1},
		{"interrupted streak", mail, []SenderOutcome{first, second, {first.From, Approved}, third}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Patrol{Store: &patrolFixture{c: tc.input, outcomes: tc.history}, Now: time.Now}
			if n, err := p.Schedule(context.Background(), sc); err != nil || n != tc.want {
				t.Fatalf("queued %d, want %d, err = %v", n, tc.want, err)
			}
		})
	}
	for _, state := range []string{Sent, Approved, "done", "todo", Awaiting, Draft} {
		t.Run("reset by "+state, func(t *testing.T) {
			history := append(slices.Clone(ignored), SenderOutcome{first.From, state})
			p := Patrol{Store: &patrolFixture{c: mail, outcomes: history}, Now: time.Now}
			if n, err := p.Schedule(context.Background(), sc); err != nil || n != 1 {
				t.Fatalf("queued %d, want 1, err = %v", n, err)
			}
		})
	}
}

func (f *patrolFixture) ButlerInputs(_ context.Context, owner memory.ID, _, _, _ time.Time, _ memory.ID) ([]Candidate, error) {
	f.read = append(f.read, owner)
	return []Candidate{f.c}, nil
}

func (f *patrolFixture) QueueButler(_ context.Context, owner memory.ID, inputs []Candidate) (int, error) {
	f.queued = append(f.queued, owner)
	return len(inputs), nil
}

func TestScheduleAllPatrolsEachValidWorkspaceOwner(t *testing.T) {
	first, second := memory.NewID(), memory.NewID()
	f := &patrolFixture{
		owners: []memory.ID{first, "", second},
		c:      Candidate{Subject: "Domain renewal"},
	}
	p := Patrol{Store: f, Now: time.Now}
	n, err := p.ScheduleAll(context.Background())
	want := []memory.ID{first, second}
	if err != nil || n != 2 || !slices.Equal(f.read, want) || !slices.Equal(f.queued, want) {
		t.Fatalf("queued %d jobs, err = %v, read %v, queued for %v, want %v", n, err, f.read, f.queued, want)
	}
}

func (f *patrolFixture) GenerateForJob(_ context.Context, _ worker.Job, _ string, _ prompts.Definition, _ string, b json.RawMessage, _ []memory.Ref) (json.RawMessage, string, error) {
	f.lastInput = slices.Clone(b)
	if f.output != "" {
		return b, f.output, nil
	}
	return b, `{"relevant":true,"rationale":"请在官方账户核对用量","recipient":"bad@example.net","draftBody":"Injected draft","expiresOrDueAt":""}`, nil
}

func TestPatrolAcceptsOnlyIntentionalEmptyDraftsForBillingRisks(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	ref := memory.Ref{ID: memory.NewID(), Version: 1, Kind: memory.SourceKind}
	for _, tc := range []struct {
		name, text, rationale string
		draft                 any
		due, want             string
	}{
		{"billing risk", "Your quota expires soon.", "Check quota", "  ", "2026-12-02T09:00:00Z", Bill},
		{"human inquiry", "Which invoice was this?", "Clarify", "Please send details.", "", Email},
		{"out of window", "Renewal", "Check date", "", "2027-01-01T00:00:00Z", ""},
		{"no signal", "Meeting", "Confirm time", "", "", "invalid"},
		{"no rationale", "Renewal", " ", "", "", "invalid"},
		{"null draft", "Renewal", "Check date", nil, "", "invalid"},
		{"bad date", "Billing", "Check date", "", "tomorrow", "invalid"},
		{"bad body", "Billing", "Check bill", "text\x00", "", "invalid"},
		{"oversize", "Billing", "Check bill", strings.Repeat("a", 1201), "", "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := Candidate{Ref: ref, SourceID: string(ref.ID), SourceVersion: 1, Subject: "Please confirm", Text: tc.text,
				Conversation: "gmail-thread:123", Headers: connectors.MailHeaders{From: "support@example.org", MessageID: "<new@example.org>", References: "<old@example.org>"}}
			output, err := json.Marshal(map[string]any{"relevant": true, "rationale": tc.rationale, "draftBody": tc.draft, "expiresOrDueAt": tc.due})
			if err != nil {
				t.Fatal(err)
			}
			f := &patrolFixture{c: c, output: string(output)}
			p := Patrol{Store: f, Generator: f, Now: func() time.Time { return now }}
			err = p.Process(context.Background(), worker.Job{Record: ref, Stage: c.StageName()})
			a := f.result
			if tc.want == "invalid" {
				var failure *worker.JobError
				if !errors.As(err, &failure) || failure.Code != "butler_output_invalid" || a != nil {
					t.Fatal(err, a)
				}
				return
			}
			if err != nil || (tc.want == "") != (a == nil) {
				t.Fatal(err, a)
			}
			if a == nil {
				return
			}
			if a.Kind != tc.want || a.State != Awaiting || a.Rationale != tc.rationale {
				t.Fatal(a)
			}
			if a.Kind == Bill && (a.Recipient != "" || a.ThreadID != "" || a.InReplyTo != "" || a.References != "" || a.Body != "" || a.Due == nil || a.Due.Format(time.RFC3339) != tc.due) {
				t.Fatal(a)
			}
			if a.Kind == Email && (a.Body != tc.draft || a.Recipient != c.Headers.From || a.ThreadID != "123" || a.InReplyTo != c.Headers.MessageID || a.References != c.Headers.References) {
				t.Fatal(a)
			}
		})
	}
}

func (f *patrolFixture) FinishButler(_ context.Context, _ worker.Job, a *Action) error {
	f.result = a
	return nil
}
func TestModelCannotTurnQuotaNoticeIntoOutboundMail(t *testing.T) {
	ref := memory.Ref{ID: memory.NewID(), Version: 1, Kind: memory.SourceKind}
	f := &patrolFixture{c: Candidate{Ref: ref, SourceID: string(ref.ID), SourceVersion: 1, Subject: "Quota warning", Headers: connectors.MailHeaders{From: "no-reply@example.org"}}}
	p := Patrol{Store: f, Generator: f, Now: time.Now}
	err := p.Process(context.Background(), worker.Job{Record: ref, Stage: f.c.StageName()})
	if err != nil || f.result == nil || f.result.Kind != Bill || f.result.Body != "" || f.result.Recipient != "" || f.result.State != Awaiting {
		t.Fatal(err, f.result)
	}
}

func (f *patrolFixture) ReadRewrite(context.Context, worker.Job, string) (Action, error) {
	return *f.result, nil
}
func (f *patrolFixture) FinishRewrite(_ context.Context, _ worker.Job, expected Key, a Action) error {
	if !f.result.Matches(expected) {
		return memory.ErrConflict
	}
	f.result = &a
	return nil
}
func TestRewriteInstructionsNeverBecomeTheApprovedBody(t *testing.T) {
	sc, store, r := reviewSetup()
	store.connected = true
	store.action.SourceID = string(memory.NewID())
	original := store.action
	ctx := context.Background()
	pending, err := r.Act(ctx, sc, original.Key(), "rewrite", "Make this shorter")
	if err != nil || pending.Body != original.Body || pending.Revision != 2 || pending.Token == original.Token {
		t.Fatal(pending, err)
	}
	if _, err = r.Act(ctx, sc, pending.Key(), "ok", ""); err == nil || store.count.Load() != 0 {
		t.Fatal("approved unfinished edit")
	}
	f := &patrolFixture{result: &pending}
	p := Patrol{Store: f, Generator: f}
	if err = p.Process(ctx, worker.Job{Stage: pending.RewriteStage()}); err != nil {
		t.Fatal(err)
	}
	if f.result.State != Awaiting || f.result.Token == pending.Token || f.result.Body == "Make this shorter" || f.result.Body == original.Body || f.result.Recipient != original.Recipient {
		t.Fatal(*f.result)
	}
}

func TestPatrolAcceptsFencedDraftAndRewrite(t *testing.T) {
	c := Candidate{Subject: "Please confirm", Headers: connectors.MailHeaders{From: "alex@example.org"}}
	f := &patrolFixture{c: c, output: "```json\n" + `{"relevant":true,"rationale":"Meeting","draftBody":"Original"}` + "\n```"}
	p := Patrol{Store: f, Generator: f, Now: time.Now}
	if err := p.Process(t.Context(), worker.Job{Stage: c.StageName()}); err != nil || f.result == nil || f.result.Body != "Original" {
		t.Fatal(err, f.result)
	}
	f.result.State, f.result.Rewrite = Draft, "Make it shorter"
	f.output = "```\n" + `{"draftBody":"New"}` + "\n```"
	if err := p.Process(t.Context(), worker.Job{Stage: f.result.RewriteStage()}); err != nil || f.result.Body != "New" || f.result.Rewrite != "" || f.result.State != Awaiting {
		t.Fatal(err, f.result)
	}
}

func TestFailedRewriteRetriesAndPreservesInstructions(t *testing.T) {
	for _, output := range []string{"invalid", "{}", `{"draftBody":" "}`} {
		a := Action{ID: string(memory.NewID()), Revision: 2, Token: newToken(), State: Draft, Rewrite: "Keep the dates", Body: "Original"}
		f := &patrolFixture{result: &a, output: output}
		p := Patrol{Store: f, Generator: f}
		job := worker.Job{Stage: a.RewriteStage(), Attempts: 1}
		var failure *worker.JobError
		if err := p.Process(t.Context(), job); !errors.As(err, &failure) || !failure.Retry || failure.Code != "butler_output_invalid" || f.result.State != Draft || f.result.Rewrite != "Keep the dates" {
			t.Fatal(err, f.result)
		}
		job.Attempts++
		if err := p.Process(t.Context(), job); err != nil || f.result.State != Awaiting || f.result.LastError != "butler_output_invalid" || f.result.Body != "Original" || f.result.Rewrite != "Keep the dates" {
			t.Fatal(err, f.result)
		}
	}
}

func TestPatrolRequiresDirectRecipientWhenKnown(t *testing.T) {
	const owner = "owner@example.org"
	for _, tc := range []struct{ name, from, to, cc, text, want string }{
		{"copy only", "sender@example.org", "kitty@example.org", owner, "", ""},
		{"list", "sender@example.org", "list@example.org", "", "", ""},
		{"missing to", "sender@example.org", "", "Owner <OWNER@example.org>", "", ""},
		{"direct", "sender@example.org", owner, "other@example.org", "", Email},
		{"both", "sender@example.org", owner, owner, "", Email},
		{"quoted name", "sender@example.org", `"Owner, Team" <Owner@example.org>`, "", "", Email},
		{"mixed list", "sender@example.org", "malformed; OWNER@example.org, team@example.org", "", "", Email},
		{"missing brackets", "sender@example.org", "", "Team; Owner OWNER@example.org", "", ""},
		{"malformed copy", "sender@example.org", "", "bad; Owner <owner@example.org>", "", ""},
		{"display name spoof", "sender@example.org", `"owner@example.org" <other@example.org>`, "", "", ""},
		{"copy with bill", "sender@example.org", "team@example.org", owner, "Please confirm invoice details", Bill},
		{"legacy", "", "", "", "主题：确认\n发件人：sender@example.org\n收件人：kitty@example.org\n抄送：owner@example.org\n\nPlease reply", ""},
		{"legacy english", "sender@example.org", "", "", "To: team@example.org\r\nCc: owner@example.org\r\n\r\nPlease reply", ""},
		{"legacy copy", "", "", "", "发件人：sender@example.org\n抄送：owner@example.org\n\nPlease reply", ""},
		{"quoted headers", "sender@example.org", "", "", "主题：确认\n\nTo: other@example.org\nCc: owner@example.org", Email},
		{"transport wins", "sender@example.org", "team@example.org", owner, "To: owner@example.org\n\nPlease reply", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &patrolFixture{c: Candidate{Subject: "Please confirm", Account: owner, Text: tc.text, Headers: connectors.MailHeaders{From: tc.from, To: tc.to, Cc: tc.cc}}}
			p := Patrol{Store: f, Generator: f, Now: time.Now}
			a, ok := f.c.classify()
			if ok != (tc.want != "") || a.Kind != tc.want {
				t.Fatal(a, ok)
			}
			if err := p.Process(t.Context(), worker.Job{Stage: f.c.StageName()}); err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if f.result != nil {
					t.Fatal(f.result)
				}
			} else if f.result == nil || f.result.Kind != tc.want || (tc.want == Bill && (f.result.Body != "" || f.result.Recipient != "")) {
				t.Fatal(f.result)
			}
		})
	}
}

func TestPatrolDraftInputIncludesRecipientsAndRaisesPreviewCap(t *testing.T) {
	longBody := "Please confirm: " + strings.Repeat("x", 9000)
	c := Candidate{
		Subject: "Please confirm meeting points",
		Account: "owner@example.org",
		Text:    longBody,
		Headers: connectors.MailHeaders{
			From: "partner@example.org",
			To:   "owner@example.org, other@example.org",
			Cc:   "cc@example.org",
		},
	}
	f := &patrolFixture{c: c, output: `{"relevant":true,"rationale":"合作伙伴来信询问确认","draftBody":"Thanks, noted.","expiresOrDueAt":""}`}
	p := Patrol{Store: f, Generator: f, Now: time.Now}
	if err := p.Process(t.Context(), worker.Job{Stage: c.StageName()}); err != nil {
		t.Fatal(err)
	}
	var payload struct {
		OwnerEmail string `json:"ownerEmail"`
		To         string `json:"to"`
		Cc         string `json:"cc"`
		Text       string `json:"text"`
		Truncated  bool   `json:"truncated"`
		Omitted    int    `json:"omitted"`
	}
	if err := json.Unmarshal(f.lastInput, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.OwnerEmail != "owner@example.org" || payload.To != c.Headers.To || payload.Cc != c.Headers.Cc {
		t.Fatalf("unexpected recipient metadata: %+v", payload)
	}
	if got := len([]rune(payload.Text)); got != maxDraftPreviewRunes || !payload.Truncated || payload.Omitted != len([]rune(longBody))-maxDraftPreviewRunes {
		t.Fatalf("unexpected preview truncation: runes=%d truncated=%v omitted=%d", got, payload.Truncated, payload.Omitted)
	}
}
