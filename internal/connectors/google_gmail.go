package connectors

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultGmailQuery = "newer_than:30d -category:promotions -category:social"

	googleScopeEmail    = "https://www.googleapis.com/auth/userinfo.email"
	googleScopeGmailRO  = "https://www.googleapis.com/auth/gmail.readonly"
	googleScopeCalRO    = "https://www.googleapis.com/auth/calendar.readonly"
	googleDefaultAuth   = "https://accounts.google.com/o/oauth2/v2/auth"
	googleDefaultToken  = "https://oauth2.googleapis.com/token"
	googleDefaultRevoke = "https://oauth2.googleapis.com/revoke"
	googleDefaultUser   = "https://www.googleapis.com/oauth2/v2/userinfo"
	googleDefaultGmail  = "https://gmail.googleapis.com"
	googleDefaultCal    = "https://www.googleapis.com"
)

var (
	ErrGoogleNotConfigured = errors.New("google_oauth_not_configured")
	ErrGoogleNotConnected  = errors.New("google_not_connected")
	ErrGoogleInvalidState  = errors.New("google_invalid_oauth_state")
)

// GoogleSettingsPath returns the server-side 0600 file path storing Google OAuth
// credentials and per-owner refresh tokens alongside model-api.json and notify.json.
func GoogleSettingsPath() string {
	if p := strings.TrimSpace(os.Getenv("PCAS_GOOGLE_OAUTH_FILE")); p != "" {
		return p
	}
	p := strings.TrimSpace(os.Getenv("PCAS_MODEL_SETTINGS_FILE"))
	if p == "" {
		p = "data/models.json"
	}
	return filepath.Join(filepath.Dir(p), "google-oauth.json")
}

// GoogleConfigInput updates OAuth client credentials and Gmail sync preferences.
type GoogleConfigInput struct {
	ClientID         string `json:"clientId"`
	ClientSecret     string `json:"clientSecret,omitempty"`
	GmailQuery       string `json:"gmailQuery,omitempty"`
	SyncCalendar     *bool  `json:"syncCalendar,omitempty"`
	AutoCreateStudio *bool  `json:"autoCreateStudio,omitempty"`
}

// GoogleStatusView is the safe, secret-free view returned to the UI.
type GoogleStatusView struct {
	Configured       bool     `json:"configured"`
	EnvConfigured    bool     `json:"envConfigured"`
	ClientID         string   `json:"clientId,omitempty"`
	SecretConfigured bool     `json:"secretConfigured"`
	Connected        bool     `json:"connected"`
	Email            string   `json:"email,omitempty"`
	Scopes           []string `json:"scopes,omitempty"`
	GmailQuery       string   `json:"gmailQuery"`
	SyncCalendar     bool     `json:"syncCalendar"`
	AutoCreateStudio bool     `json:"autoCreateStudio"`
	LastSyncAt       string   `json:"lastSyncAt,omitempty"`
	LastSyncImported int      `json:"lastSyncImported"`
	LastError        string   `json:"lastError,omitempty"`
	RedirectURI      string   `json:"redirectUri"`
}

type GoogleAccount struct {
	Email            string    `json:"email,omitempty"`
	AccessToken      string    `json:"access_token,omitempty"`
	RefreshToken     string    `json:"refresh_token,omitempty"`
	ExpiresAt        time.Time `json:"expires_at,omitempty"`
	Scopes           []string  `json:"scopes,omitempty"`
	GmailQuery       string    `json:"gmail_query,omitempty"`
	SyncCalendar     bool      `json:"sync_calendar"`
	AutoCreateStudio bool      `json:"auto_create_studio"`
	LastSyncAt       string    `json:"last_sync_at,omitempty"`
	LastSyncImported int       `json:"last_sync_imported"`
	LastError        string    `json:"last_error,omitempty"`
}

type googleOAuthFile struct {
	ClientID     string                   `json:"client_id,omitempty"`
	ClientSecret string                   `json:"client_secret,omitempty"`
	Accounts     map[string]GoogleAccount `json:"accounts,omitempty"`
}

type pendingGoogleAuth struct {
	OwnerID         string
	RedirectURI     string
	CodeVerifier    string
	IncludeCalendar bool
	ExpiresAt       time.Time
}

