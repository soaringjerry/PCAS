package telegram

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/notify"
	"github.com/soaringjerry/PCAS/internal/workspace/butler"
)

type cardTransport struct{ *botFixture }

func (tr cardTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	tr.serve(w, r)
	return w.Result(), nil
}

type cardStore struct {
	butler.ReviewStore
	a butler.Action
}

func (s *cardStore) ChangeButler(_ context.Context, _ memory.Scope, _ butler.Key, fn butler.Mutation) (butler.Action, error) {
	a := s.a
	_, err := fn(&a)
	if err == nil {
		s.a = a
	}
	return a, err
}

func TestButlerEditReplacesCardAndRejectsStaleApproval(t *testing.T) {
	ctx := context.Background()
	b := &botFixture{seq: 100}
	c := notify.Credentials{TelegramToken: "fixture", TelegramChatID: "123"}
	token := strings.Repeat("a", 32)
	s := &cardStore{a: butler.Action{ID: string(memory.NewID()), Subject: "<proposal>", Kind: butler.Email, Recipient: "alex@example.org", Body: "old", Revision: 1, Token: token, State: butler.Awaiting}}
	p := poller{scope: memory.Scope{OwnerID: memory.NewID(), PrincipalID: "telegram", IsOwner: true}, api: botAPI{baseURL: "https://example.org", client: &http.Client{Transport: cardTransport{b}}}, review: butler.Review{Store: s}}
	if err := p.deliverButler(ctx, c, s.a); err != nil {
		t.Fatal(err)
	}
	handle := func(u update) {
		t.Helper()
		if err := p.handle(ctx, c, &p.state, u); err != nil {
			t.Fatal(err)
		}
	}
	wrong := callbackUpdate(1, "ba:ig:"+token, 101)
	wrong.Callback.From.ID = 333
	handle(wrong)
	handle(callbackUpdate(2, "ba:ed:"+token, 101))
	if s.a.EditPrompt != 102 {
		t.Fatal(s.a)
	}
	edit := textUpdate(3, "revised <body>")
	edit.Message.ReplyTo = &replyMessage{ID: 102, Text: editRequest}
	if isCoalescablePlainText(edit.Message, c.TelegramChatID) {
		t.Fatal("edit could enter secretary burst")
	}
	handle(edit)
	if s.a.Revision != 2 || s.a.Token == token || s.a.Body != "revised <body>" || s.a.MessageID != 103 {
		t.Fatal(s.a)
	}
	card := b.of("sendMessage")[2].body
	if !strings.Contains(decode[string](card["text"]), "revised &lt;body&gt;") {
		t.Fatal(card)
	}
	keys := decode[keyboard](card["reply_markup"]).Rows[0]
	for i, op := range []string{"ok", "ed", "ig"} {
		if keys[i].Data != "ba:"+op+":"+s.a.Token || len(keys[i].Data) > 64 {
			t.Fatal(keys)
		}
	}
	handle(callbackUpdate(4, "ba:ok:"+token, 101))
	handle(callbackUpdate(5, keys[0].Data, 103))
	if s.a.State != butler.Awaiting || !strings.Contains(decode[string](b.of("sendMessage")[4].body["text"]), "gmail.send") {
		t.Fatal(s.a)
	}
	handle(callbackUpdate(6, keys[2].Data, 103))
	if s.a.State != butler.Ignored {
		t.Fatal(s.a)
	}
}

func TestButlerBillCardHasOnlyWorkspaceActions(t *testing.T) {
	b := &botFixture{}
	tg := notify.Telegram{BaseURL: "https://example.org", Client: &http.Client{Transport: cardTransport{b}}}
	_, err := tg.SendButler(context.Background(), notify.Credentials{TelegramToken: "fixture", TelegramChatID: "123"}, butler.Action{Kind: butler.Bill, Token: strings.Repeat("b", 32), Subject: "GoDaddy renewal"})
	if err != nil {
		t.Fatal(err)
	}
	keys := decode[keyboard](b.of("sendMessage")[0].body["reply_markup"]).Rows[0]
	for i, op := range []string{"td", "done", "ig"} {
		if !strings.HasPrefix(keys[i].Data, "ba:"+op+":") || len(keys[i].Data) > 64 {
			t.Fatal(keys)
		}
	}
}
