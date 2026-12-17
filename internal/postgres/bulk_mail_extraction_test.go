package postgres

import (
	"testing"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/interpretation/extraction"
)

func TestImportedBulkMailRetainsSourceWithoutAnExtractionModel(t *testing.T) {
	s, scope := testStore(t), owner()
	_, rec, err := connectors.ParseEmail([]byte("From: news@example.org\r\nSubject: Weekly sale\r\nList-Unsubscribe: <mailto:leave@example.org>\r\n\r\nSpecial offers"))
	if err != nil {
		t.Fatal(err)
	}
	src, err := s.IngestConnectorRecord(t.Context(), scope, "email-import", rec)
	if err != nil {
		t.Fatal(err)
	}
	job := leaseStage(t, s, scope, src.Ref, extraction.Stage)
	if err := (extraction.Service{Store: s.ExtractionStore()}).Process(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSource(t.Context(), scope, src.ID, src.Version)
	if err != nil || got.Source.Text != rec.Text || got.Context == nil || got.Context.Mail == nil || !got.Context.Mail.Bulk {
		t.Fatal(err, got.Context)
	}
}
