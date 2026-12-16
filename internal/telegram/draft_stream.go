package telegram

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/telegram/tghtml"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

const (
	defaultDraftInterval      = 140 * time.Millisecond
	legacyProgressMinInterval = 1200 * time.Millisecond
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

// draftStreamer drives native Telegram Bot API 9.5+ real-time streaming via
// sendMessageDraft on a single non-blocking worker goroutine per turn, with
// automatic fallback to temporary sendMessage + editMessageText + deleteMessage
// if an upstream Bot API endpoint rejects sendMessageDraft.
type draftStreamer struct {
	api         botAPI
	baseCtx     context.Context
	generation  context.Context
	token       string
	chatID      string
	replyToID   int64
	draftID     int64
	minInterval time.Duration

	mu              sync.Mutex
	desiredText     string
	lastSentText    string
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

func newDraftStreamer(baseCtx, generation context.Context, api botAPI, token, chatID string, replyToID int64, minInterval time.Duration) *draftStreamer {
	s := &draftStreamer{
		api:         api,
		baseCtx:     baseCtx,
		generation:  generation,
		token:       token,
		chatID:      chatID,
		replyToID:   replyToID,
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
	if status == s.desiredText {
		s.mu.Unlock()
		return
	}
	s.desiredText = status
	s.signalLocked()
	s.mu.Unlock()
}

func (s *draftStreamer) OnReplyPreview(preview string) {
	cleaned := strings.TrimSpace(preview)
	if cleaned == "" {
		return
	}
	clipped := tghtml.ClipPlain(cleaned, tghtml.MaxMessageUTF16)
	s.mu.Lock()
	if s.stopped || s.generation.Err() != nil {
		s.mu.Unlock()
		return
	}
	s.streamingAnswer = true
	if clipped == s.desiredText {
		s.mu.Unlock()
		return
	}
	s.desiredText = clipped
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
			text := s.desiredText
			if text == "" || text == s.lastSentText {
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

			s.pushSnapshot(text)
		}
	}
}

func (s *draftStreamer) flushPendingBeforeExit() {
	s.mu.Lock()
	shouldFlush := s.flushOnStop && s.desiredText != "" && s.desiredText != s.lastSentText &&
		(s.minInterval == 0 || s.lastSentAt.IsZero())
	text := s.desiredText
	s.mu.Unlock()
	if shouldFlush {
		s.pushSnapshot(text)
	}
}

func (s *draftStreamer) pushSnapshot(text string) {
	if s.token == "" || s.chatID == "" || text == "" {
		return
	}
	sendCtx, cancel := context.WithTimeout(s.baseCtx, 5*time.Second)
	defer cancel()

	s.mu.Lock()
	legacy := s.useLegacy
	legacyID := s.legacyMsgID
	s.mu.Unlock()

	if !legacy {
		err := s.api.sendMessageDraft(sendCtx, s.token, s.chatID, s.draftID, text)
		if err == nil {
			s.mu.Lock()
			s.draftActive = true
			s.lastSentText = text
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
		if id, err := s.api.sendReply(sendCtx, s.token, s.chatID, s.replyToID, text, nil); err == nil && id > 0 {
			s.mu.Lock()
			s.legacyMsgID = id
			s.lastSentText = text
			s.lastSentAt = time.Now()
			s.mu.Unlock()
		}
		return
	}
	if err := s.api.editMessage(sendCtx, s.token, s.chatID, legacyID, text, "", nil); err == nil {
		s.mu.Lock()
		s.lastSentText = text
		s.lastSentAt = time.Now()
		s.mu.Unlock()
	}
}

// Finish halts background draft streaming and waits for any in-flight Telegram
// request to complete before final message delivery. When willDeliverFinal is
// false (error or turn_superseded), any active draft preview is cleared.
func (s *draftStreamer) Finish(willDeliverFinal bool) {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		s.stopped = true
		s.flushOnStop = willDeliverFinal && s.generation.Err() == nil
		s.mu.Unlock()
		close(s.stopCh)
		<-s.doneCh

		s.mu.Lock()
		legacyID := s.legacyMsgID
		draftActive := s.draftActive
		s.legacyMsgID = 0
		s.draftActive = false
		s.mu.Unlock()

		if legacyID > 0 {
			delCtx, cancel := context.WithTimeout(context.WithoutCancel(s.baseCtx), 3*time.Second)
			_ = s.api.deleteMessage(delCtx, s.token, s.chatID, legacyID)
			cancel()
			return
		}
		if draftActive && !willDeliverFinal {
			clearCtx, cancel := context.WithTimeout(context.WithoutCancel(s.baseCtx), 3*time.Second)
			_ = s.api.sendMessageDraft(clearCtx, s.token, s.chatID, s.draftID, "")
			cancel()
		}
	})
}
