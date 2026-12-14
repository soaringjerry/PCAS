package telegram

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/notify"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/butler"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

type store interface {
	Snapshot(context.Context, memory.Scope) (workspace.State, error)
	DeskTurn(context.Context, memory.Scope, workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error)
	DeskTurns(context.Context, memory.Scope, string) (workspace.DeskTurnsResponse, error)
	DeskTurnByRequest(context.Context, memory.Scope, string) (workspace.DeskTurnResponse, error)
	Undo(context.Context, memory.Scope, string) (workspace.State, error)
	IngestAttachment(context.Context, memory.Scope, memory.IngestRequest, io.Reader) (memory.IngestResult, error)
}

// The transcriber records the call and its cost for the owner.
type transcriber interface {
	TranscribeVoice(ctx context.Context, scope memory.Scope, audio io.Reader, name string, seconds float64) (string, error)
}

// Pending input is transient only; committed turns are recovered from DeskTurns.
type state struct{ Pending *preparedTurn }

type preparedTurn struct {
	Request workspace.DeskTurnRequest
	Prefix  string
}

type queuedTurn struct {
	creds        notify.Credentials
	event        string
	replyToID    int64
	conversation string
	text         string
	prefix       string
	attachments  []memory.Ref
	coalescable  bool
}

type poller struct {
	review         butler.Review
	settings       notify.Settings
	store          store
	models         transcriber
	scope          memory.Scope
	api            botAPI
	interval       time.Duration
	retry          time.Duration
	coalesceBursts bool
	burstWindow    time.Duration
	bubbleDelay    time.Duration
	asyncTurns     bool
	logger         *slog.Logger
	state          state
	menuSynced     bool
	failedUpdateID int64
	failedCount    int
	turnCh         chan queuedTurn
}

// Run is started only by serve. The supervisor cancels in-flight polling and
// handling on credential changes; one session at a time owns getUpdates.
func Run(ctx context.Context, s store, models transcriber, settings notify.Settings, owner memory.ID, logger *slog.Logger, reviews ...butler.Review) {
	p := &poller{
		settings:       settings,
		store:          s,
		models:         models,
		scope:          memory.Scope{OwnerID: owner, PrincipalID: "telegram", IsOwner: true},
		api:            newAPI(),
		interval:       5 * time.Second,
		retry:          3 * time.Second,
		coalesceBursts: true,
		burstWindow:    900 * time.Millisecond,
		bubbleDelay:    220 * time.Millisecond,
		asyncTurns:     true,
		logger:         logger,
	}
	if len(reviews) > 0 {
		p.review = reviews[0]
	}
	p.run(ctx)
}

