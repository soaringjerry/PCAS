package modelcall

import (
	"context"
	"errors"
	"strings"

	"github.com/soaringjerry/PCAS/internal/ai"
)

var ErrTurnSuperseded = errors.New("turn_superseded")

func IsSuperseded(ctx context.Context) bool {
	var s interface{ Superseded() bool }
	return ctx != nil && errors.As(context.Cause(ctx), &s) && s.Superseded()
}

type fallbackKey struct{}

func WithSoftTimeoutFallback(ctx context.Context, reason string) context.Context {
	return context.WithValue(ctx, fallbackKey{}, reason)
}

func SoftTimeoutFallback(ctx context.Context) string {
	reason, _ := ctx.Value(fallbackKey{}).(string)
	return reason
}

// Replacement classifies intentional cancellations before persistence detaches
// from the request. Ordinary disconnects keep their unknown outcome.
func Replacement(ctx context.Context, err error) (code, reason, detail string) {
	if err == nil {
		return
	}
	if IsSuperseded(ctx) {
		return ErrTurnSuperseded.Error(), ErrTurnSuperseded.Error(), "turn superseded by follow-up message"
	}
	if fb := SoftTimeoutFallback(ctx); fb != "" && errors.Is(err, context.DeadlineExceeded) && ctx.Err() != context.Canceled {
		return "soft_timeout_fallback", fb, SanitizeErrorDetail("soft timeout exceeded; degraded to " + fb)
	}
	return
}

// Keep actual usage from completed rounds, discarding only the adapter's
// inferred input charge for an interrupted call without a response.
func ReplacementUsage(usage ai.Result) ai.Result {
	if strings.TrimSpace(usage.Text) == "" && usage.OutputTokens == 0 && (usage.InputEstimated || usage.InputTokens == 0) {
		return ai.Result{DurationMS: usage.DurationMS, Searches: usage.Searches, ToolTraces: usage.ToolTraces,
			RoundUsages: usage.RoundUsages, RoundTranscripts: usage.RoundTranscripts}
	}
	return usage
}

func replacementDetails(code, detail string) *FailureDetails {
	cancellation := "deadline"
	if code == ErrTurnSuperseded.Error() {
		cancellation = "superseded"
	}
	return &FailureDetails{Cancellation: cancellation, Summary: detail}
}
