package memorypolicy

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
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

var vaultPattern = regexp.MustCompile(`(?i)` +
	`\[vault\]|#vault\b|strictly confidential|intimate secret|seed[-_ ]?phrase|recovery[-_ ]?phrase|mnemonic phrase|绝密|隐私秘密|助记词` +
	`|-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----` +
	`|\b(?:sk-[a-z0-9_-]{10,}|gh[pousr]_[a-z0-9]{12,}|AKIA[A-Z0-9]{16}|pcas_mcp_[a-z0-9_-]{12,}|AIza[0-9A-Za-z_-]{20,}|xox[baprs]-[0-9A-Za-z-]{10,})\b` +
	`|\bbearer\s+[a-z0-9._~+/-]{16,}\b` +
	`|\b(?:(?:medical|clinical)\s+diagnos(?:is|es)|diagnosed\s+with)\b|医学诊断|病理诊断|诊断报告|诊断书|确诊`)

// Standard automated legal footers on corporate/carrier emails routinely include
// "This email ... is strictly confidential". Downgrade only that boilerplate
// phrase on email connectors so real secrets in the same message still lock.
var emailConfidentialityDisclaimer = regexp.MustCompile(`(?i)(?:` +
	`(?:this (?:e-?mail|message|communication|transmission|correspondence|notice)|(?:the )?(?:information(?: contained)?|contents?) (?:in|of) this (?:e-?mail|message|communication|transmission))` +
	`[^.\n]{0,180}\bstrictly confidential\b` +
	`|\bstrictly confidential\b[^.\n]{0,180}(?:intended (?:solely|only) for|privileged|recipient|unauthori[sz]ed|prohibited)` +
	`)`)
var strictlyConfidentialWord = regexp.MustCompile(`(?i)\bstrictly confidential\b`)

func stripEmailConfidentialityDisclaimer(connector, text string) string {
	switch strings.ToLower(strings.TrimSpace(connector)) {
	case "gmail", "google_gmail", "email", "email-import":
	default:
		return text
	}
	return emailConfidentialityDisclaimer.ReplaceAllStringFunc(text, func(span string) string {
		return strictlyConfidentialWord.ReplaceAllString(span, "confidential")
	})
}

var credentialAssignment = regexp.MustCompile(`(?i)(?:\b(?:password|passphrase|passwd|api[-_ ]?key|private[-_ ]?key|client[-_ ]?secret|access[-_ ]?token|secret[-_ ]?key)\b|密码|密钥|口令)` +
	`[ \t]*([:=：是为]|\bis\b)[ \t]*([^\s"'\x60,;，；。！？()（）]{4,})`)
var credentialPlaceholder = regexp.MustCompile(`(?i)^(?:required|reset|forgot|none|empty|hidden|redacted|click|here|link|n/a|[*•x.\-]+)$`)
var credentialProse = regexp.MustCompile(`(?i)^(?:incorrect|invalid|expired|wrong|changed|updated|missing|needed|protected|encrypted|strong|weak|case-sensitive|too|not|already|now|still|set|the|your|this|that|必需|必填|错误|无效|过期|已重置|已修改|不能为空|至少|需要|包含)$`)

func hasCredentialValue(text string) bool {
	for _, match := range credentialAssignment.FindAllStringSubmatch(text, -1) {
		value := strings.TrimRight(match[2], ".!?")
		if credentialPlaceholder.MatchString(match[2]) || credentialPlaceholder.MatchString(value) {
			continue
		}
		if !strings.Contains(":=：", match[1]) && credentialProse.MatchString(value) {
			continue
		}
		return true
	}
	return false
}

var sensitiveNumber = regexp.MustCompile(`\b(?:\d{3}-\d{2}-\d{4}|[1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx])\b`)
var labeledID = regexp.MustCompile(`(?i)(?:\b(?:(?:bank account|credit card|debit card|social security|passport|national id|tax file)(?: (?:number|no))?|account number|account no|routing number|iban|card number|ssn|tfn|id number|id no)\b\.?` +
	`|(?:银行卡|银行账号|身份证|护照|税号)号?)` +
	`([ \t]*[:#：号是为]?[ \t]*)([a-z]*-?\d[a-z0-9-]*(?:[ \t]+\d[a-z0-9-]*)*)`)

