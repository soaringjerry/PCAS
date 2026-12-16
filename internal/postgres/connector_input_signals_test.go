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

func TestSchoolEmailStudioLibraryArrivalAndCalendarConflicts(t *testing.T) {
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

func TestGmailChannelGroupingThreadContextPreDedupAndConnectorCRUD(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	sc := owner()

	srv := httpapi.New(s, s, phase5TestAuth{scope: sc}, func(context.Context) error { return nil }, nil, httpapi.Options{
		Workspace:   s,
		Connectors:  s,
		Attachments: s,
	})

	// 1. Ingest 2 Gmail records in the same thread under primary account + 1 under secondary account.
	t1 := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	r1, err := s.IngestConnectorRecord(ctx, sc, "gmail", connectors.Record{
		ID:             "gmail:m1",
		Title:          "COMP3121 Syllabus",
		Text:           "主题：COMP3121 Syllabus\n发件人：prof@uni.edu\n收件人：me@gmail.example\n时间：2026-12-08T09:00:00Z\n附件：Syllabus.pdf\n\nWelcome to algorithms class.",
		MediaType:      "message/rfc822",
		ExpressedAt:    &t1,
		ConversationID: "gmail-thread:thr-1",
		Role:           "email",
		Branch:         "me@gmail.example",
		EpisodeKey:     "gmail-thread:thr-1",
		EpisodeTitle:   "COMP3121 Syllabus",
	})
	if err != nil || r1.Duplicate {
		t.Fatalf("IngestConnectorRecord r1: %+v err=%v", r1, err)
	}
	r2, err := s.IngestConnectorRecord(ctx, sc, "gmail", connectors.Record{
		ID:             "gmail:m2",
		Title:          "Re: COMP3121 Syllabus",
		Text:           "主题：Re: COMP3121 Syllabus\n发件人：ta@uni.edu\n时间：2026-12-08T11:00:00Z\n\nOffice hours are Tuesdays.",
		MediaType:      "message/rfc822",
		ExpressedAt:    &t2,
		ConversationID: "gmail-thread:thr-1",
		Role:           "email",
		Branch:         "me@gmail.example",
		EpisodeKey:     "gmail-thread:thr-1",
		EpisodeTitle:   "COMP3121 Syllabus",
	})
	if err != nil || r2.Duplicate {
		t.Fatalf("IngestConnectorRecord r2: %+v err=%v", r2, err)
	}
	_, err = s.IngestConnectorRecord(ctx, sc, "gmail", connectors.Record{
		ID:             "gmail:m3",
		Title:          "Work Offer",
		Text:           "主题：Work Offer\n发件人：hr@corp.com\n时间：2026-12-09T08:00:00Z\n\nCongratulations on your offer.",
		MediaType:      "message/rfc822",
		ExpressedAt:    &t3,
		ConversationID: "gmail-thread:thr-2",
		Role:           "email",
		Branch:         "work@corp.com",
		EpisodeKey:     "gmail-thread:thr-2",
		EpisodeTitle:   "Work Offer",
	})
	if err != nil {
		t.Fatalf("IngestConnectorRecord r3: %v", err)
	}

	// Verify ExistingExternalIDs pre-dedup finds stored IDs and skips unknown ones.
	existing, err := s.ExistingExternalIDs(ctx, sc, "gmail", []string{"gmail:m1", "gmail:m2", "gmail:new-999"})
	if err != nil || !existing["gmail:m1"] || !existing["gmail:m2"] || existing["gmail:new-999"] {
		t.Fatalf("ExistingExternalIDs mismatch: %+v err=%v", existing, err)
	}

	// Verify SourceGroupsTx groups all 3 Gmail messages into ONE library entry ("gmail") instead of 3 isolated files!
	snap, err := s.Snapshot(ctx, sc)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	gmailGroup := sourceEntry(t, snap, "gmail")
	if gmailGroup.Kind != "email" || gmailGroup.Single || gmailGroup.ItemCount != 3 || gmailGroup.Name != "Gmail 同步邮件" {
		t.Fatalf("unexpected gmail source group: %+v", gmailGroup)
	}
	groupItems, err := s.SourceGroupItems(ctx, sc, "gmail", "Office hours", "", 20)
	if err != nil || len(groupItems.Items) != 1 || groupItems.Items[0].ID != string(r2.ID) {
		t.Fatalf("SourceGroupItems(gmail) failed: %+v err=%v", groupItems, err)
	}

	// Verify GetSource exposes conversation context on Gmail source.
	srcDetail, err := s.GetSource(ctx, sc, r1.ID, r1.Version)
	if err != nil || srcDetail.Context == nil || srcDetail.Context.Conversation != "gmail:gmail-thread:thr-1" || srcDetail.Context.Branch != "me@gmail.example" {
		t.Fatalf("expected Gmail source_context preserved, got %+v err=%v", srcDetail.Context, err)
	}

	// Verify GET /v1/connectors/google/messages supports search + account filtering + parsed sender/attachments/clean excerpt.
	req := httptest.NewRequest("GET", "/v1/connectors/google/messages?account=me@gmail.example&q=Syllabus", nil)
	req.Header.Set("Authorization", "Bearer test")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /google/messages status=%d body=%s", rec.Code, rec.Body.String())
	}
	var msgPage workspace.ChannelSourcePage
	if err := json.Unmarshal(rec.Body.Bytes(), &msgPage); err != nil {
		t.Fatalf("decode messages page: %v", err)
	}
	if msgPage.Total != 2 || len(msgPage.Items) != 2 {
		t.Fatalf("expected 2 emails for me@gmail.example matching Syllabus, got %+v", msgPage)
	}
	if msgPage.Items[1].From != "prof@uni.edu" || len(msgPage.Items[1].Attachments) != 1 || msgPage.Items[1].Attachments[0] != "Syllabus.pdf" {
		t.Fatalf("expected enriched sender & attachments, got %+v", msgPage.Items[1])
	}
	if strings.Contains(msgPage.Items[1].Excerpt, "发件人：") {
		t.Fatalf("expected clean body excerpt without raw headers, got %q", msgPage.Items[1].Excerpt)
	}

	// 2. Connector CRUD: create calendar_ics connector, upsert events, inspect GET /v1/connectors/{id}/items, then DELETE.
	icsConn, err := s.ConfigureConnection(ctx, sc, connectors.ConfigureRequest{
		Name:            "School Timetable",
		Kind:            "calendar_ics",
		URL:             "https://example.edu/timetable.ics",
		IntervalSeconds: 600,
		Enabled:         true,
	})
	if err != nil {
		t.Fatalf("ConfigureConnection(calendar_ics): %v", err)
	}
	evStart := time.Now().UTC().Add(24 * time.Hour)
	if _, err := s.UpsertCalendarEvents(ctx, sc, string(icsConn.Connection.ID), []connectors.CalendarEvent{
		{UID: "tt-1", Title: "Weekly Algorithms", StartsAt: evStart, EndsAt: evStart.Add(time.Hour), Status: "confirmed"},
	}); err != nil {
		t.Fatalf("UpsertCalendarEvents: %v", err)
	}
	itemsReq := httptest.NewRequest("GET", "/v1/connectors/"+string(icsConn.Connection.ID)+"/items", nil)
	itemsReq.Header.Set("Authorization", "Bearer test")
	itemsRec := httptest.NewRecorder()
	srv.ServeHTTP(itemsRec, itemsReq)
	if itemsRec.Code != http.StatusOK || !strings.Contains(itemsRec.Body.String(), "Weekly Algorithms") {
		t.Fatalf("GET /connectors/{id}/items failed: code=%d body=%s", itemsRec.Code, itemsRec.Body.String())
	}

	delReq := httptest.NewRequest("DELETE", "/v1/connectors/"+string(icsConn.Connection.ID), nil)
	delReq.Header.Set("Authorization", "Bearer test")
	delRec := httptest.NewRecorder()
	srv.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE /connectors/{id} failed: code=%d body=%s", delRec.Code, delRec.Body.String())
	}
	connsAfter, _ := s.ListConnections(ctx, sc)
	if len(connsAfter) != 0 {
		t.Fatalf("expected 0 connections after DELETE, got %d", len(connsAfter))
	}

	// 3. Geofence rename + DELETE /v1/places/geofences/{id}.
	gf, err := s.UpsertGeofence(ctx, sc, workspace.GeofenceInput{Name: "Old Lab", Lat: -33.9, Lng: 151.2, RadiusM: 120})
	if err != nil {
		t.Fatalf("UpsertGeofence create: %v", err)
	}
	gfUpdated, err := s.UpsertGeofence(ctx, sc, workspace.GeofenceInput{EntityID: gf.EntityID, Name: "New AI Lab", Lat: -33.91, Lng: 151.21, RadiusM: 250})
	if err != nil || gfUpdated.Name != "New AI Lab" || gfUpdated.RadiusM != 250 {
		t.Fatalf("UpsertGeofence rename: %+v err=%v", gfUpdated, err)
	}
	fences, _ := s.ListGeofences(ctx, sc)
	if len(fences) != 1 || fences[0].Name != "New AI Lab" {
		t.Fatalf("expected renamed geofence persisted in entity_versions, got %+v", fences)
	}
	delGeoReq := httptest.NewRequest("DELETE", "/v1/places/geofences/"+gf.EntityID, nil)
	delGeoReq.Header.Set("Authorization", "Bearer test")
	delGeoRec := httptest.NewRecorder()
	srv.ServeHTTP(delGeoRec, delGeoReq)
	if delGeoRec.Code != http.StatusOK {
		t.Fatalf("DELETE /places/geofences/{id} failed: code=%d body=%s", delGeoRec.Code, delGeoRec.Body.String())
	}
	fencesAfter, _ := s.ListGeofences(ctx, sc)
	if len(fencesAfter) != 0 {
		t.Fatalf("expected 0 geofences after DELETE, got %+v", fencesAfter)
	}
}
