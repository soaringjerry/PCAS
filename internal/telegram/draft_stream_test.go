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

type fixedVoiceTranscriber struct{ text string }

func (f fixedVoiceTranscriber) TranscribeVoice(context.Context, memory.Scope, io.Reader, string, float64) (string, error) {
	return f.text, nil
}

func TestTelegramNativeDraftStreamsProgressiveReplyOnSingleDraftID(t *testing.T) {
	p, _, b := fixture(t)
	ps := &progressFakeStore{}
	ps.onDeskTurn = func(ctx context.Context, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
		if prog := modelcall.Progress(ctx); prog != nil {
			prog(ai.ToolProgress{
				Round: 1,
				Phase: "calling",
				Calls: []ai.ToolTrace{{Tool: "archivist_deep_research", Role: "archivist"}},
			})
		}
		waitBotCalls(t, b, "sendMessageDraft", 1)

		stream := modelcall.ReplyStream(ctx)
		if stream == nil {
			t.Fatal("expected ReplyStream callback attached to turn context")
		}
		for i, chunk := range []string{
			"查到啦！",
			"查到啦！这周共有 3 项安排",
			"查到啦！这周共有 3 项安排，明天下午两点开评审会。",
		} {
			stream(chunk)
			waitBotCalls(t, b, "sendMessageDraft", i+2)
		}

		turn := workspace.SecretaryTurn{
			ID:    string(memory.NewID()),
			Text:  in.Text,
			Reply: "查到啦！这周共有 3 项安排，明天下午两点开评审会。",
		}
		return workspace.DeskTurnResponse{ConversationID: *in.ConversationID, Turn: turn}, nil
	}
	p.store = ps

	b.enqueue(textUpdate(50, "这周有什么安排"))
	step(t, p)

	drafts := b.of("sendMessageDraft")
	// Because the final streamed draft already matches the permanent sendMessage prefix,
	// PrepareDelivery needs zero extra bridge requests (4 total draft frames).
	if len(drafts) != 4 {
		t.Fatalf("expected 4 progressive sendMessageDraft calls, got %d", len(drafts))
	}
	firstDraftID := decode[int64](drafts[0].body["draft_id"])
	if firstDraftID <= 0 {
		t.Fatalf("expected non-zero draft_id, got %d", firstDraftID)
	}
	for idx, call := range drafts {
		if gotID := decode[int64](call.body["draft_id"]); gotID != firstDraftID {
			t.Fatalf("draft call %d changed draft_id: got %d want %d", idx, gotID, firstDraftID)
		}
		if mode := decode[string](call.body["parse_mode"]); mode != "HTML" {
			t.Fatalf("draft call %d missing HTML parse_mode: got %q", idx, mode)
		}
	}
	if got := decode[string](drafts[0].body["text"]); !strings.Contains(got, "司卷") {
		t.Fatalf("expected tool status in first draft update, got %q", got)
	}
	if got := decode[string](drafts[3].body["text"]); got != "查到啦！这周共有 3 项安排，明天下午两点开评审会。" {
		t.Fatalf("unexpected final streamed draft preview: %q", got)
	}

	sent := b.of("sendMessage")
	if len(sent) != 1 || !strings.Contains(decode[string](sent[0].body["text"]), "明天下午两点开评审会") {
		t.Fatalf("expected 1 permanent sendMessage after draft streaming, got %d", len(sent))
	}
	if deleted := b.of("deleteMessage"); len(deleted) != 0 {
		t.Fatalf("expected zero deleteMessage calls in native draft mode, got %d", len(deleted))
	}
}

