package googlesync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type existingExternalIDsReader interface {
	ExistingExternalIDs(context.Context, memory.Scope, string, []string) (map[string]bool, error)
}

type connectorRecordIngester interface {
	IngestConnectorRecord(context.Context, memory.Scope, string, connectors.Record) (memory.IngestResult, error)
}

type DerivedAttachmentIngester interface {
	IngestDerivedAttachment(context.Context, memory.Scope, memory.IngestRequest, memory.Ref, io.Reader) (memory.IngestResult, error)
	IngestDerivedText(context.Context, memory.Scope, memory.IngestRequest, memory.Ref) (memory.IngestResult, error)
}

func (s Service) findExistingExternalIDs(ctx context.Context, scope memory.Scope, connector string, ids []string) (map[string]bool, error) {
	for _, cand := range []any{s.Connectors, s.Workspace, s.Sources} {
		if r, ok := cand.(existingExternalIDsReader); ok {
			return r.ExistingExternalIDs(ctx, scope, connector, ids)
		}
	}
	return nil, nil
}

func (s Service) IngestRecord(ctx context.Context, scope memory.Scope, connector string, rec connectors.Record) (memory.IngestResult, error) {
	for _, cand := range []any{s.Connectors, s.Workspace, s.Sources} {
		if ing, ok := cand.(connectorRecordIngester); ok {
			return ing.IngestConnectorRecord(ctx, scope, connector, rec)
		}
	}
	return s.Sources.Ingest(ctx, scope, memory.IngestRequest{
		Connector:       connector,
		ExternalID:      rec.ID,
		ExternalVersion: rec.Version,
		Title:           rec.Title,
		Text:            rec.Text,
		MediaType:       rec.MediaType,
		ExpressedAt:     rec.ExpressedAt,
	})
}

func (s Service) findDerivedIngester() (DerivedAttachmentIngester, bool) {
	for _, cand := range []any{s.Attachments, s.Connectors, s.Workspace} {
		if ing, ok := cand.(DerivedAttachmentIngester); ok {
			return ing, true
		}
	}
	return nil, false
}

func (s Service) ingestMessages(ctx context.Context, scope memory.Scope, accessToken string, acc connectors.GoogleAccount, fetchRes connectors.GmailFetchResult, syncAtt, autoStudio bool, out *Outcome) {
	ownerID := string(scope.OwnerID)
	backfill := out.Backfill
	out.Duplicates = fetchRes.SkippedExisting
	if backfill {
		out.Duplicates += fetchRes.FoldedCI
	}
	out.Failed = fetchRes.FetchErrors
	now := time.Now().UTC()
	out.Gaps = append([]string{}, fetchRes.Gaps...)
	out.Items = make([]EmailBrief, 0, min(len(fetchRes.Records), 100))
	derivedIng, _ := s.findDerivedIngester()
	p5, hasP5 := s.Workspace.(workspace.Phase5Store)

	const maxAttachmentsPerSync = 50
	for i, rec := range fetchRes.Records {
		if ctx.Err() != nil {
			out.Failed += len(fetchRes.Records) - i
			break
		}
		parsed := fetchRes.Emails[i]
		brief := EmailBrief{
			ExternalID:  rec.ID,
			Title:       rec.Title,
			From:        parsed.From,
			Date:        parsed.Date.UTC().Format(time.RFC3339),
			Attachments: parsed.Attachments,
		}
		srcRes, ierr := s.IngestRecord(ctx, scope, "gmail", rec)
		if errors.Is(ierr, memory.ErrBlocked) {
			out.Blocked++
			if backfill {
				out.Failed++
			}
			brief.Status = "blocked"
			if len(out.Items) < 100 {
				out.Items = append(out.Items, brief)
			}
			continue
		}
		if ierr != nil {
			out.Failed++
			brief.Status = "failed"
			if len(out.Gaps) < 25 {
				out.Gaps = append(out.Gaps, fmt.Sprintf("ingest %s: %v", rec.ID, ierr))
			}
			if len(out.Items) < 100 {
				out.Items = append(out.Items, brief)
			}
			continue
		}
		brief.SourceID = string(srcRes.ID)
		if srcRes.Duplicate {
			out.Duplicates++
			brief.Status = "duplicate"
			if len(out.Items) < 100 {
				out.Items = append(out.Items, brief)
			}
			continue
		}
		out.Imported++
		brief.Status = "imported"

		// Download & ingest supported attachments (PDF, images, audio, ICS, text/md/csv).
		skipHistorical := backfill && !acc.BackfillAttachments && connectors.HistoricalEmail(parsed.Date, now)
		if syncAtt && !skipHistorical && out.AttachmentsImported < maxAttachmentsPerSync {
			atts := fetchRes.Attachments[rec.ID]
			perEmail := 0
			for _, att := range atts {
				if perEmail >= 5 || out.AttachmentsImported >= maxAttachmentsPerSync {
					break
				}
				rawAtt, aerr := s.Google.FetchGmailAttachment(ctx, accessToken, att.MessageID, att.AttachmentID)
				if aerr != nil {
					if len(out.Gaps) < 25 {
						out.Gaps = append(out.Gaps, fmt.Sprintf("attachment %s: download failed", att.Filename))
					}
					continue
				}
				perEmail++

				events, imported := ingestAttachment(ctx, scope, p5, derivedIng, rec, srcRes.Ref, att, rawAtt)
				if imported {
					out.CalendarEvents += events
					out.AttachmentsImported++
					brief.AttachmentsImported++
				}
			}
		}

		proposal := connectors.AnalyzeEmailForStudio(parsed, now)
		if proposal.Detected {
			brief.ProposalDetected = true
			out.Proposals = append(out.Proposals, proposal)
			if autoStudio && s.Workspace != nil {
				if _, _, _, cerr := s.CreateStudio(ctx, scope, parsed, string(srcRes.ID), proposal); cerr == nil {
					out.StudiosCreated++
				}
			} else if hasP5 {
				_, _ = p5.CreateSuggestion(ctx, scope, workspace.ProactiveSuggestion{
					Kind:      "assignment",
					Title:     connectors.FormatAssignmentSuggestionTitle("Gmail", proposal),
					Reason:    proposal.Reason,
					SourceID:  string(srcRes.ID),
					DedupeKey: "assignment:" + parsed.MessageID,
					Meta: map[string]any{
						"startDate":      proposal.StartDate,
						"estimatedHours": proposal.EstimatedHours,
						"materials":      proposal.Materials,
					},
				})
			}
		}

		if len(out.Items) < 100 {
			out.Items = append(out.Items, brief)
		}
		if (i+1)%5 == 0 || i+1 == len(fetchRes.Records) {
			s.Google.UpdateSyncProgress(ownerID, func(p *connectors.GmailSyncProgress) {
				p.Imported = out.Imported
				p.Duplicates = out.Duplicates
				p.Attachments = out.AttachmentsImported
				p.Errors = out.Failed
			})
		}
	}
}

