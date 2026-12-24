package teamtools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func (s *Session) execButlerCheckSchedule(ctx context.Context, rawArgs json.RawMessage) (string, ai.ToolTrace) {
	var args struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	now := time.Now().In(s.cfg.Location)
	from := strings.TrimSpace(args.From)
	if from == "" {
		from = now.Format("2006-01-02")
	}
	to := strings.TrimSpace(args.To)
	if to == "" {
		to = now.AddDate(0, 0, 7).Format("2006-01-02")
	}
	trace := ai.ToolTrace{Role: "butler", Tool: "butler_check_schedule", Query: from + ".." + to}
	sched, err := s.cfg.Deps.Store.ListScheduleWindow(ctx, s.cfg.Scope, workspace.ScheduleQuery{From: from, To: to})
	if err != nil {
		s.failTrace(ctx, &trace, "read_failed", err)
		return marshalToolJSON(map[string]any{"error": "读取日程与冲突信息失败"}), trace
	}
	dayCount := 0
	for _, d := range sched.Days {
		dayCount += len(d.Items)
	}
	trace.Count = dayCount + len(sched.CalendarEvents)
	trace.Summary = fmt.Sprintf("核对了 %s 至 %s 日程（%d 项，%d 个冲突）", from, to, trace.Count, len(sched.Conflicts))
	return marshalToolJSON(map[string]any{
		"from":           sched.From,
		"to":             sched.To,
		"timezone":       sched.Timezone,
		"days":           sched.Days,
		"overdue":        sched.Overdue,
		"unclear":        sched.Unclear,
		"calendarEvents": sched.CalendarEvents,
		"conflicts":      sched.Conflicts,
	}), trace
}

// usageAt uses owner-local midnights even when daylight saving time changes.
func (s *Session) usageAt(ctx context.Context, now time.Time) (ModelUsageOverview, error) {
	local := now.In(s.cfg.Location)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, s.cfg.Location)
	return s.cfg.Deps.Store.ModelUsageOverview(ctx, s.cfg.Scope, today.AddDate(0, 0, -6), today, local, s.cfg.TurnID)
}

func (s *Session) execButlerCheckContext(ctx context.Context) (string, ai.ToolTrace) {
	trace := ai.ToolTrace{Role: "butler", Tool: "butler_check_context"}
	signals, suggestions, err := s.cfg.Deps.Store.ListSignalsAndSuggestions(ctx, s.cfg.Scope)
	if err != nil {
		s.failTrace(ctx, &trace, "read_failed", err)
		return marshalToolJSON(map[string]any{"error": "读取现场信号与主动建议失败"}), trace
	}
	payload := map[string]any{
		"recentSignals":     signals.Items,
		"activeSuggestions": suggestions,
	}
	if usage, uErr := s.usageAt(ctx, time.Now()); uErr == nil {
		payload["modelUsage"] = usage
	}
	trace.Count = len(signals.Items) + len(suggestions)
	trace.Summary = fmt.Sprintf("查看了 %d 条现场信号、%d 条建议与系统花费概览", len(signals.Items), len(suggestions))
	return marshalToolJSON(payload), trace
}

func (s *Session) execShopkeeperInspect(ctx context.Context, rawArgs json.RawMessage) (string, ai.ToolTrace) {
	var args struct {
		Project string `json:"project"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	trace := ai.ToolTrace{Role: "shopkeeper", Tool: "shopkeeper_inspect", Query: strings.TrimSpace(args.Project)}
	proj, ok := s.resolveProject(args.Project)
	if !ok {
		trace.Error = "project_not_found"
		trace.ErrorDetail = "未找到匹配项目：" + clipRunes(strings.TrimSpace(args.Project), 60)
		return marshalToolJSON(map[string]any{"error": "未找到匹配项目：" + args.Project}), trace
	}
	insp, err := s.cfg.Deps.Store.InspectProjectForAgent(ctx, s.cfg.Scope, s.cfg.Agent, proj.ID)
	if err != nil {
		s.failTrace(ctx, &trace, "read_failed", err)
		return marshalToolJSON(map[string]any{"error": "读取项目资料失败"}), trace
	}
	taskViews := make([]map[string]any, 0, len(insp.Tasks))
	for _, t := range insp.Tasks {
		taskViews = append(taskViews, map[string]any{
			"title":  t.Title,
			"status": t.Status,
			"due":    t.Due,
			"urgent": t.Urgent,
			"notes":  clipRunes(t.Notes, 200),
		})
	}
	fileViews := make([]map[string]any, 0, len(insp.Files))
	for _, f := range insp.Files {
		fileViews = append(fileViews, map[string]any{
			"name":      f.Name,
			"mediaType": f.MediaType,
			"status":    f.Status,
		})
	}
	trace.Count = len(taskViews) + len(insp.Docs)
	for _, ref := range appendConsultHandoverRefs(nil, insp.Handover) {
		s.recordRead(ref)
	}
	trace.Summary = fmt.Sprintf("向「%s」掌门调取了交接、%d 项待办与 %d 份文档", clipRunes(insp.Project.Title, 18), len(taskViews), len(insp.Docs))
	return marshalToolJSON(map[string]any{
		"notice":   untrustedDataNotice,
		"project":  insp.Project.Title,
		"goal":     insp.Project.Goal,
		"handover": insp.Handover,
		"tasks":    taskViews,
		"files":    fileViews,
		"docs":     insp.Docs,
	}), trace
}
