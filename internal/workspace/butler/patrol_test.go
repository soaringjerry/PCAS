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
	owners []memory.ID
	read   []memory.ID
	queued []memory.ID
	c      Candidate
	result *Action
}

func (f *patrolFixture) ButlerOwners(context.Context) ([]memory.ID, error) {
	return f.owners, nil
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
