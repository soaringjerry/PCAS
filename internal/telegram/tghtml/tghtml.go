// Package tghtml provides Telegram Bot API HTML formatting, Markdown-to-HTML
// conversion, UTF-16 length accounting, tag-balanced clipping/splitting, and
// safe plain-text fallback helpers.
//
// It intentionally depends only on the Go standard library so both
// internal/telegram and internal/notify share one authoritative formatter.
package tghtml

import (
	"html"
	"net"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxMessageUTF16 is Telegram's hard UTF-16 visible length limit per text message.
	MaxMessageUTF16 = 4096
	// SafeChunkUTF16 leaves headroom for prefixes, chunk headers, or appended notices.
	SafeChunkUTF16 = 3900
)

// Escape escapes text for safe embedding in Telegram HTML.
func Escape(s string) string {
	return html.EscapeString(s)
}

// UTF16Len returns the length of s in UTF-16 code units, matching Telegram Bot API.
func UTF16Len(s string) int {
	units := 0
	for _, r := range s {
		units++
		if r > 0xffff {
			units++
		}
	}
	return units
}

// ClipPlain truncates plain text to at most maxUnits UTF-16 code units, appending "…" if clipped.
func ClipPlain(s string, maxUnits int) string {
	if maxUnits <= 0 {
		return ""
	}
	if UTF16Len(s) <= maxUnits {
		return s
	}
	if maxUnits == 1 {
		return "…"
	}
	units := 0
	for i, r := range s {
		size := 1
		if r > 0xffff {
			size = 2
		}
		if units+size > maxUnits-1 {
			return s[:i] + "…"
		}
		units += size
	}
	return s
}

// VisibleUTF16Len counts the rendered UTF-16 length of Telegram HTML after
// stripping markup tags and decoding HTML character entities.
func VisibleUTF16Len(htmlStr string) int {
	units := 0
	i := 0
	n := len(htmlStr)
	for i < n {
		if htmlStr[i] == '<' {
			if end := strings.IndexByte(htmlStr[i:], '>'); end >= 0 {
				i += end + 1
				continue
			}
		}
		if htmlStr[i] == '&' {
			if semi := strings.IndexByte(htmlStr[i:], ';'); semi > 1 && semi <= 12 {
				ent := htmlStr[i : i+semi+1]
				dec := html.UnescapeString(ent)
				if dec != ent {
					units += UTF16Len(dec)
					i += semi + 1
					continue
				}
			}
		}
		r, sz := utf8.DecodeRuneInString(htmlStr[i:])
		units++
		if r > 0xffff {
			units++
		}
		i += sz
	}
	return units
}

// StripToPlain converts Telegram HTML into readable plain text, preserving
// blockquote visual markers and unescaping HTML entities so fallback messages
// never leak raw "&amp;" or "&lt;".
func StripToPlain(htmlStr string) string {
	var b strings.Builder
	i := 0
	n := len(htmlStr)
	inQuote := false
	lineStart := true
	for i < n {
		if htmlStr[i] == '<' {
			if end := strings.IndexByte(htmlStr[i:], '>'); end >= 0 {
				rawTag := htmlStr[i+1 : i+end]
				name, closing := parseTagName(rawTag)
				if name == "blockquote" {
					inQuote = !closing
					if closing && !lineStart {
						b.WriteByte('\n')
						lineStart = true
					}
				}
				i += end + 1
				continue
			}
		}
		if htmlStr[i] == '&' {
			if semi := strings.IndexByte(htmlStr[i:], ';'); semi > 1 && semi <= 12 {
				ent := htmlStr[i : i+semi+1]
				dec := html.UnescapeString(ent)
				if dec != ent {
					if inQuote && lineStart {
						b.WriteString("▎ ")
						lineStart = false
					}
					b.WriteString(dec)
					i += semi + 1
					continue
				}
			}
		}
		r, sz := utf8.DecodeRuneInString(htmlStr[i:])
		if r == '\n' {
			b.WriteByte('\n')
			lineStart = true
		} else {
			if inQuote && lineStart {
				b.WriteString("▎ ")
				lineStart = false
			}
			b.WriteRune(r)
		}
		i += sz
	}
	return strings.TrimSpace(b.String())
}

type openTag struct {
	name string
	raw  string
}

