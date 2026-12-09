package ai

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ProviderError distinguishes a received HTTP failure from a lost response.
// Cause is diagnostic only; Error never exposes provider content or a URL.
type ProviderError struct {
	HTTPStatus     int
	OutcomeUnknown bool
	RetryAfter     time.Duration
	Cause          error
}

func (e *ProviderError) Error() string {
	if e.HTTPStatus != 0 {
		return fmt.Sprintf("model provider HTTP %d", e.HTTPStatus)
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
