package tghtml

import (
	"regexp"
	"strings"
	"unicode"
)

// Blockquote wraps innerHTML in a Telegram <blockquote>, flattening any
// disallowed nested <blockquote> tags inside innerHTML.
func Blockquote(innerHTML string) string {
	inner := flattenNestedBlockquotes(strings.TrimSpace(innerHTML))
	if inner == "" {
		return ""
	}
	return "<blockquote>" + inner + "</blockquote>"
}

// ExpandableBlockquote wraps innerHTML in a collapsible Telegram
// <blockquote expandable>, flattening any nested <blockquote> tags.
func ExpandableBlockquote(innerHTML string) string {
	inner := flattenNestedBlockquotes(strings.TrimSpace(innerHTML))
	if inner == "" {
		return ""
	}
	return "<blockquote expandable>" + inner + "</blockquote>"
}

// AutoBlockquote chooses <blockquote> for short content and
// <blockquote expandable> when content exceeds maxLines or maxUnits.
func AutoBlockquote(innerHTML string, maxLines, maxUnits int) string {
	inner := flattenNestedBlockquotes(strings.TrimSpace(innerHTML))
	if inner == "" {
		return ""
	}
	plain := StripToPlain(inner)
	lines := strings.Count(plain, "\n") + 1
	if lines > maxLines || UTF16Len(plain) > maxUnits {
		return "<blockquote expandable>" + inner + "</blockquote>"
	}
	return "<blockquote>" + inner + "</blockquote>"
}

var nestedBlockquoteRe = regexp.MustCompile(`(?i)</?blockquote(?:\s+expandable)?>`)

func flattenNestedBlockquotes(s string) string {
	if !strings.Contains(strings.ToLower(s), "blockquote") {
		return s
	}
	return nestedBlockquoteRe.ReplaceAllString(s, "")
}

// ---------------------------------------------------------------------------
// Markdown -> Telegram HTML converter
// ---------------------------------------------------------------------------

var (
	fenceOpenRe   = regexp.MustCompile(`^[ ]{0,3}(` + "```" + `+|~~~+)[ \t]*([A-Za-z0-9_+#.-]*)?[ \t]*$`)
	headingRe     = regexp.MustCompile(`^[ ]{0,3}(#{1,6})[ \t]+(.+?)[ \t]*#*[ \t]*$`)
	hrRe          = regexp.MustCompile(`^[ ]{0,3}(?:-[ \t]*){3,}$|^[ ]{0,3}(?:\*[ \t]*){3,}$|^[ ]{0,3}(?:_[ \t]*){3,}$`)
	unorderedRe   = regexp.MustCompile(`^([ ]*)([-*+])[ \t]+(.*)$`)
	orderedRe     = regexp.MustCompile(`^([ ]*)(\d+)[.)][ \t]+(.*)$`)
	checkboxRe    = regexp.MustCompile(`^\[([ xX])\][ \t]+(.*)$`)
	tableSepCell  = regexp.MustCompile(`^:?-{2,}:?$`)
	langSanitizer = regexp.MustCompile(`[^A-Za-z0-9_+#.-]`)
)

