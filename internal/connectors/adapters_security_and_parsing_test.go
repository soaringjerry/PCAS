package connectors

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

func TestParseICSHandlesShortDatesValarmQuotedTZIDAndWindowsTZ(t *testing.T) {
	ics := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:short-date-no-panic",
		"SUMMARY:Short Date Event",
		"DTSTART;VALUE=DATE:2026",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:with-valarm",
		"SUMMARY:Real Lecture",
		"DESCRIPTION:Bring laptop",
		"DTSTART;TZID=\"China Standard Time\":20261210T090000",
		"DTEND;TZID=\"China Standard Time\":20261210T110000",
		"BEGIN:VALARM",
		"TRIGGER:-PT15M",
		"SUMMARY:Alarm Summary Must Not Overwrite Event",
		"DESCRIPTION:Alarm Description Must Not Overwrite Event",
		"END:VALARM",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	events, _, err := ParseICS([]byte(ics), "UTC")
	if err != nil {
		t.Fatalf("ParseICS failed: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 valid event (short malformed date skipped without panic), got %d: %+v", len(events), events)
	}
	ev := events[0]
	if ev.Title != "Real Lecture" {
		t.Fatalf("VALARM overwrote event title: got %q", ev.Title)
	}
	if ev.Description != "Bring laptop" {
		t.Fatalf("VALARM overwrote event description: got %q", ev.Description)
	}
	// 09:00 Asia/Shanghai == 01:00 UTC.
	if ev.StartsAt.UTC().Hour() != 1 {
		t.Fatalf("expected Windows TZID China Standard Time 09:00 -> 01:00 UTC, got %s", ev.StartsAt.UTC().Format(time.RFC3339))
	}
}

func TestSSRFHostGuardBlocksPrivateAndMetadataHosts(t *testing.T) {
	blocked := []string{
		"localhost",
		"127.0.0.1",
		"169.254.169.254",
		"10.0.0.5",
		"192.168.1.1",
		"::1",
		"metadata.google.internal",
	}
	for _, host := range blocked {
		if !isBlockedHostLiteral(host) {
			t.Fatalf("expected host %q to be blocked", host)
		}
	}
	if isBlockedHostLiteral("api.example.com") {
		t.Fatalf("expected public host api.example.com not to be blocked")
	}
}

func TestIMAPRejectsCRLFInjectionAndInvalidPort(t *testing.T) {
	if err := syncIMAP(context.Background(), nil, Lease{
		Connection: Connection{
			Name: "evil",
			Kind: "email_imap",
			Config: map[string]any{
				"host":     "imap.example.com\r\nA002 LOGOUT",
				"username": "user@example.com",
				"port":     993,
			},
		},
	}); err == nil {
		t.Fatalf("expected CR/LF in host to be rejected")
	}

	if err := syncIMAP(context.Background(), nil, Lease{
		Connection: Connection{
			Name: "badport",
			Kind: "email_imap",
			Config: map[string]any{
				"host":     "imap.example.com",
				"username": "user@example.com",
				"port":     "99999",
			},
		},
	}); err == nil {
		t.Fatalf("expected out-of-range port to be rejected")
	}
}

func TestArchiveStreamRoutesEmlIcsYufoloAndTelegramJSON(t *testing.T) {
	ctx := context.Background()

	t.Run("telegram_json_preserves_large_int64_ids", func(t *testing.T) {
		payload := `{"name":"Study Group","type":"private_supergroup","id":1001987654321098,"messages":[{"id":9007199254740993,"type":"message","date":"2026-12-06T10:00:00","from":"Alice","text":"Assignment due Friday"}]}`
		batch, ok, err := ParseIMArchive("result.json", []byte(payload))
		if err != nil || !ok {
			t.Fatalf("ParseIMArchive failed: ok=%v err=%v", ok, err)
		}
		if len(batch.Records) != 1 || !strings.Contains(batch.Records[0].ID, "9007199254740993") {
			t.Fatalf("large int64 message id lost precision: %+v", batch.Records)
		}
		arch, err := OpenArchive(ctx, "result.json", bytes.NewReader([]byte(payload)))
		if err != nil {
			t.Fatalf("OpenArchive telegram failed: %v", err)
		}
		defer arch.Close()
		if arch.Preview.Messages != 1 {
			t.Fatalf("expected 1 message in telegram archive preview, got %+v", arch.Preview)
		}
	})

	t.Run("yufolo_json_transcript", func(t *testing.T) {
		payload := `{"title":"Lab Meeting","utterances":[{"speaker":"Prof","text":"Submit milestone next week","start":"00:01:12"}]}`
		arch, err := OpenArchive(ctx, "meeting.json", bytes.NewReader([]byte(payload)))
		if err != nil {
			t.Fatalf("OpenArchive yufolo failed: %v", err)
		}
		defer arch.Close()
		if arch.Preview.Messages != 1 {
			t.Fatalf("expected 1 message in yufolo archive preview, got %+v", arch.Preview)
		}
	})

	t.Run("eml_legacy_routing", func(t *testing.T) {
		eml := "From: prof@uni.edu\r\nSubject: HW1\r\nDate: Mon, 07 Dec 2026 09:00:00 +0000\r\n\r\nPlease submit HW1."
		arch, err := OpenArchive(ctx, "hw1.eml", bytes.NewReader([]byte(eml)))
		if err != nil {
			t.Fatalf("OpenArchive eml failed: %v", err)
		}
		defer arch.Close()
		if arch.Preview.Messages != 1 {
			t.Fatalf("expected 1 message in eml archive preview, got %+v", arch.Preview)
		}
	})
}

func TestWhatsAppPreservesMultilineMessages(t *testing.T) {
	txt := "[12/06/2026, 09:30:15] Alice: Line one\nLine two continuation\n[12/06/2026, 09:31:00] Bob: Got it"
	batch, ok, err := ParseIMArchive("wa.txt", []byte(txt))
	if err != nil || !ok {
		t.Fatalf("ParseIMArchive whatsapp failed: ok=%v err=%v", ok, err)
	}
	recs := batch.Records
	if len(recs) != 2 {
		t.Fatalf("expected 2 records, got %d", len(recs))
	}
	if !strings.Contains(recs[0].Text, "Line one\nLine two continuation") {
		t.Fatalf("expected multiline continuation preserved, got %q", recs[0].Text)
	}
}

func TestStudioDetectRejectsInvalidCalendarDate(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	prop := AnalyzeEmailForStudio(ParsedEmail{
		Subject:  "Course Assignment 1",
		BodyText: "Please submit your assignment by 2026-02-31.",
	}, now)
	if prop.DueAt != "" {
		t.Fatalf("expected impossible date 2026-02-31 not to roll over into March, got %q", prop.DueAt)
	}
}
