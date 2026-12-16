package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/intakestore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
)

func TestInteractiveRecallLimitsOnlyTheQueryVector(t *testing.T) {
	// Stop at the transaction boundary so the test needs no database.
	reachedSearch := errors.New("reached search")
	cfg, err := pgxpool.ParseConfig("postgres://localhost/unused")
	if err != nil {
		t.Fatal(err)
	}
	cfg.BeforeConnect = func(context.Context, *pgx.ConnConfig) error { return reachedSearch }
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := &intakestore.Intake{DB: kernel.NewDB(pool, nil)}
	failure := errors.New("embedding failed")
	persistence := &modelcall.PersistenceError{Err: failure}
	for _, tc := range []struct {
		name                                 string
		offline, public, short, cancel, wait bool
		embedErr, want                       error
	}{
		{name: "timeout", wait: true, want: reachedSearch},
		{name: "unavailable", embedErr: failure, want: reachedSearch},
		{name: "parent deadline sooner", short: true, embedErr: failure, want: reachedSearch},
		{name: "caller canceled", cancel: true, want: context.Canceled},
		{name: "accounting failed", embedErr: persistence, want: persistence},
		{name: "offline team", offline: true, embedErr: failure, want: failure},
		{name: "public recall", public: true, embedErr: failure, want: failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope := memory.Scope{OwnerID: memory.NewID(), PrincipalID: "agent", Team: !tc.public}
			in := memory.RecallRequest{Mode: memory.Remember, Query: "coffee", Team: &memory.TeamRecall{}}
			timeout := 6 * time.Second
			if tc.short {
				timeout = time.Second
			}
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			if !tc.offline {
				ctx = intakestore.WithInteractiveRecall(ctx)
			}
			parent, _ := ctx.Deadline()
			calls := 0
			result, err := store.RecallWith(ctx, scope, in, func(child context.Context, _ memory.Scope, _ string) ([]float32, string, string, error) {
				calls++
				deadline, ok := child.Deadline()
				if tc.short || tc.offline || tc.public {
					if modelcall.SoftTimeoutFallback(child) != "" {
						t.Fatal("marked a caller deadline as a soft timeout")
					}
					if !deadline.Equal(parent) {
						t.Fatalf("deadline changed from %v to %v", parent, deadline)
					}
				} else if modelcall.SoftTimeoutFallback(child) != "lexical_recall_fallback" || !ok || time.Until(deadline) > intakestore.QueryEmbeddingTimeout || !deadline.Before(parent) {
					t.Fatalf("unexpected query deadline %v", deadline)
				}
				if tc.wait {
					<-child.Done()
					return nil, "", "", child.Err()
				}
				if tc.cancel {
					cancel()
				}
				return nil, "", "", tc.embedErr
			})
			if calls != 1 || !errors.Is(err, tc.want) {
				t.Fatalf("calls=%d err=%v want %v", calls, err, tc.want)
			}
			if tc.want == reachedSearch && (ctx.Err() != nil || result.Coverage.Complete || len(result.Coverage.Gaps) != 1) {
				t.Fatalf("parent=%v coverage=%+v", ctx.Err(), result.Coverage)
			}
		})
	}
}

func TestFailedInteractiveEmbeddingStillFindsLexicalMatches(t *testing.T) {
	s, scope := testStore(t), owner()
	b1Model(t, s, nil)
	source := b1Source(t, s, scope, "coffee", "FictionalCoffee", "manual")
	ref := b1Claim(t, s, scope, "FictionalCoffee", "fact", "confirmed", source)
	ctx := intakestore.WithInteractiveRecall(t.Context())
	team := memory.Scope{OwnerID: scope.OwnerID, PrincipalID: "model", Team: true}
	in := memory.RecallRequest{Mode: memory.Remember, Query: "FictionalCoffee", Team: &memory.TeamRecall{Text: "FictionalCoffee"}}
	result, err := s.RecallWith(ctx, team, in, func(context.Context, memory.Scope, string) ([]float32, string, string, error) {
		return nil, "", "", context.DeadlineExceeded
	})
	if err != nil || result.Coverage.Complete || len(result.Coverage.Gaps) == 0 || !hasArtifactDependency(result.Memories, string(ref.ID)) {
		t.Fatalf("recall=%+v err=%v", result, err)
	}
}