func parseTagName(inner string) (name string, closing bool) {
	inner = strings.TrimSpace(inner)
	if inner == "" {
		return "", false
	}
	if inner[0] == '/' {
		closing = true
		inner = strings.TrimSpace(inner[1:])
	}
	end := 0
	for end < len(inner) && !unicode.IsSpace(rune(inner[end])) && inner[end] != '/' {
		end++
	}
	name = strings.ToLower(inner[:end])
	if !isTelegramTagName(name) {
		return "", false
	}
	return name, closing
}

func isTelegramTagName(name string) bool {
	switch name {
	case "b", "strong", "i", "em", "u", "ins", "s", "strike", "del",
		"code", "pre", "a", "blockquote", "tg-spoiler", "span", "tg-emoji":
		return true
	}
	return false
}

func popTag(stack []openTag, name string) []openTag {
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i].name == name {
			return append(stack[:i], stack[i+1:]...)
		}
	}
	return stack
}

func closeTags(stack []openTag) string {
	var b strings.Builder
	for i := len(stack) - 1; i >= 0; i-- {
		b.WriteString("</")
		b.WriteString(stack[i].name)
		b.WriteByte('>')
	}
	return b.String()
}

func reopenTags(stack []openTag) string {
	var b strings.Builder
	for _, t := range stack {
		b.WriteString(t.raw)
	}
	return b.String()
}

// ClipHTML truncates Telegram HTML to at most maxVisibleUnits visible UTF-16
// code units without ever slicing through a tag or HTML entity, closing any
// open tags cleanly before returning.
func ClipHTML(htmlStr string, maxVisibleUnits int) string {
	if maxVisibleUnits <= 0 {
		return ""
	}
	if VisibleUTF16Len(htmlStr) <= maxVisibleUnits {
		return htmlStr
	}
	limit := maxVisibleUnits - 1 // reserve 1 unit for "…"
	if limit < 0 {
		limit = 0
	}
	var out strings.Builder
	var stack []openTag
	units := 0
	i := 0
	n := len(htmlStr)
	for i < n {
		if htmlStr[i] == '<' {
			if end := strings.IndexByte(htmlStr[i:], '>'); end >= 0 {
				raw := htmlStr[i : i+end+1]
				name, closing := parseTagName(htmlStr[i+1 : i+end])
				if name != "" {
					if closing {
						stack = popTag(stack, name)
					} else {
						stack = append(stack, openTag{name: name, raw: raw})
					}
				}
				out.WriteString(raw)
				i += end + 1
				continue
			}
		}
		if htmlStr[i] == '&' {
			if semi := strings.IndexByte(htmlStr[i:], ';'); semi > 1 && semi <= 12 {
				ent := htmlStr[i : i+semi+1]
				dec := html.UnescapeString(ent)
				if dec != ent {
					sz := UTF16Len(dec)
					if units+sz > limit {
						break
					}
					out.WriteString(ent)
					units += sz
					i += semi + 1
					continue
				}
			}
		}
		r, sz := utf8.DecodeRuneInString(htmlStr[i:])
		u := 1
		if r > 0xffff {
			u = 2
		}
		if units+u > limit {
			break
		}
		out.WriteRune(r)
		units += u
		i += sz
	}
	res := strings.TrimRight(out.String(), " \t\n")
	// Re-walk the trimmed string's tag balance to guarantee exact closure.
	finalStack := scanOpenTags(res)
	return res + "…" + closeTags(finalStack)
}

func scanOpenTags(s string) []openTag {
	var stack []openTag
	i := 0
	n := len(s)
	for i < n {
		if s[i] == '<' {
			if end := strings.IndexByte(s[i:], '>'); end >= 0 {
				raw := s[i : i+end+1]
				name, closing := parseTagName(s[i+1 : i+end])
				if name != "" {
					if closing {
						stack = popTag(stack, name)
					} else {
						stack = append(stack, openTag{name: name, raw: raw})
					}
				}
				i += end + 1
				continue
			}
		}
		i++
	}
	return stack
}

type htmlToken struct {
	raw     string
	isTag   bool
	tagName string
	closing bool
	units   int
	isNL    bool
}

