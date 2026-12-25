package retrieval

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
)

type delayedDirectProviders struct {
	provider ai.Provider
	calls    atomic.Int32
	delay    time.Duration
}

func (p *delayedDirectProviders) Available(id string) bool { return id == p.provider.ID }
func (p *delayedDirectProviders) EmbedProviderUsage(ctx context.Context, _ ai.Provider, _ []string) ([]memory.Embedding, ai.Result, error) {
	p.calls.Add(1)
	if p.delay > 0 {
		timer := time.NewTimer(p.delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil, ai.Result{}, ctx.Err()
		}
	}
	return []memory.Embedding{{Model: p.provider.ID + ":" + p.provider.Model, Values: []float32{0.5, 0.5}}}, ai.Result{InputTokens: 4}, nil
}
func (p *delayedDirectProviders) Vision(context.Context, string, string, ai.Image) (ai.Result, error) {
	return ai.Result{}, nil
}
func (p *delayedDirectProviders) TranscribeProviderUsage(context.Context, ai.Provider, io.Reader, string, bool) (ai.Result, error) {
	return ai.Result{}, nil
}

func TestPrefetchEmbedOverlapsAndReusesVector(t *testing.T) {
	provider := ai.Provider{ID: "embed-test", Model: "synthetic-embed", Embedding: true}
	dp := &delayedDirectProviders{provider: provider, delay: 80 * time.Millisecond}
	gw := (&modelcall.Gateway{}).WithDirectCalls(dp, fakeDirectJournal{})
	r := Recaller{Providers: embeddingProviderRegistry{provider: provider}, Calls: gw}
	scope := memory.Scope{OwnerID: memory.NewID(), PrincipalID: "secretary", Team: true}

	start := time.Now()
	ctx, finish := r.PrefetchEmbed(context.Background(), scope, "季度汇报")
	defer finish()
	// Simulate concurrent static database work while embedding is in flight.
	time.Sleep(60 * time.Millisecond)

	values, model, gap, err := r.Embed(ctx, scope, "季度汇报")
	elapsed := time.Since(start)
	if err != nil || gap != "" || len(values) != 2 || model != "embed-test:synthetic-embed" {
		t.Fatalf("unexpected embed result: values=%v model=%q gap=%q err=%v", values, model, gap, err)
	}
	if dp.calls.Load() != 1 {
		t.Fatalf("expected single embedding call, got %d", dp.calls.Load())
	}
	if elapsed >= 130*time.Millisecond {
		t.Fatalf("expected overlapped execution under 130ms, took %s", elapsed)
	}
}

func TestPrefetchEmbedPropagatesSoftTimeout(t *testing.T) {
	provider := ai.Provider{ID: "embed-test", Model: "synthetic-embed", Embedding: true}
	dp := &delayedDirectProviders{provider: provider, delay: 250 * time.Millisecond}
	gw := (&modelcall.Gateway{}).WithDirectCalls(dp, fakeDirectJournal{})
	r := Recaller{Providers: embeddingProviderRegistry{provider: provider}, Calls: gw}
	scope := memory.Scope{OwnerID: memory.NewID(), PrincipalID: "secretary", Team: true}

	ctx := WithInteractiveEmbedTimeout(context.Background(), 40*time.Millisecond)
	ctx, finish := r.PrefetchEmbed(ctx, scope, "超时测试")
	defer finish()

	_, _, _, err := r.Embed(ctx, scope, "超时测试")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded on soft timeout, got %v", err)
	}
}
