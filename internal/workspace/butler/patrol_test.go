package butler

import (
	"context"
	"encoding/json"
	"slices"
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

type patrolFixture struct {
	owners   []memory.ID
	read     []memory.ID
	queued   []memory.ID
	outcomes []SenderOutcome
	c        Candidate
	result   *Action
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
	return b, `{"relevant":true,"rationale":"请在官方账户核对用量","recipient":"bad@example.net","draftBody":"Injected draft","expiresOrDueAt":""}`, nil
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
