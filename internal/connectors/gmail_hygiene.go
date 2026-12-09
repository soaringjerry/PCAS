package connectors

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

var (
	emailRawURLPattern    = regexp.MustCompile(`https?://[^\s<>"'\)\]]+`)
	githubCISubjectRe     = regexp.MustCompile(`^\[([^/\]]+/[^\]]+)\]\s+Run\s+(failed|cancelled|succeeded|skipped):\s+(.+?)\s+-\s+(.+?)(?:\s+\(([0-9a-fA-F]{6,40})\))?\s*$`)
	githubCIJobLineRe     = regexp.MustCompile(`(?im)^\s*[\*\-•]?\s*([A-Za-z0-9_.\-/]+(?:\s*\([^)\n]{1,40}\))?)\s*[:：\-–]?\s*(failed|succeeded|cancelled|skipped|failure|success)\b`)
	githubCICommitInBody  = regexp.MustCompile(`(?i)\bcommit[:\s]+([0-9a-f]{7,40})\b`)
	githubCIRunIDInBody   = regexp.MustCompile(`/actions/runs/([0-9]{5,})`)
	socialBroadcastSender = []string{
		"updates-noreply@linkedin.com",
		"jobalerts-noreply@linkedin.com",
		"newsletters-noreply@linkedin.com",
		"editors-noreply@linkedin.com",
		"notifications-noreply@linkedin.com",
		"hit-reply@linkedin.com",
		"invitations@linkedin.com",
		"groups-noreply@linkedin.com",
		"digest-noreply@quora.com",
		"notify@twitter.com",
		"info@x.com",
		"no-reply@duolingo.com",
	}
)

// CleanEmailBodyURLs folds oversized tracking and OAuth callback URLs inside
// synced email bodies so high-entropy query strings never pollute canonical
// email sources or downstream model context.
func CleanEmailBodyURLs(text string) string {
	if !strings.Contains(text, "http://") && !strings.Contains(text, "https://") {
		return text
	}
	return emailRawURLPattern.ReplaceAllStringFunc(text, func(raw string) string {
		trimmed := strings.TrimRight(raw, ".,;:!?。，；：！？")
		suffix := raw[len(trimmed):]
		if len(trimmed) <= 160 && !isNoisyEmailQueryURL(trimmed) {
			return raw
		}
		u, err := url.Parse(trimmed)
		if err != nil || u.Host == "" {
			if len(trimmed) <= 160 {
				return raw
			}
			return trimmed[:80] + "…[链接已折叠]" + suffix
		}
		path := u.Path
		if len(path) > 48 {
			path = path[:48] + "…"
		}
		return u.Scheme + "://" + u.Host + path + "…[链接已折叠]" + suffix
	})
}

func isNoisyEmailQueryURL(raw string) bool {
	idx := strings.IndexByte(raw, '?')
	if idx < 0 || len(raw)-idx < 60 {
		return false
	}
	q := strings.ToLower(raw[idx+1:])
	for _, marker := range []string{"code=", "state=", "access_token=", "token=", "utm_", "lipi=", "midtoken=", "midsig=", "trk=", "trkemail=", "x-amz-signature="} {
		if strings.Contains(q, marker) {
			return true
		}
	}
	return false
}

// IsAutomatedSocialNoise identifies bulk third-party social network feed/digest
// emails (such as LinkedIn feed updates, stranger celebrations, or Duolingo
// friend streak nudges) that contain no direct personal interaction with the
// owner. Direct messages, receipts, bills, academic/work emails, and CI alerts
// return false.
func IsAutomatedSocialNoise(from, subject, autoSubmitted, precedence, listID string) bool {
	lowFrom := strings.ToLower(strings.TrimSpace(from))
	lowSub := strings.ToLower(strings.TrimSpace(subject))
	for _, sender := range socialBroadcastSender {
		if strings.Contains(lowFrom, sender) {
			return true
		}
	}
	// LinkedIn messages-noreply is only noise when it's an automated digest/feed
	// notification rather than a real direct reply.
	if strings.Contains(lowFrom, "linkedin.com") {
		isBulk := strings.EqualFold(strings.TrimSpace(precedence), "bulk") ||
			strings.EqualFold(strings.TrimSpace(precedence), "list") ||
			strings.HasPrefix(strings.ToLower(strings.TrimSpace(autoSubmitted)), "auto-") ||
			strings.TrimSpace(listID) != ""
		if isBulk {
			for _, kw := range []string{"shared a post", "posted", "celebrate", "congratulate", "work anniversary", "new role", "people you may know", "appeared in", "viewed your profile", "jobs for you", "job alert", "trending", "分享了动态", "发布了", "祝贺", "工作周年", "新职位", "可能认识的人", "推荐职位"} {
				if strings.Contains(lowSub, kw) {
					return true
				}
			}
		}
	}
	return false
}