// GoogleGmailManager owns Google OAuth 2.0 + PKCE state, 0600 server-side
// credential & token persistence, automatic access-token refresh, Gmail API message
// retrieval, and optional Google Calendar event retrieval.
type GoogleGmailManager struct {
	Path        string
	HTTP        *http.Client
	AuthURL     string
	TokenURL    string
	RevokeURL   string
	UserInfoURL string
	GmailBase   string
	CalBase     string

	mu        sync.Mutex
	refreshMu sync.Mutex
	pending   map[string]pendingGoogleAuth
}

func NewGoogleGmailManager(path string) *GoogleGmailManager {
	if path == "" {
		path = GoogleSettingsPath()
	}
	return &GoogleGmailManager{
		Path:        path,
		HTTP:        &http.Client{Timeout: 25 * time.Second},
		AuthURL:     googleDefaultAuth,
		TokenURL:    googleDefaultToken,
		RevokeURL:   googleDefaultRevoke,
		UserInfoURL: googleDefaultUser,
		GmailBase:   googleDefaultGmail,
		CalBase:     googleDefaultCal,
		pending:     map[string]pendingGoogleAuth{},
	}
}

func (m *GoogleGmailManager) httpClient() *http.Client {
	if m.HTTP != nil {
		return m.HTTP
	}
	return &http.Client{Timeout: 25 * time.Second}
}

func (m *GoogleGmailManager) authURL() string {
	if m.AuthURL != "" {
		return m.AuthURL
	}
	return googleDefaultAuth
}

func (m *GoogleGmailManager) tokenURL() string {
	if m.TokenURL != "" {
		return m.TokenURL
	}
	return googleDefaultToken
}

func (m *GoogleGmailManager) revokeURL() string {
	if m.RevokeURL != "" {
		return m.RevokeURL
	}
	return googleDefaultRevoke
}

func (m *GoogleGmailManager) userInfoURL() string {
	if m.UserInfoURL != "" {
		return m.UserInfoURL
	}
	return googleDefaultUser
}

func (m *GoogleGmailManager) gmailBase() string {
	if m.GmailBase != "" {
		return strings.TrimRight(m.GmailBase, "/")
	}
	return googleDefaultGmail
}

func (m *GoogleGmailManager) calBase() string {
	if m.CalBase != "" {
		return strings.TrimRight(m.CalBase, "/")
	}
	return googleDefaultCal
}

func (m *GoogleGmailManager) readFileLocked() (googleOAuthFile, error) {
	f := googleOAuthFile{Accounts: map[string]GoogleAccount{}}
	if m.Path == "" {
		return f, nil
	}
	raw, err := os.ReadFile(m.Path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &f); err != nil {
			return f, err
		}
	}
	if f.Accounts == nil {
		f.Accounts = map[string]GoogleAccount{}
	}
	return f, nil
}

