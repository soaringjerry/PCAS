package connectors

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

// EmailSignals are transport metadata. Keep these out of the canonical text.
type EmailSignals struct {
	Labels                                                     []string
	ListID, ListUnsubscribe, Precedence, InReplyTo, References string
}

type EmailValue int

const (
	EmailOrdinary EmailValue = iota
	EmailHighValue
	EmailBulkNoise
)

var (
	// A newsletter footer or a coupon deadline is not a service expiry.
	marketingBoilerplate = regexp.MustCompile(`(?i)\b(manage|update|change) (your |my )?(email )?subscriptions?\b|\b(offer|coupon|deal|discount|promotion|sale) expires?\b|\border now\b|取消订阅|管理订阅|优惠券?即将到期`)
	billingMail          = regexp.MustCompile(`(?i)\b(billing|bills?|invoices?|receipts?|orders?|tax(es)?|payments?|refunds?|charged|transactions?|amount due|past due|card declined|direct debit)\b|账单|帐单|帳單|发票|發票|收据|收款|订单|訂單|税款|税务|付款|支付|扣款|退款|退费|交易|欠费|缴费|充值`)
	serviceMail          = regexp.MustCompile(`(?i)\b(renew(al|als|ed|ing|s)?|expir(y|ation|ing|e[ds]?)|domains?|ssl|tls|certificates?|subscriptions?|quotas?|credits?|balance|usage (alert|limit|warning)|spending limit|budget alert|api limit|free tier usage|running low|out of funds|minutes remaining)\b|续费|續費|续订|续约|到期|过期|域名|证书|订阅|配额|额度|余量|余额|餘額|用量|超限|停服|即将失效`)
	securityMail         = regexp.MustCompile(`(?i)\b(security|sign[ -]?in|log[ -]?in|password|verification code|one[ -]time (code|password)|unauthori[sz]ed|suspicious activity|account (alert|locked|suspended|disabled|security)|2fa|mfa)\b|安全提醒|安全警报|异常活动|登录|登入|密码|验证码|账号异常|账户异常`)
	businessMail         = regexp.MustCompile(`(?i)\b(partner(s|ship|ships|ing)?|collab(orate|oration|orating|orative)?|cooperation|invit(e|ation|ing|ed)|professor|business (proposal|opportunity|inquiry|development)|proposal|joint venture|sponsorship|research|academic|university|meeting request|direct message|sent you a message)\b|合作|商务|商洽|赞助|邀约|邀请|学术|科研|课题|私信`)
	broadcastMail        = regexp.MustCompile(`(?i)no[-_.]?reply|newsletter|marketing|promotions?|digest|news@|deals?@|alerts?@|notifications?@|updates?@|unsubscribe|\b(sale|deals?|offers?|discounts?|coupons?|shop now|save now|clearance|specials?)\b|%\s*off|退订|促销|打折|优惠|特卖`)
)

// ClassifyEmailValue gives operational and direct correspondence priority over
// list headers and Gmail labels. A category alone can mislabel a human sender.
func ClassifyEmailValue(mail ParsedEmail, signals EmailSignals) EmailValue {
	text := mail.Subject + "\n" + mail.BodyText + "\n" + strings.Join(mail.Attachments, " ")
	content := marketingBoilerplate.ReplaceAllString(text, "")
	if signals.InReplyTo != "" || signals.References != "" || reReplyPrefix.MatchString(mail.Subject) ||
		billingMail.MatchString(mail.From+"\n"+content) || serviceMail.MatchString(content) ||
		securityMail.MatchString(text) || businessMail.MatchString(text) || strings.Contains(strings.ToLower(mail.From), "professor") || strongAcademic.MatchString(text) {
		return EmailHighValue
	}
	// CI notifications can have unsubscribe headers. Keep them for batch folding.
	if _, ok := parseGitHubCIEmail(mail); ok {
		return EmailHighValue
	}
	precedence := strings.ToLower(strings.TrimSpace(signals.Precedence))
	if signals.ListUnsubscribe != "" || precedence == "bulk" || precedence == "junk" {
		return EmailBulkNoise
	}
	if signals.ListID != "" || precedence == "list" ||
		slices.Contains(signals.Labels, "CATEGORY_PROMOTIONS") || slices.Contains(signals.Labels, "CATEGORY_SOCIAL") {
		if !strings.Contains(mail.From, "@") || broadcastMail.MatchString(mail.From+"\n"+text) {
			return EmailBulkNoise
		}
	}
	return EmailOrdinary
}

func classifyMail(mail ParsedEmail, h *MailHeaders, labels []string) EmailValue {
	return ClassifyEmailValue(mail, EmailSignals{
		Labels: labels, ListID: h.ListID, ListUnsubscribe: h.ListUnsubscribe,
		Precedence: h.Precedence, InReplyTo: h.InReplyTo, References: h.References,
	})
}

func skipSyncedEmail(mail ParsedEmail, h *MailHeaders, labels []string) bool {
	if h.Sent {
		return false
	}
	value := classifyMail(mail, h, labels)
	return value == EmailBulkNoise || value != EmailHighValue && IsAutomatedSocialNoise(mail.From, mail.Subject, h.AutoSubmitted, h.Precedence, h.ListID)
}

// HistoricalEmail uses elapsed time so a daylight-saving change cannot move
// the cutoff. A missing message date gives no evidence of age.
func HistoricalEmail(sent, reference time.Time) bool {
	return !sent.IsZero() && sent.Before(reference.Add(-30*24*time.Hour))
}
