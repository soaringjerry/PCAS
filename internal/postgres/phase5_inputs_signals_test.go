package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/httpapi"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type phase5TestAuth struct{ scope memory.Scope }

func (a phase5TestAuth) Authenticate(*http.Request) (memory.Scope, bool) { return a.scope, true }

func TestPhase5SchoolEmailStudioLibraryArrivalAndCalendarConflicts(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	sc := owner()

	srv := httpapi.New(s, s, phase5TestAuth{scope: sc}, func(context.Context) error { return nil }, nil, httpapi.Options{
		Workspace:  s,
		Connectors: s,
	})

	// 1. Whitepaper Acceptance Target #1: School email creates a Workspace/Lab with materials & start suggestion.
	emailBody := map[string]any{
		"from":             "prof@university.edu",
		"subject":          "COMP3121 Assignment 2 — due in 7 days",
		"body":             "Please submit a 2400 words algorithm analysis report. Assignment 2 is due in 7 days.",
		"attachments":      []string{"COMP3121_A2_Spec.pdf", "Lecture_Week6.pdf"},
		"autoCreateStudio": true,
	}
	rawEmailReq, _ := json.Marshal(emailBody)
	req := httptest.NewRequest("POST", "/v1/connectors/email/import", bytes.NewReader(rawEmailReq))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("email import status=%d body=%s", rec.Code, rec.Body.String())
	}
	var emailResp struct {
		ProjectID string `json:"projectId"`
		TaskID    string `json:"taskId"`
		Proposal  struct {
			Detected       bool    `json:"detected"`
			StartDate      string  `json:"startDate"`
			EstimatedHours float64 `json:"estimatedHours"`
		} `json:"proposal"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &emailResp); err != nil {
		t.Fatalf("decode email import response: %v", err)
	}
	if !emailResp.Proposal.Detected || emailResp.ProjectID == "" || emailResp.TaskID == "" || emailResp.Proposal.StartDate == "" {
		t.Fatalf("expected auto-created studio + task + startDate, got %+v", emailResp)
	}

	// Verify workspace state contains the project, material doc, and task with startDate.
	snap, err := s.Snapshot(ctx, sc)
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	foundProj, foundDoc, foundTask := false, false, false
	for _, p := range snap.Projects {
		if p.ID == emailResp.ProjectID {
			foundProj = true
		}
	}
	for _, d := range snap.Docs {
		if d.ThingID == emailResp.ProjectID {
			foundDoc = true
		}
	}
	for _, tk := range snap.Tasks {
		if tk.ID == emailResp.TaskID && tk.StartDate != nil && *tk.StartDate != "" {
			foundTask = true
		}
	}
	if !foundProj || !foundDoc || !foundTask {
		t.Fatalf("missing studio artifacts: proj=%v doc=%v task=%v", foundProj, foundDoc, foundTask)
	}

	// 2. Whitepaper Acceptance Target #2: Library arrival produces an applicable study suggestion (0 LLM).
	gf, err := s.UpsertGeofence(ctx, sc, workspace.GeofenceInput{
		Name:    "图书馆",
		Lat:     -33.9173,
		Lng:     151.2313,
		RadiusM: 200,
		Address: "UNSW Main Library",
	})
	if err != nil || gf.EntityID == "" {
		t.Fatalf("UpsertGeofence failed: %v %+v", err, gf)
	}

	arrRes, err := s.RecordSignal(ctx, sc, workspace.SignalInput{
		Kind:    "location",
		Payload: map[string]any{"lat": -33.91735, "lng": 151.23125, "source": "phone-gps"},
	})
	if err != nil {
		t.Fatalf("RecordSignal(location) failed: %v", err)
	}
	if len(arrRes.MatchedPlaces) != 1 || arrRes.MatchedPlaces[0].Name != "图书馆" {
		t.Fatalf("expected to match Library geofence, got %+v", arrRes.MatchedPlaces)
	}
	if len(arrRes.NewSuggestions) != 1 || !strings.Contains(arrRes.NewSuggestions[0].Title, "图书馆") || arrRes.NewSuggestions[0].TaskID != emailResp.TaskID {
		t.Fatalf("expected library study suggestion linked to assignment task, got %+v", arrRes.NewSuggestions)
	}

	// Repeat arrival signal on same day must deduplicate active suggestions.
	if _, err := s.RecordSignal(ctx, sc, workspace.SignalInput{
		Kind:    "location",
		Payload: map[string]any{"lat": -33.91731, "lng": 151.23131, "source": "phone-gps"},
	}); err != nil {
		t.Fatalf("second RecordSignal failed: %v", err)
	}
	activeSugs, err := s.ListSuggestions(ctx, sc, "active")
	if err != nil {
		t.Fatalf("ListSuggestions failed: %v", err)
	}
	arrivalCount := 0
	for _, sug := range activeSugs {
		if sug.Kind == "arrival" {
			arrivalCount++
		}
	}
	if arrivalCount != 1 {
		t.Fatalf("expected 1 deduplicated arrival suggestion, got %d", arrivalCount)
	}

	// 3. Whitepaper Acceptance Target #3: External ICS calendar sync & exact conflict detection.
	tomorrow := time.Now().UTC().AddDate(0, 0, 1)
	slotStart := time.Date(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), 10, 0, 0, 0, time.UTC)
	slotEnd := slotStart.Add(2 * time.Hour)
	conflictStart := slotStart.Add(30 * time.Minute)
	conflictEnd := conflictStart.Add(time.Hour)

	upserted, err := s.UpsertCalendarEvents(ctx, sc, "", []connectors.CalendarEvent{
		{UID: "cal-1", Title: "COMP3121 Tutorial", StartsAt: slotStart, EndsAt: slotEnd, Status: "confirmed"},
		{UID: "cal-2", Title: "Team Standup", StartsAt: conflictStart, EndsAt: conflictEnd, Status: "confirmed"},
	})
	if err != nil || upserted != 2 {
		t.Fatalf("UpsertCalendarEvents failed: upserted=%d err=%v", upserted, err)
	}

	calView, err := s.ListCalendarView(ctx, sc, slotStart.Add(-time.Hour), slotEnd.Add(time.Hour))
	if err != nil {
		t.Fatalf("ListCalendarView failed: %v", err)
	}
	if len(calView.Events) != 2 || len(calView.Conflicts) != 1 || calView.Conflicts[0].OverlapMinutes != 60 {
		t.Fatalf("expected 2 events and 1 60-minute conflict, got events=%d conflicts=%+v", len(calView.Events), calView.Conflicts)
	}

	// Also verify ScheduleReader surfaces the calendar conflict on the home schedule endpoint.
	dayStr := slotStart.Format("2006-01-02")
	sched, err := s.ListSchedule(ctx, sc, workspace.ScheduleQuery{From: dayStr, To: dayStr})
	if err != nil {
		t.Fatalf("ListSchedule failed: %v", err)
	}
	if len(sched.Conflicts) != 1 {
		t.Fatalf("expected ListSchedule to report 1 calendar conflict, got %+v", sched.Conflicts)
	}

	// 4. Verify Phase 5 connector kinds persist with config JSONB and phone bearer auth works.
	cfgRes, err := s.ConfigureConnection(ctx, sc, connectors.ConfigureRequest{
		Name:            "Phone Companion",
		Kind:            "phone",
		IntervalSeconds: 300,
		Enabled:         true,
		Config:          map[string]any{"platform": "ios"},
	})
	if err != nil || cfgRes.WebhookToken == "" {
		t.Fatalf("ConfigureConnection(phone) failed: err=%v token=%q", err, cfgRes.WebhookToken)
	}
	authScope, err := s.AuthenticateConnection(ctx, cfgRes.Connection.ID, cfgRes.WebhookToken)
	if err != nil || authScope.OwnerID != sc.OwnerID {
		t.Fatalf("AuthenticateConnection(phone) failed: %v", err)
	}
}