func tokenizeHTML(s string) []htmlToken {
	var tokens []htmlToken
	i := 0
	n := len(s)
	for i < n {
		if s[i] == '<' {
			if end := strings.IndexByte(s[i:], '>'); end >= 0 {
				raw := s[i : i+end+1]
				name, closing := parseTagName(s[i+1 : i+end])
				tokens = append(tokens, htmlToken{raw: raw, isTag: true, tagName: name, closing: closing})
				i += end + 1
				continue
			}
		}
		if s[i] == '&' {
			if semi := strings.IndexByte(s[i:], ';'); semi > 1 && semi <= 12 {
				ent := s[i : i+semi+1]
				dec := html.UnescapeString(ent)
				if dec != ent {
					tokens = append(tokens, htmlToken{raw: ent, units: UTF16Len(dec)})
					i += semi + 1
					continue
				}
			}
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		u := 1
		if r > 0xffff {
			u = 2
		}
		tokens = append(tokens, htmlToken{raw: s[i : i+sz], units: u, isNL: r == '\n'})
		i += sz
	}
	return tokens
}

// SplitHTML splits a Telegram HTML message into balanced chunks, each within
// maxVisibleUnits visible UTF-16 code units. Open tags are closed at the end
// of each chunk and cleanly re-opened at the start of the next chunk.
func SplitHTML(htmlStr string, maxVisibleUnits int) []string {
	htmlStr = strings.TrimSpace(htmlStr)
	if htmlStr == "" {
		return nil
	}
	if maxVisibleUnits <= 0 {
		maxVisibleUnits = SafeChunkUTF16
	}
	if VisibleUTF16Len(htmlStr) <= maxVisibleUnits {
		return []string{htmlStr}
	}

	tokens := tokenizeHTML(htmlStr)
	var chunks []string
	var active []openTag
	start := 0

	for start < len(tokens) {
		// Drop any leading closing tags that would otherwise create an empty
		// reopened-and-immediately-closed wrapper (e.g., "<blockquote></blockquote>").
		for start < len(tokens) && len(active) > 0 && tokens[start].isTag && tokens[start].closing && active[len(active)-1].name == tokens[start].tagName {
			active = active[:len(active)-1]
			start++
		}
		// Skip leading whitespace/newlines when no block tags are open.
		if len(active) == 0 {
			for start < len(tokens) && !tokens[start].isTag && strings.TrimSpace(tokens[start].raw) == "" {
				start++
			}
			if start >= len(tokens) {
				break
			}
		}

		stack := append([]openTag(nil), active...)
		units := 0
		bestDoubleNL := -1
		var bestDoubleNLStack []openTag
		bestNL := -1
		var bestNLStack []openTag
		bestSpace := -1
		var bestSpaceStack []openTag

		idx := start
		prevNL := false
		for idx < len(tokens) {
			tk := tokens[idx]
			if !tk.isTag && units+tk.units > maxVisibleUnits {
				break
			}
			if tk.isTag {
				if tk.tagName != "" {
					if tk.closing {
						stack = popTag(stack, tk.tagName)
					} else {
						stack = append(stack, openTag{name: tk.tagName, raw: tk.raw})
					}
				}
				idx++
				continue
			}
			units += tk.units
			idx++
			// Prefer natural breaks once we've filled at least 35% of the chunk.
			if units >= maxVisibleUnits/3 {
				if tk.isNL {
					if prevNL && len(stack) == 0 {
						bestDoubleNL = idx
						bestDoubleNLStack = append([]openTag(nil), stack...)
					} else {
						bestNL = idx
						bestNLStack = append([]openTag(nil), stack...)
					}
				} else if tk.raw == " " || tk.raw == "。" || tk.raw == "！" || tk.raw == "？" || tk.raw == "." {
					bestSpace = idx
					bestSpaceStack = append([]openTag(nil), stack...)
				}
			}
			prevNL = tk.isNL
		}

		cut := idx
		nextStack := stack
		if idx < len(tokens) {
			switch {
			case bestDoubleNL > start:
				cut = bestDoubleNL
				nextStack = bestDoubleNLStack
			case bestNL > start:
				cut = bestNL
				nextStack = bestNLStack
			case bestSpace > start:
				cut = bestSpace
				nextStack = bestSpaceStack
			}
			if cut == start {
				// Single giant token fallback: force advance by 1 token.
				cut = start + 1
				if tokens[start].isTag && tokens[start].tagName != "" {
					if tokens[start].closing {
						nextStack = popTag(active, tokens[start].tagName)
					} else {
						nextStack = append(append([]openTag(nil), active...), openTag{name: tokens[start].tagName, raw: tokens[start].raw})
					}
				}
			}
		}

		var b strings.Builder
		b.WriteString(reopenTags(active))
		for k := start; k < cut; k++ {
			b.WriteString(tokens[k].raw)
		}
		b.WriteString(closeTags(nextStack))
		piece := strings.TrimSpace(b.String())
		if VisibleUTF16Len(piece) > 0 {
			chunks = append(chunks, piece)
		}
		active = nextStack
		start = cut
	}
	return chunks
}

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

// SanitizeURL validates that raw is an http/https URL without userinfo.
func SanitizeURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", false
	}
	return u.String(), true
}

