package connectors

import (
	"testing"
	"time"
)

func TestParseICSAndFoldedLines(t *testing.T) {
	raw := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:evt-comp-1\r\nSUMMARY:COMP3121 \r\n Lecture\r\nLOCATION:CLB 7\r\nDTSTART:20261210T020000Z\r\nDTEND:20261210T040000Z\r\nDESCRIPTION:Dynamic programming\\nBring notes\r\nEND:VEVENT\r\nBEGIN:VEVENT\r\nUID:evt-allday\r\nSUMMARY:Term Break\r\nDTSTART;VALUE=DATE:20261215\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	events, batch, err := ParseICS([]byte(raw), "UTC")
	if err != nil {
		t.Fatalf("ParseICS failed: %v", err)
	}
	if len(events) != 2 || len(batch.Records) != 2 {
		t.Fatalf("expected 2 events and 2 records, got %d / %d", len(events), len(batch.Records))
	}
	if events[0].Title != "COMP3121 Lecture" || events[0].Location != "CLB 7" {
		t.Fatalf("unexpected first event: %+v", events[0])
	}
	if !events[1].AllDay || events[1].Title != "Term Break" {
		t.Fatalf("expected all-day event, got %+v", events[1])
	}
}

func TestParseEmailAndAnalyzeSchoolAssignment(t *testing.T) {
	eml := "From: Prof Smith <smith@university.edu>\r\n" +
		"To: Student <student@university.edu>\r\n" +
		"Subject: COMP3121 Assignment 2 Released\r\n" +
		"Date: Sun, 06 Dec 2026 09:00:00 +0000\r\n" +
		"Message-ID: <assign2-2026@university.edu>\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"B123\"\r\n\r\n" +
		"--B123\r\n" +
		"Content-Type: text/plain; charset=\"utf-8\"\r\n\r\n" +
		"Hi class, COMP3121 Assignment 2 is due in 7 days. Please write a 2000 words report.\r\n" +
		"--B123\r\n" +
		"Content-Type: application/pdf; name=\"Spec.pdf\"\r\n" +
		"Content-Disposition: attachment; filename=\"Spec.pdf\"\r\n\r\n" +
		"%PDF-1.4\r\n" +
		"--B123--\r\n"

	parsed, rec, err := ParseEmail([]byte(eml))
	if err != nil {
		t.Fatalf("ParseEmail failed: %v", err)
	}
	if parsed.Subject != "COMP3121 Assignment 2 Released" || len(parsed.Attachments) != 1 || parsed.Attachments[0] != "Spec.pdf" {
		t.Fatalf("unexpected parsed email: %+v", parsed)
	}
	if rec.EpisodeKey != "email-thread:assign2-2026@university.edu" || len(rec.MissingAttachments) != 1 {
		t.Fatalf("unexpected record: %+v", rec)
	}

	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	prop := AnalyzeEmailForStudio(parsed, now)
	if !prop.Detected {
		t.Fatalf("expected school assignment to be detected: %+v", prop)
	}
	if prop.DueAt == "" || prop.StartDate == "" || prop.EstimatedHours < 4 {
		t.Fatalf("expected due, startDate, and hours >= 4, got %+v", prop)
	}
	if len(prop.Materials) != 1 || prop.Materials[0] != "Spec.pdf" {
		t.Fatalf("expected Spec.pdf material, got %+v", prop.Materials)
	}
}

func TestParseYufoloAndIMArchives(t *testing.T) {
	yufoloJSON := `{"session_id":"sess-9","title":"Sprint Sync","started_at":"2026-12-06T08:00:00Z","segments":[{"speaker":"Sam","text":"Let us ship Phase 5 today.","start":0},{"speaker":"Alex","text":"Agreed, calendar conflicts first.","start":12}]}`
	b, matched, err := ParseYufoloOrTranscript("sync.json", []byte(yufoloJSON))
	if err != nil || !matched || len(b.Records) != 1 {
		t.Fatalf("expected 1 yufolo record, matched=%v err=%v len=%d", matched, err, len(b.Records))
	}
	if b.Records[0].EpisodeKey != "yufolo:sess-9" {
		t.Fatalf("unexpected episode key: %s", b.Records[0].EpisodeKey)
	}

	tgJSON := `{"name":"Study Group","type":"personal_chat","id":42,"messages":[{"id":1,"type":"message","date":"2026-12-06T10:00:00","from":"Jerry","text":"Meet at the library at 3pm"},{"id":2,"type":"message","date":"2026-12-06T10:02:00","from":"Sam","text":["Sounds good! ",{"type":"bold","text":"See you"}]}]}`
	tb, tMatched, err := ParseIMArchive("result.json", []byte(tgJSON))
	if err != nil || !tMatched || len(tb.Records) != 2 {
		t.Fatalf("expected 2 telegram records, matched=%v err=%v len=%d", tMatched, err, len(tb.Records))
	}

	waTXT := "[2026/12/06, 10:00:00] Jerry: Library study session?\n[2026/12/06, 10:01:00] Sam: Yes, bringing notes\n"
	wb, wMatched, err := ParseIMArchive("_chat.txt", []byte(waTXT))
	if err != nil || !wMatched || len(wb.Records) != 2 {
		t.Fatalf("expected 2 whatsapp records, matched=%v err=%v len=%d", wMatched, err, len(wb.Records))
	}
}

func TestCheckConfigurationForNativeConnectorKinds(t *testing.T) {
	valid := []ConfigureRequest{
		{Name: "School IMAP", Kind: "email_imap", TokenEnv: "PCAS_CONNECTOR_IMAP_PASS", IntervalSeconds: 300, Config: map[string]any{"host": "imap.uni.edu", "username": "me@uni.edu"}},
		{Name: "Class ICS", Kind: "calendar_ics", URL: "webcal://uni.edu/timetable.ics", IntervalSeconds: 600},
		{Name: "Yufolo Push", Kind: "yufolo", IntervalSeconds: 300},
		{Name: "IM Bridge", Kind: "im", IntervalSeconds: 300},
		{Name: "Phone Sensors", Kind: "phone", IntervalSeconds: 300},
	}
	for _, cfg := range valid {
		if err := CheckConfiguration(cfg); err != nil {
			t.Fatalf("expected %s to be valid, got %v", cfg.Name, err)
		}
	}
	if err := CheckConfiguration(ConfigureRequest{Name: "Bad IMAP", Kind: "email_imap", IntervalSeconds: 300, Config: map[string]any{"host": "imap.uni.edu"}}); err == nil {
		t.Fatalf("expected missing username/token_env IMAP config to fail")
	}
}