func (m *GoogleGmailManager) writeFileLocked(f googleOAuthFile) error {
	if m.Path == "" {
		return errors.New("google_oauth_path_unset")
	}
	dir := filepath.Dir(m.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(dir, ".google-oauth-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()
	cleanup := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmpFile.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmpFile.Write(raw); err != nil {
		cleanup()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, m.Path)
}

func (m *GoogleGmailManager) resolveCredentialsLocked(f googleOAuthFile) (clientID, clientSecret string, fromEnv bool) {
	envID := strings.TrimSpace(os.Getenv("PCAS_GOOGLE_CLIENT_ID"))
	envSecret := strings.TrimSpace(os.Getenv("PCAS_GOOGLE_CLIENT_SECRET"))
	if envID != "" && envSecret != "" {
		return envID, envSecret, true
	}
	cid := strings.TrimSpace(f.ClientID)
	sec := strings.TrimSpace(f.ClientSecret)
	if cid == "" {
		cid = envID
	}
	if sec == "" {
		sec = envSecret
	}
	return cid, sec, false
}

func (m *GoogleGmailManager) buildStatusViewLocked(f googleOAuthFile, ownerID, redirectURI string) GoogleStatusView {
	cid, sec, fromEnv := m.resolveCredentialsLocked(f)
	acc := f.Accounts[ownerID]
	query := strings.TrimSpace(acc.GmailQuery)
	if query == "" {
		query = DefaultGmailQuery
	}
	connected := acc.RefreshToken != "" || (acc.AccessToken != "" && time.Now().Before(acc.ExpiresAt))
	return GoogleStatusView{
		Configured:       cid != "" && sec != "",
		EnvConfigured:    fromEnv,
		ClientID:         cid,
		SecretConfigured: sec != "",
		Connected:        connected,
		Email:            acc.Email,
		Scopes:           acc.Scopes,
		GmailQuery:       query,
		SyncCalendar:     acc.SyncCalendar,
		AutoCreateStudio: acc.AutoCreateStudio,
		LastSyncAt:       acc.LastSyncAt,
		LastSyncImported: acc.LastSyncImported,
		LastError:        acc.LastError,
		RedirectURI:      redirectURI,
	}
}

// Status returns the non-secret Google OAuth & Gmail connection status for ownerID.
func (m *GoogleGmailManager) Status(ownerID, redirectURI string) (GoogleStatusView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := m.readFileLocked()
	if err != nil {
		return GoogleStatusView{}, err
	}
	return m.buildStatusViewLocked(f, ownerID, redirectURI), nil
}

// SaveConfig persists OAuth client credentials and/or per-owner sync preferences.
func (m *GoogleGmailManager) SaveConfig(ownerID, redirectURI string, in GoogleConfigInput) (GoogleStatusView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := m.readFileLocked()
	if err != nil {
		return GoogleStatusView{}, err
	}
	if strings.TrimSpace(in.ClientID) != "" {
		f.ClientID = strings.TrimSpace(in.ClientID)
	}
	if strings.TrimSpace(in.ClientSecret) != "" {
		f.ClientSecret = strings.TrimSpace(in.ClientSecret)
	}
	acc := f.Accounts[ownerID]
	if strings.TrimSpace(in.GmailQuery) != "" {
		acc.GmailQuery = strings.TrimSpace(in.GmailQuery)
	}
	if in.SyncCalendar != nil {
		acc.SyncCalendar = *in.SyncCalendar
	}
	if in.AutoCreateStudio != nil {
		acc.AutoCreateStudio = *in.AutoCreateStudio
	}
	f.Accounts[ownerID] = acc
	if err := m.writeFileLocked(f); err != nil {
		return GoogleStatusView{}, err
	}
	return m.buildStatusViewLocked(f, ownerID, redirectURI), nil
}

func randomURLToken(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// BeginAuth creates a single-use PKCE + CSRF state and returns the Google consent URL.
func (m *GoogleGmailManager) BeginAuth(ownerID, redirectURI string, includeCalendar bool) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := m.readFileLocked()
	if err != nil {
		return "", "", err
	}
	cid, sec, _ := m.resolveCredentialsLocked(f)
	if cid == "" || sec == "" {
		return "", "", ErrGoogleNotConfigured
	}

	state, err := randomURLToken(24)
	if err != nil {
		return "", "", err
	}
	verifier, err := randomURLToken(32)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	// Prune expired pending states and cap map size against unbounded growth.
	now := time.Now()
	for k, v := range m.pending {
		if now.After(v.ExpiresAt) {
			delete(m.pending, k)
		}
	}
	if len(m.pending) >= 256 {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range m.pending {
			if oldestKey == "" || v.ExpiresAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.ExpiresAt
			}
		}
		if oldestKey != "" {
			delete(m.pending, oldestKey)
		}
	}
	m.pending[state] = pendingGoogleAuth{
		OwnerID:         ownerID,
		RedirectURI:     redirectURI,
		CodeVerifier:    verifier,
		IncludeCalendar: includeCalendar,
		ExpiresAt:       now.Add(15 * time.Minute),
	}

	scopes := []string{googleScopeEmail, googleScopeGmailRO}
	if includeCalendar {
		scopes = append(scopes, googleScopeCalRO)
	}
	q := url.Values{}
	q.Set("client_id", cid)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("scope", strings.Join(scopes, " "))
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	q.Set("include_granted_scopes", "true")
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	return m.authURL() + "?" + q.Encode(), state, nil
}

// CompleteAuth validates the single-use CSRF state, exchanges the authorization code + PKCE
// verifier for access & refresh tokens, fetches the connected Gmail email, and persists them.
func (m *GoogleGmailManager) CompleteAuth(ctx context.Context, state, code string) (string, string, error) {
	m.mu.Lock()
	pend, ok := m.pending[state]
	if ok {
		delete(m.pending, state)
	}
	f, err := m.readFileLocked()
	var cid, sec string
	if err == nil {
		cid, sec, _ = m.resolveCredentialsLocked(f)
	}
	m.mu.Unlock()

	if !ok || time.Now().After(pend.ExpiresAt) || strings.TrimSpace(code) == "" {
		return "", "", ErrGoogleInvalidState
	}
	if err != nil {
		return "", "", err
	}
	if cid == "" || sec == "" {
		return "", "", ErrGoogleNotConfigured
	}

	form := url.Values{}
	form.Set("code", code)
	form.Set("client_id", cid)
	form.Set("client_secret", sec)
	form.Set("redirect_uri", pend.RedirectURI)
	form.Set("grant_type", "authorization_code")
	form.Set("code_verifier", pend.CodeVerifier)

	tokReq, err := http.NewRequestWithContext(ctx, http.MethodPost, m.tokenURL(), strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", err
	}
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := m.httpClient().Do(tokReq)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("google_token_exchange_failed: status=%d", resp.StatusCode)
	}
	var tok struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		Scope        string `json:"scope"`
	}
	if err := json.Unmarshal(body, &tok); err != nil || tok.AccessToken == "" {
		return "", "", errors.New("google_invalid_token_response")
	}

	emailAddr, _ := m.fetchUserEmail(ctx, tok.AccessToken)
	scopes := strings.Fields(tok.Scope)
	hasCal := pend.IncludeCalendar
	for _, sc := range scopes {
		if strings.Contains(sc, "calendar") {
			hasCal = true
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	f, err = m.readFileLocked()
	if err != nil {
		return "", "", err
	}
	acc := f.Accounts[pend.OwnerID]
	switchingAccount := emailAddr != "" && acc.Email != "" && !strings.EqualFold(acc.Email, emailAddr)
	acc.Email = emailAddr
	acc.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		acc.RefreshToken = tok.RefreshToken
	} else if switchingAccount {
		// Never keep the previous Google account's refresh token when switching accounts.
		acc.RefreshToken = ""
	}
	ttl := tok.ExpiresIn
	if ttl <= 0 {
		ttl = 3600
	}
	acc.ExpiresAt = time.Now().Add(time.Duration(ttl) * time.Second)
	acc.Scopes = scopes
	acc.SyncCalendar = hasCal
	if strings.TrimSpace(acc.GmailQuery) == "" {
		acc.GmailQuery = DefaultGmailQuery
	}
	acc.LastError = ""
	f.Accounts[pend.OwnerID] = acc
	if err := m.writeFileLocked(f); err != nil {
		return "", "", err
	}
	return pend.OwnerID, emailAddr, nil
}

