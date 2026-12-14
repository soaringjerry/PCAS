package butler

import (
	"context"
	"encoding/base64"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type reviewFixture struct {
	ReviewStore
	mu        sync.Mutex
	action    Action
	states    []string
	tasks     []workspace.Item
	count     atomic.Int32
	connected bool
	failure   error
}

func (f *reviewFixture) ChangeButler(_ context.Context, _ memory.Scope, _ Key, fn Mutation) (Action, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.action
	item, err := fn(&a)
	if err == nil {
		f.action = a
		f.states = append(f.states, a.State)
		if item != nil {
			f.tasks = append(f.tasks, *item)
		}
	}
	return a, err
}
func (f *reviewFixture) Status(string, string) (connectors.SenderStatus, error) {
	return connectors.SenderStatus{Connected: f.connected, Email: "me@example.net"}, nil
}
func (f *reviewFixture) SendReply(context.Context, string, string, connectors.GmailReply) (string, error) {
	f.count.Add(1)
	return "gmailID", f.failure
}
func reviewSetup() (memory.Scope, *reviewFixture, Review) {
	scope := memory.Scope{OwnerID: memory.NewID(), PrincipalID: "owner", IsOwner: true}
	f := &reviewFixture{action: Action{ID: string(memory.NewID()), Kind: Email, Recipient: "partner@example.net", Subject: "Proposal", Body: "Thank you", Revision: 1, Token: newToken(), State: Awaiting}}
	return scope, f, Review{Store: f, Sender: f}
}

func TestApprovalRequiresConnectionAndCurrentRevision(t *testing.T) {
	scope, f, r := reviewSetup()
	ctx := context.Background()
	key := f.action.Key()
	if _, err := r.Act(ctx, scope, key, "ok", ""); !errors.Is(err, connectors.ErrGoogleNotConnected) || f.action.State != Awaiting {
		t.Fatal(err, f.action)
	}
	edited, err := r.Act(ctx, scope, key, "ed", "New text")
	if err != nil || edited.State != Awaiting || edited.Token == key.Token || edited.Body != "New text" || edited.Revision != 2 {
		t.Fatal(err, edited)
	}
	raw, err := base64.RawURLEncoding.DecodeString(edited.Token)
	if err != nil || len(raw) != 24 {
		t.Fatal(err, len(raw))
	}
	f.connected = true
	for _, stale := range []Key{key, {ID: key.ID, Token: edited.Token, Revision: 1}, {ID: key.ID, Token: key.Token, Revision: 2}} {
		if _, err = r.Act(ctx, scope, stale, "ok", ""); !errors.Is(err, memory.ErrConflict) {
			t.Fatal(err)
		}
	}
	if f.count.Load() != 0 {
		t.Fatal("sent stale draft")
	}
}

func TestConcurrentApprovalsSubmitOnceEvenAfterTimeout(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{{nil, Sent}, {context.DeadlineExceeded, Uncertain}, {connectors.ErrSendUncertain, Uncertain}, {errors.New("rejected"), Failed}} {
		scope, f, r := reviewSetup()
		f.connected = true
		f.failure = tc.err
		k := f.action.Key()
		var wg sync.WaitGroup
		for range 12 {
			wg.Go(func() { _, _ = r.Act(context.Background(), scope, k, "ok", "") })
		}
		wg.Wait()
		if f.count.Load() != 1 || len(f.states) != 3 || f.states[0] != Approved || f.states[1] != Sending || f.states[2] != tc.want {
			t.Fatal(f.states, f.count.Load())
		}
		if tc.want == Sent && (f.action.SentID != "gmailID" || f.action.ExecutedAt == nil) {
			t.Fatal(f.action)
		}
	}
}

func TestBillButtonsCannotSendAndCreateOnlyOneLinkedTask(t *testing.T) {
	scope, f, r := reviewSetup()
	f.connected = true
	due := time.Now().Add(time.Hour)
	f.action.Kind = Bill
	f.action.SourceID = string(memory.NewID())
	f.action.SourceVersion = 4
	f.action.Due = &due
	k := f.action.Key()
	if _, err := r.Act(context.Background(), scope, k, "ok", ""); err == nil {
		t.Fatal("bill accepted send")
	}
	for range 2 {
		_, _ = r.Act(context.Background(), scope, k, "td", "")
	}
	if f.count.Load() != 0 || len(f.tasks) != 1 || f.tasks[0].Sources[0].SourceID != f.action.SourceID || f.tasks[0].Due != due.Format(time.RFC3339) || f.action.ExecutedAt == nil {
		t.Fatal(f.action, f.tasks)
	}
}
