package telegram

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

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
		// Wait briefly so the worker goroutine flushes the tool progress draft first.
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
