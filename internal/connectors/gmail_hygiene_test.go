package connectors

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestIsAutomatedSocialNoiseFiltersThirdPartyBroadcastsAndKeepsRealMail(t *testing.T) {
	if !IsAutomatedSocialNoise("LinkedIn <updates-noreply@linkedin.com>", "Ai Horikoshi shared a post", "auto-generated", "bulk", "") {
		t.Fatal("expected LinkedIn feed update to be filtered as social noise")
	}
	if !IsAutomatedSocialNoise("Duolingo <no-reply@duolingo.com>", "Kory Lum reached a 1,111 day streak!", "auto-generated", "bulk", "") {
		t.Fatal("expected Duolingo friend streak nudge to be filtered as social noise")
	}
	if IsAutomatedSocialNoise("Alice Chen <alice@monash.edu>", "PSY2042 Assignment 1 Re-mark Decision", "", "", "") {
		t.Fatal("direct academic email must never be filtered")
	}
	if IsAutomatedSocialNoise("Anthropic Billing <billing@anthropic.com>", "Your Claude Pro subscription receipt", "auto-generated", "", "") {
		t.Fatal("transactional billing email must never be filtered")
	}
	if IsAutomatedSocialNoise("GitHub <notifications@github.com>", "[soaringjerry/PCAS] Run failed: memory - main (d7ced96)", "auto-generated", "list", "<PCAS.soaringjerry.github.com>") {
		t.Fatal("GitHub CI alerts should go to CI folding, not social noise filter")
	}
}

func TestFoldCIMachineEmailsCollapsesMatrixIntoOneSummary(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	emails := make([]ParsedEmail, 0, 17)
	records := make([]Record, 0, 17)
	for i := 0; i < 16; i++ {
		outcome := "succeeded"
		jobLine := fmt.Sprintf("* postgres (%d): succeeded", i)
		if i == 4 || i == 6 || i == 8 || i == 10 || i == 11 {
			outcome = "failed"
			jobLine = fmt.Sprintf("* postgres (%d): failed", i)
		}
		subj := fmt.Sprintf("[soaringjerry/PCAS] Run %s: memory - main (d7ced96)", outcome)
		em := ParsedEmail{
			MessageID: fmt.Sprintf("ci-%d", i),
			From:      "GitHub <notifications@github.com>",
			Subject:   subj,
			Date:      now.Add(time.Duration(i) * time.Second),
			BodyText:  "Workflow run failed.\n" + jobLine + "\nhttps://github.com/soaringjerry/PCAS/actions/runs/987654321",
		}
		emails = append(emails, em)
		records = append(records, Record{ID: "gmail:" + em.MessageID, Title: subj, Text: em.BodyText})
	}
	emails = append(emails, ParsedEmail{MessageID: "real-1", From: "prof@monash.edu", Subject: "SCI1000 feedback", Date: now, BodyText: "Great infographic."})
	records = append(records, Record{ID: "gmail:real-1", Title: "SCI1000 feedback", Text: "Great infographic."})

	outEmails, outRecs, folded := FoldCIMachineEmails(emails, records)
	if folded != 15 || len(outEmails) != 2 || len(outRecs) != 2 {
		t.Fatalf("folded=%d len(emails)=%d len(recs)=%d", folded, len(outEmails), len(outRecs))
	}
	if !strings.HasPrefix(outRecs[0].ID, "gmail-ci:") || !strings.Contains(outRecs[0].Text, "共折叠 16 封 CI 通知") || !strings.Contains(outRecs[0].Text, "失败 5") || !strings.Contains(outRecs[0].Text, "postgres (4)") {
		t.Fatalf("unexpected folded CI record: %+v", outRecs[0])
	}
	if outRecs[1].ID != "gmail:real-1" {
		t.Fatalf("non-CI email should be preserved untouched: %+v", outRecs[1])
	}
}

func TestCleanEmailBodyURLsFoldsLongTrackingAndOAuthLinks(t *testing.T) {
	in := "点击确认：https://accounts.example.com/oauth2/callback?code=4/0AeanS0abcdefghijklmnopqrstuvwxyz1234567890&state=abcdef0123456789012345678901234567890&scope=openid\n文档见 https://pcas.dev/docs"
	got := CleanEmailBodyURLs(in)
	if !strings.Contains(got, "https://accounts.example.com/oauth2/callback…[链接已折叠]") {
		t.Fatalf("expected folded OAuth URL, got %q", got)
	}
	if !strings.Contains(got, "https://pcas.dev/docs") {
		t.Fatalf("normal short URL was broken: %q", got)
	}
}
