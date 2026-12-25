package secretary

import (
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/modelcall"
)

// replyStreamExtractor incrementally extracts clean human-readable preview text
// from Secretary's streaming model output (either a natural-language tool-round
// transition sentence or the `"reply"` / `"bubbles"` / `"ask.question"` fields
// inside Secretary's structured JSON output), never leaking raw JSON syntax.
type replyStreamExtractor struct {
	mu          sync.Mutex
	sink        modelcall.ReplyStreamFunc
	round       int
	initialized bool
	buf         strings.Builder
	lastEmitted string
}

func newReplyStreamExtractor(sink modelcall.ReplyStreamFunc) *replyStreamExtractor {
	return &replyStreamExtractor{sink: sink}
}

func (e *replyStreamExtractor) OnDelta(ev ai.TextDelta) {
	if e == nil || e.sink == nil {
		return
	}
	e.mu.Lock()
	if !e.initialized || ev.Reset || ev.Round != e.round {
		e.round = ev.Round
		e.initialized = true
		e.buf.Reset()
	}
	if ev.Delta != "" {
		e.buf.WriteString(ev.Delta)
	}
	preview := extractSecretaryPreview(e.buf.String())
	if preview == "" || preview == e.lastEmitted {
		e.mu.Unlock()
		return
	}
	e.lastEmitted = preview
	sink := e.sink
	e.mu.Unlock()
	sink(preview)
}

func extractSecretaryPreview(raw string) string {
	s := strings.TrimLeft(raw, " \t\r\n")
	if s == "" {
		return ""
	}
	// Strip an opening markdown code fence such as ```json\n if present.
	if strings.HasPrefix(s, "`") {
		nl := strings.IndexByte(s, '\n')
		brace := strings.IndexByte(s, '{')
		switch {
		case brace >= 0 && (nl < 0 || brace < nl):
			s = s[brace:]
		case nl >= 0 && strings.HasPrefix(s, "```"):
			s = strings.TrimLeft(s[nl+1:], " \t\r\n")
		default:
			// Incomplete opening fence (e.g. "``" or "```jso"); wait for more bytes.
			return ""
		}
	}
	if s == "" {
		return ""
	}
	if s[0] != '{' {
		// If a plain-text preamble was followed by a JSON block on a new line,
		// switch cleanly to extracting the JSON answer.
		if idx := strings.Index(s, "\n{"); idx >= 0 {
			if jsonPreview := extractPartialJSONReply(s[idx+1:]); jsonPreview != "" {
				return jsonPreview
			}
			s = s[:idx]
		}
		return clipPreviewRunes(strings.TrimSpace(s), 240)
	}
	return extractPartialJSONReply(s)
}

func clipPreviewRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	n := 0
	for idx := range s {
		if n == maxRunes {
			return s[:idx]
		}
		n++
	}
	return s
}

