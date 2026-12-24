package modelcall

import (
	"context"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// IndependentRunContext separates the preparation of a delegated run from
// the secretary turn that requested it. The worker will install its own
// execution when it acquires the run's lease.
func IndependentRunContext(ctx context.Context) context.Context {
	if memory.GatewayFrom(ctx) == nil {
		return ctx
	}
	ctx = memory.WithoutContextGateway(ctx)
	ctx = context.WithValue(ctx, privacyContextKey{}, &privacyState{})
	return context.WithValue(ctx, executionKey{}, (*Request)(nil))
}
