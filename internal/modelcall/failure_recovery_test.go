package modelcall

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/worker"
)

func TestPaidFailureRetainsRetryClassificationAfterAccountingRecovery(t *testing.T) {
	for _, category := range []string{"serverOverloaded", "responseStreamDisconnected", "refresh_token_expired"} {
		t.Run(category, func(t *testing.T) {
			fixture := &generationFixture{provider: ai.Provider{ID: "default", Model: "fictitious-model"}, failAt: "record", generationError: &ai.CodexError{Operation: "turn/completed", Category: category, HTTPStatus: 503, Cause: errors.New("fictitious private provider text")}}
			request := generationRequest()
			if _, err := New(fixture, fixture, fixture, fixture).Call(context.Background(), request); err == nil {
				t.Fatal("accounting failure was hidden")
			}
			encoded, err := json.Marshal(fixture.paid)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), "private provider") {
				t.Fatal("diagnostic text reached durable receipt")
			}
			fixture.paid = &PaidResult{}
			if err := json.Unmarshal(encoded, fixture.paid); err != nil {
				t.Fatal(err)
			}
			_, err = New(nil, fixture, fixture, fixture).Call(context.Background(), request)
			var failure *Failure
			var detail *ai.CodexError
			if !errors.As(err, &failure) || !errors.As(err, &detail) || detail.Category != category || detail.HTTPStatus != 503 || detail.Operation != "turn/completed" || fixture.calls != 1 || failure.InvocationID != "invocation" {
				t.Fatal("saved failure lost identity or retry classification", err, fixture.calls)
			}
			if errors.Is(err, ErrOutcomeUnknown) != (category == "responseStreamDisconnected") {
				t.Fatal("unknown outcome sentinel changed", err)
			}
		})
	}
}

func TestPaidFailurePreservesCancellationWithoutRetainingProviderCause(t *testing.T) {
	fixture := &generationFixture{provider: ai.Provider{ID: "default"}, generationError: &ai.CodexError{Category: "serverOverloaded", Cause: context.DeadlineExceeded}}
	_, err := New(fixture, fixture, fixture, fixture).Call(context.Background(), generationRequest())
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatal("cancellation classification disappeared", err)
	}
	var detail *ai.CodexError
	if !errors.As(err, &detail) || detail.Category != "serverOverloaded" {
		t.Fatal(err)
	}
}

func TestInapplicablePaidResultFinishesAccountingBeforeRejection(t *testing.T) {
	fixture := &generationFixture{paid: &PaidResult{InvocationID: "previous", NotApplicable: true}}
	if paid, err := New(nil, fixture, fixture, fixture).Call(context.Background(), generationRequest()); paid != nil || !errors.Is(err, ErrNotApplicable) || fixture.records != 1 || fixture.settlements != 1 || fixture.calls != 0 {
		t.Fatal(paid, err, fixture)
	}
}

func TestAccountingContinuationDoesNotNeedAProviderOrAnApplicationResult(t *testing.T) {
	fixture := &generationFixture{failAt: "record"}
	request := generationRequest()
	paid := &PaidResult{InvocationID: "original", Reservation: "original-reservation", Provider: "original-provider", Model: "original-model", NotApplicable: true, Cost: 0.01}
	gateway := New(nil, fixture, fixture, fixture)
	if err := gateway.RecoverAccounting(context.Background(), request, paid); err == nil {
		t.Fatal("accounting failure was hidden")
	}
	if err := gateway.RecoverAccounting(context.Background(), request, paid); err != nil {
		t.Fatal(err)
	}
	if fixture.calls != 0 || fixture.reservations != 0 || fixture.paid != nil || fixture.prepared.ExecutionID != "" || fixture.records != 2 || fixture.settlements != 1 {
		t.Fatal("accounting continuation invoked or replaced work", fixture)
	}
}

type rateLimitTestFixture struct {
	*generationFixture
	cooldownUntil time.Time
	recorded429   int
	recordedOK    int
	settledCost   float64
}

func (f *rateLimitTestFixture) GenerateProvider(_ context.Context, p ai.Provider, _, _ string, modes ...ai.GenerationMode) (ai.Result, error) {
	f.calls++
	f.called = p
	f.mode = modes[0]
	return ai.Result{}, f.generationError
}

func (f *rateLimitTestFixture) Settle(_ context.Context, _ Request, paid *PaidResult) error {
	f.settlements++
	f.settledCost = paid.Cost
	return nil
}

func (f *rateLimitTestFixture) PrepareBackgroundCall(_ context.Context, _ ai.Provider) (time.Time, error) {
	return f.cooldownUntil, nil
}

