package prompts

import "strings"

// StripJSONFence accepts one complete outer Markdown fence around a JSON response.
func StripJSONFence(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if body, ok := strings.CutPrefix(raw, "```"); ok {
		body, ok = strings.CutSuffix(body, "```")
		if !ok {
			return "", false
		}
		raw = strings.TrimSpace(body)
		if len(raw) >= 4 && strings.EqualFold(raw[:4], "json") && (len(raw) == 4 || raw[4] == '\n' || raw[4] == '\r' || raw[4] == ' ' || raw[4] == '\t') {
			raw = strings.TrimSpace(raw[4:])
		}
	}
	return raw, true
}
