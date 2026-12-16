// Package tghtml provides Telegram Bot API HTML formatting, Markdown-to-HTML
// conversion, UTF-16 length accounting, tag-balanced clipping/splitting, and
// safe plain-text fallback helpers.
//
// It intentionally depends only on the Go standard library so both
// internal/telegram and internal/notify share one authoritative formatter.
package tghtml

import (
	"html"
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
