package contextbuilder

import (
	"regexp"
	"slices"
	"strings"
)

var jevDropAlias = regexp.MustCompile(`^[MS][0-9]{1,63}$`)

// DropReason exposes only verified per-item codes. Never infer a reason from
// the overall assessment, the candidate's text, or its position in the list.
func (t JEVTrace) DropReason(alias string) (string, string) {
	if t.Fallback != "" || !slices.Contains(t.Dropped, alias) || slices.Contains(t.Keep, alias) || slices.Contains(t.Open, alias) {
		return "", ""
	}
	code, note := t.dropCode(alias)
	switch code {
	case "low_rel":
		return "low_relevance", ""
	case "outdated":
		return "outdated", note
	case "dup":
		return "duplicate", ""
	}
	return "jev_filtered", ""
}

// CompactDropReasons is safe to persist or reuse as supervised labels, even
// when the input is an old or untrusted recorded trace.
func (t JEVTrace) CompactDropReasons() []string {
	var out []string
	if t.Fallback != "" || len(t.DropReasons) == 0 || len(t.Dropped) > jevCandidates {
		return nil
	}
	for _, alias := range t.Dropped {
		if slices.Contains(t.Keep, alias) || slices.Contains(t.Open, alias) {
			continue
		}
		code, note := t.dropCode(alias)
		if code != "" {
			value := alias + ":" + code
			if note != "" {
				value += ":" + note
			}
			out = append(out, value)
		}
	}
	return out
}

func (t JEVTrace) dropCode(alias string) (string, string) {
	if len(t.DropReasons) > jevCandidates || !jevDropAlias.MatchString(alias) {
		return "", ""
	}
	count := 0
	for _, candidate := range t.Candidates {
		if candidate.ID == alias {
			count++
		}
	}
	if count != 1 {
		return "", ""
	}
	var reason string
	var found bool
	for _, entry := range t.DropReasons {
		id, value, _ := strings.Cut(entry, ":")
		if id != alias {
			continue
		}
		if found {
			return "", ""
		}
		reason, found = value, true
	}
	code, note, _ := strings.Cut(reason, ":")
	switch code {
	case "low_rel", "dup":
		return code, ""
	case "outdated":
		// A fixed vocabulary avoids quoting names, numbers or private details.
		switch note {
		case "日期冲突", "金额冲突", "地点冲突", "版本冲突", "状态冲突":
			return code, note
		}
		return code, ""
	}
	return "", ""
}
