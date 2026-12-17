package extraction

import (
	"slices"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestBulkMailSkipsExtractionBeforeConversationOrWindowing(t *testing.T) {
	for _, imported := range []bool{false, true} {
		f := &fake{imported: imported, notConfigured: true, source: source("email-import", strings.Repeat("Sale ", 10000), &memory.SourceContext{Role: "email", Conversation: "thread", Mail: &memory.MailHeaders{Bulk: true}})}
		if err := run(f, job); err != nil || !slices.Equal(f.log, []string{"empty"}) || f.modelInput != "" || len(f.starts) != 0 {
			t.Fatal(err, f.log)
		}
	}
}

func TestOperationalAndDirectBulkMailStillExtractsWithoutTransportMetadata(t *testing.T) {
	for _, tc := range []struct {
		body string
		h    memory.MailHeaders
	}{
		{"Invoice due", memory.MailHeaders{}}, {"Security alert", memory.MailHeaders{}}, {"Assignment feedback", memory.MailHeaders{}},
		{"Friday", memory.MailHeaders{Sent: true}}, {"Friday", memory.MailHeaders{References: "<parent@example.org>"}}, {"Friday", memory.MailHeaders{InReplyTo: "<parent@example.org>"}},
	} {
		tc.h.Bulk = true
		tc.h.ListUnsubscribe = "<mailto:leave@example.org>"
		f := &fake{source: source("connection:mail", tc.body, &memory.SourceContext{Role: "email", Mail: &tc.h}), answer: `{"signals":[],"items":[]}`}
		if err := run(f, job); err != nil || f.modelInput == "" || strings.Contains(f.modelInput, "example.org") {
			t.Fatal(tc, err, f.log)
		}
	}
}