func (f *rateLimitTestFixture) RecordCallSuccess(string) { f.recordedOK++ }

func (f *rateLimitTestFixture) RecordRateLimit(_ context.Context, _ ai.Provider, _ error) time.Time {
	f.recorded429++
	return time.Now().Add(2 * time.Minute)
}

func TestRateLimitReleasesReservationWithoutFakeUsageAndNotUnknown(t *testing.T) {
	base := &generationFixture{
		provider:        ai.Provider{ID: "default", Protocol: "codex", Model: "gpt-6.1-sol", InputPerMillion: 9, OutputPerMillion: 36, MaxOutput: 4096},
		generationError: &ai.CodexError{Operation: "turn/completed", Category: "responseTooManyFailedAttempts", HTTPStatus: 429},
	}
	fix := &rateLimitTestFixture{generationFixture: base}
	req := generationRequest()
	req.Policy = worker.Job{ID: req.ExecutionID, OwnerID: req.OwnerID, Stage: "source.extract"}

	_, err := New(fix, fix, fix, fix).Call(context.Background(), req)
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited, got %v", err)
	}
	if errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("HTTP 429 responseTooManyFailedAttempts must not be classified as OutcomeUnknown: %v", err)
	}
	if fix.records != 0 {
		t.Fatalf("HTTP 429 must not write fake model_usage row, got records=%d", fix.records)
	}
	if fix.settlements != 1 || fix.settledCost != 0 {
		t.Fatalf("HTTP 429 must settle reservation to 0, got settlements=%d cost=%g", fix.settlements, fix.settledCost)
	}
	if fix.recorded429 != 1 {
		t.Fatalf("expected provider circuit breaker notification, got %d", fix.recorded429)
	}
}

func TestBackgroundProactiveRateLimitDefersBeforePrepareOrReserve(t *testing.T) {
	until := time.Now().Add(10 * time.Minute).Truncate(time.Second)
	base := &generationFixture{
		provider: ai.Provider{ID: "default", Protocol: "codex", Model: "gpt-6.1-sol"},
	}
	fix := &rateLimitTestFixture{generationFixture: base, cooldownUntil: until}

	// Background job defers cleanly before prepare, reserve, or provider call.
	bgReq := generationRequest()
	bgReq.Policy = worker.Job{ID: bgReq.ExecutionID, OwnerID: bgReq.OwnerID, Stage: "source.extract"}
	_, err := New(fix, fix, fix, fix).Call(context.Background(), bgReq)
	var rlErr *RateLimitError
	if !errors.As(err, &rlErr) || !rlErr.Until.Equal(until) {
		t.Fatalf("expected proactive RateLimitError(%v), got %v", until, err)
	}
	if fix.calls != 0 || fix.reservations != 0 || fix.prepared.ExecutionID != "" {
		t.Fatalf("proactive cooldown must not prepare/reserve/call: calls=%d res=%d", fix.calls, fix.reservations)
	}

	// Interactive policy bypasses background cooldown guard so live chat stays responsive.
	fgReq := generationRequest()
	if _, err := New(fix, fix, fix, fix).Call(context.Background(), fgReq); err != nil {
		t.Fatalf("interactive call should bypass background quota guard, got %v", err)
	}
	if fix.calls != 1 || fix.recordedOK != 1 {
		t.Fatalf("expected interactive call to execute and record success: calls=%d ok=%d", fix.calls, fix.recordedOK)
	}
}

func TestPreInferenceZeroUsageFailureSettlesToZeroWithoutFakeUsageRow(t *testing.T) {
	base := &generationFixture{
		provider:        ai.Provider{ID: "default", Protocol: "siwc", Model: "gpt-6.3-astra", MaxOutput: 4096},
		generationError: errors.New("ChatGPT service unreachable"),
	}
	fix := &rateLimitTestFixture{generationFixture: base}
	req := generationRequest()
	req.Policy = worker.Job{ID: req.ExecutionID, OwnerID: req.OwnerID, Stage: "memory.graph_weave"}

	_, err := New(fix, fix, fix, fix).Call(context.Background(), req)
	var failed *Failure
	if !errors.As(err, &failed) || failed.Code != "model_call_failed" {
		t.Fatalf("expected model_call_failed Failure, got %v", err)
	}
	if fix.records != 0 {
		t.Fatalf("zero-usage pre-inference failure must not write fake model_usage row, got records=%d", fix.records)
	}
	if fix.settlements != 1 || fix.settledCost != 0 {
		t.Fatalf("zero-usage pre-inference failure must settle reservation to 0, got settlements=%d cost=%g", fix.settlements, fix.settledCost)
	}
}
