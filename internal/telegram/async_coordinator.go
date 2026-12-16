package telegram

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/notify"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type queuedTurn struct {
	creds              notify.Credentials
	event              string
	firstID, replyToID int64
	text, prefix       string
	attachments        []memory.Ref
	count              int // Zero keeps an option or command separate from ordinary input.
}

func messageTurn(c notify.Credentials, id int64, text, prefix string, refs []memory.Ref) queuedTurn {
	return queuedTurn{creds: c, event: fmt.Sprintf("message:%d", id), firstID: id, replyToID: id, text: text, prefix: prefix, attachments: refs, count: 1}
}

func (t queuedTurn) merge(next queuedTurn) (queuedTurn, bool) {
	if t.count == 0 || next.count == 0 || t.count+next.count > 6 ||
		t.creds.TelegramConversation != next.creds.TelegramConversation ||
		len(t.attachments)+len(next.attachments) > 4 {
		return t, false
	}
	text := strings.TrimSpace(t.text + "\n" + next.text)
	if utf8.RuneCountInString(text) > 3800 {
		return t, false
	}
	t.text = text
	if t.prefix == "" {
		t.prefix = next.prefix
	} else if next.prefix != "" {
		t.prefix += "\n" + strings.TrimPrefix(next.prefix, "🎤 听到：")
	}
	t.attachments = slices.Concat(t.attachments, next.attachments)
	t.count += next.count
	t.replyToID = next.replyToID
	t.event = fmt.Sprintf("burst:%d-%d", t.firstID, t.replyToID)
	return t, true
}

// Reserve a position before starting a download. Only the coordinator reads
// or changes these slots, under mu. Workers prepare into private values.
type pendingPrep struct {
	turn                 queuedTurn
	at, voiceDone        time.Time
	ready, flush, settle bool
}

type asyncCoordinator struct {
	ctx            context.Context
	p              *poller
	wg             sync.WaitGroup
	actions, media chan func()
	checking       atomic.Bool
	wake           chan struct{}

	mu         sync.Mutex
	pending    []*pendingPrep
	running    queuedTurn
	ctrl       *workspace.SupersedeController
	stopTyping context.CancelFunc
}

func newAsyncCoordinator(ctx context.Context, p *poller) *asyncCoordinator {
	a := &asyncCoordinator{ctx: ctx, p: p, wake: make(chan struct{}, 1)}
	a.actions = a.pool(8)
	a.media = a.pool(4)
	a.wg.Go(a.runTurnWorker)
	return a
}

func (a *asyncCoordinator) pool(size int) chan func() {
	jobs := make(chan func(), 256)
	for range size {
		a.wg.Go(func() {
			for a.ctx.Err() == nil {
				select {
				case <-a.ctx.Done():
					return
				case job := <-jobs:
					job()
				}
			}
		})
	}
	return jobs
}

func (a *asyncCoordinator) checkButler(c notify.Credentials) {
	if a.p.review.Store == nil || !a.checking.CompareAndSwap(false, true) {
		return
	}
	select {
	case a.actions <- func() {
		defer a.checking.Store(false)
		if err := a.p.pendingButler(a.ctx, c); err != nil && a.p.logger != nil {
			a.p.logger.Warn("Butler card delivery pending")
		}
	}:
	default:
		a.checking.Store(false)
	}
}

func documentImport(name, mime string) string {
	name, mime = strings.ToLower(name), strings.ToLower(mime)
	switch {
	case strings.HasSuffix(name, ".ics") || strings.Contains(mime, "text/calendar"):
		return "ics"
	case strings.HasSuffix(name, ".eml") || strings.Contains(mime, "message/rfc822"):
		return "eml"
	}
	return ""
}

func (p *poller) prepareVoice(ctx context.Context, c notify.Credentials, data []byte, name string, duration int) (string, error) {
	if p.models == nil {
		return "", memory.ErrUnavailable
	}
	if !p.asyncTurns {
		defer p.api.startTyping(ctx, c.TelegramToken, c.TelegramChatID)()
	}
	asr, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	asr = ai.WithTranscriptionHint(asr, p.recentVoiceHint(asr, c.TelegramConversation))
	return p.models.TranscribeVoice(asr, p.scope, bytes.NewReader(data), name, float64(duration))
}

