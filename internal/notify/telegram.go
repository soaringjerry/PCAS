package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/telegram/tghtml"
)

var (
	// Invalid credentials remain terminal failures for background delivery.
	ErrTelegramTokenInvalid  = fmt.Errorf("telegram_token_invalid: %w", ErrGone)
	ErrTelegramWebhookActive = errors.New("telegram_webhook_active")
	ErrTelegramNoChat        = errors.New("telegram_no_chat")
	ErrTelegramSendFailed    = fmt.Errorf("telegram_send_failed: %w", ErrDelivery)
	errTelegramHTMLRejected  = errors.New("telegram_html_rejected")
)

type Telegram struct {
	Settings Settings
	BaseURL  string // override only in tests
	Client   *http.Client
}

func (*Telegram) Name() string { return "telegram" }
func (t *Telegram) call(ctx context.Context, token, method string, input, output any) error {
	base := t.BaseURL
	if base == "" {
		base = "https://api.telegram.org"
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return ErrTelegramSendFailed
	}
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/bot"+token+"/"+method, bytes.NewReader(payload))
	if err != nil {
		return ErrTelegramSendFailed
	}
	req.Header.Set("Content-Type", "application/json")
	client := t.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	response, err := client.Do(req)
	if err != nil {
		return ErrTelegramSendFailed
	} // never return an error containing the token-bearing URL
	defer response.Body.Close()
	// Classify HTTP failures even when Telegram returns a non-JSON body.
	if response.StatusCode == 401 || response.StatusCode == 404 {
		return ErrTelegramTokenInvalid
	}
	if method == "getUpdates" && response.StatusCode == 409 {
		return ErrTelegramWebhookActive
	}
	var result struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Code        int             `json:"error_code"`
		Description string          `json:"description"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result) != nil {
		return ErrTelegramSendFailed
	}
	if !result.OK || response.StatusCode != 200 {
		if result.Code == 401 || result.Code == 404 {
			return ErrTelegramTokenInvalid
		}
		if method == "getUpdates" && result.Code == 409 {
			return ErrTelegramWebhookActive
		}
		if result.Code == 403 || response.StatusCode == 403 {
			return fmt.Errorf("%w: %w", ErrTelegramSendFailed, ErrGone)
		}
		if response.StatusCode == 400 || result.Code == 400 {
			desc := strings.ToLower(result.Description)
			if strings.Contains(desc, "parse") || strings.Contains(desc, "entit") || strings.Contains(desc, "button_url") || strings.Contains(desc, "tag") {
				return errTelegramHTMLRejected
			}
		}
		return ErrTelegramSendFailed
	}
	if output != nil && json.Unmarshal(result.Result, output) != nil {
		return ErrTelegramSendFailed
	}
	return nil
}
func (t *Telegram) ResolveChat(ctx context.Context, token string) (string, error) {
	var updates []struct {
		Message *struct {
			Chat struct {
				ID   json.Number `json:"id"`
				Type string      `json:"type"`
			} `json:"chat"`
		} `json:"message"`
	}
	if err := t.call(ctx, token, "getUpdates", map[string]any{"timeout": 0, "limit": 100}, &updates); err != nil {
		return "", err
	}
	for i := len(updates) - 1; i >= 0; i-- {
		if m := updates[i].Message; m != nil && m.Chat.Type == "private" {
			return string(m.Chat.ID), nil
		}
	}
	return "", ErrTelegramNoChat
}

func formatTelegramNoticeHTML(m Message) (htmlText string, buttonLabel string, buttonURL string) {
	title := tghtml.Escape(tghtml.ClipPlain(strings.TrimSpace(m.Title), 140))
	if m.Result {
		bodyHTML := tghtml.MarkdownToHTML(strings.TrimSpace(m.Body))
		var out strings.Builder
		out.WriteString("📄 <b>")
		out.WriteString(title)
		out.WriteString("</b>")
		if bodyHTML != "" {
			out.WriteString("\n\n")
			out.WriteString(tghtml.AutoBlockquote(bodyHTML, 6, 360))
		}
		if tghtml.IsTelegramButtonURL(m.URL) {
			buttonLabel = "🔗 查看完整结果"
			buttonURL = strings.TrimSpace(m.URL)
		} else if cleaned, ok := tghtml.SanitizeURL(m.URL); ok {
			out.WriteString("\n\n🔗 ")
			out.WriteString(tghtml.FormatLink(cleaned, "在 PCAS 中查看"))
		}
		return tghtml.ClipHTML(out.String(), tghtml.SafeChunkUTF16), buttonLabel, buttonURL
	}

	clock, reason, hasReason := strings.Cut(strings.TrimSpace(m.Body), " · ")
	var qLines []string
	if clock = strings.TrimSpace(clock); clock != "" {
		qLines = append(qLines, "🗓 <code>"+tghtml.Escape(tghtml.ClipPlain(clock, 80))+"</code>")
	}
	if hasReason && strings.TrimSpace(reason) != "" {
		qLines = append(qLines, "📌 "+tghtml.Escape(tghtml.ClipPlain(strings.TrimSpace(reason), 240)))
	}
	var out strings.Builder
	out.WriteString("⏰ <b>")
	out.WriteString(title)
	out.WriteString("</b>")
	if len(qLines) > 0 {
		out.WriteString("\n")
		out.WriteString(tghtml.Blockquote(strings.Join(qLines, "\n")))
	}
	if tghtml.IsTelegramButtonURL(m.URL) {
		buttonLabel = "🔗 在 PCAS 中打开"
		buttonURL = strings.TrimSpace(m.URL)
	} else if cleaned, ok := tghtml.SanitizeURL(m.URL); ok {
		out.WriteString("\n🔗 ")
		out.WriteString(tghtml.FormatLink(cleaned, "在 PCAS 中打开"))
	}
	return tghtml.ClipHTML(out.String(), tghtml.SafeChunkUTF16), buttonLabel, buttonURL
}

func (t *Telegram) SendTo(ctx context.Context, token, chatID string, m Message) error {
	if token == "" || chatID == "" {
		return ErrUnconfigured
	}
	htmlText, btnLabel, btnURL := formatTelegramNoticeHTML(m)
	in := map[string]any{
		"chat_id":              chatID,
		"text":                 htmlText,
		"parse_mode":           "HTML",
		"link_preview_options": map[string]bool{"is_disabled": true},
	}
	if btnLabel != "" && btnURL != "" {
		in["reply_markup"] = map[string]any{
			"inline_keyboard": [][]map[string]string{
				{{"text": btnLabel, "url": btnURL}},
			},
		}
	}
	err := t.call(ctx, token, "sendMessage", in, nil)
	if !errors.Is(err, errTelegramHTMLRejected) {
		return err
	}
	// Fallback cleanly to plain text without inline URL buttons if Telegram
	// rejects markup or button URLs.
	plain := tghtml.StripToPlain(htmlText)
	if btnURL != "" && !strings.Contains(plain, btnURL) {
		plain += "\n" + btnURL
	}
	return t.call(ctx, token, "sendMessage", map[string]any{
		"chat_id":              chatID,
		"text":                 tghtml.ClipPlain(plain, tghtml.MaxMessageUTF16),
		"link_preview_options": map[string]bool{"is_disabled": true},
	}, nil)
}

func (t *Telegram) Send(ctx context.Context, m Message) error {
	c, err := t.Settings.Read()
	if err != nil {
		return ErrDelivery
	}
	return t.SendTo(ctx, c.TelegramToken, c.TelegramChatID, m)
}
