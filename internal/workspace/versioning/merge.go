package versioning

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Edits use half-open coordinates in the common ancestor. Insertions occupy a
// gap, so they do not collide with changes to either adjacent line.
type edit struct {
	start, end  int
	replacement []string
}

func edits(base, branch []string) []edit {
	var out []edit
	pos := 0
	for _, d := range DiffLines(base, branch, true) {
		switch d.Kind {
		case "change":
			out = append(out, edit{pos, pos + 1, []string{d.After}})
			pos++
		case "delete":
			out = append(out, edit{pos, pos + 1, nil})
			pos++
		case "add":
			if n := len(out); n > 0 && out[n-1].start == pos && out[n-1].end == pos {
				out[n-1].replacement = append(out[n-1].replacement, d.After)
			} else {
				out = append(out, edit{pos, pos, []string{d.After}})
			}
		case "equal":
			pos++
		}
	}
	return out
}

func sentences(s string) []string {
	var out []string
	start := 0
	for i, r := range s {
		end := i + utf8.RuneLen(r)
		nextSpace := end == len(s)
		if !nextSpace {
			nr, _ := utf8.DecodeRuneInString(s[end:])
			nextSpace = unicode.IsSpace(nr)
		}
		if strings.ContainsRune("。！？!?；", r) || (r == '.' && nextSpace) {
			out = append(out, s[start:end])
			start = end
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

func mergeParts(base, current, incoming []string, sep, path string) MergeResult {
	a, b := edits(base, current), edits(base, incoming)
	var out []string
	var conflicts []FieldConflict
	pos := 0
	for len(a)+len(b) > 0 {
		var next edit
		switch {
		case len(b) == 0 || len(a) > 0 && (a[0].start < b[0].start || a[0].start == b[0].start && a[0].end < b[0].end):
			next, a = a[0], a[1:]
		case len(a) == 0 || b[0].start < a[0].start || b[0].end < a[0].end:
			next, b = b[0], b[1:]
		default:
			x, y := a[0], b[0]
			a, b = a[1:], b[1:]
			next = x
			if !slices.Equal(x.replacement, y.replacement) {
				field := fmt.Sprintf("%s[%d]", path, x.start)
				before := strings.Join(base[x.start:x.end], sep)
				left, right := strings.Join(x.replacement, sep), strings.Join(y.replacement, sep)
				if sep == "\n" && x.end > x.start && left != "" && right != "" && len(sentences(before)) > 1 {
					inner := mergeParts(sentences(before), sentences(left), sentences(right), "", field+".sentence")
					next.replacement = []string{inner.MergedText}
					conflicts = append(conflicts, inner.Conflicts...)
				} else {
					conflicts = append(conflicts, FieldConflict{field, before, left, right})
				}
			}
		}
		if pos < next.start {
			out = append(out, base[pos:next.start]...)
		}
		out = append(out, next.replacement...)
		pos = max(pos, next.end)
	}
	if pos < len(base) {
		out = append(out, base[pos:]...)
	}
	return MergeResult{strings.Join(out, sep), len(conflicts) > 0, conflicts}
}

func MergeText3Way(base, current, incoming string) MergeResult {
	if base == current {
		return MergeResult{MergedText: incoming}
	}
	if base == incoming || current == incoming {
		return MergeResult{MergedText: current}
	}
	return mergeParts(lines(base), lines(current), lines(incoming), "\n", "line")
}

// Keep repeated boilerplate from aligning across section boundaries.
func MergeHandover3Way(base, current, incoming string) MergeResult {
	sections := func(text string) ([]string, []string) {
		titles, bodies := []string{""}, []string{""}
		for line := range strings.SplitAfterSeq(text, "\n") {
			if strings.HasPrefix(line, "## ") {
				titles = append(titles, line)
				bodies = append(bodies, "")
			} else {
				bodies[len(bodies)-1] += line
			}
		}
		return titles, bodies
	}
	headings, x := sections(base)
	a, y := sections(current)
	b, z := sections(incoming)
	if !slices.Equal(headings, a) || !slices.Equal(headings, b) {
		return MergeText3Way(base, current, incoming)
	}
	var out MergeResult
	for i, title := range headings {
		r := MergeText3Way(x[i], y[i], z[i])
		out.MergedText += title + r.MergedText
		for _, c := range r.Conflicts {
			c.FieldPath = fmt.Sprintf("sections[%d].%s", i, c.FieldPath)
			out.Conflicts = append(out.Conflicts, c)
		}
	}
	out.HasConflicts = len(out.Conflicts) > 0
	return out
}
