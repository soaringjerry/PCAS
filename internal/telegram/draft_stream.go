package telegram

import (
	"context"
	"errors"
	"html"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/telegram/tghtml"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

const (
	defaultDraftInterval      = 140 * time.Millisecond
	legacyProgressMinInterval = 1200 * time.Millisecond
	asyncTurnFailureNotice    = "刚才处理这句话时遇到一点波动，请再发一次试试。"
)

var globalDraftSeq atomic.Int64

func nextDraftID() int64 {
	// Keep draft_id within positive 31-bit signed integer range [1, 1_000_000_000]
	// for full compatibility with Telegram Bot API integer parsing.
	n := globalDraftSeq.Add(1)
	if n < 0 {
		n = -n
	}
	return (n % 1_000_000_000) + 1
}

// draftStreamer drives native Telegram Bot API 9.5+ real-time HTML streaming via
// sendMessageDraft on a single non-blocking worker goroutine per turn.
//
// Crucially, Telegram clients (e.g. Telegram Desktop HistoryStreamedDrafts::adoptIncoming)
// only adopt and replace an active streamed draft bubble in-place when the final
// sendMessage shares a non-empty leading text prefix (CommonPrefixLength > 0)
// with the draft's post-entity-parsed text. draftStreamer therefore:
//  1. Renders live Markdown into balanced Telegram HTML with parse_mode="HTML"
//     (so bold headings like **AI 与科技** render cleanly without raw asterisks
//     and match final entity-parsed text);
//  2. Prepends the turn's voice/quote prefix block (e.g. "🎤 听到：...") to every
//     draft frame whenever present; and
//  3. Bridges any prefix mismatch (e.g. tool-only turns or selfcheck rewrites)
//     in PrepareDelivery right before sendMessage so in-place adoption succeeds 100%.
type draftStreamer struct {
	api         botAPI
	baseCtx     context.Context
	generation  context.Context
	token       string
	chatID      string
	replyToID   int64
	prefixHTML  string
	draftID     int64
	minInterval time.Duration

	mu              sync.Mutex
	desiredHTML     string
	lastSentHTML    string
	lastSentAt      time.Time
	streamingAnswer bool
	draftActive     bool
	useLegacy       bool
	legacyMsgID     int64
	stopped         bool
	flushOnStop     bool

	wake     chan struct{}
	stopCh   chan struct{}
	doneCh   chan struct{}
	stopOnce sync.Once
}

func newDraftStreamer(baseCtx, generation context.Context, api botAPI, token, chatID string, replyToID int64, prefix string, minInterval time.Duration) *draftStreamer {
	var prefixHTML string
	if trimmed := strings.TrimSpace(prefix); trimmed != "" {
		prefixHTML = formatPrefixBlock(trimmed)
	}
	s := &draftStreamer{
		api:         api,
		baseCtx:     baseCtx,
		generation:  generation,
		token:       token,
		chatID:      chatID,
		replyToID:   replyToID,
		prefixHTML:  prefixHTML,
		draftID:     nextDraftID(),
		minInterval: minInterval,
		wake:        make(chan struct{}, 1),
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
	}
	go s.run()
	return s
}

func (s *draftStreamer) Context() context.Context {
	ctx := modelcall.WithProgress(s.generation, s.OnToolProgress)
	return modelcall.WithReplyStream(ctx, s.OnReplyPreview)
}

func (s *draftStreamer) OnToolProgress(ev ai.ToolProgress) {
	status := strings.TrimSpace(teamtools.FormatProgressStatus(ev))
	if status == "" {
		return
	}
	formatted := formatStreamingDraftHTML(s.prefixHTML, status, true)
	if formatted == "" {
		return
	}
	s.mu.Lock()
	if s.stopped || s.generation.Err() != nil {
		s.mu.Unlock()
		return
	}
	// Once final reply text is streaming, only replace it if a new tool-calling round starts.
	if s.streamingAnswer && ev.Phase != "calling" {
		s.mu.Unlock()
		return
	}
	if ev.Phase == "calling" {
		s.streamingAnswer = false
	}
	if formatted == s.desiredHTML {
		s.mu.Unlock()
		return
	}
	s.desiredHTML = formatted
	s.signalLocked()
	s.mu.Unlock()
}

func (s *draftStreamer) OnReplyPreview(preview string) {
	if strings.TrimSpace(preview) == "" {
		return
	}
	formatted := formatStreamingDraftHTML(s.prefixHTML, preview, false)
	if formatted == "" {
		return
	}
	s.mu.Lock()
	if s.stopped || s.generation.Err() != nil {
		s.mu.Unlock()
		return
	}
	s.streamingAnswer = true
	if formatted == s.desiredHTML {
		s.mu.Unlock()
		return
	}
	s.desiredHTML = formatted
	s.signalLocked()
	s.mu.Unlock()
}

func (s *draftStreamer) signalLocked() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *draftStreamer) run() {
	defer close(s.doneCh)
	for {
		select {
		case <-s.stopCh:
			s.flushPendingBeforeExit()
			return
		case <-s.generation.Done():
			return
		case <-s.wake:
		}

		for {
			s.mu.Lock()
			if s.stopped || s.generation.Err() != nil {
				s.mu.Unlock()
				return
			}
			htmlSnap := s.desiredHTML
			if htmlSnap == "" || htmlSnap == s.lastSentHTML {
				s.mu.Unlock()
				break
			}
			interval := s.minInterval
			if s.useLegacy && interval < legacyProgressMinInterval {
				interval = legacyProgressMinInterval
			}
			var wait time.Duration
			if !s.lastSentAt.IsZero() && interval > 0 {
				if elapsed := time.Since(s.lastSentAt); elapsed < interval {
					wait = interval - elapsed
				}
			}
			s.mu.Unlock()

			if wait > 0 {
				timer := time.NewTimer(wait)
				select {
				case <-s.stopCh:
					timer.Stop()
					s.flushPendingBeforeExit()
					return
				case <-s.generation.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
				continue
			}

			s.pushSnapshot(htmlSnap)
		}
	}
}

func (s *draftStreamer) flushPendingBeforeExit() {
	s.mu.Lock()
	shouldFlush := s.flushOnStop && s.desiredHTML != "" && s.desiredHTML != s.lastSentHTML &&
		(s.minInterval == 0 || s.lastSentAt.IsZero())
	htmlSnap := s.desiredHTML
	s.mu.Unlock()
	if shouldFlush {
		s.pushSnapshot(htmlSnap)
	}
}

func (s *draftStreamer) pushSnapshot(htmlSnap string) {
	if s.token == "" || s.chatID == "" || htmlSnap == "" {
		return
	}
	sendCtx, cancel := context.WithTimeout(s.baseCtx, 5*time.Second)
	defer cancel()

	s.mu.Lock()
	legacy := s.useLegacy
	legacyID := s.legacyMsgID
	s.mu.Unlock()

	if !legacy {
		err := s.api.sendMessageDraft(sendCtx, s.token, s.chatID, s.draftID, htmlSnap)
		if err == nil {
			s.mu.Lock()
			s.draftActive = true
			s.lastSentHTML = htmlSnap
			s.lastSentAt = time.Now()
			s.mu.Unlock()
			return
		}
		if !errors.Is(err, errDraftUnsupported) {
			return
		}
		s.mu.Lock()
		s.useLegacy = true
		legacyID = s.legacyMsgID
		s.mu.Unlock()
	}

	if legacyID == 0 {
		if id, err := s.api.sendHTMLReply(sendCtx, s.token, s.chatID, s.replyToID, htmlSnap, nil); err == nil && id > 0 {
			s.mu.Lock()
			s.legacyMsgID = id
			s.lastSentHTML = htmlSnap
			s.lastSentAt = time.Now()
			s.mu.Unlock()
		}
		return
	}
	if err := s.api.editMessage(sendCtx, s.token, s.chatID, legacyID, htmlSnap, "HTML", nil); err == nil {
		s.mu.Lock()
		s.lastSentHTML = htmlSnap
		s.lastSentAt = time.Now()
		s.mu.Unlock()
	}
}

func (s *draftStreamer) stopWorker(flush bool) (legacyID int64, draftActive bool, lastSentHTML string) {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		s.stopped = true
		s.flushOnStop = flush && s.generation.Err() == nil
		s.mu.Unlock()
		close(s.stopCh)
	})
	<-s.doneCh

	s.mu.Lock()
	legacyID = s.legacyMsgID
	draftActive = s.draftActive
	lastSentHTML = s.lastSentHTML
	s.legacyMsgID = 0
	s.draftActive = false
	s.mu.Unlock()
	return legacyID, draftActive, lastSentHTML
}