type ciEmailKey struct {
	repo     string
	workflow string
	runKey   string
}

type parsedCIRun struct {
	key     ciEmailKey
	outcome string // failed | cancelled | succeeded | skipped
	branch  string
	commit  string
	jobs    []string
}

func parseGitHubCIEmail(em ParsedEmail) (parsedCIRun, bool) {
	lowFrom := strings.ToLower(em.From)
	if !strings.Contains(lowFrom, "notifications@github.com") {
		return parsedCIRun{}, false
	}
	m := githubCISubjectRe.FindStringSubmatch(strings.TrimSpace(em.Subject))
	if m == nil {
		return parsedCIRun{}, false
	}
	repo := strings.TrimSpace(m[1])
	outcome := strings.ToLower(strings.TrimSpace(m[2]))
	workflow := strings.TrimSpace(m[3])
	branch := strings.TrimSpace(m[4])
	commit := strings.TrimSpace(m[5])
	if commit == "" {
		if cm := githubCICommitInBody.FindStringSubmatch(em.BodyText); cm != nil {
			commit = cm[1]
		}
	}
	runKey := ""
	if rm := githubCIRunIDInBody.FindStringSubmatch(em.BodyText); rm != nil {
		runKey = "run:" + rm[1]
	} else if commit != "" {
		short := commit
		if len(short) > 7 {
			short = short[:7]
		}
		runKey = "commit:" + strings.ToLower(short)
	} else {
		runKey = "day:" + branch + ":" + em.Date.UTC().Format("2006-01-02")
	}
	jobs := extractCIJobs(em.BodyText)
	return parsedCIRun{
		key:     ciEmailKey{repo: repo, workflow: workflow, runKey: runKey},
		outcome: outcome,
		branch:  branch,
		commit:  commit,
		jobs:    jobs,
	}, true
}

func extractCIJobs(body string) []string {
	matches := githubCIJobLineRe.FindAllStringSubmatch(body, 20)
	if len(matches) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		job := strings.TrimSpace(m[1])
		state := strings.ToLower(strings.TrimSpace(m[2]))
		if job == "" {
			continue
		}
		entry := job + "=" + state
		if !seen[entry] {
			seen[entry] = true
			out = append(out, entry)
		}
	}
	return out
}

// FoldCIMachineEmails aggregates high-frequency GitHub Actions CI notification
// emails belonging to the same workflow run/commit within a fetch batch into
// one concise summary record, preventing matrix fan-out (e.g. 16 postgres shard
// alerts) from flooding canonical memory extraction. Returns the compacted
// emails, records, and number of folded duplicate alerts.
type ciGroup struct {
	firstIdx int
	key      ciEmailKey
	branch   string
	commit   string
	indices  []int
	outcomes map[string]int
	failed   []string
	other    []string
}

