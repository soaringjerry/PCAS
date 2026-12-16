package tghtml

import (
	"net"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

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
