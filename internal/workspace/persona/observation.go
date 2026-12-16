package persona

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
)

// ClassifyObservation preserves the speaker boundary even when a claim
// came from an attention stream or an external speaker.
func ClassifyObservation(r *ObservationRecord, acquisition string) {
	policy := connectors.ClassifySourceSignal(r.Connector, r.SpeakerRole, r.AuthorOrPeer, r.Modality, r.Title)
	r.SignalTier = string(policy.Tier)
	r.Modality, _, _ = strings.Cut(r.Modality, "/")
	if r.Connector == "x" {
		r.ownerAccount = r.AuthorOrPeer
		r.AuthorOrPeer = xBylineAuthor(r)
	}
	if r.SpeakerRole == "assistant" {
		return
	}
	if r.Ref.Kind == memory.ClaimKind && acquisition != "direct" {
		r.SpeakerRole = acquisition
	} else if r.Ref.Kind == memory.ClaimKind && r.SpeakerRole == "" && r.Connector == "memory" {
		r.SignalTier, r.SpeakerRole = string(connectors.SignalDirectSelf), "owner"
	} else if policy.Tier == connectors.SignalDirectSelf && (r.SpeakerRole == "" || r.SpeakerRole == "user") {
		r.SpeakerRole = "owner"
	}
}

var (
	xByline = regexp.MustCompile(`原作者\s*(@[A-Za-z0-9_]{1,15})\b|\((@[A-Za-z0-9_]{1,15})\)[:：]`)
	xLink   = regexp.MustCompile(`(?i)(?:\s*https?://(?:t\.co/[^\s]+|(?:www\.)?x\.com/[^/\s]+/status/[^\s]+))+$`)
)

// A missing byline leaves the author unknown. source_contexts.branch
// identifies the synced account, even for posts written by someone else.
func xBylineAuthor(r *ObservationRecord) string {
	for _, s := range []string{r.Title, r.Text} {
		if match := xByline.FindStringSubmatch(s); match != nil {
			return match[1] + match[2]
		}
	}
	return ""
}

func observationText(r *ObservationRecord) string {
	text := strings.TrimSpace(r.Text)
	if r.Connector != "x" {
		return text
	}
	if text == "" {
		text = strings.TrimSpace(r.Title)
	}
	if strings.HasPrefix(text, "【X ") {
		if _, body, ok := strings.Cut(text, "】"); ok {
			text = strings.TrimSpace(body)
		}
	} else if strings.HasPrefix(text, "X ") {
		if _, body, ok := strings.Cut(text, "):"); ok {
			text = strings.TrimSpace(body)
		}
	}
	if strings.HasPrefix(text, "发布时间：") || strings.HasPrefix(text, "发布时间:") {
		_, text, _ = strings.Cut(text, "\n")
	}
	// The connector appends media and quoted posts after its permalink.
	text, _, _ = strings.Cut(text, "\nhttps://x.com/i/status/")
	return strings.TrimSpace(xLink.ReplaceAllString(strings.TrimSpace(text), ""))
}

func automatedNotice(r *ObservationRecord) bool {
	switch r.SubKind {
	case "receipt", "paid", "bill", "billing", "invoice", "shipping", "transaction", "tracking":
		return true
	}
	if channel(r) != "mail" && r.SpeakerRole != "reported" && r.SpeakerRole != "email" {
		return false
	}
	text := strings.ToLower(r.Title + " " + r.Text)
	return containsAny(text,
		"transaction at", "transaction alert", "transaction notification", "card transaction", "card payment", "card ending", "you spent", "you paid", "payment receipt", "automatic payment", "payment received", "payment successful", "payment due", "was charged", "invoice", "your receipt", "receipt for", "payment confirmation", "payment reminder", "card purchase", "order confirmation", "order receipt",
		"auto-renew", "auto renew", "automatic renewal", "will renew", "subscription renewal", "renewal reminder", "billing statement",
		"shipment", "tracking number", "tracking update", "track your package", "shipping confirmation", "shipping update", "out for delivery", "has been shipped", "has been delivered", "delivery notification",
		"刷卡", "消费提醒", "消费通知", "消费限额已更新", "交易提醒", "交易通知", "交易成功", "扣款", "支付提醒", "付款成功", "支付成功", "收据", "账单", "发票", "自动续", "物流通知", "物流更新", "快递提醒", "运单", "包裹已", "已发货", "已签收") ||
		containsAny(text, "stripe", "paypal", "wise", "revolut", "doordash", "uber", "fedex", "ups", "dhl") &&
			containsAny(text, "payment", "transaction", "charge", "debit", "alert", "shipping", "parcel", "bill", "物流", "快递", "包裹", "spent", "purchase", "renew", "receipt", "delivery", "tracking", "order", "消费", "交易", "支付", "续订", "续费", "配送", "订单")
}

// Filter before centering vectors and calculating day and drift denominators.
// Keep source records unchanged for the independent channel overview.
func portraitRecords(records []ObservationRecord) []ObservationRecord {
	aliases, accounts := ownerAliases(records)
	out := make([]ObservationRecord, 0, len(records))
	for _, r := range records {
		if r.SpeakerRole == "assistant" || automatedNotice(&r) {
			continue
		}
		text := observationText(&r)
		if utf8.RuneCountInString(text) < 8 {
			continue
		}
		if r.Connector == "x" {
			if author := xBylineAuthor(&r); author != "" {
				r.AuthorOrPeer = author
			}
			if accounts[aliasKey(r.AuthorOrPeer)] {
				r.AuthorOrPeer = ""
			}
			r.Text, r.Title = text, ""
		}
		entities := make([]EntityTag, 0, len(r.Entities))
		for _, e := range r.Entities {
			name := aliasKey(e.Name)
			if e.Kind == "self" || e.Kind == "person" && (aliases[name] || aliases[strings.ReplaceAll(name, " ", "")]) {
				continue
			}
			entities = append(entities, e)
		}
		r.Entities = entities
		out = append(out, r)
	}
	return out
}
