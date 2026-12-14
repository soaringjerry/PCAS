package connectors

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const googleScopeSend = "https://www.googleapis.com/auth/gmail.send"

var ErrSendUncertain = errors.New("gmail_send_uncertain")
var errSenderRejected = errors.New("gmail_sender_rejected")

type SenderStatus struct {
	Configured  bool   `json:"configured"`
	Connected   bool   `json:"connected"`
	Email       string `json:"email,omitempty"`
	RedirectURI string `json:"redirectUri"`
}

type senderAccount struct {
	ClientID, ClientSecret, Email, AccessToken, RefreshToken string
	Expires                                                  time.Time
}

type GoogleSenderManager struct {
	mu      sync.Mutex
	path    string
	client  *http.Client
	pending map[string]pendingGoogleAuth
}

func NewGoogleSenderManager(path string) *GoogleSenderManager {
	if path == "" {
		path = filepath.Join(filepath.Dir(GoogleSettingsPath()), "google-sender-oauth.json")
	}
	return &GoogleSenderManager{path: path, client: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, pending: make(map[string]pendingGoogleAuth)}
}

func (m *GoogleSenderManager) read() (map[string]senderAccount, error) {
	accounts := map[string]senderAccount{}
	if filepath.Clean(m.path) == filepath.Clean(GoogleSettingsPath()) {
		return nil, ErrGoogleNotConfigured
	}
	b, err := os.ReadFile(m.path)
	if errors.Is(err, os.ErrNotExist) {
		return accounts, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(b, &accounts) != nil || accounts == nil {
		return nil, ErrGoogleNotConfigured
	}
	return accounts, nil
}

func (m *GoogleSenderManager) Status(owner, redirect string) (SenderStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	accounts, err := m.read()
	a := accounts[owner]
	return SenderStatus{Configured: a.ClientID != "" && a.ClientSecret != "", Connected: a.Email != "" && a.RefreshToken != "", Email: a.Email, RedirectURI: redirect}, err
}

func (m *GoogleSenderManager) SaveConfig(owner, id, secret string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	accounts, err := m.read()
	if err != nil {
		return err
	}
	if strings.TrimSpace(id) == "" || strings.TrimSpace(secret) == "" {
		return ErrGoogleNotConfigured
	}
	a := accounts[owner]
	if a.ClientID == id && a.ClientSecret == secret {
		return nil
	}
	m.clearPending(owner)
	accounts[owner] = senderAccount{ClientID: id, ClientSecret: secret}
	return writeGoogleCredentials(m.path, accounts)
}

func (m *GoogleSenderManager) clearPending(owner string) {
	for key, p := range m.pending {
		if p.OwnerID == owner || time.Now().After(p.ExpiresAt) {
			delete(m.pending, key)
		}
	}
}

func (m *GoogleSenderManager) Disconnect(owner string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	accounts, err := m.read()
	if err != nil {
		return err
	}
	m.clearPending(owner)
	a := accounts[owner]
	accounts[owner] = senderAccount{ClientID: a.ClientID, ClientSecret: a.ClientSecret}
	return writeGoogleCredentials(m.path, accounts)
}

func (m *GoogleSenderManager) BeginAuth(owner, redirect string) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	accounts, err := m.read()
	if err != nil {
		return "", "", err
	}
	a := accounts[owner]
	if a.ClientID == "" || a.ClientSecret == "" {
		return "", "", ErrGoogleNotConfigured
	}
	state, err := randomURLToken(32)
	if err != nil {
		return "", "", err
	}
	verifier, err := randomURLToken(48)
	if err != nil {
		return "", "", err
	}
	m.clearPending(owner)
	m.pending[state] = pendingGoogleAuth{OwnerID: owner, RedirectURI: redirect, CodeVerifier: verifier, ExpiresAt: time.Now().Add(10 * time.Minute)}
	challenge := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id": {a.ClientID}, "redirect_uri": {redirect}, "response_type": {"code"},
		"scope": {googleScopeEmail + " " + googleScopeSend}, "access_type": {"offline"},
		"prompt": {"consent select_account"}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"},
	}
	return googleDefaultAuth + "?" + q.Encode(), state, nil
}

