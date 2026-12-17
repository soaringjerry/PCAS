package memorypolicy

import (
	"regexp"
	"strings"
)

type Drawer = string

const (
	DrawerPublic  Drawer = "public"
	DrawerWork    Drawer = "work"
	DrawerPrivate Drawer = "private"
	DrawerVault   Drawer = "vault"
)

type DrawerThresholds struct {
	WorkMin    float64 `json:"workMin"`
	PrivateMin float64 `json:"privateMin"`
	VaultMin   float64 `json:"vaultMin"`
}

func DefaultDrawerThresholds() DrawerThresholds { return DrawerThresholds{.20, .55, .85} }

func (t DrawerThresholds) valid() bool {
	return t.WorkMin > 0 && t.WorkMin < t.PrivateMin && t.PrivateMin < t.VaultMin && t.VaultMin <= 1
}

func DrawerRank(d string) int {
	switch d {
	case DrawerPublic:
		return 0
	case DrawerWork:
		return 1
	case DrawerPrivate:
		return 2
	case DrawerVault:
		return 3
	}
	return -1
}

type SensitivityInput struct {
	Connector, Title, Text, Kind string
	Thresholds                   DrawerThresholds
}

// Audit receipts contain generated UUIDs and fractional timestamps. Their
// numeric segments would otherwise look like phone or card numbers.
var receiptMetadata = regexp.MustCompile(`(?i)"(?:[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}|[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.+-]+Z?)"`)

var vaultPattern = regexp.MustCompile(`(?i)(\bvault\b|api[-_ ]?key|private[-_ ]?key|client[-_ ]?secret|access[-_ ]?token|bearer\s+\S+|password|passphrase|passwd|seed[-_ ]?phrase|recovery[-_ ]?phrase|mnemonic phrase|bank account|account (number|no\.)|routing number|iban|credit card|debit card|card number|\bssn\b|social security|passport|\bid (number|no\.)|national id|tax (file|id)|\btfn\b|\bid[-_ ]?(no|number)\b|\bpcas_mcp_[a-z0-9_-]{12,}|diagnos(is|ed|es)|intimate secret|私密|绝密|保险库|密码|密钥|助记词|银行卡|银行账号|身份证|护照|税号|诊断|确诊|隐私秘密|\b(sk-[a-z0-9_-]{10,}|gh[pousr]_[a-z0-9]{12,}|AKIA[A-Z0-9]{16})|\b\d{3}-\d{2}-\d{4}\b|\b(?:\d[ -]?){12,18}\d[xX]?\b)`)
var privatePattern = regexp.MustCompile(`(?i)(\b(dm|direct message|private|personal|family|mom|dad|daughter|son|partner|relationship|health|salary|payroll|mortgage|rent|spouse|wife|husband|children|medical|finance|financial|phone|mobile)\b|home address|bank statement|\b\d+ .{1,45} (street|road|avenue|lane)\b|私聊|家人|家庭|感情|健康|工资|薪资|住址|手机|电话|账单|财务|\b[\w.+-]+@[\w.-]+\.\w+|(?:\+?\d[ ().-]?){9,12}\d)`)
var workPattern = regexp.MustCompile(`(?i)(\b(work|engineering|code|project|task|meeting|internal|confidential|sprint|office)\b|工作|项目|任务|会议|代码|内部)`)
var publicPattern = regexp.MustCompile(`(?i)(\b(public (article|web|docs?|documentation)|open (docs?|documentation)|bookmark)\b|公开文章|公开文档|书签)`)

// Explicit secrets always win. Custom thresholds can tighten the decision,
// but cannot declassify a secret or personal data.
func ScoreSensitivity(in SensitivityInput) (score float64, drawer string, reason string) {
	text := in.Title + "\n" + in.Text
	if in.Connector == "actions" {
		text = receiptMetadata.ReplaceAllString(text, "")
	}
	switch {
	case vaultPattern.MatchString(text):
		return .96, DrawerVault, "secret"
	case privatePattern.MatchString(text):
		score, reason = .72, "personal"
	case workPattern.MatchString(text):
		score, reason = .4, "workspace"
	case publicPattern.MatchString(text) || in.Kind == "bookmark":
		score, reason = .1, "published"
	default:
		switch strings.ToLower(strings.TrimSpace(in.Connector)) {
		case "gmail", "google_gmail", "email", "email-import", "wechat", "telegram", "whatsapp", "sms", "dm":
			score, reason = .65, "personal_channel"
		case "public", "bookmark", "bookmarks", "web", "rss", "open_docs":
			score, reason = .1, "published"
		default:
			score, reason = .25, "workspace_default"
		}
	}
	return score, in.Thresholds.DrawerForScore(score), reason
}
func (t DrawerThresholds) DrawerForScore(score float64) (drawer string) {
	if !t.valid() {
		t = DefaultDrawerThresholds()
	}
	switch {
	case score >= t.VaultMin || score >= .85:
		drawer = DrawerVault
	case score >= t.PrivateMin || score >= .55:
		drawer = DrawerPrivate
	case score >= t.WorkMin || score >= .2:
		drawer = DrawerWork
	default:
		drawer = DrawerPublic
	}
	return
}

func AllowedDrawersForTrustTier(tier string, allowTrustedCloudSensitive bool) []string {
	d := []string{DrawerPublic, DrawerWork}
	if tier == "local" {
		return append(d, DrawerPrivate, DrawerVault)
	}
	if tier == "trusted_cloud" && allowTrustedCloudSensitive {
		return append(d, DrawerPrivate)
	}
	return d
}
