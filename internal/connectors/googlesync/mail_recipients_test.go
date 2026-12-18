package googlesync

import (
	"context"
	"testing"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
)

type mailRecorder struct {
	memory.Sources
	record connectors.Record
}

func (r *mailRecorder) IngestConnectorRecord(_ context.Context, _ memory.Scope, _ string, rec connectors.Record) (memory.IngestResult, error) {
	r.record = rec
	return memory.IngestResult{}, nil
}

func TestGmailSyncPreservesAccountAndTransportRecipients(t *testing.T) {
	const account = "owner@example.org"
	headers := memory.MailHeaders{To: "team@example.org", Cc: account}
	batch := connectors.GmailFetchResult{
		Emails:  []connectors.ParsedEmail{{To: headers.To}},
		Records: []connectors.Record{{ID: "gmail:message", Branch: account, Mail: &headers}},
	}
	for _, backfill := range []bool{true, false} {
		var saved mailRecorder
		s := Service{Google: &connectors.GoogleGmailManager{}, Sources: &saved}
		out := Outcome{Backfill: backfill}
		s.ingestMessages(t.Context(), memory.Scope{OwnerID: memory.NewID()}, "", connectors.GoogleAccount{Email: account}, batch, false, false, &out)
		if out.Imported != 1 || saved.record.Branch != account || saved.record.Mail == nil || saved.record.Mail.To != "team@example.org" || saved.record.Mail.Cc != account {
			t.Fatal(out, saved.record.Mail)
		}
	}
}
