package contextbuilder

import (
	"net/url"
	"regexp"
	"strings"
)

const longURLThreshold = 140

var rawURLPattern = regexp.MustCompile(`https?://[^\s<>"'\)\]]+`)

// FoldLongURLs shortens oversized URLs (such as OAuth callbacks, signed links,
// and marketing tracking URLs) in prompt-rendered excerpts without modifying
// canonical stored source text. Short normal URLs are preserved verbatim.
func FoldLongURLs(text string) string {
	if !strings.Contains(text, "http://") && !strings.Contains(text, "https://") {
		return text
	}
	return rawURLPattern.ReplaceAllStringFunc(text, func(raw string) string {
		trimmed := strings.TrimRight(raw, ".,;:!?。，；：！？")
		suffix := raw[len(trimmed):]
		if len(trimmed) <= longURLThreshold && !hasNoisyAuthOrTrackingQuery(trimmed) {
			return raw
		}
		u, err := url.Parse(trimmed)
		if err != nil || u.Host == "" {
			if len(trimmed) <= longURLThreshold {
				return raw
			}
			return trimmed[:80] + "…[长链接已折叠]" + suffix
		}
		path := u.Path
		if len(path) > 48 {
			path = path[:48] + "…"
		}
		return u.Scheme + "://" + u.Host + path + "…[长链接已折叠]" + suffix
	})
}

func hasNoisyAuthOrTrackingQuery(raw string) bool {
	idx := strings.IndexByte(raw, '?')
	if idx < 0 || len(raw)-idx < 60 {
		return false
	}
	q := strings.ToLower(raw[idx+1:])
	for _, marker := range []string{"code=", "state=", "access_token=", "id_token=", "token=", "sig=", "signature=", "utm_", "lipi=", "midtoken=", "midsig=", "trk=", "trkemail=", "x-amz-signature="} {
		if strings.Contains(q, marker) {
			return true
		}
	}
	return false
}