func (m *GoogleGmailManager) fetchUserEmail(ctx context.Context, accessToken string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.userInfoURL(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := m.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("userinfo_status_%d", resp.StatusCode)
	}
	var out struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&out); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.Email), nil
}

// ValidAccessToken returns a fresh Bearer access token, automatically refreshing via
// refresh_token when near expiry.
func (m *GoogleGmailManager) ValidAccessToken(ctx context.Context, ownerID string) (string, GoogleAccount, error) {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()

	m.mu.Lock()
	f, err := m.readFileLocked()
	if err != nil {
		m.mu.Unlock()
		return "", GoogleAccount{}, err
	}
	acc := f.Accounts[ownerID]
	cid, sec, _ := m.resolveCredentialsLocked(f)
	m.mu.Unlock()

	if acc.AccessToken == "" && acc.RefreshToken == "" {
		return "", acc, ErrGoogleNotConnected
	}
	if acc.AccessToken != "" && time.Now().Add(90*time.Second).Before(acc.ExpiresAt) {
		return acc.AccessToken, acc, nil
	}
	if acc.RefreshToken == "" {
		return "", acc, ErrGoogleNotConnected
	}
	if cid == "" || sec == "" {
		return "", acc, ErrGoogleNotConfigured
	}
	origRefresh := acc.RefreshToken

	form := url.Values{}
	form.Set("client_id", cid)
	form.Set("client_secret", sec)
	form.Set("refresh_token", origRefresh)
	form.Set("grant_type", "refresh_token")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.tokenURL(), strings.NewReader(form.Encode()))
	if err != nil {
		return "", acc, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := m.httpClient().Do(req)
	if err != nil {
		return "", acc, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", acc, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", acc, fmt.Errorf("google_token_refresh_failed: status=%d", resp.StatusCode)
	}
	var refreshed struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &refreshed); err != nil || refreshed.AccessToken == "" {
		return "", acc, errors.New("google_invalid_refresh_response")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	f, err = m.readFileLocked()
	if err != nil {
		return "", acc, err
	}
	acc = f.Accounts[ownerID]
	// If the account was disconnected or switched while we were refreshing, do not resurrect old tokens.
	if acc.RefreshToken == "" || acc.RefreshToken != origRefresh {
		return "", acc, ErrGoogleNotConnected
	}
	acc.AccessToken = refreshed.AccessToken
	ttl := refreshed.ExpiresIn
	if ttl <= 0 {
		ttl = 3600
	}
	acc.ExpiresAt = time.Now().Add(time.Duration(ttl) * time.Second)
	f.Accounts[ownerID] = acc
	if err := m.writeFileLocked(f); err != nil {
		return "", acc, err
	}
	return acc.AccessToken, acc, nil
}