func (p *poller) run(ctx context.Context) {
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	var token, chatID string
	var cancel context.CancelFunc
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	defer stop()
	for {
		c, err := p.settings.Read()
		if err != nil || c.TelegramToken != token || c.TelegramChatID != chatID {
			stop()
			token, chatID = "", ""
			if err == nil {
				token, chatID = c.TelegramToken, c.TelegramChatID
				if token != "" && chatID != "" {
					cancel = p.start(ctx, token, chatID)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (p *poller) start(ctx context.Context, token, chatID string) context.CancelFunc {
	session, cancel := context.WithCancel(ctx)
	// DeskTurn can finish an accepted turn after cancellation. A separate
	// session owns its transient state so new credentials take effect promptly.
	sessionPoller := *p
	sessionPoller.state = state{}
	go func() { defer cancel(); sessionPoller.poll(session, token, chatID) }()
	return cancel
}

func (p *poller) poll(ctx context.Context, token, chatID string) {
	var wg sync.WaitGroup
	if p.asyncTurns {
		p.turnCh = make(chan queuedTurn, 16)
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.runTurnWorker(ctx)
		}()
		defer func() {
			close(p.turnCh)
			wg.Wait()
		}()
	}
	for ctx.Err() == nil {
		if err := p.step(ctx, token, chatID); err != nil {
			if ctx.Err() != nil {
				return
			}
			if p.logger != nil {
				p.logger.Warn("Telegram polling will retry")
			}
			if !pause(ctx, p.retry) {
				return
			}
		}
	}
}

func (p *poller) runTurnWorker(ctx context.Context) {
	var workerState state
	for first := range p.turnCh {
		if ctx.Err() != nil {
			return
		}
		item := first
		// Coalesce any additional consecutive plain-text bubbles queued while
		// the previous turn was finishing, so rapid follow-ups become one turn.
		if item.coalescable {
			for drained := 0; drained < 5; drained++ {
				select {
				case next, ok := <-p.turnCh:
					if !ok {
						goto runOne
					}
					if next.coalescable && next.conversation == item.conversation && utf8.RuneCountInString(item.text+"\n"+next.text) <= 3800 {
						item.text = item.text + "\n" + next.text
						item.replyToID = next.replyToID
						item.event = fmt.Sprintf("burst:%s:%d", item.event, next.replyToID)
					} else {
						// Run the accumulated burst first, then process next immediately.
						p.executeQueuedTurn(ctx, &workerState, item)
						item = next
						if !item.coalescable {
							goto runOne
						}
					}
				default:
					goto runOne
				}
			}
		}
	runOne:
		p.executeQueuedTurn(ctx, &workerState, item)
		workerState.Pending = nil
	}
}

func (p *poller) executeQueuedTurn(ctx context.Context, st *state, item queuedTurn) {
	if ctx.Err() != nil {
		return
	}
	if err := p.turn(ctx, item.creds, st, item.event, item.replyToID, item.conversation, item.text, item.prefix, item.attachments...); err != nil && ctx.Err() == nil {
		if p.logger != nil {
			p.logger.Warn("telegram async turn failed", "error", err)
		}
		_ = p.sayReply(ctx, item.creds, item.replyToID, "刚才处理这句话时遇到一点波动，请再发一次试试。")
	}
}
func pause(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (p *poller) step(ctx context.Context, token, chatID string) error {
	c, err := p.settings.Read()
	if err != nil {
		return err
	}
	if c.TelegramToken != token || c.TelegramChatID != chatID || token == "" || chatID == "" {
		return context.Canceled
	}
	if c.TelegramBotID == "" || c.TelegramTokenHash != notify.TelegramCredentialHash(token) {
		botID, identityErr := p.api.identity(ctx, token)
		if identityErr != nil {
			return identityErr
		}
		c, err = p.settings.ConfirmTelegramIdentity(token, chatID, strconv.FormatInt(botID, 10))
		if err != nil {
			return err
		}
	}
	if !p.menuSynced {
		if err := p.api.setMyCommands(ctx, token, superBotCommands); err == nil {
			p.menuSynced = true
		}
	}
	if err := p.pendingButler(ctx, c); err != nil && p.logger != nil {
		p.logger.Warn("Butler card delivery pending")
	}
	var updates []update
	if err = p.api.call(ctx, token, "getUpdates", map[string]any{"offset": c.TelegramOffset, "timeout": 30, "limit": 100, "allowed_updates": []string{"message", "callback_query"}}, &updates); err != nil {
		return err
	}
	sort.SliceStable(updates, func(i, j int) bool { return updates[i].ID < updates[j].ID })
	for i := 0; i < len(updates); i++ {
		u := updates[i]
		c, err = p.settings.Read()
		if err != nil {
			return err
		}
		if c.TelegramToken != token || c.TelegramChatID != chatID {
			return context.Canceled
		}
		if u.ID < c.TelegramOffset {
			continue
		}
		// Coalesce consecutive WeChat-style rapid plain-text bursts from the owner
		// into a single coherent turn when burst coalescing is enabled (always on
		// in Run), while keeping attachments, commands, and duplicate update IDs
		// completely distinct.
		if (p.coalesceBursts || p.burstWindow > 0) && isCoalescablePlainText(u.Message, chatID) {
			group := []update{u}
			combinedLen := utf8.RuneCountInString(strings.TrimSpace(u.Message.Text))
			for i+1 < len(updates) && len(group) < 6 {
				next := updates[i+1]
				if next.ID <= group[len(group)-1].ID {
					if next.ID == group[len(group)-1].ID {
						i++
						continue
					}
					break
				}
				if !isCoalescablePlainText(next.Message, chatID) {
					break
				}
				nextLen := utf8.RuneCountInString(strings.TrimSpace(next.Message.Text))
				if combinedLen+1+nextLen > 3800 {
					break
				}
				group = append(group, next)
				combinedLen += 1 + nextLen
				i++
			}
			if p.burstWindow > 0 && i == len(updates)-1 && len(group) < 6 {
				deadline := time.Now().Add(p.burstWindow)
				for len(group) < 6 && time.Now().Before(deadline) && ctx.Err() == nil {
					if !pause(ctx, min(350*time.Millisecond, time.Until(deadline))) {
						return ctx.Err()
					}
					var more []update
					peekErr := p.api.call(ctx, token, "getUpdates", map[string]any{
						"offset":          group[len(group)-1].ID + 1,
						"timeout":         0,
						"limit":           10,
						"allowed_updates": []string{"message", "callback_query"},
					}, &more)
					if peekErr != nil || len(more) == 0 {
						break
					}
					sort.SliceStable(more, func(a, b int) bool { return more[a].ID < more[b].ID })
					for _, mu := range more {
						if mu.ID <= group[len(group)-1].ID {
							continue
						}
						if isCoalescablePlainText(mu.Message, chatID) && len(group) < 6 {
							nextLen := utf8.RuneCountInString(strings.TrimSpace(mu.Message.Text))
							if combinedLen+1+nextLen <= 3800 {
								group = append(group, mu)
								combinedLen += 1 + nextLen
								continue
							}
						}
						updates = append(updates, mu)
					}
				}
			}
			if len(group) > 1 {
				last := group[len(group)-1]
				if err = p.handleBurst(ctx, c, &p.state, group); err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					return err
				}
				c, err = p.settings.Read()
				if err != nil {
					return err
				}
				if err = p.settings.UpdateTelegramProgress(token, chatID, last.ID+1, c.TelegramConversation); err != nil {
					return err
				}
				p.state.Pending = nil
				continue
			}
		}
		if err = p.handle(ctx, c, &p.state, u); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Guard against poison-pill updates halting the bot indefinitely:
			// retry up to 3 times on the same update ID, then advance past it cleanly.
			if p.failedUpdateID == u.ID {
				p.failedCount++
			} else {
				p.failedUpdateID = u.ID
				p.failedCount = 1
			}
			if p.failedCount < 3 {
				return err
			}
			if p.logger != nil {
				p.logger.Warn("telegram skipping poison-pill update after repeated failures", "update_id", u.ID, "error", err)
			}
			p.failedUpdateID = 0
			p.failedCount = 0
		} else if p.failedUpdateID == u.ID {
			p.failedUpdateID = 0
			p.failedCount = 0
		}
		c, err = p.settings.Read()
		if err != nil {
			return err
		}
		if err = p.settings.UpdateTelegramProgress(token, chatID, u.ID+1, c.TelegramConversation); err != nil {
			return err
		}
		p.state.Pending = nil
	}
	// Real long polls block; this also bounds a gateway returning empty batches immediately.
	if len(updates) == 0 && !pause(ctx, 100*time.Millisecond) {
		return ctx.Err()
	}
	return nil
}

func authorized(m *message, chatID string) bool {
	return m != nil && m.Chat.Type == "private" && strconv.FormatInt(m.Chat.ID, 10) == chatID
}

func requestID(chatID, event string) string {
	b := sha256.Sum256([]byte("PCAS telegram\x00" + chatID + "\x00" + event))
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func botChat(c notify.Credentials) string {
	return "bot:" + c.TelegramBotID + ":chat:" + c.TelegramChatID
}

// Lookup never resubmits text. Legacy keys are usable only under the migration
// anchor saved before the first identity confirmation for unchanged settings.
func (p *poller) savedTurn(ctx context.Context, c notify.Credentials, event string) (workspace.DeskTurnResponse, string, error) {
	id := requestID(botChat(c), event)
	out, err := p.store.DeskTurnByRequest(ctx, p.scope, id)
	if !errors.Is(err, memory.ErrNotFound) {
		return out, id, err
	}
	if c.TelegramLegacyConversation != "" {
		legacy := requestID(c.TelegramChatID, event)
		out, err = p.store.DeskTurnByRequest(ctx, p.scope, legacy)
		if err == nil && out.ConversationID == c.TelegramLegacyConversation {
			return out, legacy, nil
		}
		if err != nil && !errors.Is(err, memory.ErrNotFound) {
			return out, id, err
		}
	}
	return workspace.DeskTurnResponse{}, id, memory.ErrNotFound
}

func (p *poller) say(ctx context.Context, c notify.Credentials, text string) error {
	_, err := p.api.send(ctx, c.TelegramToken, c.TelegramChatID, text, nil)
	return err
}

func (p *poller) sayReply(ctx context.Context, c notify.Credentials, replyToID int64, text string) error {
	_, err := p.api.sendReply(ctx, c.TelegramToken, c.TelegramChatID, replyToID, text, nil)
	return err
}

func (p *poller) recentVoiceHint(ctx context.Context, conversationID string) string {
	if p.store == nil || strings.TrimSpace(conversationID) == "" {
		return ""
	}
	hintCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	resp, err := p.store.DeskTurns(hintCtx, p.scope, conversationID)
	if err != nil || len(resp.Turns) == 0 {
		return ""
	}
	start := max(0, len(resp.Turns)-2)
	var parts []string
	for _, t := range resp.Turns[start:] {
		q := strings.TrimSpace(t.Text)
		if q != "" {
			parts = append(parts, q)
		}
		if !t.Outdated {
			a := strings.TrimSpace(t.Reply)
			if a != "" {
				if r := []rune(a); len(r) > 60 {
					a = string(r[:60])
				}
				parts = append(parts, a)
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "最近对话：" + strings.Join(parts, "；")
}

func (p *poller) conversation(c *notify.Credentials) error {
	if c.TelegramConversation != "" {
		return nil
	}
	c.TelegramConversation = string(memory.NewID())
	return p.settings.UpdateTelegramProgress(c.TelegramToken, c.TelegramChatID, c.TelegramOffset, c.TelegramConversation)
}

func isCoalescablePlainText(m *message, chatID string) bool {
	if !authorized(m, chatID) {
		return false
	}
	if (m.ReplyTo != nil && strings.HasPrefix(m.ReplyTo.Text, editRequest)) || m.Voice != nil || m.Audio != nil || m.Document != nil || len(m.Photo) > 0 || m.Location != nil {
		return false
	}
	trimmed := strings.TrimSpace(m.Text)
	return trimmed != "" && !strings.HasPrefix(trimmed, "/")
}

func (p *poller) handleBurst(ctx context.Context, c notify.Credentials, st *state, group []update) error {
	if err := p.conversation(&c); err != nil {
		return err
	}
	parts := make([]string, 0, len(group))
	for _, u := range group {
		if u.Message == nil {
			continue
		}
		if txt := enrichMessageContext(u.Message, strings.TrimSpace(u.Message.Text)); txt != "" {
			parts = append(parts, txt)
		}
	}
	if len(parts) == 0 {
		return nil
	}
	first, last := group[0].Message, group[len(group)-1].Message
	event := fmt.Sprintf("burst:%d-%d", first.ID, last.ID)
	return p.dispatchTurn(ctx, c, st, event, last.ID, c.TelegramConversation, strings.Join(parts, "\n"), "", true)
}

func (p *poller) dispatchTurn(ctx context.Context, c notify.Credentials, st *state, event string, replyToID int64, conversation, text, prefix string, coalescable bool, attachments ...memory.Ref) error {
	if p.asyncTurns && p.turnCh != nil {
		select {
		case p.turnCh <- queuedTurn{
			creds:        c,
			event:        event,
			replyToID:    replyToID,
			conversation: conversation,
			text:         text,
			prefix:       prefix,
			attachments:  attachments,
			coalescable:  coalescable,
		}:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return p.turn(ctx, c, st, event, replyToID, conversation, text, prefix, attachments...)
}

func (p *poller) handle(ctx context.Context, c notify.Credentials, st *state, u update) error {
	if u.Callback != nil {
		q := u.Callback
		if !authorized(q.Message, c.TelegramChatID) || strconv.FormatInt(q.From.ID, 10) != c.TelegramChatID {
			return nil
		}
		if strings.HasPrefix(q.Data, "ba:") {
			return p.butlerCallback(ctx, c, q)
		}
		if handled, err := p.handleActionCallback(ctx, c, q); handled {
			return err
		}
		return p.callback(ctx, c, st, q)
	}
	m := u.Message
	if !authorized(m, c.TelegramChatID) {
		return nil
	}
	if p.review.Store != nil && m.ReplyTo != nil && strings.HasPrefix(m.ReplyTo.Text, editRequest) {
		return p.butlerEdit(ctx, c, m)
	}
	if handled, err := p.handleCommand(ctx, c, m); handled {
		return err
	}
	if m.Location != nil {
		return p.handleLocation(ctx, c, m)
	}
	if err := p.conversation(&c); err != nil {
		return err
	}
	event := fmt.Sprintf("message:%d", m.ID)
	saved, savedID, lookupErr := p.savedTurn(ctx, c, event)
	if lookupErr == nil {
		prefix := ""
		if m.Voice != nil || m.Audio != nil {
			prefix = "🎤 听到：" + saved.Turn.Text
		}
		return p.deliver(ctx, c, savedID, m.ID, saved, prefix)
	}
	if !errors.Is(lookupErr, memory.ErrNotFound) {
		return lookupErr
	}
	text, prefix := strings.TrimSpace(m.Text), ""
	var attachments []memory.Ref
	var f *file
	audio := false
	switch {
	case m.Voice != nil:
		f, audio = m.Voice, true
	case m.Audio != nil:
		f, audio = m.Audio, true
	case m.Document != nil:
		f = m.Document
	case len(m.Photo) > 0:
		f = &m.Photo[len(m.Photo)-1]
	}
	if st.Pending != nil && st.Pending.Request.RequestID == requestID(botChat(c), event) {
		return p.turn(ctx, c, st, event, m.ID, c.TelegramConversation, st.Pending.Request.Text, st.Pending.Prefix, st.Pending.Request.Attachments...)
	}
	if f != nil {
		data, path, err := p.api.download(ctx, c.TelegramToken, *f)
		if errors.Is(err, errFile) {
			return p.sayReply(ctx, c, m.ID, "附件无法下载，请发送不超过 20 MB 的文件。")
		}
		if err != nil {
			return err
		}
		name := f.Name
		if name == "" {
			name = filepath.Base(path)
		}
		if audio {
			var transcript string
			if p.models == nil {
				err = memory.ErrUnavailable
			} else {
				stopTyping := p.api.startTyping(ctx, c.TelegramToken, c.TelegramChatID)
				asrCtx := ai.WithTranscriptionHint(ctx, p.recentVoiceHint(ctx, c.TelegramConversation))
				transcript, err = p.models.TranscribeVoice(asrCtx, p.scope, bytes.NewReader(data), name, float64(f.Duration))
				stopTyping()
			}
			if err == nil {
				text = strings.TrimSpace(transcript)
				prefix = "🎤 听到：" + text
				if capText := strings.TrimSpace(m.Caption); capText != "" {
					if text != "" {
						text = text + "\n" + capText
					} else {
						text = capText
					}
				}
			} else {
				if saveErr := p.ingest(ctx, c, m, *f, data, name); saveErr != nil {
					if errors.Is(saveErr, memory.ErrInvalid) {
						return p.sayReply(ctx, c, m.ID, "这种音频格式暂时无法存进资料，请换成 MP3、WAV 或 OGG。")
					}
					return saveErr
				}
				if errors.Is(err, memory.ErrUnavailable) {
					return p.sayReply(ctx, c, m.ID, "还没有配置语音转写，先发文字吧")
				}
				return p.sayReply(ctx, c, m.ID, "语音转写暂时失败，音频已存进资料，先发文字吧")
			}
		} else {
			if m.Document != nil {
				lowerName := strings.ToLower(name)
				lowerMIME := strings.ToLower(f.MIME)
				if strings.HasSuffix(lowerName, ".ics") || strings.Contains(lowerMIME, "text/calendar") {
					return p.handleICSDocument(ctx, c, m.ID, data, name)
				}
				if strings.HasSuffix(lowerName, ".eml") || strings.Contains(lowerMIME, "message/rfc822") {
					return p.handleEMLDocument(ctx, c, m.ID, data, name)
				}
			}
			saved, err := p.saveAttachment(ctx, c, m, *f, data, name)
			if err != nil {
				if errors.Is(err, memory.ErrInvalid) {
					return p.sayReply(ctx, c, m.ID, "这种文件格式暂时不支持，请发送 PDF、图片、.ics 日历或 .eml 邮件。")
				}
				return err
			}
			text = strings.TrimSpace(m.Caption)
			attachments = []memory.Ref{saved.Ref}
		}
	}
	text = enrichMessageContext(m, text)
	if text == "" && len(attachments) == 0 {
		return nil
	}
	return p.dispatchTurn(ctx, c, st, event, m.ID, c.TelegramConversation, text, prefix, isCoalescablePlainText(m, c.TelegramChatID), attachments...)
}

func (p *poller) ingest(ctx context.Context, c notify.Credentials, m *message, f file, data []byte, name string) error {
	_, err := p.saveAttachment(ctx, c, m, f, data, name)
	return err
}
func (p *poller) saveAttachment(ctx context.Context, c notify.Credentials, m *message, f file, data []byte, name string) (memory.IngestResult, error) {
	media := f.MIME
	if media == "" {
		media = http.DetectContentType(data)
	}
	if m.Voice != nil {
		media = "audio/ogg"
	}
	result, err := p.store.IngestAttachment(ctx, p.scope, memory.IngestRequest{Connector: "telegram", ExternalID: botChat(c) + ":" + strconv.FormatInt(m.ID, 10), ExternalVersion: "1", Title: clip(name, 200), MediaType: media}, bytes.NewReader(data))
	return result, err
}

func (p *poller) turn(ctx context.Context, c notify.Credentials, st *state, event string, replyToID int64, conversation, text, prefix string, attachments ...memory.Ref) error {
	saved, savedID, lookupErr := p.savedTurn(ctx, c, event)
	if lookupErr == nil {
		return p.deliver(ctx, c, savedID, replyToID, saved, prefix)
	}
	if !errors.Is(lookupErr, memory.ErrNotFound) {
		return lookupErr
	}
	request := workspace.DeskTurnRequest{RequestID: requestID(botChat(c), event), ConversationID: &conversation, Text: text, Attachments: attachments}
	if st.Pending != nil && st.Pending.Request.RequestID == request.RequestID {
		request, prefix = st.Pending.Request, st.Pending.Prefix
		text = request.Text
	}
	if utf8.RuneCountInString(text) > 4000 {
		return p.sayReply(ctx, c, replyToID, "这句话超过 4000 字，请分成几句发给我。")
	}
	st.Pending = &preparedTurn{Request: request, Prefix: prefix}
	stopTyping := p.api.startTyping(ctx, c.TelegramToken, c.TelegramChatID)

	var progressMu sync.Mutex
	var progressMsgID int64
	var lastProgressAt time.Time
	var lastProgressText string

	turnCtx := modelcall.WithProgress(ctx, func(ev ai.ToolProgress) {
		status := teamtools.FormatProgressStatus(ev)
		if status == "" {
			return
		}
		progressMu.Lock()
		msgID := progressMsgID
		now := time.Now()
		if status == lastProgressText {
			progressMu.Unlock()
			return
		}
		if msgID != 0 && now.Sub(lastProgressAt) < 1500*time.Millisecond {
			progressMu.Unlock()
			return
		}
		lastProgressAt = now
		lastProgressText = status
		progressMu.Unlock()

		sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if msgID == 0 {
			if id, sendErr := p.api.sendReply(sendCtx, c.TelegramToken, c.TelegramChatID, replyToID, status, nil); sendErr == nil && id > 0 {
				progressMu.Lock()
				if progressMsgID == 0 {
					progressMsgID = id
				}
				progressMu.Unlock()
			}
		} else {
			_ = p.api.editMessage(sendCtx, c.TelegramToken, c.TelegramChatID, msgID, status, "", nil)
		}
	})

	clearProgress := func() {
		progressMu.Lock()
		msgID := progressMsgID
		progressMsgID = 0
		progressMu.Unlock()
		if msgID > 0 {
			delCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			_ = p.api.deleteMessage(delCtx, c.TelegramToken, c.TelegramChatID, msgID)
			cancel()
		}
	}

	out, err := p.store.DeskTurn(turnCtx, p.scope, request)
	stopTyping()
	if err != nil {
		clearProgress()
	}
	if errors.Is(err, memory.ErrConflict) {
		// Another accepted turn may have committed between lookup and execution.
		// Recover its real result; an uncommitted conflict must remain retryable.
		saved, savedID, lookupErr := p.savedTurn(ctx, c, event)
		if lookupErr == nil {
			deliverErr := p.deliver(ctx, c, savedID, replyToID, saved, prefix)
			clearProgress()
			return deliverErr
		}
		if !errors.Is(lookupErr, memory.ErrNotFound) {
			return lookupErr
		}
	}
	if err != nil {
		return err
	}
	deliverErr := p.deliver(ctx, c, request.RequestID, replyToID, out, prefix)
	clearProgress()
	return deliverErr
}

func (p *poller) deliver(ctx context.Context, c notify.Credentials, request string, replyToID int64, out workspace.DeskTurnResponse, prefix string) error {
	if strings.HasPrefix(prefix, "🎤 听到：") {
		prefix = "🎤 听到：" + out.Turn.Text
	}
	if out.Turn.Text == "" {
		prefix = ""
	}
	chunks, rows := formatChunks(out.Turn, prefix, out.State.Settings.Timezone)
	id, err := p.api.sendHTMLChunksPaced(ctx, c.TelegramToken, c.TelegramChatID, replyToID, chunks, rows, p.bubbleDelay)
	if err != nil {
		return err
	}
	return p.settings.RecordTelegramReceipt(c.TelegramToken, c.TelegramChatID, c.TelegramBotID, notify.TelegramReceipt{MessageID: id, RequestID: request, ConversationID: out.ConversationID, TurnID: out.Turn.ID})
}

func (p *poller) callback(ctx context.Context, c notify.Credentials, st *state, q *callback) error {
	var binding *notify.TelegramReceipt
	for i := range c.TelegramReceipts {
		r := &c.TelegramReceipts[i]
		if r.MessageID == q.Message.ID && r.SentAt > time.Now().Add(-30*24*time.Hour).Unix() {
			binding = r
			break
		}
	}
	if binding == nil {
		return p.api.answer(ctx, c.TelegramToken, q.ID, "这条回执已失效。")
	}
	out, err := p.store.DeskTurnByRequest(ctx, p.scope, binding.RequestID)
	if errors.Is(err, memory.ErrNotFound) {
		return p.api.answer(ctx, c.TelegramToken, q.ID, "这条回执已失效。")
	}
	if err != nil {
		return err
	}
	if out.ConversationID != binding.ConversationID || out.Turn.ID != binding.TurnID {
		return p.api.answer(ctx, c.TelegramToken, q.ID, "这条回执已失效。")
	}
	if strings.HasPrefix(q.Data, "u:") {
		id := strings.TrimPrefix(q.Data, "u:")
		valid := false
		for _, receipt := range out.Turn.Receipts {
			if receipt.Undoable && receipt.ActionID != nil && *receipt.ActionID == id {
				valid = true
				break
			}
		}
		if !memory.ID(id).Valid() || !valid {
			return p.api.answer(ctx, c.TelegramToken, q.ID, "这条回执已失效。")
		}
		_, err := p.store.Undo(ctx, p.scope, id)
		text := "已撤销"
		switch {
		case errors.Is(err, workspace.ErrNewerAction):
			text = "后面还有改动，请先撤销它"
		case errors.Is(err, workspace.ErrChangedSince):
			text = "这件事之后又改过，没法直接撤销。"
		case errors.Is(err, workspace.ErrWorkStarted):
			text = "副手已经开始做了，没法撤销。"
		case errors.Is(err, workspace.ErrAlreadyUndone):
			text = "已经撤销过了。"
		case errors.Is(err, workspace.ErrExpired):
			text = "超过 30 天或相关资料已删除，无法撤销"
		case errors.Is(err, memory.ErrNotFound):
			text = "这条回执已失效。"
		case err != nil:
			return err
		}
		if err == nil {
			// Best-effort clear consumed inline undo button so it cannot be tapped twice.
			_ = p.api.editReplyMarkup(ctx, c.TelegramToken, c.TelegramChatID, q.Message.ID, nil)
		}
		return p.api.answer(ctx, c.TelegramToken, q.ID, text)
	}
	if strings.HasPrefix(q.Data, "a:") {
		index, err := strconv.Atoi(strings.TrimPrefix(q.Data, "a:"))
		turn := out.Turn
		if err != nil || index < 0 || turn.Ask == nil || turn.Text == "" || index >= len(turn.Ask.Options) || binding.ConversationID != c.TelegramConversation {
			return p.api.answer(ctx, c.TelegramToken, q.ID, "这个选项已失效，请再说一句。")
		}
		turns, err := p.store.DeskTurns(ctx, p.scope, binding.ConversationID)
		if err != nil {
			return err
		}
		if len(turns.Turns) == 0 || turns.Turns[len(turns.Turns)-1].ID != turn.ID {
			// A selected turn may have committed before its reply was sent.
			// Restore that result, but never reuse a prompt already delivered.
			saved, savedID, lookupErr := p.savedTurn(ctx, c, "answer:"+turn.ID)
			if lookupErr != nil && !errors.Is(lookupErr, memory.ErrNotFound) {
				return lookupErr
			}
			delivered := false
			for _, receipt := range c.TelegramReceipts {
				if receipt.RequestID == savedID {
					delivered = true
					break
				}
			}
			if lookupErr == nil && !delivered {
				if err = p.api.answer(ctx, c.TelegramToken, q.ID, "收到"); err != nil {
					return err
				}
				return p.deliver(ctx, c, savedID, q.Message.ID, saved, "")
			}
			return p.api.answer(ctx, c.TelegramToken, q.ID, "这个选项已失效，请再说一句。")
		}
		if err = p.api.answer(ctx, c.TelegramToken, q.ID, "收到"); err != nil {
			return err
		}
		_ = p.api.editReplyMarkup(ctx, c.TelegramToken, c.TelegramChatID, q.Message.ID, nil)
		return p.turn(ctx, c, st, "answer:"+turn.ID, q.Message.ID, binding.ConversationID, turn.Ask.Options[index], "")
	}
	return p.api.answer(ctx, c.TelegramToken, q.ID, "这个按钮已失效。")
}
