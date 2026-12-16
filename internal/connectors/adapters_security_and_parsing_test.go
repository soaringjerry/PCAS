package connectors

import (
	"bytes"
	"context"
	"net/http"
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

func TestWrappedDefaultTransportKeepsConnectorDialGuards(t *testing.T) {
	original := http.DefaultTransport
	http.DefaultTransport = struct{ http.RoundTripper }{original}
	t.Cleanup(func() { http.DefaultTransport = original })
	t.Setenv("PCAS_ALLOW_LOCAL_POLL", "true")
	for _, tc := range []struct {
		client *http.Client
		addr   string
	}{
		{NewXManager("").HTTP, "127.0.0.1:80"},
		{pollHTTPClient(time.Second), "169.254.169.254:80"},
	} {
		tr, ok := tc.client.Transport.(*http.Transport)
		if !ok || tr.DialContext == nil {
			t.Fatalf("missing guarded dialer on %T", tc.client.Transport)
		}
		if conn, err := tr.DialContext(t.Context(), "tcp", tc.addr); err == nil {
			conn.Close()
			t.Fatalf("allowed connection to %s", tc.addr)
		} else if err.Error() != "blocked_remote_host" {
			t.Fatalf("unexpected dial error for %s: %v", tc.addr, err)
		}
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

func TestParseICSRRuleExdateRecurrenceOverrideAndWindow(t *testing.T) {
	// 1. Weekly Mon/Wed class with EXDATE and a RECURRENCE-ID moved instance.
	ics := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:comp-lec-weekly",
		"SUMMARY:COMP3121 Algorithms Lecture",
		"LOCATION:CLB 7",
		"DTSTART:20261207T020000Z", // Monday
		"DTEND:20261207T040000Z",
		"RRULE:FREQ=WEEKLY;BYDAY=MO,WE;COUNT=4",
		"EXDATE:20261209T020000Z", // Skip Wednesday Dec 9
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:comp-lec-weekly",
		"RECURRENCE-ID:20261214T020000Z", // Override Monday Dec 14 -> moved to Dec 15
		"SUMMARY:COMP3121 Rescheduled Lecture",
		"DTSTART:20261215T050000Z",
		"DTEND:20261215T070000Z",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	wStart := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	wEnd := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	events, _, err := ParseICSInWindow([]byte(ics), "UTC", wStart, wEnd)
	if err != nil {
		t.Fatalf("ParseICSInWindow failed: %v", err)
	}
	// Original 4 instances: Dec 7, Dec 9 (exdate), Dec 14 (overridden), Dec 16 -> 2 from master + 1 override = 3 events.
	if len(events) != 3 {
		t.Fatalf("expected 3 expanded events (4 - 1 exdate - 1 override + 1 rescheduled), got %d: %+v", len(events), events)
	}
	if events[0].StartsAt.Format("2006-01-02") != "2026-12-07" ||
		events[1].StartsAt.Format("2006-01-02") != "2026-12-16" ||
		events[2].Title != "COMP3121 Rescheduled Lecture" {
		t.Fatalf("unexpected expanded sequence: %+v", events)
	}

	// 2. Unbounded recurring event starting years ago fast-forwards cleanly into current window.
	oldWeekly := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:weekly-standup",
		"SUMMARY:Weekly Sync",
		"DTSTART;TZID=Asia/Shanghai:20220103T100000",
		"DTEND;TZID=Asia/Shanghai:20220103T110000",
		"RRULE:FREQ=WEEKLY",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")
	winEvents, _, err := ParseICSInWindow([]byte(oldWeekly), "Asia/Shanghai",
		time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("ParseICSInWindow oldWeekly failed: %v", err)
	}
	// Mondays in Dec 2026: Dec 7, 14, 21, 28 -> 4 instances, all at 02:00 UTC (10:00 Shanghai).
	if len(winEvents) != 4 {
		t.Fatalf("expected 4 Mondays in Dec 2026, got %d: %+v", len(winEvents), winEvents)
	}
	for _, ev := range winEvents {
		if ev.StartsAt.UTC().Hour() != 2 {
			t.Fatalf("expected 10:00 Asia/Shanghai == 02:00 UTC, got %v", ev.StartsAt)
		}
	}
}

func TestStudioDetectRejectsNoiseFalsePositives(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	noiseCases := []struct {
		name string
		em   ParsedEmail
	}{
		{
			name: "github notification",
			em: ParsedEmail{
				From:     "notifications@github.com",
				Subject:  "[org/project] New issue: report bug due to nil pointer",
				BodyText: "Someone commented on your project report. Reply to this email directly.",
			},
		},
		{
			name: "credit card invoice due",
			em: ParsedEmail{
				From:     "billing@bank.com",
				Subject:  "Your monthly statement is ready - amount due 2026-12-20",
				BodyText: "Your credit card statement is available. Amount due: $420.00. Unsubscribe from paperless reminders.",
			},
		},
		{
			name: "weekly newsletter with report keyword",
			em: ParsedEmail{
				From:     "newsletter@technews.io",
				Subject:  "Weekly Digest: 2026 AI Industry Report",
				BodyText: "Read our latest project report in your browser. Click unsubscribe to manage preferences.",
			},
		},
		{
			name: "casual email mentioning project without deliverable cues",
			em: ParsedEmail{
				From:     "friend@gmail.example",
				Subject:  "Weekend coffee",
				BodyText: "How is your side project going? Let's catch up soon!",
			},
		},
	}
	for _, tc := range noiseCases {
		prop := AnalyzeEmailForStudio(tc.em, now)
		if prop.Detected {
			t.Errorf("noise case %q triggered false-positive StudioProposal: %+v", tc.name, prop)
		}
	}

	// Real work deliverable with explicit deadline + action cue still triggers cleanly.
	realWork := AnalyzeEmailForStudio(ParsedEmail{
		From:        "manager@company.com",
		Subject:     "Q4 Architecture Proposal Submission",
		BodyText:    "Please submit the final design report draft by 2026-12-18 (around 2000 words).",
		Attachments: []string{"Q4_Template.pdf"},
	}, now)
	if !realWork.Detected || realWork.DueAt == "" {
		t.Fatalf("expected real deliverable email to trigger proposal, got %+v", realWork)
	}
}

func TestPollSSRFBlockedByDefaultAndMetadataAlwaysBlocked(t *testing.T) {
	t.Setenv("PCAS_ALLOW_LOCAL_POLL", "")
	if err := syncHTTP(context.Background(), &syncStore{}, Lease{
		Connection: Connection{Name: "ssrf", Kind: "poll", URL: "http://127.0.0.1:9999/feed"},
	}); err == nil {
		t.Fatalf("expected syncHTTP to block 127.0.0.1 by default")
	}
	if !isAlwaysBlockedHostLiteral("169.254.169.254") || !isAlwaysBlockedHostLiteral("metadata.google.internal") {
		t.Fatalf("expected cloud metadata hosts to be unconditionally blocked")
	}
	res := TestConnection(context.Background(), ConfigureRequest{
		Name: "ssrf-ics", Kind: "calendar_ics", URL: "http://169.254.169.254/latest/meta-data", IntervalSeconds: 300,
	}, "UTC")
	if res.OK {
		t.Fatalf("expected TestConnection to block metadata URL, got %+v", res)
	}
}
