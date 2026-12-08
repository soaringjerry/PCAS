package telegram

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type richFakeStore struct {
	fakeStore
	state        workspace.State
	executed     []workspace.Command
	ingested     []memory.IngestRequest
	signals      []workspace.SignalInput
	calImported  []connectors.CalendarEvent
	calConflicts []workspace.CalendarConflict
	suggestions  []workspace.ProactiveSuggestion
	sugStatuses  map[string]string
	recallResult memory.RecallResult
	expandResult memory.ExpandResult
}

func (s *richFakeStore) Snapshot(context.Context, memory.Scope) (workspace.State, error) {
	return s.state, nil
}

func (s *richFakeStore) Execute(_ context.Context, _ memory.Scope, cmd workspace.Command) (workspace.State, error) {
	s.executed = append(s.executed, cmd)
	switch cmd.Type {
	case "addTask":
		s.state.Tasks = append(s.state.Tasks, workspace.Item{ID: cmd.ID, Kind: "task", Title: cmd.Title, Status: "open"})
	case "addIdea":
		s.state.Ideas = append(s.state.Ideas, workspace.Item{ID: cmd.ID, Kind: "idea", Title: cmd.Title, Body: cmd.Text})
	case "setTaskStatus":
		for i := range s.state.Tasks {
			if s.state.Tasks[i].ID == cmd.ID {
				s.state.Tasks[i].Status = cmd.Status
			}
		}
	case "deferTask":
		for i := range s.state.Tasks {
			if s.state.Tasks[i].ID == cmd.ID {
				s.state.Tasks[i].Scheduled = time.Now().AddDate(0, 0, cmd.Days).UTC().Format(time.RFC3339)
			}
		}
	}
	s.state.Revision++
	return s.state, nil
}

func (s *richFakeStore) Recall(context.Context, memory.Scope, memory.RecallRequest) (memory.RecallResult, error) {
	return s.recallResult, nil
}

func (s *richFakeStore) Expand(context.Context, memory.Scope, memory.ExpandRequest) (memory.ExpandResult, error) {
	return s.expandResult, nil
}

func (s *richFakeStore) Ingest(_ context.Context, _ memory.Scope, in memory.IngestRequest) (memory.IngestResult, error) {
	s.ingested = append(s.ingested, in)
	return memory.IngestResult{Ref: memory.Ref{ID: memory.NewID(), Version: 1, Kind: memory.SourceKind}}, nil
}

func (s *richFakeStore) RecordSignal(_ context.Context, _ memory.Scope, in workspace.SignalInput) (workspace.SignalRecordResult, error) {
	s.signals = append(s.signals, in)
	return workspace.SignalRecordResult{
		Signal:        workspace.SignalRecord{ID: "sig-1", Kind: in.Kind},
		MatchedPlaces: []workspace.GeofenceEntry{{EntityID: "ent-lib", Name: "图书馆", RadiusM: 200}},
		NewSuggestions: []workspace.ProactiveSuggestion{
			{ID: "sug-arr-1", Kind: "arrival", Title: "已到达「图书馆」· 优先写 COMP3121 作业", Reason: "检测到图书馆围栏与近期截止待办"},
		},
	}, nil
}

func (s *richFakeStore) ListSignals(context.Context, memory.Scope, string, int) (workspace.SignalTimeline, error) {
	return workspace.SignalTimeline{}, nil
}
func (s *richFakeStore) ListGeofences(context.Context, memory.Scope) ([]workspace.GeofenceEntry, error) {
	return nil, nil
}
func (s *richFakeStore) UpsertGeofence(context.Context, memory.Scope, workspace.GeofenceInput) (workspace.GeofenceEntry, error) {
	return workspace.GeofenceEntry{}, nil
}
func (s *richFakeStore) ListSuggestions(context.Context, memory.Scope, string) ([]workspace.ProactiveSuggestion, error) {
	return s.suggestions, nil
}
func (s *richFakeStore) CreateSuggestion(_ context.Context, _ memory.Scope, sug workspace.ProactiveSuggestion) (workspace.ProactiveSuggestion, error) {
	if sug.ID == "" {
		sug.ID = "sug-created-1"
	}
	s.suggestions = append(s.suggestions, sug)
	return sug, nil
}
func (s *richFakeStore) SetSuggestionStatus(_ context.Context, _ memory.Scope, id, status string) (workspace.ProactiveSuggestion, error) {
	if s.sugStatuses == nil {
		s.sugStatuses = map[string]string{}
	}
	s.sugStatuses[id] = status
	return workspace.ProactiveSuggestion{ID: id, Status: status}, nil
}
func (s *richFakeStore) UpsertCalendarEvents(_ context.Context, _ memory.Scope, _ string, evs []connectors.CalendarEvent) (int, error) {
	s.calImported = append(s.calImported, evs...)
	return len(evs), nil
}
func (s *richFakeStore) ListCalendarView(context.Context, memory.Scope, time.Time, time.Time) (workspace.CalendarView, error) {
	evs := make([]workspace.CalendarEventView, 0, len(s.calImported))
	for _, e := range s.calImported {
		evs = append(evs, workspace.CalendarEventView{
			ID:       e.UID,
			UID:      e.UID,
			Title:    e.Title,
			Location: e.Location,
			StartsAt: e.StartsAt.Format(time.RFC3339),
			EndsAt:   e.EndsAt.Format(time.RFC3339),
			AllDay:   e.AllDay,
			Status:   e.Status,
		})
	}
	return workspace.CalendarView{Events: evs, Conflicts: s.calConflicts}, nil
}