func (m *GoogleSenderManager) exchange(ctx context.Context, a *senderAccount, form url.Values) error {
	form.Set("client_id", a.ClientID)
	form.Set("client_secret", a.ClientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleDefaultToken, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := m.client.Do(req)
	if err != nil {
		return ErrGoogleNotConnected
	}
	defer res.Body.Close()
	var t struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		TTL     int    `json:"expires_in"`
		Scope   string `json:"scope"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<18)).Decode(&t) != nil || t.Access == "" {
		return ErrGoogleNotConnected
	}
	if t.Scope != "" || form.Get("grant_type") == "authorization_code" {
		send := false
		for _, scope := range strings.Fields(t.Scope) {
			switch scope {
			case googleScopeSend:
				send = true
			case googleScopeEmail, "openid", "email":
			default:
				return ErrGoogleNotConnected
			}
		}
		if !send {
			return ErrGoogleNotConnected
		}
	}
	if t.Refresh != "" {
		a.RefreshToken = t.Refresh
	}
	if a.RefreshToken == "" {
		return ErrGoogleNotConnected
	}
	a.AccessToken = t.Access
	a.Expires = time.Now().Add(time.Duration(t.TTL) * time.Second)
	return nil
}

func (m *GoogleSenderManager) CompleteAuth(ctx context.Context, state, code string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.pending[state]
	delete(m.pending, state)
	if !ok || code == "" || time.Now().After(p.ExpiresAt) {
		return ErrGoogleInvalidState
	}
	accounts, err := m.read()
	if err != nil {
		return err
	}
	a := accounts[p.OwnerID]
	a.RefreshToken = ""
	if err = m.exchange(ctx, &a, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {p.CodeVerifier}, "redirect_uri": {p.RedirectURI}}); err != nil {
		return err
	}
	a.Email, err = googleUserEmail(ctx, m.client, googleDefaultUser, a.AccessToken)
	if err != nil || a.Email == "" {
		return ErrGoogleNotConnected
	}
	accounts[p.OwnerID] = a
	return writeGoogleCredentials(m.path, accounts)
}

type GmailReply struct {
	AccountEmail, Recipient, Subject, ThreadID, InReplyTo, References, Body string
}

func replyMIME(from string, r GmailReply) ([]byte, error) {
	for _, v := range []string{from, r.Recipient, r.Subject, r.InReplyTo, r.References} {
		if strings.ContainsAny(v, "\r\n\x00") {
			return nil, errSenderRejected
		}
	}
	sender, e := mail.ParseAddress(from)
	if e != nil {
		return nil, errSenderRejected
	}
	to, e := mail.ParseAddress(r.Recipient)
	if e != nil || strings.TrimSpace(r.Body) == "" {
		return nil, errSenderRejected
	}
	subject := r.Subject
	if !reReplyPrefix.MatchString(subject) {
		subject = "Re: " + subject
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nDate: %s\r\nSubject: %s\r\n", sender.String(), to.String(), time.Now().UTC().Format(time.RFC1123Z), mime.BEncoding.Encode("UTF-8", subject))
	if r.InReplyTo != "" {
		fmt.Fprintf(&b, "In-Reply-To: %s\r\nReferences: %s\r\n", r.InReplyTo, strings.TrimSpace(r.References+" "+r.InReplyTo))
	}
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	writer := quotedprintable.NewWriter(&b)
	if _, err := writer.Write([]byte(r.Body)); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// SendReply serializes account changes with submission. No POST is replayed.
func (m *GoogleSenderManager) SendReply(ctx context.Context, owner, expectedSender string, r GmailReply) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	accounts, err := m.read()
	if err != nil {
		return "", err
	}
	a := accounts[owner]
	if a.RefreshToken == "" || a.Email == "" || a.Email != expectedSender {
		return "", ErrGoogleNotConnected
	}
	raw, err := replyMIME(a.Email, r)
	if err != nil {
		return "", err
	}
	if time.Until(a.Expires) < time.Minute || a.AccessToken == "" {
		if err = m.exchange(ctx, &a, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {a.RefreshToken}}); err != nil {
			return "", err
		}
		accounts[owner] = a
		if err = writeGoogleCredentials(m.path, accounts); err != nil {
			return "", err
		}
	}
	payload := map[string]string{"raw": base64.RawURLEncoding.EncodeToString(raw)}
	if strings.EqualFold(a.Email, r.AccountEmail) && r.ThreadID != "" {
		payload["threadId"] = r.ThreadID
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleDefaultGmail+"/gmail/v1/users/me/messages/send", bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.AccessToken)
	resp, err := m.client.Do(req)
	if err != nil {
		return "", ErrSendUncertain
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return "", ErrGoogleNotConnected
	}
	if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 408 {
		return "", errSenderRejected
	}
	var result struct {
		ID string `json:"id"`
	}
	if resp.StatusCode/100 != 2 || json.NewDecoder(io.LimitReader(resp.Body, 1<<18)).Decode(&result) != nil || result.ID == "" {
		return "", ErrSendUncertain
	}
	return result.ID, nil
}