// RecordSyncResult persists the last Gmail sync status for UI observability.
func (m *GoogleGmailManager) RecordSyncResult(ownerID string, imported int, syncErr string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := m.readFileLocked()
	if err != nil {
		return
	}
	acc := f.Accounts[ownerID]
	acc.LastSyncAt = time.Now().UTC().Format(time.RFC3339)
	acc.LastSyncImported = imported
	acc.LastError = syncErr
	f.Accounts[ownerID] = acc
	_ = m.writeFileLocked(f)
}

// Disconnect revokes the Google token and removes stored tokens for ownerID
// without touching already-imported memories or OAuth client configuration.
func (m *GoogleGmailManager) Disconnect(ctx context.Context, ownerID string) error {
	m.mu.Lock()
	f, err := m.readFileLocked()
	if err != nil {
		m.mu.Unlock()
		return err
	}
	acc := f.Accounts[ownerID]
	tok := acc.RefreshToken
	if tok == "" {
		tok = acc.AccessToken
	}
	acc.AccessToken = ""
	acc.RefreshToken = ""
	acc.Email = ""
	acc.Scopes = nil
	acc.ExpiresAt = time.Time{}
	acc.LastError = ""
	f.Accounts[ownerID] = acc
	err = m.writeFileLocked(f)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if tok != "" {
		form := url.Values{}
		form.Set("token", tok)
		req, rerr := http.NewRequestWithContext(ctx, http.MethodPost, m.revokeURL(), strings.NewReader(form.Encode()))
		if rerr == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if resp, derr := m.httpClient().Do(req); derr == nil {
				_ = resp.Body.Close()
			}
		}
	}
	return nil
}

// -----------------------------------------------------------------------------
// Gmail REST API v1 Message Fetcher
// -----------------------------------------------------------------------------

