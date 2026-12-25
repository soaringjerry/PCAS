package secretary

import (
	"context"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// EmbedPrefetch starts query embedding asynchronously so static database reads
// in Compose can overlap with the embedding provider's network round trip.
type EmbedPrefetch func(ctx context.Context, scope memory.Scope, query string) (context.Context, func())

type embedPrefetchKey struct{}

func withEmbedPrefetch(ctx context.Context, fn EmbedPrefetch) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, embedPrefetchKey{}, fn)
}

func startEmbedPrefetch(ctx context.Context, scope memory.Scope, query string) (context.Context, func()) {
	fn, _ := ctx.Value(embedPrefetchKey{}).(EmbedPrefetch)
	if fn == nil || query == "" {
		return ctx, func() {}
	}
	return fn(ctx, scope, query)
}

type staticUsePrefetcher interface {
	PrefetchStaticUse(ctx context.Context, agent workspace.Agent, thing *string, installed bool) error
}

func prefetchStaticUse(ctx context.Context, u InputUnit, agent workspace.Agent, thing *string, installed bool) error {
	if p, ok := u.(staticUsePrefetcher); ok {
		return p.PrefetchStaticUse(ctx, agent, thing, installed)
	}
	return nil
}