// PrepareDelivery stops background streaming and guarantees that the upcoming
// permanent sendMessage will cleanly adopt and replace any active draft bubble
// in-place (preventing duplicate draft + final bubbles in Telegram clients).
func (s *draftStreamer) PrepareDelivery(ctx context.Context, firstChunkHTML string) {
	if s == nil {
		return
	}
	legacyID, draftActive, lastSentHTML := s.stopWorker(true)
	if legacyID > 0 {
		delCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		_ = s.api.deleteMessage(delCtx, s.token, s.chatID, legacyID)
		cancel()
		return
	}
	if !draftActive || strings.TrimSpace(firstChunkHTML) == "" {
		return
	}
	lastPlain := strings.TrimSpace(telegramEntityPlainText(lastSentHTML))
	finalPlain := strings.TrimSpace(telegramEntityPlainText(firstChunkHTML))
	if !hasAdoptionPrefix(lastPlain, finalPlain) {
		bridgeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_ = s.api.sendMessageDraft(bridgeCtx, s.token, s.chatID, s.draftID, firstChunkHTML)
		cancel()
	}
}

// Abort stops background streaming when DeskTurn exits without calling deliver.
// When errorReplyHTML is non-empty, an active native draft is bridged to that
// notice so the subsequent error sendMessage adopts the draft bubble cleanly.
// On turn_superseded (errorReplyHTML == ""), we deliberately avoid sending an
// empty text="" draft (which renders a 30s "Thinking…" bubble in Telegram) and
// let the immediately following coalesced turn replace the draft via previousRandomId.
func (s *draftStreamer) Abort(errorReplyHTML string) {
	if s == nil {
		return
	}
	legacyID, draftActive, _ := s.stopWorker(false)
	if legacyID > 0 {
		delCtx, cancel := context.WithTimeout(context.WithoutCancel(s.baseCtx), 3*time.Second)
		_ = s.api.deleteMessage(delCtx, s.token, s.chatID, legacyID)
		cancel()
		return
	}
	if draftActive && strings.TrimSpace(errorReplyHTML) != "" {
		bridgeCtx, cancel := context.WithTimeout(context.WithoutCancel(s.baseCtx), 3*time.Second)
		_ = s.api.sendMessageDraft(bridgeCtx, s.token, s.chatID, s.draftID, errorReplyHTML)
		cancel()
	}
}

