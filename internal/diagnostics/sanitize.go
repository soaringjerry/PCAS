// Package diagnostics removes credentials from short technical error messages.
package diagnostics

import (
	"regexp"
	"strings"
)

var (
	userInfo    = regexp.MustCompile(`://[^/@\s]+@`)
	querySecret = regexp.MustCompile(`(?i)([?&](?:key|api_key|token|access_token|secret|password)=)[^&\s"']+`)
	credential  = regexp.MustCompile(`(?i:bearer\s+[^\s"',;]+)|sk-[A-Za-z0-9_-]+|AIza[A-Za-z0-9_-]+|gh[pousr]_[A-Za-z0-9_]+|github_pat_[A-Za-z0-9_]+|ya29\.[A-Za-z0-9._-]+|xox[baprs]-[A-Za-z0-9-]+|eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`)
	email       = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
)

func Sanitize(raw string, limit int) string {
	if raw == "" {
		return ""
	}
	s := strings.Join(strings.Fields(strings.ReplaceAll(raw, "\x00", " ")), " ")
	s = userInfo.ReplaceAllString(s, "://[REDACTED]@")
	s = querySecret.ReplaceAllString(s, "${1}[REDACTED]")
	s = email.ReplaceAllString(s, "[EMAIL]")
	s = credential.ReplaceAllString(s, "[REDACTED]")
	r := []rune(s)
	return string(r[:min(len(r), limit)])
}
