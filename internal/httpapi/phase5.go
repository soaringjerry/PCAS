package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func (s *Server) phase5Store() (workspace.Phase5Store, bool) {
	p5, ok := s.options.Workspace.(workspace.Phase5Store)
	return p5, ok
}

type geofenceDeleter interface {
	DeleteGeofence(context.Context, memory.Scope, string) error
}

func (s *Server) ownerTimezone(ctx context.Context, scope memory.Scope) string {
	if s.options.Workspace != nil {
		if snap, err := s.options.Workspace.Snapshot(ctx, scope); err == nil {
			if tz := strings.TrimSpace(snap.Settings.Timezone); tz != "" {
				return tz
			}
		}
	}
	return "UTC"
}

func (s *Server) phase5Routes(mux *http.ServeMux) {
	// 1. 0-LLM Multimodal Signals (accepts Owner session OR connector Bearer token via X-Connector-Id).
	mux.HandleFunc("POST /v1/signals", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		connID := memory.ID(strings.TrimSpace(r.Header.Get("X-Connector-Id")))
		if connID.Valid() && s.options.Connectors != nil {
			auth := r.Header.Get("Authorization")
			if !strings.HasPrefix(auth, "Bearer ") {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			tok := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
			scope, err := s.options.Connectors.AuthenticateConnection(r.Context(), connID, tok)
			if err != nil {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
			defer cancel()
			s.handleRecordSignal(w, r.WithContext(ctx), scope)
			return
		}
		s.authorize(s.handleRecordSignal)(w, r)
	})
	mux.HandleFunc("GET /v1/signals", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		p5, ok := s.phase5Store()
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		kind := strings.TrimSpace(r.URL.Query().Get("kind"))
		limit := 50
		if raw := r.URL.Query().Get("limit"); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
				limit = n
			}
		}
		out, err := p5.ListSignals(r.Context(), scope, kind, limit)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))

	// 2. Geofenced Places (entity_places).
	mux.HandleFunc("GET /v1/places/geofences", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		p5, ok := s.phase5Store()
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		items, err := p5.ListGeofences(r.Context(), scope)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	}))
	mux.HandleFunc("POST /v1/places/geofences", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		p5, ok := s.phase5Store()
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		var in workspace.GeofenceInput
		if !decode(w, r, &in) {
			return
		}
		out, err := p5.UpsertGeofence(r.Context(), scope, in)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("DELETE /v1/places/geofences/{id}", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		del, ok := s.options.Workspace.(geofenceDeleter)
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		entityID := strings.TrimSpace(r.PathValue("id"))
		if err := del.DeleteGeofence(r.Context(), scope, entityID); err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "entityId": entityID})
	}))

	// 3. Proactive Suggestions (Geofence arrivals, Email auto-studios, Calendar conflicts).
	mux.HandleFunc("GET /v1/workspace/suggestions", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		p5, ok := s.phase5Store()
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		status := strings.TrimSpace(r.URL.Query().Get("status"))
		items, err := p5.ListSuggestions(r.Context(), scope, status)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	}))
	for _, action := range []struct {
		verb   string
		status string
	}{{"accept", "accepted"}, {"dismiss", "dismissed"}} {
		act := action
		mux.HandleFunc("POST /v1/workspace/suggestions/{id}/"+act.verb, s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			p5, ok := s.phase5Store()
			if !ok {
				s.fail(w, memory.ErrUnavailable)
				return
			}
			out, err := p5.SetSuggestionStatus(r.Context(), scope, r.PathValue("id"), act.status)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, out)
		}))
	}

	// 4. Calendar View & Direct .ics Import (0-LLM + Conflict Detection).
	mux.HandleFunc("GET /v1/workspace/calendar", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		p5, ok := s.phase5Store()
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		days := 14
		if raw := r.URL.Query().Get("days"); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 90 {
				days = n
			}
		}
		now := time.Now().UTC()
		from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		to := from.AddDate(0, 0, days)
		if rawFrom := r.URL.Query().Get("from"); rawFrom != "" {
			t, err := time.Parse(time.RFC3339, rawFrom)
			if err != nil {
				s.fail(w, memory.ErrInvalid)
				return
			}
			from = t.UTC()
		}
		if rawTo := r.URL.Query().Get("to"); rawTo != "" {
			t, err := time.Parse(time.RFC3339, rawTo)
			if err != nil {
				s.fail(w, memory.ErrInvalid)
				return
			}
			to = t.UTC()
		}
		if !to.After(from) || to.Sub(from) > 366*24*time.Hour {
			s.fail(w, memory.ErrInvalid)
			return
		}
		view, err := p5.ListCalendarView(r.Context(), scope, from, to)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	}))
	mux.HandleFunc("POST /v1/connectors/calendar/import", s.authorize(s.handleCalendarImport))

	// 5. Email Import + Automatic Assignment Studio Preparation.
	mux.HandleFunc("POST /v1/connectors/email/import", s.authorize(s.handleEmailImport))
}

