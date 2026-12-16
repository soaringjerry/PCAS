package telegram

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func enableAsync(t *testing.T, p *poller) {
	t.Helper()
	p.asyncTurns, p.coalesceBursts = true, true
	p.burstWindow = 60 * time.Millisecond
	p.async = newAsyncCoordinator(t.Context(), p)
	t.Cleanup(p.async.wg.Wait)
}

func waitBotCalls(t *testing.T, b *botFixture, method string, count int) []botCall {
	t.Helper()
	end := time.Now().Add(2 * time.Second)
	for time.Now().Before(end) {
		if calls := b.of(method); len(calls) >= count {
			return calls
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("got %d %s calls, want %d", len(b.of(method)), method, count)
	return nil
}

func asyncReply(in workspace.DeskTurnRequest, reply string) workspace.DeskTurnResponse {
	return workspace.DeskTurnResponse{ConversationID: *in.ConversationID, Turn: workspace.SecretaryTurn{ID: string(memory.NewID()), Text: in.Text, Reply: reply}}
}

type asyncBot struct {
	*poller
	*botFixture
	requests chan workspace.DeskTurnRequest
}

func asyncFixture(t *testing.T, run func(context.Context, workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error)) *asyncBot {
	t.Helper()
	p, _, b := fixture(t)
	f := &asyncBot{p, b, make(chan workspace.DeskTurnRequest, 16)}
	p.store = &progressFakeStore{onDeskTurn: func(ctx context.Context, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
		f.requests <- in
		if run != nil {
			return run(ctx, in)
		}
		return asyncReply(in, "OK"), nil
	}}
	enableAsync(t, p)
	return f
}

func (f *asyncBot) send(t *testing.T, updates ...update) {
	t.Helper()
	f.enqueue(updates...)
	if err := f.step(t.Context(), "fixture", "123"); err != nil {
		t.Fatal(err)
	}
}

func (f *asyncBot) wantTurn(t *testing.T, text string) workspace.DeskTurnRequest {
	t.Helper()
	select {
	case req := <-f.requests:
		if req.Text != text {
			t.Fatalf("got turn %q, want %q", req.Text, text)
		}
		return req
	case <-time.After(2 * time.Second):
		t.Fatalf("no turn for %q", text)
		return workspace.DeskTurnRequest{}
	}
}

func (f *asyncBot) wantReplies(t *testing.T, ids ...int64) []botCall {
	t.Helper()
	sent := waitBotCalls(t, f.botFixture, "sendMessage", len(ids))
	if len(sent) != len(ids) {
		t.Fatalf("got %d replies, want %d", len(sent), len(ids))
	}
	for i, id := range ids {
		if got := decode[replyParameters](sent[i].body["reply_parameters"]).MessageID; got != id {
			t.Fatalf("reply %d targets %d, want %d", i, got, id)
		}
	}
	return sent
}

func TestAsyncBurstSlidesAcrossPollsAndSkipsDuplicateAndForeignUpdates(t *testing.T) {
	f := asyncFixture(t, nil)
	f.send(t, textUpdate(10, "查下账单"))
	waitBotCalls(t, f.botFixture, "sendChatAction", 1)
	time.Sleep(30 * time.Millisecond)
	f.send(t, textUpdate(11, "昨天的 FreshBox"), textUpdate(11, "duplicate"))
	time.Sleep(30 * time.Millisecond)
	foreign := textUpdate(12, "foreign")
	foreign.Message.Chat.ID = 777
	f.send(t, foreign, textUpdate(13, "看能不能改期"))
	req := f.wantTurn(t, "查下账单\n昨天的 FreshBox\n看能不能改期")
	f.wantReplies(t, 13)
	c, err := f.settings.Read()
	if err != nil || c.TelegramOffset != 14 || req.RequestID != requestID(botChat(c), "burst:10-13") || len(f.of("getUpdates")) != 3 {
		t.Fatalf("offset %d, event %s, polls %d, err %v", c.TelegramOffset, req.RequestID, len(f.of("getUpdates")), err)
	}
}

func TestAsyncSupersedeBeforeWriteRemovesProgressAndReplaysOnce(t *testing.T) {
	canceled := make(chan struct{})
	f := asyncFixture(t, func(ctx context.Context, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
		if in.Text == "Message 1" {
			modelcall.Progress(ctx)(ai.ToolProgress{Round: 1, Phase: "calling", Calls: []ai.ToolTrace{{Tool: "scout_check_gmail", Role: "scout"}}})
			select {
			case <-ctx.Done():
				close(canceled)
				return workspace.DeskTurnResponse{}, workspace.ErrSuperseded
			case <-time.After(15 * time.Second):
				return workspace.DeskTurnResponse{}, context.DeadlineExceeded
			}
		}
		return asyncReply(in, "Final"), nil
	})
	f.send(t, textUpdate(1, "Message 1"))
	f.wantTurn(t, "Message 1")
	waitBotCalls(t, f.botFixture, "sendMessageDraft", 1)
	time.Sleep(100 * time.Millisecond)
	f.send(t, textUpdate(2, "Message 2"))
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("generation not canceled")
	}
	f.wantTurn(t, "Message 1\nMessage 2")
	sent := f.wantReplies(t, 2)
	drafts := f.of("sendMessageDraft")
	for _, d := range drafts {
		if decode[string](d.body["text"]) == "" {
			t.Fatal("superseded turn must not send an empty text='' draft that triggers a 30s Thinking… ghost bubble")
		}
	}
	if len(drafts) != 1 || decode[string](sent[0].body["text"]) != "Final" || len(f.requests) != 0 {
		t.Fatalf("expected 1 non-empty draft and one final reply, got drafts=%d sent=%d", len(drafts), len(sent))
	}
}

func TestAsyncFollowUpAfterWriteRunsSeparately(t *testing.T) {
	committed, release := make(chan struct{}), make(chan struct{})
	f := asyncFixture(t, func(ctx context.Context, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
		if in.Text == "Message 1" {
			if !workspace.CommitSupersedePoint(ctx) {
				t.Error("could not start write")
			}
			close(committed)
			select {
			case <-ctx.Done():
				t.Error("interrupted after write")
				return workspace.DeskTurnResponse{}, ctx.Err()
			case <-release:
			}
			return asyncReply(in, "Reply 1"), nil
		}
		return asyncReply(in, "Reply 2"), nil
	})
	f.send(t, textUpdate(1, "Message 1"))
	f.wantTurn(t, "Message 1")
	<-committed
	f.send(t, textUpdate(2, "Message 2"))
	close(release)
	f.wantTurn(t, "Message 2")
	sent := f.wantReplies(t, 1, 2)
	if decode[string](sent[0].body["text"]) != "Reply 1" || decode[string](sent[1].body["text"]) != "Reply 2" {
		t.Fatal("replies out of order")
	}
}

func TestAsyncCommandAndButtonRespondDuringBlockedTurn(t *testing.T) {
	release := make(chan struct{})
	f := asyncFixture(t, func(ctx context.Context, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
		select {
		case <-release:
			return asyncReply(in, "Done"), nil
		case <-ctx.Done():
			return workspace.DeskTurnResponse{}, ctx.Err()
		}
	})
	f.send(t, textUpdate(1, "slow"))
	f.wantTurn(t, "slow")
	f.send(t, textUpdate(2, "/status"))
	foreign := callbackUpdate(3, "cmd:help", 90)
	foreign.Callback.From.ID = 999
	f.send(t, foreign, callbackUpdate(4, "cmd:help", 91))
	f.wantReplies(t, 2)
	waitBotCalls(t, f.botFixture, "answerCallbackQuery", 1)
	edits := waitBotCalls(t, f.botFixture, "editMessageText", 1)
	if got := decode[int64](edits[0].body["message_id"]); got != 91 {
		t.Fatalf("edited wrong message %d", got)
	}
	close(release)
	f.wantReplies(t, 2, 1)
}

type slowVoice struct{ started chan struct{} }

func (v slowVoice) TranscribeVoice(ctx context.Context, _ memory.Scope, _ io.Reader, _ string, _ float64) (string, error) {
	close(v.started)
	select {
	case <-time.After(80 * time.Millisecond):
		return "昨天的福瑞盒", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func TestAsyncVoiceAndTextKeepMessageOrderWhileCommandsProceed(t *testing.T) {
	f := asyncFixture(t, nil)
	started := make(chan struct{})
	f.models = slowVoice{started}
	voice := textUpdate(201, "")
	voice.Message.Voice = &file{ID: "voice", Duration: 5}
	f.send(t, voice)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("transcription did not start")
	}
	time.Sleep(20 * time.Millisecond)
	f.send(t, textUpdate(202, "不对，是 FreshBox"))
	f.send(t, textUpdate(203, "/help"))
	f.wantTurn(t, "昨天的福瑞盒\n不对，是 FreshBox")
	sent := f.wantReplies(t, 203, 202)
	reply := decode[string](sent[1].body["text"])
	if !strings.Contains(reply, "🎤 <b>听到</b>：昨天的福瑞盒") || strings.Contains(reply, "不对") {
		t.Fatalf("bad transcript quote: %s", reply)
	}
}

func TestAsyncConversationSwitchFlushesOldBurst(t *testing.T) {
	for _, reset := range []update{textUpdate(2, "/new"), callbackUpdate(2, "cmd:new", 81)} {
		f := asyncFixture(t, nil)
		f.send(t, textUpdate(1, "old"), reset, textUpdate(3, "new"))
		old := f.wantTurn(t, "old")
		next := f.wantTurn(t, "new")
		c, err := f.settings.Read()
		if err != nil || *old.ConversationID == *next.ConversationID || *next.ConversationID != c.TelegramConversation {
			t.Fatal("conversation switch lost")
		}
	}
}

func TestAsyncPhotoReusedOnSupersede(t *testing.T) {
	f := asyncFixture(t, func(ctx context.Context, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
		if in.Text == "invoice" {
			<-ctx.Done()
			return workspace.DeskTurnResponse{}, workspace.ErrSuperseded
		}
		return asyncReply(in, "OK"), nil
	})
	photo := textUpdate(1, "")
	photo.Message.Photo = []file{{ID: "image"}}
	photo.Message.Caption = "invoice"
	f.send(t, photo)
	before := f.wantTurn(t, "invoice")
	f.send(t, textUpdate(2, "refund?"))
	after := f.wantTurn(t, "invoice\nrefund?")
	f.wantReplies(t, 2)
	if len(before.Attachments) != 1 || len(after.Attachments) != 1 || after.Attachments[0].ID != before.Attachments[0].ID || len(f.of("getFile")) != 1 {
		t.Fatal("attachment lost or downloaded twice")
	}
}

func TestAsyncBurstLimitsAndContinuation(t *testing.T) {
	f := asyncFixture(t, nil)
	f.maxBurstWait = 160 * time.Millisecond
	f.send(t, textUpdate(1, "继续，"))
	select {
	case <-f.requests:
		t.Fatal("continuation did not extend the debounce window")
	case <-time.After(95 * time.Millisecond):
	}
	f.wantTurn(t, "继续，")
	f.wantReplies(t, 1)
	f.send(t, textUpdate(2, "1"), textUpdate(3, "2"), textUpdate(4, "3"), textUpdate(5, "4"), textUpdate(6, "5"), textUpdate(7, "6"), textUpdate(8, "7"))
	f.wantTurn(t, "1\n2\n3\n4\n5\n6")
	f.wantTurn(t, "7")
	f.wantReplies(t, 1, 7, 8)
	long := strings.Repeat("字", 3800)
	f.send(t, textUpdate(9, long), textUpdate(10, "overflow"))
	f.wantTurn(t, long)
	f.wantTurn(t, "overflow")
	f.wantReplies(t, 1, 7, 8, 9, 10)
}

func TestAsyncOptionAcknowledgedBeforeItsTurnCanRun(t *testing.T) {
	p, s, b := fixture(t)
	s.ask = &workspace.DeskAsk{Question: "哪位张三？", Options: []string{"同事", "房东"}}
	b.enqueue(textUpdate(1, "给张三回邮件"))
	step(t, p)

	release := make(chan struct{})
	requests := make(chan workspace.DeskTurnRequest, 3)
	p.store = &progressFakeStore{fakeStore: *s, onDeskTurn: func(ctx context.Context, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
		requests <- in
		if in.Text == "slow" {
			select {
			case <-release:
			case <-ctx.Done():
				return workspace.DeskTurnResponse{}, ctx.Err()
			}
		}
		return asyncReply(in, "OK"), nil
	}}
	enableAsync(t, p)
	f := &asyncBot{p, b, requests}
	f.send(t, textUpdate(2, "slow"))
	f.wantTurn(t, "slow")
	f.send(t, callbackUpdate(3, "a:1", 101))
	answers := waitBotCalls(t, b, "answerCallbackQuery", 1)
	waitBotCalls(t, b, "editMessageReplyMarkup", 1)
	if decode[string](answers[0].body["text"]) != "收到" || len(requests) != 0 {
		t.Fatal("option was not acknowledged separately from the queued turn")
	}
	close(release)
	answer := f.wantTurn(t, "房东")
	if answer.RequestID != requestID("bot:7001:chat:123", "answer:"+s.turns[0].ID) {
		t.Fatal("option lost its original request identity")
	}
	f.wantReplies(t, 1, 2, 101)
}

type delayedUploads struct {
	*progressFakeStore
	first   chan struct{}
	release chan struct{}
}

func (s *delayedUploads) IngestAttachment(ctx context.Context, _ memory.Scope, in memory.IngestRequest, _ io.Reader) (memory.IngestResult, error) {
	if in.Title == "1.pdf" {
		close(s.first)
		select {
		case <-ctx.Done():
			return memory.IngestResult{}, ctx.Err()
		case <-s.release:
		}
	}
	return memory.IngestResult{Ref: memory.Ref{ID: memory.ID(in.Title), Kind: memory.SourceKind, Version: 1}}, nil
}

func TestAsyncAttachmentsStayOrderedAndOverflowStartsNextTurn(t *testing.T) {
	f := asyncFixture(t, nil)
	s := &delayedUploads{f.store.(*progressFakeStore), make(chan struct{}), make(chan struct{})}
	f.store = s
	for i, name := range []string{"1.pdf", "2.pdf", "3.pdf", "4.pdf", "5.pdf"} {
		u := textUpdate(int64(i+1), "")
		u.Message.Document = &file{ID: name, Name: name, MIME: "application/pdf"}
		f.send(t, u)
	}
	select {
	case <-s.first:
	case <-time.After(time.Second):
		t.Fatal("first upload did not start")
	}
	f.send(t, textUpdate(6, "check these"), textUpdate(7, "/help"))
	f.wantReplies(t, 7)
	close(s.release)
	first := f.wantTurn(t, "")
	second := f.wantTurn(t, "check these")
	if len(first.Attachments) != 4 || len(second.Attachments) != 1 {
		t.Fatalf("attachment counts: %d %d", len(first.Attachments), len(second.Attachments))
	}
	for i, ref := range append(first.Attachments, second.Attachments...) {
		if string(ref.ID) != string(rune('1'+i))+".pdf" {
			t.Fatalf("attachment %d out of order: %v", i, ref)
		}
	}
	f.wantReplies(t, 7, 4, 6)
}

func TestAsyncSupersedeRecoversConcurrentSavedResult(t *testing.T) {
	p, _, b := fixture(t)
	s := &progressFakeStore{}
	requests := make(chan workspace.DeskTurnRequest, 3)
	s.onDeskTurn = func(ctx context.Context, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
		requests <- in
		if in.Text == "original" {
			<-ctx.Done()
			// A concurrent replay saved the same request before the local rollback.
			if _, err := s.fakeStore.DeskTurn(t.Context(), p.scope, in); err != nil {
				t.Error(err)
			}
			return workspace.DeskTurnResponse{}, workspace.ErrSuperseded
		}
		return asyncReply(in, "second"), nil
	}
	p.store = s
	enableAsync(t, p)
	f := &asyncBot{p, b, requests}
	f.send(t, textUpdate(1, "original"))
	f.wantTurn(t, "original")
	f.send(t, textUpdate(2, "more"))
	f.wantTurn(t, "more")
	sent := f.wantReplies(t, 1, 2)
	if !strings.Contains(decode[string](sent[0].body["text"]), "安排好了") {
		t.Fatal("saved reply lost")
	}
}

func TestAsyncSessionStopWaitsForBlockedGeneration(t *testing.T) {
	p, _, b := fixture(t)
	p.asyncTurns, p.burstWindow = true, 10*time.Millisecond
	started, stopped := make(chan struct{}), make(chan struct{})
	p.store = &progressFakeStore{onDeskTurn: func(ctx context.Context, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return workspace.DeskTurnResponse{}, ctx.Err()
	}}
	b.enqueue(textUpdate(1, "slow"))
	stop := p.start(t.Context(), "fixture", "123")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		stop()
		t.Fatal("turn did not start")
	}
	stop()
	select {
	case <-stopped:
	default:
		t.Fatal("session returned with a live turn")
	}
	if len(b.of("sendMessage")) != 0 {
		t.Fatal("shutdown emitted an error reply")
	}
}