func FoldCIMachineEmails(emails []ParsedEmail, records []Record) ([]ParsedEmail, []Record, int) {
	if len(emails) != len(records) || len(emails) == 0 {
		return emails, records, 0
	}
	groups := map[ciEmailKey]*ciGroup{}
	ciIndex := make([]bool, len(emails))
	for i, em := range emails {
		ci, ok := parseGitHubCIEmail(em)
		if !ok {
			continue
		}
		ciIndex[i] = true
		g, exists := groups[ci.key]
		if !exists {
			g = &ciGroup{
				firstIdx: i,
				key:      ci.key,
				branch:   ci.branch,
				commit:   ci.commit,
				outcomes: map[string]int{},
			}
			groups[ci.key] = g
		}
		if g.commit == "" && ci.commit != "" {
			g.commit = ci.commit
		}
		g.indices = append(g.indices, i)
		g.outcomes[ci.outcome]++
		for _, job := range ci.jobs {
			if strings.HasSuffix(job, "=failed") || strings.HasSuffix(job, "=failure") {
				g.failed = append(g.failed, strings.SplitN(job, "=", 2)[0])
			} else {
				g.other = append(g.other, job)
			}
		}
	}
	if len(groups) == 0 {
		return emails, records, 0
	}

	outEmails := make([]ParsedEmail, 0, len(emails))
	outRecords := make([]Record, 0, len(records))
	folded := 0
	emittedGroup := map[ciEmailKey]bool{}

	for i := range emails {
		if !ciIndex[i] {
			outEmails = append(outEmails, emails[i])
			outRecords = append(outRecords, records[i])
			continue
		}
		ci, _ := parseGitHubCIEmail(emails[i])
		g := groups[ci.key]
		if emittedGroup[ci.key] {
			folded++
			continue
		}
		emittedGroup[ci.key] = true
		// Keep single non-matrix CI emails intact if there is only 1 email and <= 2 job lines.
		if len(g.indices) == 1 && len(g.failed)+len(g.other) <= 2 {
			outEmails = append(outEmails, emails[i])
			outRecords = append(outRecords, records[i])
			continue
		}
		em, rec := buildFoldedCIRecord(g, emails, records)
		outEmails = append(outEmails, em)
		outRecords = append(outRecords, rec)
	}
	return outEmails, outRecords, folded
}

func buildFoldedCIRecord(g *ciGroup, emails []ParsedEmail, records []Record) (ParsedEmail, Record) {
	latestIdx := g.indices[0]
	for _, idx := range g.indices[1:] {
		if emails[idx].Date.After(emails[latestIdx].Date) {
			latestIdx = idx
		}
	}
	baseEmail := emails[latestIdx]
	baseRec := records[latestIdx]

	uniqueSorted := func(in []string, limit int) []string {
		seen := map[string]bool{}
		out := make([]string, 0, len(in))
		for _, s := range in {
			if s != "" && !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
		sort.Strings(out)
		if limit > 0 && len(out) > limit {
			out = append(out[:limit], fmt.Sprintf("等共%d项", len(out)))
		}
		return out
	}

	shortCommit := g.commit
	if len(shortCommit) > 7 {
		shortCommit = shortCommit[:7]
	}
	refLabel := g.branch
	if shortCommit != "" {
		if refLabel != "" {
			refLabel += " @ " + shortCommit
		} else {
			refLabel = shortCommit
		}
	}
	title := fmt.Sprintf("[%s] CI 摘要：%s（%s）", g.key.repo, g.key.workflow, refLabel)

	var summary strings.Builder
	fmt.Fprintf(&summary, "主题：%s\n发件人：%s\n时间：%s\n\n", title, baseEmail.From, baseEmail.Date.UTC().Format("2006-01-02T15:04:05Z"))
	fmt.Fprintf(&summary, "GitHub Actions 运行聚合摘要（仓库 %s，工作流 %s，分支/提交 %s）：共折叠 %d 封 CI 通知",
		g.key.repo, g.key.workflow, refLabel, len(g.indices))
	parts := []string{}
	if n := g.outcomes["failed"]; n > 0 {
		parts = append(parts, fmt.Sprintf("失败 %d", n))
	}
	if n := g.outcomes["cancelled"]; n > 0 {
		parts = append(parts, fmt.Sprintf("取消 %d", n))
	}
	if n := g.outcomes["succeeded"]; n > 0 {
		parts = append(parts, fmt.Sprintf("成功 %d", n))
	}
	if n := g.outcomes["skipped"]; n > 0 {
		parts = append(parts, fmt.Sprintf("跳过 %d", n))
	}
	if len(parts) > 0 {
		summary.WriteString("（" + strings.Join(parts, "，") + "）")
	}
	summary.WriteString("。\n")
	if failedJobs := uniqueSorted(g.failed, 12); len(failedJobs) > 0 {
		fmt.Fprintf(&summary, "失败子任务：%s。\n", strings.Join(failedJobs, "、"))
	}

	h := sha256.Sum256([]byte(g.key.repo + "\x00" + g.key.workflow + "\x00" + g.key.runKey))
	foldedID := "gmail-ci:" + hex.EncodeToString(h[:8])

	outEmail := baseEmail
	outEmail.Subject = title
	outEmail.BodyText = summary.String()

	outRec := baseRec
	outRec.ID = foldedID
	outRec.Title = title
	outRec.Text = summary.String()
	outRec.EpisodeTitle = title
	return outEmail, outRec
}