func formatStreamingDraftHTML(prefixHTML, rawBody string, isToolStatus bool) string {
	var bodyHTML string
	if isToolStatus {
		trimmed := strings.TrimSpace(rawBody)
		if trimmed != "" {
			bodyHTML = "<i>" + tghtml.Escape(trimmed) + "</i>"
		}
	} else {
		stable := stabilizeStreamingMarkdown(rawBody)
		if strings.TrimSpace(stable) != "" {
			bodyHTML = tghtml.MarkdownToHTML(stable)
		}
	}
	combined := joinNonEmpty(prefixHTML, bodyHTML)
	if combined == "" {
		return ""
	}
	if tghtml.VisibleUTF16Len(combined) > maxTurnChunkUnits {
		combined = tghtml.ClipHTML(combined, maxTurnChunkUnits)
	}
	if rawRunes := utf8.RuneCountInString(combined); rawRunes > tghtml.MaxMessageUTF16 {
		overhead := max(0, rawRunes-tghtml.VisibleUTF16Len(combined))
		budget := max(120, tghtml.MaxMessageUTF16-overhead-16)
		combined = tghtml.ClipHTML(combined, budget)
	}
	return combined
}

// stabilizeStreamingMarkdown prevents raw incomplete Markdown delimiters (such
// as "**AI 与科" or trailing "**") on the active final line from flashing as
// literal asterisks before their closing tokens arrive.
func stabilizeStreamingMarkdown(md string) string {
	md = strings.ReplaceAll(md, "\r\n", "\n")
	md = strings.ReplaceAll(md, "\r", "\n")
	trimmedRight := strings.TrimRight(md, " \t")
	if trimmedRight == "" {
		return ""
	}

	// Check if we are currently inside an unclosed fenced code block (``` or ~~~);
	// MarkdownToHTML already closes unclosed fenced blocks cleanly, so leave inline chars untouched.
	lines := strings.Split(trimmedRight, "\n")
	inFence := false
	var fenceByte byte
	fenceLen := 0
	for idx := 0; idx < len(lines)-1; idx++ {
		t := strings.TrimSpace(lines[idx])
		if !inFence {
			if len(t) >= 3 && (strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~")) {
				inFence = true
				fenceByte = t[0]
				fenceLen = 3
				for fenceLen < len(t) && t[fenceLen] == fenceByte {
					fenceLen++
				}
			}
		} else if len(t) >= fenceLen && allRepeatByte(t, fenceByte) {
			inFence = false
		}
	}
	if inFence {
		return trimmedRight
	}

	last := lines[len(lines)-1]
	lastTrim := strings.TrimSpace(last)
	// Hold back a trailing line that is only bare heading hashes ("##") or bare fence ticks ("``").
	if lastTrim != "" && (allRepeatByte(lastTrim, '#') || (len(lastTrim) < 3 && allRepeatByte(lastTrim, '`'))) {
		if len(lines) == 1 {
			return ""
		}
		return strings.Join(lines[:len(lines)-1], "\n")
	}

	// Balance inline backticks on the active final line.
	if backticks := countUnescapedByte(last, '`'); backticks%2 == 1 {
		if strings.HasSuffix(last, "`") {
			last = strings.TrimRight(last, "`")
		} else {
			last += "`"
		}
		lines[len(lines)-1] = last
		return strings.Join(lines, "\n")
	}

	// Balance inline bold **...** (and intermediate closing * on "**text*") on the active final line.
	last = balanceTrailingBoldStars(last)
	lines[len(lines)-1] = last
	return strings.TrimRight(strings.Join(lines, "\n"), " \t")
}

