package connectors

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestGmailAndIMAPFilterBroadcastsAndRetainImportantMail(t *testing.T) {
	for _, tc := range []struct {
		from, subject, extra string
		drop                 bool
	}{
		{"news@example.org", "Weekend sale", "List-Unsubscribe: <mailto:leave@example.org>", true},
		{"news@example.org", "Monthly newsletter", "Precedence: bulk", true},
		{"news@example.org", "Monthly newsletter", "List-ID: <news.example.org>", true},
		{"updates-noreply@linkedin.com", "Feed update", "Auto-Submitted: auto-generated", true},
		{"messages-noreply@linkedin.com", "People you may know", "Auto-Submitted: auto-generated", true},
		{"updates-noreply@linkedin.com", "Security alert", "Precedence: bulk", false},
		{"news@example.org", "Invoice attached", "Precedence: bulk", false},
		{"billing@example.org", "Your statement", "Precedence: bulk", false},
		{"news@example.org", "Re: Friday", "Precedence: bulk", false},
		{"news@example.org", "Friday", "Precedence: bulk\r\nIn-Reply-To: <prior@example.org>", false},
		{"news@example.org", "Friday", "Precedence: bulk\r\nReferences: <prior@example.org>", false},
		{"professor@example.edu", "Office hours", "Precedence: bulk", false},
		{"course@example.edu", "Assignment feedback", "List-Unsubscribe: <mailto:leave@example.edu>", false},
		{"news@example.org", "Domain renewal", "Precedence: bulk", false},
		{"news@example.org", "Partnership proposal", "Precedence: bulk", false},
	} {
		t.Run(tc.subject, func(t *testing.T) {
			headers := "From: " + tc.from + "\r\nSubject: " + tc.subject + "\r\n" + tc.extra
			raw := []byte(headers + "\r\n\r\nDetails inside.")
			batch, emails := imapBatch("account", "INBOX", 10, []int64{11}, false, func(int64) ([]byte, error) { return raw, nil })
			if (len(batch.Records) == 0) != tc.drop || len(batch.Records) != len(emails) || batch.NextCursor != "11" {
				t.Fatal("IMAP", batch)
			}
			var fields []map[string]string
			for _, line := range strings.Split(headers, "\r\n") {
				k, v, _ := strings.Cut(line, ": ")
				fields = append(fields, map[string]string{"name": k, "value": v})
			}
			data, _ := json.Marshal(fields)
			gm := gmailMessageResp{ID: "message", Snippet: "Details inside."}
			if err := json.Unmarshal(data, &gm.Payload.Headers); err != nil {
				t.Fatal(err)
			}
			for _, backfill := range []bool{true, false} {
				if _, _, _, drop := gmailRespToParsedWithAccountChecked(gm, "account", backfill); drop != tc.drop {
					t.Fatal("Gmail", backfill, drop)
				}
			}
		})
	}
}

func TestEMLPreservesTransportMetadataAndCleansBodyBeforeStorage(t *testing.T) {
	raw := "From: news@example.org\r\nSubject: Digest\r\nList-Unsubscribe: <mailto:leave@example.org>\r\nPrecedence: Bulk\r\nAuto-Submitted: auto-generated\r\nReferences: <root@example.org>\r\nIn-Reply-To: <parent@example.org>\r\n\r\nhttps://example.org/go?token=" + strings.Repeat("z", 200)
	mail, rec, err := ParseEmail([]byte(raw))
	if err != nil || strings.Contains(mail.BodyText, "token=") || strings.Contains(rec.Text, "token=") || !strings.Contains(mail.BodyText, "https://example.org/go") {
		t.Fatal(err, mail)
	}
	h := rec.Mail
	if !h.Bulk || h.InReplyTo != "<parent@example.org>" || h.References != "<root@example.org>" || h.Precedence != "Bulk" || h.AutoSubmitted != "auto-generated" || h.ListUnsubscribe != "<mailto:leave@example.org>" {
		t.Fatal(h)
	}
}

func TestIMAPFoldsMatrixBeforeProposalsAndStopsCursorAtFetchGap(t *testing.T) {
	batch, emails := imapBatch("account", "INBOX", 3, []int64{4, 5, 6, 7}, true, func(uid int64) ([]byte, error) {
		if uid == 6 {
			return nil, errors.New("fetch failed")
		}
		return []byte(fmt.Sprintf("From: notifications@github.com\r\nMessage-ID: <%d@example.org>\r\nSubject: [example/test] Run failed: build - main (abcdef0)\r\nList-Unsubscribe: <mailto:leave@example.org>\r\n\r\n* test%d: failed", uid, uid)), nil
	})
	if len(batch.Records) != 1 || len(emails) != 1 || !batch.HasMore || batch.NextCursor != "5" || len(batch.Gaps) != 1 {
		t.Fatal(batch, emails)
	}
	for _, job := range []string{"test4", "test5", "test7"} {
		if !strings.Contains(batch.Records[0].Text, job) || !strings.Contains(emails[0].BodyText, job) {
			t.Fatal(job, batch)
		}
	}
}

func TestMailRecipientsSurviveEMLAndGmailImport(t *testing.T) {
	const to, cc = "Team <team@example.org>", "owner@example.org, other@example.org"
	_, eml, err := ParseEmail([]byte("To: " + to + "\r\nCc: " + cc + "\r\n\r\nMessage"))
	if err != nil {
		t.Fatal(err)
	}
	var msg gmailMessageResp
	if err := json.Unmarshal([]byte(`{"id":"sample","snippet":"Message","payload":{"headers":[{"name":"TO","value":"Team <team@example.org>"},{"name":"cC","value":"owner@example.org, other@example.org"}]}}`), &msg); err != nil {
		t.Fatal(err)
	}
	_, gmail, _ := gmailRespToParsedWithAccount(msg, "owner@example.org")
	if gmail.Branch != "owner@example.org" {
		t.Fatal(gmail.Branch)
	}
	for _, rec := range []Record{eml, gmail} {
		if rec.Mail == nil || rec.Mail.To != to || rec.Mail.Cc != cc {
			t.Fatal(rec.Mail)
		}
	}
}
