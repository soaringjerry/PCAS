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
	inDaysRe       = regexp.MustCompile(`(?i)(?:due\s+in|in)\s+(\d{1,2})\s+days?|(\d{1,2})\s*天[后内]?(?:截止|提交|交)`)
	wordCountRe    = regexp.MustCompile(`(?i)(\d{3,5})\s*(?:words?|字)`)
	assignmentWord = regexp.MustCompile(`(?i)(assignment|homework|essay|project|report|lab\s+\d+|coursework|submission|deadline|due\b|作业|论文|实验报告|课程项目|提交截止|大作业)`)
)

// AnalyzeEmailForStudio inspects a parsed email to determine whether it announces an
// assignment or structured deliverable that warrants a dedicated Workspace/Lab.
func AnalyzeEmailForStudio(em ParsedEmail, now time.Time) StudioProposal {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	combined := em.Subject + "\n" + em.BodyText
	out := StudioProposal{
		Materials: append([]string{}, em.Attachments...),
		Checklist: []string{},
	}

	if !assignmentWord.MatchString(combined) {
		out.Reason = "未检测到明显的作业、课程项目或明确截止交付信号。"
		return out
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