func TestTelegramVoiceTurnDraftRendersHTMLBoldPreservesVoicePrefixAndAdoptsInPlace(t *testing.T) {
	p, _, b := fixture(t)
	p.models = fixedVoiceTranscriber{text: "今天有什么新闻？"}
	ps := &progressFakeStore{}
	ps.onDeskTurn = func(ctx context.Context, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
		stream := modelcall.ReplyStream(ctx)
		if stream == nil {
			t.Fatal("missing ReplyStream")
		}
		// Stream partial & completed Markdown bold headings, matching the real voice news scenario.
		frames := []string{
			"今早挑了几条重点要闻：\n\n**AI 与科",
			"今早挑了几条重点要闻：\n\n**AI 与科技*",
			"今早挑了几条重点要闻：\n\n**AI 与科技**\n发布了新安全模型。\n\n**国际**\n峰会闭幕。",
		}
		for i, frame := range frames {
			stream(frame)
			waitBotCalls(t, b, "sendMessageDraft", i+1)
		}
		turn := workspace.SecretaryTurn{
			ID:    string(memory.NewID()),
			Text:  in.Text,
			Reply: "今早挑了几条重点要闻：\n\n**AI 与科技**\n发布了新安全模型。\n\n**国际**\n峰会闭幕。",
		}
		return workspace.DeskTurnResponse{ConversationID: *in.ConversationID, Turn: turn}, nil
	}
	p.store = ps

	u := textUpdate(55, "")
	u.Message.Voice = &file{ID: "voice-news", Duration: 4}
	b.enqueue(u)
	step(t, p)

	drafts := b.of("sendMessageDraft")
	if len(drafts) != 3 {
		t.Fatalf("expected 3 progressive HTML drafts without redundant bridge, got %d", len(drafts))
	}
	for idx, d := range drafts {
		htmlBody := decode[string](d.body["text"])
		if strings.Contains(htmlBody, "**") || strings.Contains(htmlBody, "科技*") {
			t.Fatalf("draft %d leaked raw markdown asterisks: %q", idx, htmlBody)
		}
		if !strings.Contains(htmlBody, "🎤 <b>听到</b>：今天有什么新闻？") {
			t.Fatalf("draft %d missing voice transcript quote header: %q", idx, htmlBody)
		}
		if !strings.Contains(htmlBody, "<b>AI 与科") {
			t.Fatalf("draft %d did not render live bold heading: %q", idx, htmlBody)
		}
	}

	sent := b.of("sendMessage")
	if len(sent) != 1 {
		t.Fatalf("expected 1 permanent sendMessage, got %d", len(sent))
	}
	lastDraftPlain := telegramEntityPlainText(decode[string](drafts[len(drafts)-1].body["text"]))
	finalMsgPlain := telegramEntityPlainText(decode[string](sent[0].body["text"]))
	if !hasAdoptionPrefix(lastDraftPlain, finalMsgPlain) {
		t.Fatalf("Telegram Desktop/Mobile adoption prefix mismatch!\ndraftPlain=%q\nfinalPlain=%q", lastDraftPlain, finalMsgPlain)
	}
}

func TestTelegramDraftFallbackUsesTemporaryMessageWhenDraftUnsupported(t *testing.T) {
	p, _, b := fixture(t)
	b.failDraft = true

	ps := &progressFakeStore{}
	ps.onDeskTurn = func(ctx context.Context, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
		stream := modelcall.ReplyStream(ctx)
		if stream == nil {
			t.Fatal("missing ReplyStream")
		}
		stream("正在生成第一段…")
		waitBotCalls(t, b, "sendMessage", 1)
		time.Sleep(10 * time.Millisecond)
		turn := workspace.SecretaryTurn{
			ID:    string(memory.NewID()),
			Text:  in.Text,
			Reply: "正在生成第一段，已完成。",
		}
		return workspace.DeskTurnResponse{ConversationID: *in.ConversationID, Turn: turn}, nil
	}
	p.store = ps

	b.enqueue(textUpdate(60, "测试草稿回退"))
	step(t, p)

	if len(b.of("sendMessageDraft")) != 1 {
		t.Fatalf("expected 1 probed sendMessageDraft before fallback, got %d", len(b.of("sendMessageDraft")))
	}
	sent := b.of("sendMessage")
	if len(sent) != 2 {
		t.Fatalf("expected 2 sendMessage calls (1 temporary fallback + 1 final), got %d", len(sent))
	}
	deleted := b.of("deleteMessage")
	if len(deleted) != 1 {
		t.Fatalf("expected temporary fallback message deleted before final reply, got %d", len(deleted))
	}
}
