package googlesync

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
)

type attachmentRecorder struct {
	req    memory.IngestRequest
	parent memory.Ref
	data   string
}

func (a *attachmentRecorder) IngestDerivedText(_ context.Context, _ memory.Scope, req memory.IngestRequest, parent memory.Ref) (memory.IngestResult, error) {
	a.req, a.parent = req, parent
	return memory.IngestResult{}, nil
}

func (a *attachmentRecorder) IngestDerivedAttachment(_ context.Context, _ memory.Scope, req memory.IngestRequest, parent memory.Ref, r io.Reader) (memory.IngestResult, error) {
	data, err := io.ReadAll(r)
	a.req, a.parent, a.data = req, parent, string(data)
	return memory.IngestResult{}, err
}

func TestGmailAttachmentsPreserveSourceIdentityAndNormalizeMedia(t *testing.T) {
	rec := connectors.Record{ID: "gmail:message", Title: "Report"}
	parent := memory.Ref{ID: memory.NewID(), Version: 2}
	for _, tc := range []struct{ name, mime, media, text, data string }{
		{"Notes.MD", "application/octet-stream", "text/plain", "notes", ""},
		{"caption.txt", "text/plain; charset=utf-8", "text/plain", "notes", ""},
		{"photo.jpg", "image/jpg", "image/jpeg", "", " notes "},
		{"report.pdf", "application/octet-stream", "application/pdf", "", " notes "},
		{"audio.m4a", "audio/x-m4a", "audio/mp4", "", " notes "},
	} {
		var saved attachmentRecorder
		att := connectors.GmailAttachmentRef{Filename: tc.name, MimeType: tc.mime, AttachmentID: "id"}
		events, ok := ingestAttachment(t.Context(), memory.Scope{}, nil, &saved, rec, parent, att, []byte(" notes "))
		if !ok || events != 0 || saved.parent != parent || saved.req.ExternalID != "gmail:message:att:id" ||
			saved.req.MediaType != tc.media || saved.req.Text != tc.text || saved.data != tc.data {
			t.Errorf("%s: %+v", tc.name, saved)
		}
	}
}

func TestGmailTextAttachmentLimitCountsRunesAndSkipsEmptyParts(t *testing.T) {
	var saved attachmentRecorder
	att := connectors.GmailAttachmentRef{Filename: "notes.txt"}
	text := strings.Repeat("é", 30000)
	for _, body := range []string{" ", text + "!"} {
		_, ok := ingestAttachment(t.Context(), memory.Scope{}, nil, &saved, connectors.Record{}, memory.Ref{}, att, []byte(body))
		if ok != (body != " ") {
			t.Fatalf("unexpected import status %t for %d bytes", ok, len(body))
		}
	}
	if saved.req.Text != text {
		t.Fatalf("saved %d bytes", len(saved.req.Text))
	}
}