func TestSuperBotSlashCommandsInlineActionsAndMenu(t *testing.T) {
	p, _, b := fixture(t)
	now := time.Now().UTC()
	entID := memory.NewID()
	clID := memory.NewID()
	rs := &richFakeStore{
		state: workspace.State{
			Revision:    5,
			MemoryTotal: 420,
			BudgetUsage: 4.5,
			Settings:    workspace.Settings{Timezone: "Asia/Shanghai", DailyBudget: 20},
			Tasks: []workspace.Item{
				{ID: "task-overdue-1", Kind: "task", Title: "提交 SCI1000 实验报告", Status: "open", Due: now.Add(-2 * time.Hour).Format(time.RFC3339), Urgent: true},
				{ID: "task-today-2", Kind: "task", Title: "复习 PSY2041 讲义", Status: "open", Due: now.Add(2 * time.Hour).Format(time.RFC3339)},
			},
			Ideas:    []workspace.Item{{ID: "idea-1", Kind: "idea", Title: "整理知识图谱"}},
			Projects: []workspace.Item{{ID: "proj-1", Kind: "project", Name: "期末复习"}},
			Runs:     []workspace.Run{{ID: "run-1", Status: "running", Prompt: "总结 SCI1000 资料", Output: "正在检索 12 份来源"}},
		},
		suggestions: []workspace.ProactiveSuggestion{
			{ID: "sug-1", Kind: "assignment", Title: "建议优先完成 SCI1000 报告", Status: "active"},
		},
		calImported: []connectors.CalendarEvent{
			{UID: "ev-1", Title: "算法研讨课", Location: "Room 301", StartsAt: now.Add(3 * time.Hour), EndsAt: now.Add(4 * time.Hour), Status: "confirmed"},
		},
		calConflicts: []workspace.CalendarConflict{
			{ID: "cf-1", Summary: "《算法研讨课》与《导师会面》重叠 30 分钟"},
		},
		recallResult: memory.RecallResult{
			Memories: []memory.Ref{{ID: clID, Version: 1, Kind: memory.ClaimKind}},
		},
		expandResult: memory.ExpandResult{
			Entities: []memory.Entity{{Revision: memory.Revision{Ref: memory.Ref{ID: entID}}, Name: "咖啡"}},
			Claims: []memory.Claim{{
				Revision:  memory.Revision{Ref: memory.Ref{ID: clID}},
				SubjectID: entID,
				Predicate: "偏好",
				Value:     json.RawMessage(`"燕麦拿铁少冰"`),
				Nature:    "preference",
			}},
		},
	}
	p.store = rs

	b.enqueue(
		textUpdate(1, "/help"),
		textUpdate(2, "/today"),
		textUpdate(3, "/todo 买牛奶和燕麦"),
		textUpdate(4, "/idea 给图谱加按学期筛选"),
		textUpdate(5, "/mem 咖啡"),
		textUpdate(6, "/cal"),
		textUpdate(7, "/runs"),
		textUpdate(8, "/status"),
		callbackUpdate(9, "done:task-overdue-1:today", 102),
		callbackUpdate(10, "defer:task-today-2:inbox", 102),
		callbackUpdate(11, "sug:ok:sug-1", 102),
		callbackUpdate(12, "cmd:inbox", 102),
	)
	step(t, p)

	if len(b.of("setMyCommands")) != 1 {
		t.Fatalf("expected setMyCommands registered once, got %d", len(b.of("setMyCommands")))
	}
	if len(rs.requests) != 0 {
		t.Fatalf("expected 0-LLM commands not to invoke DeskTurn, got %d DeskTurn calls", len(rs.requests))
	}

	sent := b.of("sendMessage")
	if len(sent) != 8 {
		t.Fatalf("expected 8 sendMessage replies for 8 slash commands, got %d", len(sent))
	}
	checks := []struct {
		idx  int
		want string
	}{
		{0, "PCAS 随身秘书"},
		{1, "提交 SCI1000 实验报告"},
		{2, "已添加待办"},
		{3, "已记录想法"},
		{4, "燕麦拿铁少冰"},
		{5, "算法研讨课"},
		{6, "总结 SCI1000 资料"},
		{7, "420"},
	}
	for _, ch := range checks {
		got := decode[string](sent[ch.idx].body["text"])
		if !strings.Contains(got, ch.want) {
			t.Errorf("command #%d reply missing %q:\n%s", ch.idx, ch.want, got)
		}
	}

	// Verify 0-LLM Execute calls: addTask, addIdea, setTaskStatus(done), deferTask(1).
	if len(rs.executed) != 4 {
		t.Fatalf("expected 4 Execute commands, got %d: %+v", len(rs.executed), rs.executed)
	}
	if rs.executed[0].Type != "addTask" || rs.executed[1].Type != "addIdea" || rs.executed[2].Type != "setTaskStatus" || rs.executed[3].Type != "deferTask" {
		t.Fatalf("unexpected executed command types: %+v", rs.executed)
	}
	if rs.sugStatuses["sug-1"] != "accepted" {
		t.Fatalf("expected sug-1 accepted, got %q", rs.sugStatuses["sug-1"])
	}
	if len(b.of("editMessageText")) < 4 {
		t.Fatalf("expected in-place editMessageText for interactive callbacks, got %d", len(b.of("editMessageText")))
	}
}

