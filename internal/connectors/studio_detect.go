package connectors

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// StudioProposal is the deterministic assignment/project workspace proposal derived from
// a school or work email without requiring an extra LLM round-trip.
type StudioProposal struct {
	Detected       bool     `json:"detected"`
	Kind           string   `json:"kind"` // assignment, project, review
	ProjectTitle   string   `json:"projectTitle"`
	TaskTitle      string   `json:"taskTitle"`
	Goal           string   `json:"goal"`
	DueAt          string   `json:"dueAt,omitempty"`
	StartDate      string   `json:"startDate,omitempty"`
	EstimatedHours float64  `json:"estimatedHours,omitempty"`
	EffortReason   string   `json:"effortReason,omitempty"`
	Materials      []string `json:"materials"`
	Checklist      []string `json:"checklist"`
	Reason         string   `json:"reason"`
}

var (
	courseCodeRe   = regexp.MustCompile(`\b([A-Z]{2,5}\s?\d{3,4}[A-Z]?)\b`)
	isoDateRe      = regexp.MustCompile(`\b(20\d{2})[-/.](\d{1,2})[-/.](\d{1,2})\b`)
	cnDateRe       = regexp.MustCompile(`(\d{1,2})\s*月\s*(\d{1,2})\s*[日号]`)
	inDaysRe       = regexp.MustCompile(`(?i)(?:due\s+in|in|within)\s+(\d{1,2})\s+days?|(\d{1,2})\s*天[后内]?(?:截止|提交|交)`)
	wordCountRe    = regexp.MustCompile(`(?i)(\d{3,5})\s*(?:words?|字)`)
	strongAcademic = regexp.MustCompile(`(?i)(assignment|homework|essay|lab\s+\d+|coursework|problem\s+set|capstone|dissertation|thesis|作业|大作业|实验报告|课程论文|课程项目|开题报告|毕业论文)`)
	contextWork    = regexp.MustCompile(`(?i)(\bproject\b|\breport\b|\bsubmission\b|\bdeadline\b|\bdeliverable\b|\bdue\b|论文|提交截止|方案交付|项目汇报)`)
	actionCueRe    = regexp.MustCompile(`(?i)(submit|rubric|grade|grading|marks|requirements?|syllabus|milestone|draft|提交|评分标准|截止|要求|初稿|答辩|汇报)`)
	noiseSenderRe  = regexp.MustCompile(`(?i)(notifications@github\.com|noreply@github\.com|newsletter@|marketing@|promotions?@|billing@|receipts?@|digest@|mailer-daemon@|no-reply@accounts\.google\.com|updates@linkedin\.com)`)
	noiseContentRe = regexp.MustCompile(`(?i)(unsubscribe|manage\s+preferences|view\s+in\s+browser|weekly\s+digest|daily\s+digest|order\s+confirmation|payment\s+received|credit\s+card\s+statement|invoice\s+#?\d+|amount\s+due|billing\s+statement|shipping\s+confirmation|tracking\s+number|verification\s+code|one-time\s+password|security\s+alert|退订|取消订阅|账单明细|还款日|发票抬头|验证码|物流单号|包裹已发出)`)
)

// FormatAssignmentSuggestionTitle formats an owner-readable Chinese suggestion title
// for an email assignment proposal (kept in domain package so storage stays sentence-free).
func FormatAssignmentSuggestionTitle(channel string, proposal StudioProposal) string {
	startHint := ""
	if proposal.StartDate != "" {
		startHint = fmt.Sprintf("，建议最晚 %s 开始", proposal.StartDate)
	}
	return fmt.Sprintf("%s 发现作业/项目邮件《%s》%s", channel, proposal.ProjectTitle, startHint)
}