type gmailMessagePart struct {
	MimeType string `json:"mimeType"`
	Filename string `json:"filename"`
	Headers  []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"headers"`
	Body struct {
		Data string `json:"data"`
	} `json:"body"`
	Parts []gmailMessagePart `json:"parts"`
}

type gmailMessageResp struct {
	ID           string           `json:"id"`
	ThreadID     string           `json:"threadId"`
	Snippet      string           `json:"snippet"`
	InternalDate string           `json:"internalDate"`
	Payload      gmailMessagePart `json:"payload"`
}

// FetchGmailMessages reads matching messages from Gmail REST API v1 and converts
// each into a structured ParsedEmail and canonical connector Record.
func (m *GoogleGmailManager) FetchGmailMessages(ctx context.Context, accessToken, query string, maxResults int) ([]ParsedEmail, []Record, error) {
	if strings.TrimSpace(query) == "" {
		query = DefaultGmailQuery
	}
	if maxResults <= 0 || maxResults > 100 {
		maxResults = 25
	}

	listURL := fmt.Sprintf("%s/gmail/v1/users/me/messages?maxResults=%d&q=%s",
		m.gmailBase(), maxResults, url.QueryEscape(query))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := m.httpClient().Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, fmt.Errorf("gmail_list_failed: status=%d", resp.StatusCode)
	}
	var list struct {
		Messages []struct {
			ID       string `json:"id"`
			ThreadID string `json:"threadId"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&list); err != nil {
		return nil, nil, err
	}

	type fetchedItem struct {
		ok     bool
		parsed ParsedEmail
		rec    Record
	}
	results := make([]fetchedItem, len(list.Messages))
	sem := make(chan struct{}, 5)
	var wg sync.WaitGroup
	for i, stub := range list.Messages {
		if stub.ID == "" {
			continue
		}
		wg.Add(1)
		go func(idx int, msgID string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			msgURL := fmt.Sprintf("%s/gmail/v1/users/me/messages/%s?format=full", m.gmailBase(), url.PathEscape(msgID))
			mReq, err := http.NewRequestWithContext(ctx, http.MethodGet, msgURL, nil)
			if err != nil {
				return
			}
			mReq.Header.Set("Authorization", "Bearer "+accessToken)
			mResp, err := m.httpClient().Do(mReq)
			if err != nil {
				return
			}
			var gm gmailMessageResp
			decErr := json.NewDecoder(io.LimitReader(mResp.Body, 4<<20)).Decode(&gm)
			_ = mResp.Body.Close()
			if mResp.StatusCode < 200 || mResp.StatusCode >= 300 || decErr != nil {
				return
			}
			parsed, rec := gmailRespToParsed(gm)
			results[idx] = fetchedItem{ok: true, parsed: parsed, rec: rec}
		}(i, stub.ID)
	}
	wg.Wait()

	emails := make([]ParsedEmail, 0, len(results))
	records := make([]Record, 0, len(results))
	for _, r := range results {
		if r.ok {
			emails = append(emails, r.parsed)
			records = append(records, r.rec)
		}
	}
	return emails, records, nil
}

func gmailRespToParsed(gm gmailMessageResp) (ParsedEmail, Record) {
	header := func(name string) string {
		for _, h := range gm.Payload.Headers {
			if strings.EqualFold(h.Name, name) {
				return strings.TrimSpace(h.Value)
			}
		}
		return ""
	}
	subject := header("Subject")
	if subject == "" {
		subject = "(无主题邮件)"
	}
	from := header("From")
	to := header("To")
	sentAt := time.Now().UTC()
	if rawDate := header("Date"); rawDate != "" {
		if parsedDate, err := mail.ParseDate(rawDate); err == nil {
			sentAt = parsedDate.UTC()
		}
	} else if ms, err := strconv.ParseInt(strings.TrimSpace(gm.InternalDate), 10, 64); err == nil && ms > 0 {
		sentAt = time.UnixMilli(ms).UTC()
	}

	var plainText, htmlText string
	var attachments []string
	var walk func(part gmailMessagePart)
	walk = func(part gmailMessagePart) {
		if part.Filename != "" {
			attachments = append(attachments, part.Filename)
		}
		if part.Body.Data != "" {
			if decoded, err := decodeGmailBase64(part.Body.Data); err == nil {
				switch strings.ToLower(part.MimeType) {
				case "text/plain", "":
					if plainText == "" {
						plainText = decoded
					}
				case "text/html":
					if htmlText == "" {
						htmlText = decoded
					}
				}
			}
		}
		for _, child := range part.Parts {
			walk(child)
		}
	}
	walk(gm.Payload)

	bodyText := strings.TrimSpace(plainText)
	if bodyText == "" && htmlText != "" {
		bodyText = stripHTMLClean(htmlText)
	}
	if bodyText == "" {
		bodyText = strings.TrimSpace(gm.Snippet)
	}
	if bodyText == "" {
		bodyText = "[邮件正文为空]"
	}
	if r := []rune(bodyText); len(r) > 12000 {
		bodyText = string(r[:12000]) + "\n…(已截断)"
	}

	parsed := ParsedEmail{
		MessageID:   gm.ID,
		ThreadID:    gm.ThreadID,
		From:        from,
		To:          to,
		Subject:     subject,
		Date:        sentAt,
		BodyText:    bodyText,
		Attachments: attachments,
	}

	var formatted strings.Builder
	fmt.Fprintf(&formatted, "主题：%s\n发件人：%s\n", subject, from)
	if to != "" {
		fmt.Fprintf(&formatted, "收件人：%s\n", to)
	}
	fmt.Fprintf(&formatted, "时间：%s\n", sentAt.Format(time.RFC3339))
	if len(attachments) > 0 {
		fmt.Fprintf(&formatted, "附件：%s\n", strings.Join(attachments, ", "))
	}
	formatted.WriteString("\n")
	formatted.WriteString(bodyText)

	rec := Record{
		ID:             "gmail:" + gm.ID,
		Title:          subject,
		Text:           formatted.String(),
		MediaType:      "message/rfc822",
		ExpressedAt:    &sentAt,
		ConversationID: "gmail-thread:" + gm.ThreadID,
		Role:           "email",
	}
	return parsed, rec
}