// IsTelegramButtonURL returns true when raw is safe to use in a Telegram
// InlineKeyboardButton url field (Telegram rejects localhost/private IPs and
// bare hostnames without a public-looking dot).
func IsTelegramButtonURL(raw string) bool {
	cleaned, ok := SanitizeURL(raw)
	if !ok {
		return false
	}
	u, err := url.Parse(cleaned)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			return false
		}
		return true
	}
	return strings.Contains(host, ".")
}

// ShortURLDisplay formats a URL into a crisp, human-readable label (host + path)
// suitable for clickable <a href="...">label</a> links in chat.
func ShortURLDisplay(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ClipPlain(raw, 56)
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	path := strings.TrimRight(u.Path, "/")
	label := host + path
	if label == "" {
		label = u.Host
	}
	return ClipPlain(label, 56)
}

// FormatLink renders a safe clickable Telegram HTML link. When label is empty,
// a concise host/path display label is derived from the URL.
func FormatLink(rawURL, label string) string {
	cleaned, ok := SanitizeURL(rawURL)
	if !ok {
		if label != "" {
			return Escape(label)
		}
		return Escape(rawURL)
	}
	if strings.TrimSpace(label) == "" {
		label = ShortURLDisplay(cleaned)
	}
	return `<a href="` + Escape(cleaned) + `">` + Escape(label) + `</a>`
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

// ---------------------------------------------------------------------------
// Inline Markdown parser (protects inline code & links, avoids snake_case bugs)
// ---------------------------------------------------------------------------

func formatInline(s string) string {
	return formatInlineDepth(s, 0, true)
}

func formatInlineDepth(s string, depth int, allowLinks bool) string {
	if depth > 4 || s == "" {
		return Escape(s)
	}
	var out strings.Builder
	i := 0
	n := len(s)
	for i < n {
		// 1. Escaped markdown punctuation (\*, \_, \`, \[, \], \~, \\).
		if s[i] == '\\' && i+1 < n && isEscapableMD(s[i+1]) {
			out.WriteString(Escape(s[i+1 : i+2]))
			i += 2
			continue
		}

		// 2. Inline code (`code` or ``code``).
		if s[i] == '`' {
			ticks := 1
			for i+ticks < n && s[i+ticks] == '`' {
				ticks++
			}
			delim := s[i : i+ticks]
			if closeIdx := strings.Index(s[i+ticks:], delim); closeIdx >= 0 {
				content := s[i+ticks : i+ticks+closeIdx]
				if ticks > 1 && len(content) >= 2 && content[0] == ' ' && content[len(content)-1] == ' ' {
					content = content[1 : len(content)-1]
				}
				out.WriteString("<code>")
				out.WriteString(Escape(content))
				out.WriteString("</code>")
				i += ticks + closeIdx + ticks
				continue
			}
			out.WriteString(delim)
			i += ticks
			continue
		}

		// 3. Markdown links [label](https://...).
		if allowLinks && s[i] == '[' {
			if label, rawURL, nextIdx, ok := parseMarkdownLink(s, i); ok {
				if cleaned, valid := SanitizeURL(rawURL); valid {
					out.WriteString(`<a href="`)
					out.WriteString(Escape(cleaned))
					out.WriteString(`">`)
					out.WriteString(formatInlineDepth(label, depth+1, false))
					out.WriteString(`</a>`)
					i = nextIdx
					continue
				}
			}
		}

		// 4. Bold + Italic ***text***.
		if strings.HasPrefix(s[i:], "***") {
			if closeIdx := findClosingDelim(s, i+3, "***", false); closeIdx > i+3 {
				out.WriteString(wrapStyleAvoidingCode("<b><i>", "</i></b>", formatInlineDepth(s[i+3:closeIdx], depth+1, allowLinks)))
				i = closeIdx + 3
				continue
			}
		}

		// 5. Bold **text**.
		if strings.HasPrefix(s[i:], "**") {
			if closeIdx := findClosingDelim(s, i+2, "**", false); closeIdx > i+2 {
				out.WriteString(wrapStyleAvoidingCode("<b>", "</b>", formatInlineDepth(s[i+2:closeIdx], depth+1, allowLinks)))
				i = closeIdx + 2
				continue
			}
		}

		// 6. Bold __text__ (word-boundary guarded and skips single ASCII dunder identifiers like __init__).
		if strings.HasPrefix(s[i:], "__") && isBoundaryBefore(s, i) {
			if closeIdx := findClosingDelim(s, i+2, "__", true); closeIdx > i+2 && !isASCIIDunderIdent(s[i+2:closeIdx]) {
				out.WriteString(wrapStyleAvoidingCode("<b>", "</b>", formatInlineDepth(s[i+2:closeIdx], depth+1, allowLinks)))
				i = closeIdx + 2
				continue
			}
		}

		// 7. Strikethrough ~~text~~.
		if strings.HasPrefix(s[i:], "~~") {
			if closeIdx := findClosingDelim(s, i+2, "~~", false); closeIdx > i+2 {
				out.WriteString(wrapStyleAvoidingCode("<s>", "</s>", formatInlineDepth(s[i+2:closeIdx], depth+1, allowLinks)))
				i = closeIdx + 2
				continue
			}
		}

		// 8. Telegram Spoiler ||text||.
		if strings.HasPrefix(s[i:], "||") {
			if closeIdx := findClosingDelim(s, i+2, "||", false); closeIdx > i+2 {
				out.WriteString(wrapStyleAvoidingCode("<tg-spoiler>", "</tg-spoiler>", formatInlineDepth(s[i+2:closeIdx], depth+1, allowLinks)))
				i = closeIdx + 2
				continue
			}
		}

		// 9. Italic *text* (must not start or end with space; avoids "3 * 4 * 5").
		if s[i] == '*' && (i+1 < n && s[i+1] != '*' && s[i+1] != ' ' && s[i+1] != '\t') {
			if closeIdx := findClosingSingle(s, i+1, '*', false); closeIdx > i+1 {
				out.WriteString(wrapStyleAvoidingCode("<i>", "</i>", formatInlineDepth(s[i+1:closeIdx], depth+1, allowLinks)))
				i = closeIdx + 1
				continue
			}
		}

		// 10. Italic _text_ (word-boundary guarded so snake_case stays literal).
		if s[i] == '_' && isBoundaryBefore(s, i) && (i+1 < n && s[i+1] != '_' && s[i+1] != ' ' && s[i+1] != '\t') {
			if closeIdx := findClosingSingle(s, i+1, '_', true); closeIdx > i+1 {
				out.WriteString(wrapStyleAvoidingCode("<i>", "</i>", formatInlineDepth(s[i+1:closeIdx], depth+1, allowLinks)))
				i = closeIdx + 1
				continue
			}
		}

		// Ordinary character (emit rune-by-rune with HTML escaping).
		r, sz := utf8.DecodeRuneInString(s[i:])
		switch r {
		case '&':
			out.WriteString("&amp;")
		case '<':
			out.WriteString("&lt;")
		case '>':
			out.WriteString("&gt;")
		default:
			out.WriteRune(r)
		}
		i += sz
	}
	return out.String()
}

// wrapStyleAvoidingCode wraps innerHTML in openTag/closeTag while splitting
// cleanly around <code>...</code> spans (preserving balanced ancestor tags like
// <a> or <i>), because Telegram Bot API forbids nesting bold/italic/strike/spoiler
// entities around code or pre entities.
func wrapStyleAvoidingCode(openStyle, closeStyle, innerHTML string) string {
	if innerHTML == "" {
		return ""
	}
	if !strings.Contains(innerHTML, "<code") && !strings.Contains(innerHTML, "<pre") {
		return openStyle + innerHTML + closeStyle
	}
	var out strings.Builder
	var ancestors []openTag
	styleOpen := false

	closeStyleAndAncestors := func() {
		if !styleOpen {
			return
		}
		out.WriteString(closeTags(ancestors))
		out.WriteString(closeStyle)
		styleOpen = false
	}
	ensureStyleAndAncestors := func() {
		if styleOpen {
			return
		}
		out.WriteString(openStyle)
		out.WriteString(reopenTags(ancestors))
		styleOpen = true
	}

	i := 0
	n := len(innerHTML)
	for i < n {
		if innerHTML[i] == '<' {
			if end := strings.IndexByte(innerHTML[i:], '>'); end >= 0 {
				raw := innerHTML[i : i+end+1]
				name, closing := parseTagName(innerHTML[i+1 : i+end])
				if !closing && (name == "code" || name == "pre") {
					closeTag := "</" + name + ">"
					closePos := strings.Index(innerHTML[i+end+1:], closeTag)
					blockEnd := n
					if closePos >= 0 {
						blockEnd = i + end + 1 + closePos + len(closeTag)
					}
					closeStyleAndAncestors()
					// Keep non-style ancestors (like <a>) around <code> without style wrapper.
					var linkAncestors []openTag
					for _, a := range ancestors {
						if a.name == "a" {
							linkAncestors = append(linkAncestors, a)
						}
					}
					out.WriteString(reopenTags(linkAncestors))
					out.WriteString(innerHTML[i:blockEnd])
					out.WriteString(closeTags(linkAncestors))
					i = blockEnd
					continue
				}
				if name != "" {
					if closing {
						closeStyleAndAncestors()
						ancestors = popTag(ancestors, name)
					} else {
						closeStyleAndAncestors()
						ancestors = append(ancestors, openTag{name: name, raw: raw})
					}
					i += end + 1
					continue
				}
			}
		}
		// Copy next literal chunk up to the next '<'.
		nextTag := strings.IndexByte(innerHTML[i+1:], '<')
		endIdx := n
		if nextTag >= 0 {
			endIdx = i + 1 + nextTag
		}
		ensureStyleAndAncestors()
		out.WriteString(innerHTML[i:endIdx])
		i = endIdx
	}
	closeStyleAndAncestors()
	return out.String()
}

func isEscapableMD(b byte) bool {
	switch b {
	case '\\', '`', '*', '_', '{', '}', '[', ']', '(', ')', '#', '+', '-', '.', '!', '~', '|':
		return true
	}
	return false
}

func isWordByte(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func isASCIIDunderIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

func isBoundaryBefore(s string, idx int) bool {
	if idx == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(s[:idx])
	return !isWordByte(r)
}

func isBoundaryAfter(s string, idx int) bool {
	if idx >= len(s) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s[idx:])
	return !isWordByte(r)
}

func findClosingDelim(s string, start int, delim string, requireBoundary bool) int {
	if start >= len(s) {
		return -1
	}
	// Reject leading space immediately after opening marker so "** a **" doesn't misfire.
	if s[start] == ' ' || s[start] == '\t' {
		return -1
	}
	inCode := false
	for i := start; i <= len(s)-len(delim); i++ {
		if s[i] == '`' {
			inCode = !inCode
			continue
		}
		if inCode {
			continue
		}
		if s[i] == '\\' {
			i++
			continue
		}
		if strings.HasPrefix(s[i:], delim) {
			if i == start || s[i-1] == ' ' || s[i-1] == '\t' {
				continue
			}
			if requireBoundary && !isBoundaryAfter(s, i+len(delim)) {
				continue
			}
			return i
		}
	}
	return -1
}

func findClosingSingle(s string, start int, ch byte, requireBoundary bool) int {
	inCode := false
	for i := start; i < len(s); i++ {
		if s[i] == '`' {
			inCode = !inCode
			continue
		}
		if inCode {
			continue
		}
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == ch {
			// Ignore doubled delimiters like ** or __ inside single-char search.
			if i+1 < len(s) && s[i+1] == ch {
				i++
				continue
			}
			if i == start || s[i-1] == ' ' || s[i-1] == '\t' {
				continue
			}
			if requireBoundary && !isBoundaryAfter(s, i+1) {
				continue
			}
			return i
		}
	}
	return -1
}

func parseMarkdownLink(s string, start int) (label, rawURL string, nextIdx int, ok bool) {
	// Find matching ']' supporting nested brackets inside label.
	depth := 0
	closeBracket := -1
	for i := start; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == '[' {
			depth++
		} else if s[i] == ']' {
			depth--
			if depth == 0 {
				closeBracket = i
				break
			}
		}
	}
	if closeBracket <= start+1 || closeBracket+1 >= len(s) || s[closeBracket+1] != '(' {
		return "", "", 0, false
	}
	// Find matching ')' supporting balanced parentheses inside URLs (e.g. Wikipedia).
	pDepth := 0
	closeParen := -1
	for i := closeBracket + 1; i < len(s); i++ {
		if s[i] == '(' {
			pDepth++
		} else if s[i] == ')' {
			pDepth--
			if pDepth == 0 {
				closeParen = i
				break
			}
		} else if s[i] == ' ' || s[i] == '\t' || s[i] == '\n' {
			return "", "", 0, false
		}
	}
	if closeParen <= closeBracket+2 {
		return "", "", 0, false
	}
	return s[start+1 : closeBracket], s[closeBracket+2 : closeParen], closeParen + 1, true
}
