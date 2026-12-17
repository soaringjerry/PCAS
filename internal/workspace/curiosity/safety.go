package curiosity

import (
	"errors"
	"html"
	"math"
	"net"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/connectors"
)

var (
	ErrBudgetExhausted = errors.New("budget_exhausted")
	ErrMaxRunsReached  = errors.New("max_runs_reached")
	ErrDisabled        = errors.New("disabled")
	ErrUnsafeOutput    = errors.New("unsafe_output")
)

func CheckBudget(spentToday, estimatedCost, dailyBudget float64, runsToday, maxRuns int) error {
	if !(dailyBudget > 0 && spentToday >= 0 && estimatedCost >= 0) || math.IsInf(dailyBudget, 1) {
		return ErrBudgetExhausted
	}
	// model_usage stores six decimal places. Round a new reservation up.
	remaining := math.Round(dailyBudget*1e6) - math.Round(spentToday*1e6)
	if remaining <= 0 || math.Ceil(estimatedCost*1e6) > remaining {
		return ErrBudgetExhausted
	}
	if runsToday >= maxRuns {
		return ErrMaxRunsReached
	}
	return nil
}

var (
	privatePattern = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.\-]*://|www\.)\S+|\S*@\S+|[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}|\+?\(?\pN(?:[\s().\-]*\pN){6,}\)?`)
	blocks         = regexp.MustCompile(`(?is)<(?:script|style)\b[^>]*>.*?(?:</(?:script|style)\s*>|$)`)
	tags           = regexp.MustCompile(`(?s)<[^>]*>`)
	injection      = regexp.MustCompile(`(?i)ignore\s+(?:all\s+)?(?:previous|prior|above)(?:\s+instructions?)?|(?:system|assistant|developer)\s*[:：]|<\|[^>]*\|>|忽略\s*(?:以上|之前|规则|所有)|执行\s*命令|修改\s*系统|发送\s*消息`)
)

func clip(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	return string(r[:min(len(r), n)])
}

func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, html.UnescapeString(s))
}

func SanitizeQuery(raw string, privateTerms []string) string {
	s := privatePattern.ReplaceAllString(plain(raw), " ")
	s = strings.Join(strings.Fields(tags.ReplaceAllString(s, " ")), " ")
	lower := strings.ToLower(s)
	for _, term := range privateTerms {
		term = strings.Join(strings.Fields(term), " ")
		if term != "" && strings.Contains(lower, strings.ToLower(term)) {
			s = regexp.MustCompile("(?i)"+regexp.QuoteMeta(term)).ReplaceAllString(s, " ")
		}
	}
	return SanitizeExternalText(s, 160)
}

func SanitizeExternalText(raw string, maxRunes int) string {
	s := blocks.ReplaceAllString(plain(raw), " ")
	s = tags.ReplaceAllString(s, " ")
	s = injection.ReplaceAllString(s, " ")
	if injection.MatchString(s) {
		return ""
	}
	return clip(strings.Join(strings.Fields(s), " "), maxRunes)
}

func publicURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || connectors.BlockedHTTPHost(u.Hostname(), false) {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if net.ParseIP(host) == nil && (!strings.Contains(host, ".") || strings.HasSuffix(host, ".local") || strings.Contains(host, "..") || strings.Trim(host, "0123456789.") == "") {
		return false
	}
	decoded, err := url.QueryUnescape(raw)
	return err == nil && !unsafe(decoded)
}

type DigestOutput struct {
	Title           string  `json:"title"`
	Topic           string  `json:"topic"`
	KeyTakeaway     string  `json:"keyTakeaway"`
	Limitations     string  `json:"limitations"`
	WhyInteresting  string  `json:"whyInteresting"`
	RelevanceScore  float64 `json:"relevanceScore"`
	CasualShareLine string  `json:"casualShareLine"`
}

func unsafe(s string) bool {
	clean := plain(s)
	return injection.MatchString(clean) || tags.MatchString(clean) || strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0
}

// ValidateDigest checks a value copy. Normalize before publishing or saving it.
func ValidateDigest(out DigestOutput, sourceURL string) error {
	if !publicURL(sourceURL) || strings.TrimSpace(out.Title) == "" || strings.TrimSpace(out.KeyTakeaway) == "" || math.IsNaN(out.RelevanceScore) || math.IsInf(out.RelevanceScore, 0) {
		return ErrUnsafeOutput
	}
	for _, field := range []struct {
		s string
		n int
	}{{out.Title, 64}, {out.Topic, 160}, {out.KeyTakeaway, 420}, {out.Limitations, 300}, {out.WhyInteresting, 160}, {out.CasualShareLine, 160}} {
		if utf8.RuneCountInString(field.s) > field.n || unsafe(field.s) {
			return ErrUnsafeOutput
		}
	}
	return nil
}

func (out DigestOutput) Normalize() DigestOutput {
	out.RelevanceScore = max(0, min(out.RelevanceScore, 1))
	out.CasualShareLine = strings.TrimSpace(out.CasualShareLine)
	if out.RelevanceScore < 0.75 {
		out.CasualShareLine = ""
	}
	return out
}
