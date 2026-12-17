package secretary

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/modelcall"
)

func TestTransientRateLimitRetriesOnceWithinOriginalDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			delay, timeout time.Duration
			want           int
		}{
			{2 * time.Second, 10 * time.Second, 2},
			{4 * time.Second, 10 * time.Second, 1},
			{2 * time.Second, time.Second, 1},
		} {
			ctx, cancel := context.WithTimeout(t.Context(), tc.timeout)
			start := time.Now()
			calls := 0
			rejected := &ai.ProviderError{HTTPStatus: 429, RetryAfter: tc.delay}
			_, err := RetryModel(ctx, func(context.Context) (ai.Result, error) { calls++; return ai.Result{}, rejected })
			cancel()
			if !errors.Is(err, rejected) || calls != tc.want || calls == 2 && time.Since(start) != tc.delay {
				t.Fatal(tc, err, calls, time.Since(start))
			}
		}
	})
}

func TestRateLimitWithPartialUsageCannotRepeatTheAnswer(t *testing.T) {
	if RetryableModelError(&modelcall.Failure{Code: "provider_rate_limited", Details: &modelcall.FailureDetails{HTTPStatus: 429, PartialUsage: true}}) {
		t.Fatal("repeated paid attempt")
	}
}
