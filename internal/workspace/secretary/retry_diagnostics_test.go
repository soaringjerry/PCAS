package secretary

import (
	"errors"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/modelcall"
)

func TestRetryAndCaptureUsePersistedProviderFailure(t *testing.T) {
	for _, status := range []int{408, 429, 500, 502, 503, 504} {
		f := &modelcall.Failure{Code: "model_call_failed", Details: &modelcall.FailureDetails{HTTPStatus: status}}
		if RetryableModelError(f) != (status == 429) {
			t.Fatal(status)
		}
		if code, _ := CaptureDiagnostic("model", f); !strings.HasPrefix(code, "http_") {
			t.Fatal(code)
		}
		f.Details.OutcomeUnknown = true
		if RetryableModelError(f) {
			t.Fatal("retried an unknown outcome")
		}
	}
	if RetryableModelError(&ai.ProviderError{HTTPStatus: 400}) {
		t.Fatal("retried rejected input")
	}
	for _, err := range []error{errors.New("provider returned no text (finish_reason=length)"), &modelcall.Failure{Code: "model_call_failed", Details: &modelcall.FailureDetails{FinishReason: "length"}}} {
		code, reason := CaptureDiagnostic("model", err)
		if !RetryableModelError(err) || code != "output_truncated_length" || !strings.Contains(reason, "finish_reason=length") {
			t.Fatal(code, reason)
		}
	}
}
