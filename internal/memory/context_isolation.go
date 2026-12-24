package memory

import "context"

// WithoutContextGateway hides the parent turn's admissions and dispatch
// position while retaining its cancellation, transaction and history.
func WithoutContextGateway(ctx context.Context) context.Context {
	if GatewayFrom(ctx) == nil {
		return ctx
	}
	ctx = context.WithValue(ctx, contextKey{}, (*ContextGateway)(nil))
	return context.WithValue(ctx, probeKey{}, ContextEvent{})
}