// ingestAttachment returns the number of calendar events and whether the
// attachment was saved. Only successful imports consume the batch allowance.
func ingestAttachment(ctx context.Context, scope memory.Scope, calendar workspace.Phase5Store, derived DerivedAttachmentIngester,
	rec connectors.Record, parent memory.Ref, att connectors.GmailAttachmentRef, data []byte) (int, bool) {
	kind, mime := connectors.ClassifyGmailAttachment(att.Filename, att.MimeType)
	if kind == "ics" {
		if calendar == nil {
			return 0, false
		}
		events, _, err := connectors.ParseICS(data, "UTC")
		if err != nil || len(events) == 0 {
			return 0, false
		}
		n, err := calendar.UpsertCalendarEvents(ctx, scope, "", events)
		return n, err == nil
	}
	if derived == nil {
		return 0, false
	}
	req := memory.IngestRequest{
		Connector:       "gmail-attachment",
		ExternalID:      fmt.Sprintf("%s:att:%s", rec.ID, att.AttachmentID),
		ExternalVersion: "1",
		Title:           fmt.Sprintf("%s · %s", rec.Title, att.Filename),
		MediaType:       mime,
		ExpressedAt:     rec.ExpressedAt,
	}
	switch kind {
	case "text":
		body := strings.TrimSpace(string(data))
		if len(body) == 0 {
			return 0, false
		}
		req.Text = body
		if len([]rune(body)) > 30000 {
			req.Text = string([]rune(body)[:30000])
		}
		_, err := derived.IngestDerivedText(ctx, scope, req, parent)
		return 0, err == nil
	case "binary":
		_, err := derived.IngestDerivedAttachment(ctx, scope, req, parent, bytes.NewReader(data))
		return 0, err == nil
	default:
		return 0, false
	}
}

// CreateStudio uses the same workspace commands for Gmail and uploaded mail.
func (s Service) CreateStudio(
	ctx context.Context,
	scope memory.Scope,
	parsed connectors.ParsedEmail,
	sourceID string,
	proposal connectors.StudioProposal,
) (string, string, *workspace.ProactiveSuggestion, error) {
	snap, err := s.Workspace.Snapshot(ctx, scope)
	if err != nil {
		return "", "", nil, err
	}
	rev := snap.Revision
	projectID := string(memory.NewID())
	state, err := s.Workspace.Execute(ctx, scope, workspace.Command{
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
	if st, err := s.Workspace.Execute(ctx, scope, workspace.Command{
		RequestID:        string(memory.NewID()),
		ExpectedRevision: rev,
		Type:             "updateProject",
		ID:               projectID,
		Patch:            patchBytes,
	}); err == nil {
		rev = st.Revision
	}
	if st, err := s.Workspace.Execute(ctx, scope, workspace.Command{
		RequestID:        string(memory.NewID()),
		ExpectedRevision: rev,
		Type:             "setNotes",
		ID:               projectID,
		Text:             notesBuf.String(),
	}); err == nil {
		rev = st.Revision
	}

	if st, err := s.Workspace.Execute(ctx, scope, workspace.Command{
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
	if st, err := s.Workspace.Execute(ctx, scope, workspace.Command{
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
		if st2, err := s.Workspace.Execute(ctx, scope, workspace.Command{
			RequestID:        string(memory.NewID()),
			ExpectedRevision: rev,
			Type:             "updateTask",
			ID:               taskID,
			Patch:            tpBytes,
		}); err == nil {
			rev = st2.Revision
		}
		for _, stepText := range proposal.Checklist {
			if st3, err := s.Workspace.Execute(ctx, scope, workspace.Command{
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
	if p5, ok := s.Workspace.(workspace.Phase5Store); ok {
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
