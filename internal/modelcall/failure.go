package modelcall

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
)

var finishPattern = regexp.MustCompile(`finish_reason=([a-zA-Z0-9_-]+)`)

func FinishReason(err error) string {
	if err == nil {
		return ""
	}
	var failure *Failure
	if errors.As(err, &failure) && failure.Details != nil && failure.Details.FinishReason != "" {
		return failure.Details.FinishReason
	}
	if m := finishPattern.FindStringSubmatch(err.Error()); m != nil {
		return SanitizeErrorDetail(m[1])
	}
	return ""
}

// FailureDetails retains the classification and a bounded, sanitized summary.
type FailureDetails struct {
	FinishReason   string         `json:"finishReason,omitempty"`
	Summary        string         `json:"summary,omitempty"`
	Cancellation   string         `json:"cancellation,omitempty"`
	Codex          *ai.CodexError `json:"codex,omitempty"`
	HTTPStatus     int            `json:"httpStatus,omitempty"`
	OutcomeUnknown bool           `json:"outcomeUnknown,omitempty"`
	PartialUsage   bool           `json:"partialUsage,omitempty"`
	RetryAfterSec  int            `json:"retryAfterSec,omitempty"`
}

func failureDetails(err error) *FailureDetails {
	out := &FailureDetails{Summary: SanitizeErrorDetail(err.Error()), FinishReason: FinishReason(err)}
	if errors.Is(err, context.Canceled) {
		out.Cancellation = "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		out.Cancellation = "deadline"
	}
	var codex *ai.CodexError
	if errors.As(err, &codex) {
		out.Codex = codex.SafeMetadata()
	}
	var provider *ai.ProviderError
	if errors.As(err, &provider) {
		if provider.HTTPStatus >= 100 && provider.HTTPStatus <= 599 {
			out.HTTPStatus = provider.HTTPStatus
		}
		out.OutcomeUnknown = provider.OutcomeUnknown
		if provider.RetryAfter > 0 {
			out.RetryAfterSec = int((provider.RetryAfter-1)/time.Second) + 1
		}
	}
	return out
}

func (d *FailureDetails) cause() error {
	if d == nil {
		return nil
	}
	var cancellation error
	switch d.Cancellation {
	case "superseded":
		return ErrTurnSuperseded
	case "canceled":
		cancellation = context.Canceled
	case "deadline":
		cancellation = context.DeadlineExceeded
	}
	if d.Codex != nil {
		safe := d.Codex.SafeMetadata()
		safe.Cause = cancellation
		return safe
	}
	if d.HTTPStatus != 0 || d.OutcomeUnknown || d.RetryAfterSec > 0 {
		return &ai.ProviderError{HTTPStatus: d.HTTPStatus, OutcomeUnknown: d.OutcomeUnknown, RetryAfter: time.Duration(d.RetryAfterSec) * time.Second, Cause: cancellation}
	}
	return cancellation
}