func extractPartialJSONReply(src string) string {
	type frame struct {
		kind      byte // '{' or '['
		expectKey bool
		afterKey  bool
		key       string
	}
	var stack []frame
	var replyText string
	var bubbles []string
	var askQuestion string

	i := 0
	n := len(src)
	skipWS := func() {
		for i < n && (src[i] == ' ' || src[i] == '\t' || src[i] == '\r' || src[i] == '\n') {
			i++
		}
	}

	for {
		skipWS()
		if i >= n {
			break
		}
		if len(stack) == 0 {
			if src[i] != '{' {
				break
			}
			stack = append(stack, frame{kind: '{', expectKey: true})
			i++
			continue
		}

		top := &stack[len(stack)-1]
		ch := src[i]

		if top.kind == '{' {
			if ch == '}' {
				stack = stack[:len(stack)-1]
				i++
				continue
			}
			if ch == ',' {
				top.expectKey = true
				top.afterKey = false
				top.key = ""
				i++
				continue
			}
			if top.expectKey {
				if ch != '"' {
					break
				}
				key, nextIdx, complete := decodePartialJSONString(src, i)
				i = nextIdx
				if !complete {
					break
				}
				top.key = key
				top.expectKey = false
				top.afterKey = true
				continue
			}
			if top.afterKey {
				if ch != ':' {
					break
				}
				top.afterKey = false
				i++
				continue
			}
		} else if top.kind == '[' {
			if ch == ']' {
				stack = stack[:len(stack)-1]
				i++
				continue
			}
			if ch == ',' {
				i++
				continue
			}
		}

		// Parsing a value inside stack[len(stack)-1].
		depth := len(stack)
		isRootReply := depth == 1 && stack[0].kind == '{' && stack[0].key == "reply"
		isBubbleElem := depth == 2 && stack[0].kind == '{' && stack[0].key == "bubbles" && stack[1].kind == '['
		isAskQuestion := depth == 2 && stack[0].kind == '{' && stack[0].key == "ask" && stack[1].kind == '{' && stack[1].key == "question"

		switch ch {
		case '{':
			stack = append(stack, frame{kind: '{', expectKey: true})
			i++
		case '[':
			stack = append(stack, frame{kind: '['})
			i++
		case '"':
			val, nextIdx, complete := decodePartialJSONString(src, i)
			i = nextIdx
			switch {
			case isRootReply:
				replyText = val
			case isBubbleElem:
				if strings.TrimSpace(val) != "" {
					bubbles = append(bubbles, val)
				}
			case isAskQuestion:
				askQuestion = val
			}
			if !complete {
				goto done
			}
		default:
			// Primitive value (true, false, null, number).
			start := i
			for i < n {
				c := src[i]
				if c == ',' || c == '}' || c == ']' || c == ' ' || c == '\t' || c == '\r' || c == '\n' {
					break
				}
				i++
			}
			if i == start {
				goto done
			}
		}
	}

done:
	if len(bubbles) >= 2 {
		return strings.Join(bubbles, "\n\n")
	}
	if strings.TrimSpace(replyText) != "" {
		return replyText
	}
	if len(bubbles) > 0 {
		return strings.Join(bubbles, "\n\n")
	}
	if strings.TrimSpace(askQuestion) != "" {
		return askQuestion
	}
	return ""
}

// decodePartialJSONString decodes a JSON string starting at openingQuote
// (src[openingQuote] == '"'). If the string is not yet closed, it returns all
// complete decoded runes so far without trailing broken escape sequences.
func decodePartialJSONString(src string, openingQuote int) (decoded string, nextIdx int, complete bool) {
	var out strings.Builder
	i := openingQuote + 1
	n := len(src)
	for i < n {
		ch := src[i]
		if ch == '"' {
			return out.String(), i + 1, true
		}
		if ch != '\\' {
			r, width := utf8.DecodeRuneInString(src[i:])
			if r == utf8.RuneError && width == 1 && !utf8.FullRuneInString(src[i:]) {
				// Incomplete multi-byte UTF-8 sequence at end of chunk.
				return out.String(), n, false
			}
			out.WriteRune(r)
			i += width
			continue
		}
		// Escape sequence starting at i.
		if i+1 >= n {
			return out.String(), n, false
		}
		esc := src[i+1]
		switch esc {
		case '"', '\\', '/':
			out.WriteByte(esc)
			i += 2
		case 'b':
			out.WriteByte('\b')
			i += 2
		case 'f':
			out.WriteByte('\f')
			i += 2
		case 'n':
			out.WriteByte('\n')
			i += 2
		case 'r':
			out.WriteByte('\r')
			i += 2
		case 't':
			out.WriteByte('\t')
			i += 2
		case 'u':
			if i+6 > n {
				return out.String(), n, false
			}
			u1, err := strconv.ParseUint(src[i+2:i+6], 16, 16)
			if err != nil {
				i += 6
				continue
			}
			r1 := rune(u1)
			if utf16.IsSurrogate(r1) {
				// Wait for low surrogate \uXXXX if near the end of the buffer.
				if i+6 == n || (i+7 == n && src[i+6] == '\\') || (i+12 > n && strings.HasPrefix(src[i+6:], `\u`)) {
					return out.String(), n, false
				}
				if i+12 <= n && src[i+6] == '\\' && src[i+7] == 'u' {
					if u2, err2 := strconv.ParseUint(src[i+8:i+12], 16, 16); err2 == nil {
						out.WriteRune(utf16.DecodeRune(r1, rune(u2)))
						i += 12
						continue
					}
				}
			}
			out.WriteRune(r1)
			i += 6
		default:
			out.WriteByte(esc)
			i += 2
		}
	}
	return out.String(), n, false
}
