package telegram

import (
	"context"
	"errors"
	"strings"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/notify"
	"github.com/soaringjerry/PCAS/internal/workspace/butler"
)

const editRequest = "请直接回复本条消息输入修改后的正文（或修改要求）"
const staleCard = "这张卡片已失效，请使用最新版本。"

func (p *poller) deliverButler(ctx context.Context, c notify.Credentials, a butler.Action) error {
	tg := notify.Telegram{BaseURL: p.api.baseURL, Client: p.api.client}
	id, err := tg.SendButler(ctx, c, a)
	if err != nil {
		return err
	}
	return p.review.Bind(ctx, p.scope, a.Key(), c.TelegramChatID, id, false)
}

// The single private poller delivers committed, unbound cards, including
// revisions created via HTTP and cards waiting while Telegram was offline.
func (p *poller) pendingButler(ctx context.Context, c notify.Credentials) error {
	if p.review.Store == nil {
		return nil
	}
	pending, err := p.review.Store.PendingButler(ctx, p.scope)
	if err != nil {
		return err
	}
	for _, a := range pending {
		if err = p.deliverButler(ctx, c, a); err != nil {
			return err
		}
	}
	return nil
}

func (p *poller) butlerCallback(ctx context.Context, c notify.Credentials, q *callback) error {
	op, token, ok := strings.Cut(strings.TrimPrefix(q.Data, "ba:"), ":")
	if !ok || len(token) != 32 || p.review.Store == nil {
		return p.api.answer(ctx, c.TelegramToken, q.ID, staleCard)
	}
	key := butler.Key{Token: token, ChatID: c.TelegramChatID, MessageID: q.Message.ID}
	if op == "ed" {
		err := p.review.CheckEdit(ctx, p.scope, key)
		if err != nil {
			return p.api.answer(ctx, c.TelegramToken, q.ID, staleCard)
		}
		_ = p.api.answer(ctx, c.TelegramToken, q.ID, "")
		id, err := p.api.sendReply(ctx, c.TelegramToken, c.TelegramChatID, q.Message.ID, editRequest+"。\n完整正文会直接替换原文。需要代改时，请以「修改要求：」开头。", nil)
		if err != nil {
			return err
		}
		return p.review.Bind(ctx, p.scope, key, c.TelegramChatID, id, true)
	}
	_ = p.api.answer(ctx, c.TelegramToken, q.ID, "")
	a, err := p.review.Act(ctx, p.scope, key, op, "")
	var msg string
	switch {
	case errors.Is(err, connectors.ErrGoogleNotConnected):
		return p.sayReply(ctx, c, q.Message.ID, "草稿仍在等待批准。请先通过 /v1/connectors/google-sender/auth-url 授权 Gmail 发信（gmail.send），再点击批准发送。")
	case errors.Is(err, memory.ErrInvalid) || errors.Is(err, memory.ErrConflict):
		return p.sayReply(ctx, c, q.Message.ID, staleCard)
	case errors.Is(err, connectors.ErrSendUncertain) || a.State == butler.Uncertain:
		msg = "发送结果未知，请先核对 Gmail 已发送邮件。不会自动重发。"
	case err != nil && a.State == butler.Failed:
		msg = "发送失败，未自动重试。"
	case err != nil:
		return err
	case op == "ok":
		msg = "✅ 已通过 Gmail 发出回复。"
	case op == "td":
		msg = "📌 已建待办跟进。"
	case op == "done":
		msg = "✅ 已标记为已处理。"
	case op == "ig":
		msg = "已忽略。"
	}
	_ = p.api.editReplyMarkup(ctx, c.TelegramToken, c.TelegramChatID, q.Message.ID, nil)
	return p.sayReply(ctx, c, q.Message.ID, msg)
}

func (p *poller) butlerEdit(ctx context.Context, c notify.Credentials, m *message) error {
	op, body := "ed", strings.TrimSpace(m.Text)
	for _, prefix := range []string{"修改要求：", "修改要求:"} {
		if v, ok := strings.CutPrefix(body, prefix); ok {
			op, body = "rewrite", v
			break
		}
	}
	a, err := p.review.Act(ctx, p.scope, butler.Key{ChatID: c.TelegramChatID, EditPrompt: m.ReplyTo.ID}, op, body)
	if errors.Is(err, memory.ErrInvalid) {
		return p.sayReply(ctx, c, m.ID, "请回复 1 到 1200 字的完整正文。")
	}
	if errors.Is(err, memory.ErrConflict) {
		return p.sayReply(ctx, c, m.ID, staleCard)
	}
	if err != nil {
		return err
	}
	if a.State == butler.Draft {
		return p.sayReply(ctx, c, m.ID, "已收到修改要求。改好后会重新请你批准。")
	}
	return p.deliverButler(ctx, c, a)
}
