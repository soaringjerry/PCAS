package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestTelegramAPIAndPrivateChatDiscovery(t *testing.T) {
	token := filepath.Base(t.TempDir())
	calls := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/bot"+token+"/") {
			t.Error("wrong bot endpoint")
		}
		calls = append(calls, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "getUpdates") {
			_, _ = w.Write([]byte(`{"ok":true,"result":[{"message":{"chat":{"id":123,"type":"private"}}},{"message":{"chat":{"id":456,"type":"private"}}},{"message":{"chat":{"id":-789,"type":"group"}}}]}`))
			return
		}
		var in struct {
			ChatID      string `json:"chat_id"`
			Text        string `json:"text"`
			ParseMode   string `json:"parse_mode"`
			ReplyMarkup struct {
				InlineKeyboard [][]struct {
					Text string `json:"text"`
					URL  string `json:"url"`
				} `json:"inline_keyboard"`
			} `json:"reply_markup"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		if in.ChatID != "456" || in.ParseMode != "HTML" {
			t.Errorf("unexpected chat/parse_mode: %+v", in)
		}
		for _, want := range []string{"⏰ <b>测试事项</b>", "<blockquote>", "<code>2026-09-30 15:00 CST</code>", "📌 截止前提醒"} {
			if !strings.Contains(in.Text, want) {
				t.Errorf("reminder missing %q in:\n%s", want, in.Text)
			}
		}
		if len(in.ReplyMarkup.InlineKeyboard) != 1 || in.ReplyMarkup.InlineKeyboard[0][0].URL != "https://example.com/t/task" {
			t.Errorf("expected inline URL button for public link, got %+v", in.ReplyMarkup)
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer server.Close()
	settings := Settings{Path: filepath.Join(t.TempDir(), "notify.json")}
	telegram := &Telegram{Settings: settings, BaseURL: server.URL, Client: server.Client()}
	chat, err := telegram.ResolveChat(context.Background(), token)
	if err != nil || chat != "456" {
		t.Fatal(chat, err)
	}
	if err := settings.SaveTelegram(token, chat); err != nil {
		t.Fatal(err)
	}
	if err := telegram.Send(context.Background(), Message{Title: "测试事项", Body: "2026-09-30 15:00 CST · 截止前提醒", URL: "https://example.com/t/task"}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatal("unexpected API calls")
	}
}

func TestTelegramResultMarkdownLocalURLAndHTMLFallback(t *testing.T) {
	var sent []map[string]json.RawMessage
	rejectFirst := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&body)
		sent = append(sent, body)
		if rejectFirst {
			rejectFirst = false
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer server.Close()
	tg := &Telegram{BaseURL: server.URL, Client: server.Client()}

	// 1. Deputy result with Markdown + localhost URL (must NOT attach inline button URL).
	err := tg.SendTo(context.Background(), "tok", "456", Message{
		Result: true,
		Title:  "调研报告",
		Body:   "## 核心结论\n发现 **3** 个关键点，详见 `report.md`。\n- 一\n- 二\n- 三\n- 四\n- 五\n- 六",
		URL:    "http://127.0.0.1:12352/t/abc",
	})
	if err != nil {
		t.Fatal(err)
	}
	var text string
	_ = json.Unmarshal(sent[0]["text"], &text)
	if !strings.Contains(text, "📄 <b>调研报告</b>") || !strings.Contains(text, "<blockquote expandable>") || !strings.Contains(text, "<b>3</b>") {
		t.Fatalf("unexpected deputy result HTML:\n%s", text)
	}
	if _, hasMarkup := sent[0]["reply_markup"]; hasMarkup {
		t.Fatalf("localhost URL must not be placed in Telegram inline keyboard button")
	}

	// 2. HTTP 400 parse rejection falls back cleanly to plain unescaped text.
	rejectFirst = true
	err = tg.SendTo(context.Background(), "tok", "456", Message{
		Title: "A & B 提醒",
		Body:  "2026-12-09 15:00 CST · 核对 <1>",
		URL:   "https://example.com/t/1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) != 3 {
		t.Fatalf("expected retry fallback send, got %d total sends", len(sent))
	}
	var fallback string
	_ = json.Unmarshal(sent[2]["text"], &fallback)
	if strings.Contains(fallback, "&amp;") || !strings.Contains(fallback, "A & B 提醒") || !strings.Contains(fallback, "https://example.com/t/1") {
		t.Fatalf("unexpected fallback plain text:\n%s", fallback)
	}
}

func TestTelegramRedactsCredentialErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":401}`))
	}))
	defer server.Close()
	telegram := &Telegram{BaseURL: server.URL, Client: server.Client()}
	token := filepath.Base(t.TempDir())
	_, err := telegram.ResolveChat(context.Background(), token)
	if !errors.Is(err, ErrGone) || strings.Contains(err.Error(), token) {
		t.Fatal("credential failure not redacted")
	}
	server.Close()
	_, err = telegram.ResolveChat(context.Background(), token)
	if !errors.Is(err, ErrDelivery) || strings.Contains(err.Error(), token) {
		t.Fatal("network error exposes token")
	}
}
