package connectors

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoogleSenderIsolatedConsentAndThreadedReply(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "google-oauth.json")
	t.Setenv("PCAS_GOOGLE_OAUTH_FILE", path)
	if err := os.WriteFile(path, []byte("read-only sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	m := NewGoogleSenderManager("")
	if err := m.SaveConfig("owner", "send-client", "send-secret"); err != nil {
		t.Fatal(err)
	}
	auth, state, err := m.BeginAuth("owner", "https://example.org/cb")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(auth)
	if err != nil || u.Query().Get("scope") != googleScopeEmail+" "+googleScopeSend || u.Query().Get("code_challenge_method") != "S256" || u.Query().Get("include_granted_scopes") == "true" {
		t.Fatal(auth)
	}
	submissions := 0
	m.client.Transport = xTransport(func(req *http.Request) *http.Response {
		switch req.URL.String() {
		case googleDefaultToken:
			if req.PostFormValue("code_verifier") == "" {
				t.Fatal("missing PKCE verifier")
			}
			return xResponse(200, `{"access_token":"sender-only","refresh_token":"refresh","expires_in":3600,"scope":"`+googleScopeEmail+" "+googleScopeSend+`"}`)
		case googleDefaultUser:
			return xResponse(200, `{"email":"me@example.org"}`)
		case googleDefaultGmail + "/gmail/v1/users/me/messages/send":
			submissions++
			if req.Header.Get("Authorization") != "Bearer sender-only" || req.Method != "POST" {
				t.Fatal("wrong sender credential")
			}
			var message map[string]string
			if err := json.NewDecoder(req.Body).Decode(&message); err != nil {
				t.Fatal(err)
			}
			if (message["threadId"] == "thread123") != (submissions == 1) {
				t.Fatal("thread crossed accounts")
			}
			raw, err := base64.RawURLEncoding.DecodeString(message["raw"])
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := mail.ReadMessage(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			h := parsed.Header
			subject, err := new(mime.WordDecoder).DecodeHeader(h.Get("Subject"))
			if err != nil || subject != "Re: 会议" || h.Get("References") != "<a@example.org> <b@example.org>" || h.Get("In-Reply-To") != "<b@example.org>" || h.Get("Bcc") != "" {
				t.Fatal(h)
			}
			body, err := io.ReadAll(quotedprintable.NewReader(parsed.Body))
			if err != nil || string(body) != "好的，谢谢。" {
				t.Fatal(err, string(body))
			}
			if submissions == 2 {
				return xResponse(503, "")
			}
			return xResponse(200, `{"id":"sent-gmail-id"}`)
		default:
			t.Fatal(req.URL)
			return nil
		}
	})
	ctx := context.Background()
	if err = m.CompleteAuth(ctx, state, "code"); err != nil {
		t.Fatal(err)
	}
	if err = m.CompleteAuth(ctx, state, "code"); !errors.Is(err, ErrGoogleInvalidState) {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "google-sender-oauth.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(err, info)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "read-only sentinel" {
		t.Fatal("read-only settings changed")
	}
	reply := GmailReply{Recipient: "support@example.org", AccountEmail: "me@example.org", ThreadID: "thread123", Subject: "会议", Body: "好的，谢谢。", InReplyTo: "<b@example.org>", References: "<a@example.org>"}
	id, err := m.SendReply(ctx, "owner", "me@example.org", reply)
	if err != nil || id != "sent-gmail-id" {
		t.Fatal(id, err)
	}
	reply.AccountEmail = "other@example.org"
	if _, err = m.SendReply(ctx, "owner", "me@example.org", reply); !errors.Is(err, ErrSendUncertain) || submissions != 2 {
		t.Fatal(err, submissions)
	}
	if err = m.Disconnect("owner"); err != nil {
		t.Fatal(err)
	}
	if _, err = m.SendReply(ctx, "owner", "me@example.org", reply); !errors.Is(err, ErrGoogleNotConnected) || submissions != 2 {
		t.Fatal(err)
	}
}

func TestReplyRejectsHeaderInjectionAndPreservesGmailMessageID(t *testing.T) {
	if _, err := replyMIME("me@example.org", GmailReply{Recipient: "you@example.org", Subject: "Hello\r\nBcc: x@example.org", Body: "Hello"}); err == nil {
		t.Fatal("accepted injected header")
	}
	var source gmailMessageResp
	if err := json.Unmarshal([]byte(`{"id":"internal","threadId":"thread","payload":{"headers":[{"name":"Message-ID","value":"<real@example.org>"},{"name":"References","value":"<root@example.org>"}]}}`), &source); err != nil {
		t.Fatal(err)
	}
	_, rec := gmailRespToParsed(source)
	if rec.Mail == nil || rec.Mail.MessageID != "<real@example.org>" || !strings.Contains(rec.Mail.References, "root") {
		t.Fatal(rec.Mail)
	}
}
