package modelcall

import (
	"errors"
	"strings"
	"testing"
)

func TestSanitizeErrorDetailPreservesTechnicalFactsAndRemovesSecrets(t *testing.T) {
	for _, token := range []string{"sk-proj-" + strings.Repeat("x", 28), "Bearer " + strings.Repeat("y", 36), "AIza" + "fictional", "ghp_" + "fictional", "github_pat_" + "fictional", "ya29." + "fictional", "xoxb-" + "fictional", "eyJ" + "one.two.three"} {
		if got := SanitizeErrorDetail(" HTTP 400\n " + token + "\tuser@example.org "); got != "HTTP 400 [REDACTED] [EMAIL]" {
			t.Fatal("redaction failed")
		}
	}
	url := "https://user:pass@example.org/api?key=private&access_token=hidden&ok=true"
	if got := SanitizeErrorDetail(url); got != "https://[REDACTED]@example.org/api?key=[REDACTED]&access_token=[REDACTED]&ok=true" {
		t.Fatal("URL redaction failed")
	}
	if got := SanitizeErrorDetail(strings.Repeat("界", 300)); got != strings.Repeat("界", 240) {
		t.Fatal("incorrect rune limit")
	}
	d := failureDetails(errors.New("user@example.org (finish_reason=length)"))
	if d.FinishReason != "length" || d.Summary != "[EMAIL] (finish_reason=length)" {
		t.Fatal("missing sanitized failure metadata")
	}
}