func hasLabeledSensitiveID(text string) bool {
	for _, match := range labeledID.FindAllStringSubmatch(text, -1) {
		if utf8.RuneCountInString(match[1]) > 12 {
			continue
		}
		digits := 0
		for _, r := range match[2] {
			if r >= '0' && r <= '9' {
				digits++
				if digits >= 4 {
					return true
				}
			}
		}
	}
	return false
}

var privatePattern = regexp.MustCompile(`(?i)(\b(dm|direct message|private|personal|family|mom|dad|daughter|son|partner|relationship|health|salary|payroll|mortgage|rent|spouse|wife|husband|children|medical|finance|financial|phone|mobile|password|passphrase|credit card|debit card|bank account|passport)\b|密码|银行卡|银行账号|身份证|护照|税号|私密|home address|bank statement|\b\d+ .{1,45} (street|road|avenue|lane)\b|私聊|家人|家庭|感情|健康|工资|薪资|住址|手机|电话|账单|财务|\b[\w.+-]+@[\w.-]+\.\w+|(?:\+?\d[ ().-]?){9,12}\d)`)
var workPattern = regexp.MustCompile(`(?i)(\b(work|engineering|code|project|task|meeting|internal|confidential|sprint|office)\b|工作|项目|任务|会议|代码|内部)`)
var publicPattern = regexp.MustCompile(`(?i)(\b(public (article|web|docs?|documentation)|open (docs?|documentation)|bookmark)\b|公开文章|公开文档|书签)`)

var numberMetadata = regexp.MustCompile(`(?i)https?://\S+|[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}`)
var cardRun = regexp.MustCompile(`\d(?:[ -]?\d){12,}`)

func hasPaymentCardNumber(text string) bool {
	// Match the entire run before checking length so a long ID cannot
	// yield a valid prefix or suffix.
	for _, span := range cardRun.FindAllStringIndex(text, -1) {
		before, _ := utf8.DecodeLastRuneInString(text[:span[0]])
		after, _ := utf8.DecodeRuneInString(text[span[1]:])
		if unicode.IsLetter(before) || unicode.IsNumber(before) || before == '_' ||
			unicode.IsLetter(after) || unicode.IsNumber(after) || after == '_' {
			continue
		}
		run := text[span[0]:span[1]]
		const maxCardDigits = 19
		if len(run) > 2*maxCardDigits-1 {
			continue
		}
		digits := strings.ReplaceAll(strings.ReplaceAll(run, " ", ""), "-", "")
		if len(digits) > maxCardDigits {
			continue
		}
		two, four := digits[:2], digits[:4]
		knownIssuer := digits[0] == '4' ||
			(two >= "51" && two <= "55") || (four >= "2221" && four <= "2720") ||
			two == "34" || two == "37" ||
			four == "6011" || two == "62" || two == "65" ||
			(four >= "3528" && four <= "3589")
		if !knownIssuer {
			continue
		}
		// Luhn doubles alternate digits starting immediately left of the check digit.
		sum := 0
		for i := len(digits) - 1; i >= 0; i-- {
			d := int(digits[i] - '0')
			if (len(digits)-i)%2 == 0 {
				d *= 2
				if d > 9 {
					d -= 9
				}
			}
			sum += d
		}
		if sum%10 == 0 {
			return true
		}
	}
	return false
}

// Explicit secrets always win. Custom thresholds can tighten the decision,
// but cannot declassify a secret or personal data.
func ScoreSensitivity(in SensitivityInput) (score float64, drawer string, reason string) {
	text := in.Title + "\n" + in.Text
	if in.Connector == "actions" {
		text = receiptMetadata.ReplaceAllString(text, "")
	}
	// Keep URL and UUID digits out of all number checks. A line break
	// prevents a label on one side from matching a value on the other.
	numbers := numberMetadata.ReplaceAllString(text, "\n")
	vaultText := stripEmailConfidentialityDisclaimer(in.Connector, text)
	switch {
	case vaultPattern.MatchString(vaultText) || hasCredentialValue(text) ||
		sensitiveNumber.MatchString(numbers) || hasLabeledSensitiveID(numbers) || hasPaymentCardNumber(numbers):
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

func AllowedDrawersForTrustTier(tier string, _ bool) []string {
	switch tier {
	case "local":
		return []string{DrawerPublic, DrawerWork, DrawerPrivate, DrawerVault}
	case "trusted_cloud":
		return []string{DrawerPublic, DrawerWork, DrawerPrivate}
	default:
		return []string{DrawerPublic, DrawerWork}
	}
}