// AnalyzeEmailForStudio inspects a parsed email to determine whether it announces an
// assignment or structured deliverable that warrants a dedicated Workspace/Lab.
func AnalyzeEmailForStudio(em ParsedEmail, now time.Time) StudioProposal {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if HistoricalEmail(em.Date, now) {
		// Extraction still records dates. Do not revive old assignments here.
		return StudioProposal{}
	}
	combined := em.Subject + "\n" + em.BodyText
	out := StudioProposal{
		Materials: append([]string{}, em.Attachments...),
		Checklist: []string{},
	}

	hasStrong := strongAcademic.MatchString(combined)
	hasCourse := courseCodeRe.MatchString(combined)

	// Reject obvious newsletters, receipts, invoices, GitHub notifications, and security alerts
	// unless an explicit academic course code + assignment keyword is present.
	if !hasStrong || !hasCourse {
		if noiseSenderRe.MatchString(em.From) {
			out.Reason = "识别为系统通知或自动化推送邮件，已跳过自动建工作室。"
			return out
		}
		if noiseContentRe.MatchString(combined) && !hasStrong {
			out.Reason = "识别为账单、订阅简报或事务通知邮件，已跳过自动建工作室。"
			return out
		}
	}

	// Determine whether the email represents a real deliverable / assignment.
	if !hasStrong {
		if !contextWork.MatchString(combined) {
			out.Reason = "未检测到明显的作业、课程项目或明确截止交付信号。"
			return out
		}
		// Contextual words ("project", "report", "due") require corroborating signals
		// (course code, explicit deadline, word count, action cue, or attached spec).
		hasDeadlineSignal := isoDateRe.MatchString(combined) || cnDateRe.MatchString(combined) || inDaysRe.MatchString(combined)
		hasActionCue := actionCueRe.MatchString(combined) || wordCountRe.MatchString(combined)
		if !hasCourse && !(hasDeadlineSignal && (hasActionCue || len(em.Attachments) > 0)) {
			out.Reason = "仅包含通用关键词但缺少明确交付要求或截止时间，已避免误报。"
			return out
		}
	}

	out.Detected = true
	out.Kind = "assignment"

	// Derive a crisp studio title: prefer course code + cleaned subject.
	course := ""
	if m := courseCodeRe.FindStringSubmatch(em.Subject); len(m) == 2 {
		course = strings.ReplaceAll(m[1], " ", "")
	} else if m := courseCodeRe.FindStringSubmatch(em.BodyText); len(m) == 2 {
		course = strings.ReplaceAll(m[1], " ", "")
	}
	cleanSubj := strings.TrimSpace(em.Subject)
	for _, prefix := range []string{"Re:", "RE:", "Fwd:", "FWD:", "回复：", "转发："} {
		cleanSubj = strings.TrimSpace(strings.TrimPrefix(cleanSubj, prefix))
	}
	if course != "" && !strings.Contains(strings.ToUpper(cleanSubj), strings.ToUpper(course)) {
		out.ProjectTitle = fmt.Sprintf("%s · %s", course, cleanSubj)
	} else {
		out.ProjectTitle = cleanSubj
	}
	if len([]rune(out.ProjectTitle)) > 64 {
		out.ProjectTitle = string([]rune(out.ProjectTitle)[:64])
	}
	out.TaskTitle = "完成并提交：" + out.ProjectTitle
	out.Goal = fmt.Sprintf("根据邮件《%s》（来自 %s）整理要求与参考资料，按时完成交付。", em.Subject, em.From)

	// Estimate effort hours from word count or deliverable type.
	hours := 4.0
	reason := "按常规作业/交付物估算约 4 小时，建议预留复核缓冲。"
	if m := wordCountRe.FindStringSubmatch(combined); len(m) == 2 {
		if words, err := strconv.Atoi(m[1]); err == nil && words > 0 {
			hours = float64(words) / 400.0
			if hours < 2 {
				hours = 2
			}
			if hours > 24 {
				hours = 24
			}
			hours = float64(int(hours*2+0.5)) / 2
			reason = fmt.Sprintf("检测到约 %d 字写作要求，估算工作量 %.1f 小时。", words, hours)
		}
	} else if strings.Contains(strings.ToLower(combined), "project") || strings.Contains(combined, "大作业") || strings.Contains(combined, "论文") {
		hours = 8.0
		reason = "检测到项目/论文类 deliverables，估算工作量 8 小时。"
	}
	out.EstimatedHours = hours
	out.EffortReason = reason

	// Detect due date (explicit ISO date, Chinese date, or relative "due in N days").
	loc := now.Location()
	if loc == nil {
		loc = time.UTC
	}
	var due time.Time
	if m := isoDateRe.FindStringSubmatch(combined); len(m) == 4 {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		if mo >= 1 && mo <= 12 && d >= 1 && d <= 31 {
			cand := time.Date(y, time.Month(mo), d, 23, 59, 0, 0, loc)
			if cand.Year() == y && cand.Month() == time.Month(mo) && cand.Day() == d {
				due = cand
			}
		}
	} else if m := cnDateRe.FindStringSubmatch(combined); len(m) == 3 {
		mo, _ := strconv.Atoi(m[1])
		d, _ := strconv.Atoi(m[2])
		if mo >= 1 && mo <= 12 && d >= 1 && d <= 31 {
			y := now.Year()
			cand := time.Date(y, time.Month(mo), d, 23, 59, 0, 0, loc)
			if cand.Month() == time.Month(mo) && cand.Day() == d {
				if cand.Before(now.AddDate(0, 0, -3)) {
					cand = cand.AddDate(1, 0, 0)
				}
				due = cand
			}
		}
	} else if m := inDaysRe.FindStringSubmatch(combined); len(m) == 3 {
		ds := m[1]
		if ds == "" {
			ds = m[2]
		}
		if days, err := strconv.Atoi(ds); err == nil && days >= 0 && days <= 90 {
			base := em.Date
			if base.IsZero() {
				base = now
			}
			due = base.AddDate(0, 0, days)
		}
	}

	if !due.IsZero() {
		out.DueAt = due.UTC().Format(time.RFC3339)
		// Lead time: 2 hours per study day + 1 day review buffer.
		leadDays := int(hours/2.0) + 1
		if leadDays < 2 {
			leadDays = 2
		}
		if leadDays > 14 {
			leadDays = 14
		}
		start := due.AddDate(0, 0, -leadDays)
		if start.Before(now) {
			start = now
		}
		out.StartDate = start.In(loc).Format("2006-01-02")
	}

	out.Checklist = []string{
		"通读邮件要求并确认评分标准",
		"归集课程讲义与附件参考资料",
		"完成初稿并留出提交前自查时间",
	}
	if len(out.Materials) > 0 {
		out.Reason = fmt.Sprintf("检测到交付/作业邮件并附带 %d 份资料，已计算工作量与建议开始日期。", len(out.Materials))
	} else {
		out.Reason = "检测到交付/作业邮件，已自动提取主题、截止时间并建议最晚开始日期。"
	}
	return out
}