func TestSuperBotLocationReplyForwardTypingAndICSEMLDrop(t *testing.T) {
	p, _, b := fixture(t)
	rs := &richFakeStore{
		state: workspace.State{Settings: workspace.Settings{Timezone: "UTC"}},
	}
	p.store = rs

	// 1. Native Location pin -> 0-LLM geofence check-in + proactive suggestion.
	locUpdate := update{
		ID: 1,
		Message: &message{
			ID:       10,
			Chat:     chat{ID: 123, Type: "private"},
			Location: &location{Latitude: -33.9173, Longitude: 151.2313},
		},
	}
	// 2. Swipe-reply + Forwarded message -> enriched context sent to DeskTurn + typing indicator.
	replyFwdUpdate := update{
		ID: 2,
		Message: &message{
			ID:   11,
			Chat: chat{ID: 123, Type: "private"},
			Text: "帮我把这个截止时间改到下周五",
			ReplyTo: &replyMessage{
				ID:   9,
				Text: "COMP3121 Assignment 2 原定周三交",
			},
			ForwardOrigin: &forwardOrigin{
				Type:           "hidden_user",
				SenderUserName: "Prof. Smith",
			},
		},
	}

	b.enqueue(locUpdate, replyFwdUpdate)
	step(t, p)

	if len(rs.signals) != 1 || rs.signals[0].Kind != "location" {
		t.Fatalf("expected 1 location signal recorded, got %+v", rs.signals)
	}
	if len(rs.requests) != 1 {
		t.Fatalf("expected exactly 1 DeskTurn (only reply/forward text, not location), got %d", len(rs.requests))
	}
	gotText := rs.requests[0].Text
	if !strings.Contains(gotText, "[回复引用：「COMP3121 Assignment 2 原定周三交」]") || !strings.Contains(gotText, "[转发自 Prof. Smith]") {
		t.Fatalf("expected reply & forward context in DeskTurn text, got:\n%s", gotText)
	}
	if len(b.of("sendChatAction")) == 0 {
		t.Fatalf("expected typing chat action during DeskTurn")
	}

	// 3. Direct .ics drop -> imports into calendar with 0 LLM.
	b.fileData = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:ics-tg-1\r\nDTSTART:20261209T090000Z\r\nDTEND:20261209T100000Z\r\nSUMMARY:期末项目答辩\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	b.fileSize = int64(len(b.fileData))
	icsUpdate := update{
		ID: 3,
		Message: &message{
			ID:       12,
			Chat:     chat{ID: 123, Type: "private"},
			Document: &file{ID: "doc-ics", Name: "schedule.ics", MIME: "text/calendar", Size: b.fileSize},
		},
	}
	b.enqueue(icsUpdate)
	step(t, p)

	if len(rs.calImported) != 1 || rs.calImported[0].Title != "期末项目答辩" {
		t.Fatalf("expected .ics event imported, got %+v", rs.calImported)
	}

	// 4. Direct .eml drop -> ingests email + detects assignment proposal.
	b.fileData = "From: prof@uni.edu\r\nTo: me@uni.edu\r\nSubject: COMP3121 Assignment 4 due in 5 days\r\nDate: Mon, 07 Dec 2026 10:00:00 +0000\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nPlease submit a 2000 words report within 5 days.\r\n"
	b.fileSize = int64(len(b.fileData))
	emlUpdate := update{
		ID: 4,
		Message: &message{
			ID:       13,
			Chat:     chat{ID: 123, Type: "private"},
			Document: &file{ID: "doc-eml", Name: "assignment.eml", MIME: "message/rfc822", Size: b.fileSize},
		},
	}
	b.enqueue(emlUpdate)
	step(t, p)

	if len(rs.ingested) != 1 || rs.ingested[0].Connector != "telegram-email" {
		t.Fatalf("expected .eml ingested into telegram-email connector, got %+v", rs.ingested)
	}
	lastMsg := decode[string](b.of("sendMessage")[len(b.of("sendMessage"))-1].body["text"])
	if !strings.Contains(lastMsg, "检测到作业/项目交付") {
		t.Fatalf("expected assignment detection in .eml reply, got:\n%s", lastMsg)
	}
}
