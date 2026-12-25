package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/diagnostics"
)

// ProviderError distinguishes a received HTTP failure from a lost response.
// Cause stays private. Only bounded, scrubbed upstream metadata is displayed.
type ProviderError struct {
	Protocol, Code, Message string
	HTTPStatus              int
	OutcomeUnknown          bool
	RetryAfter              time.Duration
	Cause                   error
}

func (e *ProviderError) Error() string {
	if e.HTTPStatus != 0 {
		label := "model provider"
		if e.Protocol != "" {
			label = "provider " + e.Protocol
		}
		msg := fmt.Sprintf("%s HTTP %d", label, e.HTTPStatus)
		if e.Code != "" {
			msg += " (" + e.Code + ")"
		}
		if e.Message != "" {
			msg += ": " + e.Message
		}
		return msg
	}
	// Surface only the standard cancellation signal, never the transport URL.
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(e.Cause, cause) {
			return "model provider response unavailable: " + cause.Error()
		}
	}
	return "model provider response unavailable"
}

func (e *ProviderError) Unwrap() error { return e.Cause }

// IsRateLimited reports whether err is a definitive upstream rate-limit or
// quota rejection (HTTP 429, Codex rateLimitExceeded/usageLimitExceeded, or
// Codex responseTooManyFailedAttempts caused by HTTP 429).
func IsRateLimited(err error) bool {
	if err == nil {
		return false
	}
	var providerErr *ProviderError
	if errors.As(err, &providerErr) && providerErr.HTTPStatus == http.StatusTooManyRequests {
		return true
	}
	var codexErr *CodexError
	if errors.As(err, &codexErr) {
		if codexErr.HTTPStatus == http.StatusTooManyRequests {
			return true
		}
		switch codexErr.Category {
		case "rateLimitExceeded", "usageLimitExceeded":
			return true
		}
	}
	return false
}

// isPreInferenceError reports whether err failed before any inference request
// reached the provider (for example SIWC token refresh or /models lookup).
func isPreInferenceError(err error) bool {
	var pe interface{ PreInference() bool }
	return errors.As(err, &pe) && pe.PreInference()
}

// RetryAfterDuration extracts an upstream-requested retry delay if present.
func RetryAfterDuration(err error) time.Duration {
	var providerErr *ProviderError
	if errors.As(err, &providerErr) && providerErr.RetryAfter > 0 {
		return providerErr.RetryAfter
	}
	return 0
}

// parseRetryAfter parses an HTTP Retry-After header (delta-seconds or HTTP-date).
func parseRetryAfter(raw string, now time.Time) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(raw); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

// Read only the structured error envelope. Ignore unstructured response bodies.
func httpProviderError(protocol, key string, response *http.Response, retryAfter time.Duration) *ProviderError {
	e := &ProviderError{Protocol: protocol, HTTPStatus: response.StatusCode, RetryAfter: retryAfter}
	var body struct {
		Error struct {
			Code                  any
			Type, Status, Message string
		}
	}
	if json.NewDecoder(io.LimitReader(response.Body, 32<<10)).Decode(&body) != nil {
		return e
	}
	code, _ := body.Error.Code.(string)
	if code == "" {
		code = body.Error.Status
	}
	if code == "" {
		code = body.Error.Type
	}
	if n, ok := body.Error.Code.(float64); ok && code == "" {
		code = fmt.Sprint(n)
	}
	if key != "" {
		code = strings.ReplaceAll(code, key, "[REDACTED]")
		body.Error.Message = strings.ReplaceAll(body.Error.Message, key, "[REDACTED]")
	}
	e.Code = diagnostics.Sanitize(code, 48)
	e.Message = diagnostics.Sanitize(body.Error.Message, 160)
	return e
}
