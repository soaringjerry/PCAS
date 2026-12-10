package telegram

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type progressFakeStore struct {
	fakeStore
	mu         sync.Mutex
	onDeskTurn func(ctx context.Context, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error)
}

func (s *progressFakeStore) DeskTurn(ctx context.Context, scope memory.Scope, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
	if s.onDeskTurn != nil {
		return s.onDeskTurn(ctx, in)
	}
	return s.fakeStore.DeskTurn(ctx, scope, in)
}

func TestTelegramLiveProgressMultiBubbleAndCollapsibleTeamSummary(t *testing.T) {
	p, _, b := fixture(t)
	ps := &progressFakeStore{}
	ps.onDeskTurn = func(ctx context.Context, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
		if cb := modelcall.Progress(ctx); cb != nil {
			cb(ai.ToolProgress{
				Round: 1,
				Phase: "calling",
				Calls: []ai.ToolTrace{{Tool: "archivist_read_evidence", Role: "archivist"}, {Tool: "scout_check_gmail", Role: "scout"}},
			})
		}
		id := string(memory.NewID())
		turn := workspace.SecretaryTurn{
			ID:          string(memory.NewID()),
			Text:        in.Text,
			Reply:       "查到啦！你的玩具配件已经打包，预计明天由 DHL 发出。",
			Bubbles:     []string{"查到啦！", "你的玩具配件已经打包，预计明天由 DHL 发出。"},
			TeamSummary: "🤝 本轮协作：司卷翻看了 2 份原文 · 驿使实时查了 Gmail（新入库 1 封）",
			TeamSteps: []workspace.TeamStep{
				{Round: 1, Role: "archivist", RoleName: "司卷", Tool: "archivist_read_evidence", Summary: "翻看 2 份原文", DurationMS: 90},
				{Round: 1, Role: "scout", RoleName: "驿使", Tool: "scout_check_gmail", Summary: "实时拉取 Gmail（新入库 1 封）", DurationMS: 380},
			},
			Receipts: []workspace.DeskReceipt{{ActionID: &id, Text: "已建：核对 DHL 物流", Status: "done", Undoable: true}},
		}
		return workspace.DeskTurnResponse{ConversationID: *in.ConversationID, Turn: turn}, nil
	}
	p.store = ps

	b.enqueue(textUpdate(10, "我买的玩具啥时候发货"))
	step(t, p)

	sent := b.of("sendMessage")
	// Expected messages: 1 quick progress message + 2 final bubbles = 3 sendMessage calls!
	if len(sent) != 3 {
		t.Fatalf("expected 3 sendMessage calls (1 live progress + 2 bubbles), got %d", len(sent))
	}
	progressText := decode[string](sent[0].body["text"])
	if !strings.Contains(progressText, "司卷") || !strings.Contains(progressText, "Gmail") {
		t.Fatalf("expected warm first-round progress status, got %q", progressText)
	}
	bubble1 := decode[string](sent[1].body["text"])
	bubble2 := decode[string](sent[2].body["text"])
	if bubble1 != "查到啦！" {
		t.Fatalf("expected clean first short bubble, got %q", bubble1)
	}
	if !strings.Contains(bubble2, "DHL") || !strings.Contains(bubble2, "🤝 本轮协作") || !strings.Contains(bubble2, "<blockquote expandable>") || !strings.Contains(bubble2, "✓ 已建：核对 DHL 物流") {
		t.Fatalf("expected final bubble to carry receipts and collapsible team summary, got %q", bubble2)
	}
	rows := decode[keyboard](sent[2].body["reply_markup"]).Rows
	if len(rows) != 1 || !strings.HasPrefix(rows[0][0].Data, "u:") {
		t.Fatalf("expected undo keyboard on final bubble, got %+v", rows)
	}
	deleted := b.of("deleteMessage")
	if len(deleted) != 1 {
		t.Fatalf("expected temporary live progress message to be deleted after final reply delivery, got %d deleteMessage calls", len(deleted))
	}
}

func TestTelegramCoalescesWeChatStyleBurstIntoSingleTurn(t *testing.T) {
	p, s, b := fixture(t)
	p.coalesceBursts = true
	b.enqueue(
		textUpdate(20, "我买的玩具"),
		textUpdate(21, "新下单的啊"),
		textUpdate(22, "帮我看看邮箱"),
	)
	step(t, p)

	if len(s.requests) != 1 {
		t.Fatalf("expected 3 burst messages coalesced into 1 DeskTurn, got %d (%+v)", len(s.requests), s.requests)
	}
	wantText := "我买的玩具\n新下单的啊\n帮我看看邮箱"
	if s.requests[0].Text != wantText {
		t.Fatalf("unexpected coalesced text: got %q want %q", s.requests[0].Text, wantText)
	}
	c, err := p.settings.Read()
	if err != nil || c.TelegramOffset != 23 {
		t.Fatalf("expected offset advanced to 23, got %d err=%v", c.TelegramOffset, err)
	}
}

func TestTelegramAsyncModeHandlesZeroTokenCommandWhileTurnIsInFlight(t *testing.T) {
	p, _, b := fixture(t)
	started := make(chan struct{})
	release := make(chan struct{})
	doneTurn := make(chan struct{})

	ps := &progressFakeStore{}
	ps.onDeskTurn = func(ctx context.Context, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
			return workspace.DeskTurnResponse{}, ctx.Err()
		}
		defer close(doneTurn)
		turn := workspace.SecretaryTurn{ID: string(memory.NewID()), Text: in.Text, Reply: "深查完毕！"}
		return workspace.DeskTurnResponse{ConversationID: *in.ConversationID, Turn: turn}, nil
	}
	p.store = ps
	p.asyncTurns = true
	p.turnCh = make(chan queuedTurn, 8)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		p.runTurnWorker(ctx)
	}()

	// Step 1: enqueue slow AI turn — step() should return immediately without blocking!
	b.enqueue(textUpdate(30, "帮我翻查过去三个月的所有订单"))
	step(t, p)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("async turn did not start in background worker")
	}

	// Step 2: while slow AI turn is STILL running, send /help (0-token command) and verify instant reply!
	b.enqueue(textUpdate(31, "/help"))
	step(t, p)
	if len(b.of("sendMessage")) == 0 {
		t.Fatal("expected /help command to respond immediately while AI turn is in flight")
	}

	// Release slow turn and verify clean shutdown with zero goroutine leaks.
	close(release)
	select {
	case <-doneTurn:
	case <-time.After(time.Second):
		t.Fatal("slow turn did not finish after release")
	}
	close(p.turnCh)
	wg.Wait()
}
