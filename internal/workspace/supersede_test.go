package workspace

import (
	"context"
	"sync"
	"testing"
)

func TestSupersedeCancelsOnlyBeforeWrite(t *testing.T) {
	parent := t.Context()
	if !CommitSupersedePoint(parent) || IsSuperseded(parent) {
		t.Fatal("ordinary turn blocked")
	}
	ctx, c := WithSupersede(parent)
	if !c.TrySupersede() || ctx.Err() != context.Canceled || !c.TrySupersede() || !IsSuperseded(ctx) || CommitSupersedePoint(context.WithoutCancel(ctx)) {
		t.Fatal("superseded turn can still write")
	}
	ctx, c = WithSupersede(parent)
	if !CommitSupersedePoint(ctx) || !CommitSupersedePoint(ctx) || c.TrySupersede() || ctx.Err() != nil || IsSuperseded(ctx) {
		t.Fatal("write winner was interrupted")
	}
}

func TestConcurrentSupersedeAndWriteAgreeOnWinner(t *testing.T) {
	for range 100 {
		ctx, c := WithSupersede(t.Context())
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				<-start
				if c.TrySupersede() == CommitSupersedePoint(ctx) {
					t.Error("expected exactly one winner")
				}
			})
			wg.Go(func() {
				<-start
				if CommitSupersedePoint(ctx) == c.TrySupersede() {
					t.Error("inconsistent winner")
				}
			})
		}
		close(start)
		wg.Wait()
		if c.IsSuperseded() != (ctx.Err() == context.Canceled) {
			t.Fatal("cancellation disagrees with winner")
		}
	}
}
