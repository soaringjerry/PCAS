package telegram

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/notify"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/secretary"
)

func TestCorrectionFollowsOnlyItsDeliveredTelegramReply(t *testing.T) {
	for _, mode := range []string{"hard", "early", "no id", "empty", "superseded", "failed", "wrong turn"} {
		t.Run(mode, func(t *testing.T) {
			b := &botFixture{seq: 100}
			target := int64(101)
			if mode == "no id" {
				b.seq = -1
				target = 55
			}
			settings := notify.Settings{Path: filepath.Join(t.TempDir(), "notify.json")}
			if err := settings.SaveTelegram("fixture", "123"); err != nil {
				t.Fatal(err)
			}
			c, err := settings.ConfirmTelegramIdentity("fixture", "123", "7001")
			if err != nil {
				t.Fatal(err)
			}
			c.TelegramConversation = string(memory.NewID())
			p := poller{settings: settings, api: botAPI{baseURL: "https://example.org", client: &http.Client{Transport: cardTransport{b}}}, asyncTurns: true}
			ctx := t.Context()
			release, done := make(chan struct{}), make(chan struct{})
			const correction = "I meant Thursday."
			p.store = &progressFakeStore{onDeskTurn: func(turnCtx context.Context, in workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
				out := asyncReply(in, "Wednesday.")
				cb := secretary.CorrectionCallback(turnCtx)
				if cb == nil {
					t.Fatal("missing callback")
				}
				go func() {
					defer close(done)
					if mode != "early" {
						<-release
					}
					turnID, text := out.Turn.ID, correction
					if mode == "empty" {
						text = ""
					}
					if mode == "wrong turn" {
						turnID = "other"
					}
					cb(ctx, out.ConversationID, turnID, text)
				}()
				if mode == "superseded" {
					return out, workspace.ErrSuperseded
				}
				if mode == "failed" {
					return out, memory.ErrUnavailable
				}
				return out, nil
			}}
			err = p.turn(ctx, ctx, &state{}, messageTurn(c, 55, "Which day?", "", nil))
			sent := b.of("sendMessage")
			close(release)
			<-done
			if mode == "superseded" || mode == "failed" {
				if err == nil || len(b.of("sendMessage")) != 0 {
					t.Fatal(err, b.of("sendMessage"))
				}
				return
			}
			if err != nil || len(sent) == 0 || (mode != "early" && len(sent) != 1) || decode[replyParameters](sent[0].body["reply_parameters"]).MessageID != 55 {
				t.Fatal(err, sent)
			}
			sent = b.of("sendMessage")
			if mode == "empty" || mode == "wrong turn" {
				if len(sent) != 1 {
					t.Fatal(sent)
				}
				return
			}
			if len(sent) != 2 {
				t.Fatal(len(sent))
			}
			follow := sent[1].body
			if decode[string](follow["text"]) != correction || decode[replyParameters](follow["reply_parameters"]).MessageID != target || decode[string](follow["chat_id"]) != "123" || follow["parse_mode"] != nil {
				t.Fatal(follow)
			}
		})
	}
}