func balanceTrailingBoldStars(line string) string {
	// Walk outside inline `code` spans to count "**" openers/closers.
	inCode := false
	boldOpen := false
	boldOpenPos := -1
	for i := 0; i < len(line); i++ {
		if line[i] == '\\' && i+1 < len(line) {
			i++
			continue
		}
		if line[i] == '`' {
			inCode = !inCode
			continue
		}
		if inCode {
			continue
		}
		if i+1 < len(line) && line[i] == '*' && line[i+1] == '*' {
			if !boldOpen {
				boldOpen = true
				boldOpenPos = i
			} else {
				boldOpen = false
				boldOpenPos = -1
			}
			i++
		}
	}

	if boldOpen {
		inner := line[boldOpenPos+2:]
		if strings.TrimSpace(inner) == "" {
			// Bare trailing "**" with no bold text yet: hide the raw "**".
			return line[:boldOpenPos]
		}
		// Intermediate "**AI 与科技*" where the first closing '*' arrived: add 1 '*' instead of 2.
		if strings.HasSuffix(line, "*") && !strings.HasSuffix(line, `\*`) {
			return line + "*"
		}
		return line + "**"
	}

	// Not inside **...**: if the line ends with a lone '*' right after whitespace
	// or start-of-line (about to become "**"), hide that lone trailing '*'.
	if strings.HasSuffix(line, "*") && !strings.HasSuffix(line, `\*`) && !strings.HasSuffix(line, "**") {
		prefix := line[:len(line)-1]
		if prefix == "" || strings.HasSuffix(prefix, " ") || strings.HasSuffix(prefix, "\t") {
			return prefix
		}
	}
	return line
}

func allRepeatByte(s string, b byte) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != b {
			return false
		}
	}
	return len(s) > 0
}

func countUnescapedByte(s string, target byte) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if s[i] == target {
			n++
		}
	}
	return n
}

// telegramEntityPlainText extracts the exact post-entity-parsing text string
// that Telegram Bot API / TDLib produces for parse_mode="HTML" (stripping tags
// and decoding HTML character entities without adding decorative quote bars).
func telegramEntityPlainText(htmlStr string) string {
	var b strings.Builder
	i := 0
	n := len(htmlStr)
	for i < n {
		if htmlStr[i] == '<' {
			if end := strings.IndexByte(htmlStr[i:], '>'); end >= 0 {
				rawTag := htmlStr[i+1 : i+end]
				name, _ := parseSimpleHTMLTag(rawTag)
				if name != "" {
					i += end + 1
					continue
				}
			}
		}
		if htmlStr[i] == '&' {
			if semi := strings.IndexByte(htmlStr[i:], ';'); semi > 1 && semi <= 12 {
				ent := htmlStr[i : i+semi+1]
				dec := html.UnescapeString(ent)
				if dec != ent {
					b.WriteString(dec)
					i += semi + 1
					continue
				}
			}
		}
		b.WriteByte(htmlStr[i])
		i++
	}
	return b.String()
}

func parseSimpleHTMLTag(inner string) (string, bool) {
	inner = strings.TrimSpace(inner)
	if inner == "" {
		return "", false
	}
	closing := false
	if inner[0] == '/' {
		closing = true
		inner = strings.TrimSpace(inner[1:])
	}
	end := 0
	for end < len(inner) && inner[end] != ' ' && inner[end] != '\t' && inner[end] != '\n' && inner[end] != '/' {
		end++
	}
	switch strings.ToLower(inner[:end]) {
	case "b", "strong", "i", "em", "u", "ins", "s", "strike", "del",
		"code", "pre", "a", "blockquote", "tg-spoiler", "span", "tg-emoji":
		return strings.ToLower(inner[:end]), closing
	}
	return "", false
}

func hasAdoptionPrefix(draftPlain, finalPlain string) bool {
	if draftPlain == "" || finalPlain == "" {
		return false
	}
	return strings.HasPrefix(finalPlain, draftPlain) || strings.HasPrefix(draftPlain, finalPlain)
}