func (s *Server) handleRecordSignal(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	p5, ok := s.phase5Store()
	if !ok {
		s.fail(w, memory.ErrUnavailable)
		return
	}
	var in workspace.SignalInput
	if !decode(w, r, &in) {
		return
	}
	out, err := p5.RecordSignal(r.Context(), scope, in)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleCalendarImport(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	p5, ok := s.phase5Store()
	if !ok {
		s.fail(w, memory.ErrUnavailable)
		return
	}

	var icsBytes []byte
	tz := ""
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			s.fail(w, memory.ErrInvalid)
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			s.fail(w, memory.ErrInvalid)
			return
		}
		defer file.Close()
		icsBytes, err = io.ReadAll(io.LimitReader(file, 8<<20+1))
		if err != nil || len(icsBytes) > 8<<20 {
			s.fail(w, memory.ErrInvalid)
			return
		}
		if v := strings.TrimSpace(r.FormValue("timezone")); v != "" {
			tz = v
		}
	} else {
		var in struct {
			ICS      string `json:"ics"`
			Timezone string `json:"timezone"`
		}
		if !decode(w, r, &in) {
			return
		}
		icsBytes = []byte(in.ICS)
		if strings.TrimSpace(in.Timezone) != "" {
			tz = strings.TrimSpace(in.Timezone)
		}
	}
	if len(icsBytes) == 0 {
		s.fail(w, memory.ErrInvalid)
		return
	}
	if tz == "" {
		tz = s.ownerTimezone(r.Context(), scope)
	}
	events, _, err := connectors.ParseICS(icsBytes, tz)
	if err != nil || len(events) == 0 {
		s.fail(w, memory.ErrInvalid)
		return
	}
	imported, err := p5.UpsertCalendarEvents(r.Context(), scope, "", events)
	if err != nil {
		s.fail(w, err)
		return
	}
	// Return fresh 30-day calendar view with immediately computed conflicts.
	now := time.Now().UTC()
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	view, err := p5.ListCalendarView(r.Context(), scope, from, from.AddDate(0, 0, 31))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"imported":  imported,
		"events":    view.Events,
		"conflicts": view.Conflicts,
	})
}