func decodeGmailBase64(data string) (string, error) {
	if b, err := base64.RawURLEncoding.DecodeString(data); err == nil {
		return string(b), nil
	}
	b, err := base64.URLEncoding.DecodeString(data)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// -----------------------------------------------------------------------------
// Google Calendar REST API v3 Event Fetcher (Optional 1-Click Sync)
// -----------------------------------------------------------------------------

// FetchGoogleCalendarEvents reads upcoming events from the user's primary Google Calendar.
func (m *GoogleGmailManager) FetchGoogleCalendarEvents(ctx context.Context, accessToken string, days int) ([]CalendarEvent, error) {
	if days <= 0 || days > 90 {
		days = 30
	}
	now := time.Now().UTC()
	timeMin := now.Add(-24 * time.Hour).Format(time.RFC3339)
	timeMax := now.Add(time.Duration(days) * 24 * time.Hour).Format(time.RFC3339)
	calURL := fmt.Sprintf("%s/calendar/v3/calendars/primary/events?singleEvents=true&orderBy=startTime&maxResults=100&timeMin=%s&timeMax=%s",
		m.calBase(), url.QueryEscape(timeMin), url.QueryEscape(timeMax))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, calURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := m.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("google_calendar_failed: status=%d", resp.StatusCode)
	}
	var payload struct {
		Items []struct {
			ID          string `json:"id"`
			Summary     string `json:"summary"`
			Location    string `json:"location"`
			Description string `json:"description"`
			Status      string `json:"status"`
			Start       struct {
				DateTime string `json:"dateTime"`
				Date     string `json:"date"`
			} `json:"start"`
			End struct {
				DateTime string `json:"dateTime"`
				Date     string `json:"date"`
			} `json:"end"`
		} `json:"items"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return nil, err
	}

	events := make([]CalendarEvent, 0, len(payload.Items))
	for _, it := range payload.Items {
		if it.ID == "" {
			continue
		}
		var startT, endT time.Time
		allDay := false
		if it.Start.DateTime != "" {
			t, err := time.Parse(time.RFC3339, it.Start.DateTime)
			if err != nil {
				continue
			}
			startT = t.UTC()
			if it.End.DateTime != "" {
				if et, err := time.Parse(time.RFC3339, it.End.DateTime); err == nil {
					endT = et.UTC()
				}
			}
			if endT.IsZero() || !endT.After(startT) {
				endT = startT.Add(time.Hour)
			}
		} else if it.Start.Date != "" {
			t, err := time.Parse("2006-01-02", it.Start.Date)
			if err != nil {
				continue
			}
			allDay = true
			startT = t.UTC()
			if it.End.Date != "" {
				if et, err := time.Parse("2006-01-02", it.End.Date); err == nil {
					endT = et.UTC()
				}
			}
			if endT.IsZero() || !endT.After(startT) {
				endT = startT.Add(24 * time.Hour)
			}
		} else {
			continue
		}
		status := it.Status
		if status != "confirmed" && status != "tentative" && status != "cancelled" {
			status = "confirmed"
		}
		title := strings.TrimSpace(it.Summary)
		if title == "" {
			title = "(未命名日程)"
		}
		events = append(events, CalendarEvent{
			UID:         "gcal:" + it.ID,
			Title:       title,
			Location:    strings.TrimSpace(it.Location),
			Description: strings.TrimSpace(it.Description),
			StartsAt:    startT,
			EndsAt:      endT,
			AllDay:      allDay,
			Status:      status,
		})
	}
	return events, nil
}