func (a *asyncCoordinator) accept(c *notify.Credentials, u update) error {
	if err := a.ctx.Err(); err != nil {
		return err
	}
	m, q := u.Message, u.Callback
	var reset string
	var ordered, media bool
	if q != nil {
		if !authorized(q.Message, c.TelegramChatID) || strconv.FormatInt(q.From.ID, 10) != c.TelegramChatID {
			return nil
		}
		ordered = strings.HasPrefix(q.Data, "a:")
		if strings.TrimSpace(q.Data) == "cmd:new" {
			reset = fmt.Sprintf("new:cb:%d", q.Message.ID)
		}
		m = q.Message
	} else {
		if !authorized(m, c.TelegramChatID) {
			return nil
		}
		cmd, _, command := parseCommand(m.Text)
		edit := a.p.review.Store != nil && m.ReplyTo != nil && strings.HasPrefix(m.ReplyTo.Text, editRequest)
		if !edit && cmd == "new" {
			reset = fmt.Sprintf("new:%d", m.ID)
		}
		importFile := m.Document != nil && documentImport(m.Document.Name, m.Document.MIME) != ""
		ordered = !edit && !command && m.Location == nil && !importFile
		media = ordered && (m.Audio != nil || m.Voice != nil || len(m.Photo) > 0 || m.Document != nil)
		if c.TelegramConversation == "" {
			c.TelegramConversation = string(memory.NewID())
		}
	}
	// Keep receipt history only for callbacks. A long burst would otherwise
	// retain a separate copy of the chat's entire history for every update.
	if q == nil {
		c.TelegramReceipts = nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if ordered && len(a.pending) >= 256 {
		return errors.New("telegram conversation queue full")
	}
	if reset != "" {
		c.TelegramConversation = requestID(botChat(*c), reset)
		for _, slot := range a.pending {
			slot.flush = true
		}
		a.signal()
	}

	slot := &pendingPrep{at: time.Now(), turn: messageTurn(*c, m.ID, "", "", nil)}
	if q != nil {
		slot.turn.count = 0
	}
	if ordered && !media && q == nil {
		slot.turn.text = enrichMessageContext(m, strings.TrimSpace(m.Text))
		if slot.turn.text == "" {
			return nil
		}
		slot.ready = true
	} else {
		pool := a.actions
		if media {
			pool = a.media
		}
		creds := *c
		select {
		case pool <- func() { a.prepare(creds, u, slot, ordered) }:
		default:
			return errors.New("telegram worker queue full")
		}
	}
	if ordered {
		a.enqueue(slot)
	}
	return nil
}

func (a *asyncCoordinator) prepare(c notify.Credentials, u update, slot *pendingPrep, ordered bool) {
	var item queuedTurn
	err := a.p.prepareUpdate(a.ctx, c, &state{}, u, &item)
	if err != nil && a.ctx.Err() == nil {
		a.report(c, slot.turn.replyToID, err)
	}
	if !ordered && item.event == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	slot.turn, slot.ready = item, true
	if u.Message != nil && (u.Message.Voice != nil || u.Message.Audio != nil) {
		slot.voiceDone = time.Now()
	}
	if !ordered {
		// Unknown slash commands retain the normal secretary fallback.
		slot.turn.count = 0
		a.enqueue(slot)
		return
	}
	if item.event == "" {
		a.pending = slices.DeleteFunc(a.pending, func(p *pendingPrep) bool { return p == slot })
	}
	a.signal()
}

func (a *asyncCoordinator) enqueue(slot *pendingPrep) {
	i := len(a.pending)
	for i > 0 {
		prev := a.pending[i-1].turn
		if prev.count == 0 || slot.turn.count == 0 || prev.creds.TelegramConversation != slot.turn.creds.TelegramConversation || prev.replyToID <= slot.turn.replyToID {
			break
		}
		i--
	}
	a.pending = slices.Insert(a.pending, i, slot)
	if a.stopTyping == nil {
		c := slot.turn.creds
		ctx, cancel := context.WithCancel(a.ctx)
		a.stopTyping = cancel
		a.wg.Go(func() {
			stop := a.p.api.startTyping(ctx, c.TelegramToken, c.TelegramChatID)
			<-ctx.Done()
			stop()
		})
	}
	a.signal()
}

// Called under mu. Never wait for network I/O while accepting an update.
func (a *asyncCoordinator) signal() {
	if a.ctrl != nil && len(a.pending) > 0 && a.pending[0].ready {
		first := a.pending[0]
		if _, ok := a.running.merge(first.turn); ok && !a.ctrl.TrySupersede() {
			first.flush = true
		}
	}
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *asyncCoordinator) window() time.Duration {
	if a.p.burstWindow > 0 {
		return a.p.burstWindow
	}
	return 2200 * time.Millisecond
}

// nextBurst returns a zero count while waiting for an earlier preparation.
// Message and attachment limits split the queue without dropping overflow.
func (a *asyncCoordinator) nextBurst() (queuedTurn, int, time.Duration) {
	if len(a.pending) == 0 || !a.pending[0].ready {
		return queuedTurn{}, 0, 0
	}
	first := a.pending[0]
	item, n := first.turn, 1
	if item.count == 0 {
		return item, n, 0
	}
	for n < len(a.pending) && item.count < 6 {
		next := a.pending[n]
		if next.turn.count == 0 || item.creds.TelegramConversation != next.turn.creds.TelegramConversation {
			return item, n, 0
		}
		if !next.ready {
			return queuedTurn{}, 0, 0
		}
		merged, ok := item.merge(next.turn)
		if !ok {
			return item, n, 0
		}
		item, n = merged, n+1
	}
	if first.flush || a.pending[n-1].flush || item.count >= 6 || utf8.RuneCountInString(item.text) >= 3800 {
		return item, n, 0
	}
	last := a.pending[n-1]
	window := a.window()
	if first.settle {
		window = min(window, 900*time.Millisecond)
	} else if strings.HasSuffix(last.turn.text, "...") || strings.TrimRight(last.turn.text, "，,、…:：") != last.turn.text {
		window += 800 * time.Millisecond
	}
	maxWait := a.p.maxBurstWait
	if maxWait <= 0 {
		maxWait = 5500 * time.Millisecond
	}
	// Pause the cap during voice preparation, counting overlapping notes
	// only once. Requeued input starts its settle delay when rollback finishes.
	latest, covered := first.at, first.at
	for _, slot := range a.pending[:n] {
		if slot.at.After(latest) {
			latest = slot.at
		}
		if slot.voiceDone.After(covered) {
			if slot.at.After(covered) {
				covered = slot.at
			}
			maxWait += slot.voiceDone.Sub(covered)
			covered = slot.voiceDone
		}
	}
	return item, n, min(time.Until(latest.Add(window)), time.Until(first.at.Add(maxWait)))
}

func (a *asyncCoordinator) runTurnWorker() {
	for a.ctx.Err() == nil {
		a.mu.Lock()
		item, n, wait := a.nextBurst()
		if n == 0 || wait > 0 {
			if len(a.pending) == 0 && a.stopTyping != nil {
				a.stopTyping()
				a.stopTyping = nil
			}
			a.mu.Unlock()
			var timer <-chan time.Time
			if wait > 0 {
				timer = time.After(wait)
			}
			select {
			case <-a.ctx.Done():
				return
			case <-a.wake:
			case <-timer:
			}
			continue
		}
		a.pending = slices.Delete(a.pending, 0, n)
		parent, cancel := context.WithCancel(a.ctx)
		generation, ctrl := workspace.WithSupersede(parent)
		a.running, a.ctrl = item, ctrl
		a.mu.Unlock()

		requeue := a.executeQueuedTurn(generation, item)
		cancel()
		a.mu.Lock()
		a.running, a.ctrl = queuedTurn{}, nil
		if requeue {
			slot := &pendingPrep{turn: item, ready: true, settle: true, at: time.Now()}
			a.pending = slices.Insert(a.pending, 0, slot)
		}
		a.mu.Unlock()
	}
}

func (a *asyncCoordinator) executeQueuedTurn(generation context.Context, item queuedTurn) bool {
	c := item.creds
	err := a.p.turn(a.ctx, generation, &state{}, item)
	if errors.Is(err, workspace.ErrSuperseded) && workspace.IsSuperseded(generation) {
		saved, id, lookup := a.p.savedTurn(a.ctx, c, item.event)
		if errors.Is(lookup, memory.ErrNotFound) {
			return true
		}
		err = lookup
		if err == nil {
			err = a.p.deliver(a.ctx, c, id, item.replyToID, saved, item.prefix)
		}
	}
	if err != nil && a.ctx.Err() == nil {
		a.report(c, item.replyToID, err)
	}
	return false
}

func (a *asyncCoordinator) report(c notify.Credentials, id int64, err error) {
	if a.p.logger != nil {
		a.p.logger.Warn("telegram async update failed", "error", err)
	}
	_ = a.p.sayReply(a.ctx, c, id, "刚才处理这句话时遇到一点波动，请再发一次试试。")
}
