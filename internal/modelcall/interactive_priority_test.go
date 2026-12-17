package modelcall

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/worker"
)

type coordinatedProviders struct {
	*rateLimitTestFixture
	callCoordinator
}

func TestGatewaySkipsWorkerQueueForInteractiveAndKeepsUpstreamRetryDelay(t *testing.T) {
	reg := &ai.Registry{}
	release, err := reg.AcquireBackgroundGate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	f := &rateLimitTestFixture{generationFixture: &generationFixture{provider: ai.Provider{ID: "default"}, generationError: &ai.ProviderError{HTTPStatus: 429, RetryAfter: 2 * time.Second}}}
	g := New(coordinatedProviders{f, reg}, f, f, f)
	req := generationRequest()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err = g.Call(ctx, req)
	if !errors.Is(err, ErrRateLimited) || ai.RetryAfterDuration(err) != 2*time.Second || f.calls != 1 || f.records != 0 {
		t.Fatal(err, ai.RetryAfterDuration(err), f.calls, f.records)
	}
	req.Policy = worker.Job{}
	cancel()
	if _, err = g.Call(ctx, req); !errors.Is(err, context.Canceled) || f.reservations != 1 {
		t.Fatal(err, f.reservations)
	}
}

func TestAutomaticRetryAndSelfcheckAvoidCoolingProvider(t *testing.T) {
	reg := newTestRoutingRegistry(t, true)
	p, ok := reg.Get("balanced-sticky")
	if !ok {
		t.Fatal("fixture missing")
	}
	reg.RecordRateLimit(t.Context(), p, &ai.ProviderError{HTTPStatus: 429})
	for _, stage := range []string{"answer", "selfcheck"} {
		j := &routingFakeJournal{hint: RoleRoutingHint{StickyProviderID: p.ID, SameExecutionProviderID: p.ID}}
		g := New(reg, j, j, j)
		req := baseGatewayReq(p.ID, "secretary")
		req.Stage, req.CachePrefixBytes = stage, 4
		selected, err := g.resolveProvider(t.Context(), &req)
		if err != nil || selected.ID == p.ID || req.ProviderID != p.ID {
			t.Fatal(stage, selected.ID, err)
		}
	}
}
