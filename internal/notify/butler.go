package notify

import (
	"context"
	"fmt"
	"strings"

	"github.com/soaringjerry/PCAS/internal/telegram/tghtml"
	"github.com/soaringjerry/PCAS/internal/workspace/butler"
)

func (t *Telegram) SendButler(ctx context.Context, c Credentials, a butler.Action) (int64, error) {
	if c.TelegramChatID == "" || c.TelegramToken == "" {
		return 0, ErrUnconfigured
	}
	button := func(op, label string) map[string]string {
		return map[string]string{"text": label, "callback_data": "ba:" + op + ":" + a.Token}
	}
	escape := func(v string, n int) string { return tghtml.Escape(tghtml.ClipPlain(v, n)) }
	var b strings.Builder
	var row []map[string]string
	if a.Kind == butler.Bill {
		b.WriteString("📌 <b>账单与到期检查</b>")
		row = []map[string]string{button("td", "📌 建待办跟进"), button("done", "✅ 已处理")}
	} else {
		fmt.Fprintf(&b, "✉️ <b>待批准回复 · 第 %d 版</b>\n收件人 <code>%s</code>", a.Revision, tghtml.Escape(a.Recipient))
		row = []map[string]string{button("ok", "✅ 批准发送"), button("ed", "✏️ 修改草稿")}
	}
	if a.LastError == "butler_output_invalid" {
		b.WriteString("\n修改未成功，请核对原稿或直接回复完整正文。")
	}
	if a.From != "" {
		b.WriteString("\n来信人 " + escape(a.From, 160))
	}
	b.WriteString("\n<b>" + escape(a.Subject, 240) + "</b>")
	if a.Due != nil {
		b.WriteString("\n⏰ " + a.Due.UTC().Format("2006-01-02 15:04 UTC"))
	}
	b.WriteString("\n" + escape(a.Rationale, 600))
	if a.Kind != butler.Bill {
		b.WriteString("\n\n" + tghtml.Blockquote(tghtml.Escape(a.Body)))
	}
	row = append(row, button("ig", "🙈 忽略"))
	var sent struct {
		ID int64 `json:"message_id"`
	}
	err := t.call(ctx, c.TelegramToken, "sendMessage", map[string]any{
		"chat_id": c.TelegramChatID, "text": tghtml.ClipHTML(b.String(), tghtml.SafeChunkUTF16), "parse_mode": "HTML", "link_preview_options": map[string]bool{"is_disabled": true},
		"reply_markup": map[string]any{"inline_keyboard": [][]map[string]string{row}},
	}, &sent)
	return sent.ID, err
}