// MarkdownToHTML converts common LLM Markdown (fenced code blocks, tables,
// headings, blockquotes, lists, checkboxes, bold/italic/strike/spoiler/code,
// and links) into valid, Telegram-safe HTML.
func MarkdownToHTML(md string) string {
	md = strings.ReplaceAll(md, "\r\n", "\n")
	md = strings.ReplaceAll(md, "\r", "\n")
	lines := strings.Split(md, "\n")

	var out []string
	i := 0
	for i < len(lines) {
		line := lines[i]

		// 1. Fenced code block (```lang ... ``` or ~~~lang ... ~~~).
		if m := fenceOpenRe.FindStringSubmatch(line); m != nil {
			fenceChar := m[1][0]
			fenceLen := len(m[1])
			lang := langSanitizer.ReplaceAllString(strings.TrimSpace(m[2]), "")
			i++
			var codeLines []string
			for i < len(lines) {
				trimmed := strings.TrimSpace(lines[i])
				if len(trimmed) >= fenceLen && allSameByte(trimmed, fenceChar) {
					i++
					break
				}
				codeLines = append(codeLines, lines[i])
				i++
			}
			body := Escape(strings.Join(codeLines, "\n"))
			if lang != "" {
				out = append(out, `<pre><code class="language-`+lang+`">`+body+`</code></pre>`)
			} else {
				out = append(out, `<pre>`+body+`</pre>`)
			}
			continue
		}

		// 2. Blockquote block (merge consecutive lines starting with >).
		if isBlockquoteLine(line) {
			var qLines []string
			for i < len(lines) && isBlockquoteLine(lines[i]) {
				qLines = append(qLines, formatBlockquoteLine(lines[i]))
				i++
			}
			inner := strings.Join(qLines, "\n")
			out = append(out, AutoBlockquote(inner, 4, 240))
			continue
		}

		// 3. Markdown pipe table (header + separator + 1+ body rows).
		if i+2 < len(lines) && isTableHeaderAndSep(lines[i], lines[i+1]) {
			headers := splitTableRow(lines[i])
			i += 2
			var rows [][]string
			for i < len(lines) && isTableBodyRow(lines[i]) {
				rows = append(rows, splitTableRow(lines[i]))
				i++
			}
			out = append(out, renderMarkdownTable(headers, rows))
			continue
		}

		// 4. Horizontal rule.
		if hrRe.MatchString(line) {
			out = append(out, "──────────")
			i++
			continue
		}

		// 5. ATX Heading (# .. ######).
		if m := headingRe.FindStringSubmatch(line); m != nil {
			inner := formatInline(m[2])
			// Avoid double <b> if the entire heading was already wrapped in **...**.
			if strings.HasPrefix(inner, "<b>") && strings.HasSuffix(inner, "</b>") && strings.Count(inner, "<b>") == 1 {
				out = append(out, inner)
			} else {
				out = append(out, wrapStyleAvoidingCode("<b>", "</b>", inner))
			}
			i++
			continue
		}

		// 6. Unordered list & task checkboxes.
		if m := unorderedRe.FindStringSubmatch(line); m != nil {
			indent := len(m[1]) / 2
			content := m[3]
			if cm := checkboxRe.FindStringSubmatch(content); cm != nil {
				box := "☐"
				if cm[1] == "x" || cm[1] == "X" {
					box = "☑"
				}
				out = append(out, strings.Repeat("  ", min(indent, 3))+box+" "+formatInline(cm[2]))
			} else {
				bullet := "•"
				if indent == 1 {
					bullet = "◦"
				} else if indent >= 2 {
					bullet = "▪"
				}
				out = append(out, strings.Repeat("  ", min(indent, 3))+bullet+" "+formatInline(content))
			}
			i++
			continue
		}

		// 7. Ordered list.
		if m := orderedRe.FindStringSubmatch(line); m != nil {
			indent := len(m[1]) / 2
			out = append(out, strings.Repeat("  ", min(indent, 3))+"<b>"+m[2]+".</b> "+formatInline(m[3]))
			i++
			continue
		}

		// 8. Blank line or normal paragraph line.
		if strings.TrimSpace(line) == "" {
			out = append(out, "")
		} else {
			out = append(out, formatInline(line))
		}
		i++
	}

	// Collapse runs of 3+ blank lines down to 1 blank line for crisp mobile rhythm.
	var compact []string
	blankRun := 0
	for _, l := range out {
		if l == "" {
			blankRun++
			if blankRun <= 1 {
				compact = append(compact, l)
			}
			continue
		}
		blankRun = 0
		compact = append(compact, l)
	}
	return strings.TrimSpace(strings.Join(compact, "\n"))
}

func allSameByte(s string, b byte) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] != b {
			return false
		}
	}
	return true
}

func isBlockquoteLine(line string) bool {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 {
		return false
	}
	return strings.HasPrefix(trimmed, ">")
}

func formatBlockquoteLine(line string) string {
	trimmed := strings.TrimLeft(line, " ")
	depth := 0
	for strings.HasPrefix(trimmed, ">") {
		depth++
		trimmed = strings.TrimPrefix(trimmed, ">")
		trimmed = strings.TrimPrefix(trimmed, " ")
	}
	prefix := ""
	if depth > 1 {
		prefix = strings.Repeat("↳ ", min(depth-1, 3))
	}
	if m := unorderedRe.FindStringSubmatch(trimmed); m != nil {
		return prefix + "• " + formatInline(m[3])
	}
	if m := orderedRe.FindStringSubmatch(trimmed); m != nil {
		return prefix + "<b>" + m[2] + ".</b> " + formatInline(m[3])
	}
	if m := headingRe.FindStringSubmatch(trimmed); m != nil {
		return prefix + wrapStyleAvoidingCode("<b>", "</b>", formatInline(m[2]))
	}
	return prefix + formatInline(trimmed)
}