func (s *Server) handleEmailImport(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	var parsed connectors.ParsedEmail
	var rec connectors.Record
	autoCreate := false

	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			s.fail(w, memory.ErrInvalid)
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			s.fail(w, memory.ErrInvalid)
			return
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, 8<<20+1))
		if err != nil || len(raw) > 8<<20 {
			s.fail(w, memory.ErrInvalid)
			return
		}
		var perr error
		parsed, rec, perr = connectors.ParseEmail(raw)
		if perr != nil {
			s.fail(w, memory.ErrInvalid)
			return
		}
		autoCreate = r.FormValue("autoCreateStudio") == "true" || r.FormValue("autoCreateStudio") == "1"
	} else {
		var in struct {
			RawEML           string   `json:"rawEml"`
			From             string   `json:"from"`
			To               string   `json:"to"`
			Subject          string   `json:"subject"`
			Body             string   `json:"body"`
			Attachments      []string `json:"attachments"`
			Date             string   `json:"date"`
			AutoCreateStudio bool     `json:"autoCreateStudio"`
		}
		if !decode(w, r, &in) {
			return
		}
		autoCreate = in.AutoCreateStudio
		if strings.TrimSpace(in.RawEML) != "" {
			var err error
			parsed, rec, err = connectors.ParseEmail([]byte(in.RawEML))
			if err != nil {
				s.fail(w, memory.ErrInvalid)
				return
			}
		} else {
			if strings.TrimSpace(in.Subject) == "" && strings.TrimSpace(in.Body) == "" {
				s.fail(w, memory.ErrInvalid)
				return
			}
			sentAt := time.Now().UTC()
			if in.Date != "" {
				if t, err := time.Parse(time.RFC3339, in.Date); err == nil {
					sentAt = t.UTC()
				}
			}
			parsed = connectors.ParsedEmail{
				MessageID:   "manual-" + string(memory.NewID()),
				ThreadID:    "manual-" + string(memory.NewID()),
				From:        strings.TrimSpace(in.From),
				To:          strings.TrimSpace(in.To),
				Subject:     strings.TrimSpace(in.Subject),
				Date:        sentAt,
				BodyText:    strings.TrimSpace(in.Body),
				Attachments: in.Attachments,
			}
			if parsed.Subject == "" {
				parsed.Subject = "(未命名邮件)"
			}
			rec = connectors.Record{
				Mail:        &connectors.MailHeaders{From: parsed.From},
				ID:          "email:" + parsed.MessageID,
				Title:       parsed.Subject,
				Text:        fmt.Sprintf("主题：%s\n发件人：%s\n时间：%s\n\n%s", parsed.Subject, parsed.From, parsed.Date.Format(time.RFC3339), parsed.BodyText),
				MediaType:   "message/rfc822",
				ExpressedAt: &sentAt,
				Role:        "email",
			}
		}
	}

	// 1. Ingest the email into canonical memory sources with thread context & episode linking.
	srcRes, err := s.ingestConnectorRecord(r.Context(), scope, "email-import", rec)
	if err != nil {
		s.fail(w, err)
		return
	}

	// 2. Analyze email for school/work assignment studio preparation.
	proposal := connectors.AnalyzeEmailForStudio(parsed, time.Now().UTC())

	resp := map[string]any{
		"email":    parsed,
		"source":   srcRes,
		"proposal": proposal,
	}

	// 3. Optionally auto-create the Workspace/Lab via official workspace.API.Execute (itemstore owner).
	if autoCreate && proposal.Detected && s.options.Workspace != nil {
		projectID, taskID, sug, err := s.createStudioFromEmailProposal(r.Context(), scope, parsed, string(srcRes.ID), proposal)
		if err != nil {
			s.fail(w, err)
			return
		}
		resp["projectId"] = projectID
		if taskID != "" {
			resp["taskId"] = taskID
		}
		if sug != nil {
			resp["suggestion"] = *sug
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) createStudioFromEmailProposal(
	ctx context.Context,
	scope memory.Scope,
	parsed connectors.ParsedEmail,
	sourceID string,
	proposal connectors.StudioProposal,
) (string, string, *workspace.ProactiveSuggestion, error) {
	snap, err := s.options.Workspace.Snapshot(ctx, scope)
	if err != nil {
		return "", "", nil, err
	}
	rev := snap.Revision
	projectID := string(memory.NewID())
	state, err := s.options.Workspace.Execute(ctx, scope, workspace.Command{
		RequestID:        string(memory.NewID()),
		ExpectedRevision: rev,
		Type:             "addProject",
		ID:               projectID,
		Name:             proposal.ProjectTitle,
	})
	if err != nil {
		return "", "", nil, err
	}
	rev = state.Revision

	var notesBuf strings.Builder
	fmt.Fprintf(&notesBuf, "## 邮件来源\n- 主题：%s\n- 发件人：%s\n- 时间：%s\n", parsed.Subject, parsed.From, parsed.Date.Format("2006-01-02 15:04"))
	if len(proposal.Materials) > 0 {
		notesBuf.WriteString("\n## 随附资料\n")
		for _, m := range proposal.Materials {
			fmt.Fprintf(&notesBuf, "- %s\n", m)
		}
	}
	notesBuf.WriteString("\n## 原始要求\n")
	notesBuf.WriteString(parsed.BodyText)

	patchBytes, _ := json.Marshal(map[string]any{
		"goal": proposal.Goal,
	})
	if st, err := s.options.Workspace.Execute(ctx, scope, workspace.Command{
		RequestID:        string(memory.NewID()),
		ExpectedRevision: rev,
		Type:             "updateProject",
		ID:               projectID,
		Patch:            patchBytes,
	}); err == nil {
		rev = st.Revision
	}
	if st, err := s.options.Workspace.Execute(ctx, scope, workspace.Command{
		RequestID:        string(memory.NewID()),
		ExpectedRevision: rev,
		Type:             "setNotes",
		ID:               projectID,
		Text:             notesBuf.String(),
	}); err == nil {
		rev = st.Revision
	}

	if st, err := s.options.Workspace.Execute(ctx, scope, workspace.Command{
		RequestID:        string(memory.NewID()),
		ExpectedRevision: rev,
		Type:             "createDoc",
		Doc: &workspace.Doc{
			ID:      string(memory.NewID()),
			ThingID: projectID,
			Title:   "邮件要求与资料清单",
			Body:    notesBuf.String(),
			By:      "user",
		},
	}); err == nil {
		rev = st.Revision
	}

	taskID := string(memory.NewID())
	createdTaskID := ""
	if st, err := s.options.Workspace.Execute(ctx, scope, workspace.Command{
		RequestID:        string(memory.NewID()),
		ExpectedRevision: rev,
		Type:             "addTask",
		ID:               taskID,
		Title:            proposal.TaskTitle,
		ProjectID:        projectID,
		Due:              proposal.DueAt,
		Text:             proposal.EffortReason,
	}); err == nil {
		rev = st.Revision
		createdTaskID = taskID
		tpBytes, _ := json.Marshal(map[string]any{
			"estimatedHours": proposal.EstimatedHours,
		})
		if st2, err := s.options.Workspace.Execute(ctx, scope, workspace.Command{
			RequestID:        string(memory.NewID()),
			ExpectedRevision: rev,
			Type:             "updateTask",
			ID:               taskID,
			Patch:            tpBytes,
		}); err == nil {
			rev = st2.Revision
		}
		for _, stepText := range proposal.Checklist {
			if st3, err := s.options.Workspace.Execute(ctx, scope, workspace.Command{
				RequestID:        string(memory.NewID()),
				ExpectedRevision: rev,
				Type:             "addCheck",
				ID:               taskID,
				Text:             stepText,
			}); err == nil {
				rev = st3.Revision
			}
		}
	}

	var outSug *workspace.ProactiveSuggestion
	if p5, ok := s.phase5Store(); ok {
		startHint := ""
		if proposal.StartDate != "" {
			startHint = fmt.Sprintf("，建议最晚 %s 开始", proposal.StartDate)
		}
		sug, err := p5.CreateSuggestion(ctx, scope, workspace.ProactiveSuggestion{
			Kind:      "assignment",
			Title:     fmt.Sprintf("已为邮件《%s》准备好工作室%s", proposal.ProjectTitle, startHint),
			Reason:    proposal.Reason,
			ProjectID: projectID,
			TaskID:    createdTaskID,
			SourceID:  sourceID,
			DedupeKey: "assignment:" + parsed.MessageID,
			Meta: map[string]any{
				"startDate":      proposal.StartDate,
				"estimatedHours": proposal.EstimatedHours,
				"materials":      proposal.Materials,
			},
		})
		if err == nil {
			outSug = &sug
		}
	}
	return projectID, createdTaskID, outSug, nil
}