func isTableHeaderAndSep(header, sep string) bool {
	if !strings.Contains(header, "|") || !strings.Contains(sep, "|") {
		return false
	}
	hCells := splitTableRow(header)
	sCells := splitTableRow(sep)
	if len(hCells) < 2 || len(sCells) != len(hCells) {
		return false
	}
	for _, c := range sCells {
		if !tableSepCell.MatchString(strings.TrimSpace(c)) {
			return false
		}
	}
	return true
}

func isTableBodyRow(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || !strings.Contains(trimmed, "|") {
		return false
	}
	return len(splitTableRow(trimmed)) >= 2
}

func splitTableRow(line string) []string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	s = strings.TrimSuffix(s, "|")
	var cells []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && s[i+1] == '|' {
			cur.WriteByte('|')
			i++
			continue
		}
		if s[i] == '|' {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(s[i])
	}
	cells = append(cells, strings.TrimSpace(cur.String()))
	return cells
}

func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		if isWideRune(r) {
			w += 2
		} else {
			w++
		}
	}
	return w
}

func isWideRune(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) ||
		(r >= 0xFF00 && r <= 0xFFEF) || (r >= 0x3000 && r <= 0x303F) || r > 0xFFFF
}

func padRightDisplay(s string, target int) string {
	diff := target - displayWidth(s)
	if diff <= 0 {
		return s
	}
	return s + strings.Repeat(" ", diff)
}

func renderMarkdownTable(headers []string, rows [][]string) string {
	cols := len(headers)
	// Check whether the table is narrow & plain enough for a crisp monospace <pre> grid.
	canPre := cols <= 3 && len(rows) <= 12
	widths := make([]int, cols)
	hasInlineMarkup := func(s string) bool {
		return strings.Contains(s, "](") || strings.Contains(s, "**") || strings.Contains(s, "`")
	}
	for c, h := range headers {
		if hasInlineMarkup(h) {
			canPre = false
		}
		widths[c] = displayWidth(h)
	}
	for _, row := range rows {
		for c := 0; c < cols && c < len(row); c++ {
			if hasInlineMarkup(row[c]) {
				canPre = false
			}
			if w := displayWidth(row[c]); w > widths[c] {
				widths[c] = w
			}
		}
	}
	totalW := (cols - 1) * 3
	for _, w := range widths {
		totalW += w
	}
	if canPre && totalW <= 34 {
		var b strings.Builder
		for c, h := range headers {
			if c > 0 {
				b.WriteString(" │ ")
			}
			b.WriteString(padRightDisplay(h, widths[c]))
		}
		b.WriteByte('\n')
		for c, w := range widths {
			if c > 0 {
				b.WriteString("─┼─")
			}
			b.WriteString(strings.Repeat("─", max(w, 1)))
		}
		for _, row := range rows {
			b.WriteByte('\n')
			for c := 0; c < cols; c++ {
				if c > 0 {
					b.WriteString(" │ ")
				}
				val := ""
				if c < len(row) {
					val = row[c]
				}
				b.WriteString(padRightDisplay(val, widths[c]))
			}
		}
		return "<pre>" + Escape(b.String()) + "</pre>"
	}

	// Mobile-friendly card rows inside a blockquote (automatically expandable for large tables).
	var lines []string
	for _, row := range rows {
		if len(row) == 0 {
			continue
		}
		first := strings.TrimSpace(row[0])
		if first == "" {
			first = "—"
		}
		var parts []string
		for c := 1; c < cols; c++ {
			val := ""
			if c < len(row) {
				val = strings.TrimSpace(row[c])
			}
			if val == "" {
				continue
			}
			h := strings.TrimSpace(headers[c])
			if h != "" {
				parts = append(parts, Escape(h)+"："+formatInline(val))
			} else {
				parts = append(parts, formatInline(val))
			}
		}
		firstHTML := wrapStyleAvoidingCode("<b>", "</b>", formatInline(first))
		if len(parts) == 0 {
			lines = append(lines, "• "+firstHTML)
		} else if len(parts) <= 2 && UTF16Len(first)+UTF16Len(strings.Join(parts, " · ")) <= 60 {
			lines = append(lines, "• "+firstHTML+" · "+strings.Join(parts, " · "))
		} else {
			lines = append(lines, "• "+firstHTML+"\n  "+strings.Join(parts, " · "))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return AutoBlockquote(strings.Join(lines, "\n"), 6, 320)
}
