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
	"net/url"
	"slices"
	"strings"
	"time"
)

func randomURLToken(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// BeginAuth creates a single-use PKCE + CSRF state and returns the Google consent URL.
func (m *GoogleGmailManager) BeginAuth(ownerID, redirectURI string, includeCalendar bool) (string, string, error) {
	return m.BeginAuthWithOptions(ownerID, redirectURI, GoogleAuthOptions{IncludeCalendar: includeCalendar})
}

// BeginAuthWithOptions creates a single-use PKCE + CSRF state with optional multi-account mode.
func (m *GoogleGmailManager) BeginAuthWithOptions(ownerID, redirectURI string, opts GoogleAuthOptions) (string, string, error) {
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

	now := time.Now()
	if m.pending == nil {
		m.pending = map[string]pendingGoogleAuth{}
	}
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
		IncludeCalendar: opts.IncludeCalendar,
		AddAccount:      opts.AddAccount,
		ExpiresAt:       now.Add(15 * time.Minute),
	}

	scopes := []string{googleScopeEmail, googleScopeGmailRO}
	if opts.IncludeCalendar {
		scopes = append(scopes, googleScopeCalRO)
	}
	q := url.Values{}
	q.Set("client_id", cid)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("scope", strings.Join(scopes, " "))
	q.Set("access_type", "offline")
	if opts.AddAccount {
		q.Set("prompt", "select_account consent")
	} else {
		q.Set("prompt", "consent")
	}
	q.Set("include_granted_scopes", "false")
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
		if sc == googleScopeSend {
			return "", "", errors.New("unexpected_google_send_scope")
		}
		if strings.Contains(sc, "calendar") {
			hasCal = true
		}
	}
	ttl := tok.ExpiresIn
	if ttl <= 0 {
		ttl = 3600
	}
	expiresAt := time.Now().Add(time.Duration(ttl) * time.Second)

	m.mu.Lock()
	defer m.mu.Unlock()
	f, err = m.readFileLocked()
	if err != nil {
		return "", "", err
	}

	primary := f.Accounts[pend.OwnerID]
	addAsExtra := pend.AddAccount && primary.isConnected() && emailAddr != "" && !strings.EqualFold(primary.Email, emailAddr)

	if addAsExtra {
		extras := f.ExtraAccounts[pend.OwnerID]
		idx := -1
		for i := range extras {
			if strings.EqualFold(extras[i].Email, emailAddr) {
				idx = i
				break
			}
		}
		var extra GoogleAccount
		if idx >= 0 {
			extra = extras[idx]
		} else {
			// Inherit owner sync preferences from primary account.
			extra.GmailQuery = primary.GmailQuery
			extra.MaxResults = primary.MaxResults
			extra.AutoSync = primary.AutoSync
			extra.SyncIntervalMinutes = primary.SyncIntervalMinutes
			extra.SyncAttachments = primary.SyncAttachments
			extra.AutoCreateStudio = primary.AutoCreateStudio
		}
		extra.Email = emailAddr
		extra.AccessToken = tok.AccessToken
		if tok.RefreshToken != "" {
			extra.RefreshToken = tok.RefreshToken
		}
		extra.ExpiresAt = expiresAt
		extra.Scopes = scopes
		extra.SyncCalendar = hasCal
		if strings.TrimSpace(extra.GmailQuery) == "" {
			extra.GmailQuery = DefaultGmailQuery
		}
		extra.LastError = ""
		if extra.EffectiveAutoSync() {
			extra.NextSyncAt = time.Now().UTC().Add(time.Duration(extra.EffectiveSyncIntervalMinutes()) * time.Minute)
		}
		if idx >= 0 {
			extras[idx] = extra
		} else {
			extras = append(extras, extra)
		}
		f.ExtraAccounts[pend.OwnerID] = extras
	} else {
		switchingAccount := emailAddr != "" && primary.Email != "" && !strings.EqualFold(primary.Email, emailAddr)
		if switchingAccount {
			prev, _, _ := findAccountLocked(f, pend.OwnerID, emailAddr)
			primary.copyBackfillFrom(prev)
		}
		primary.Email = emailAddr
		primary.AccessToken = tok.AccessToken
		if tok.RefreshToken != "" {
			primary.RefreshToken = tok.RefreshToken
		} else if switchingAccount {
			// Never keep the previous Google account's refresh token when switching accounts.
			primary.RefreshToken = ""
		}
		primary.ExpiresAt = expiresAt
		primary.Scopes = scopes
		primary.SyncCalendar = hasCal
		if strings.TrimSpace(primary.GmailQuery) == "" {
			primary.GmailQuery = DefaultGmailQuery
		}
		primary.LastError = ""
		if primary.EffectiveAutoSync() {
			primary.NextSyncAt = time.Now().UTC().Add(time.Duration(primary.EffectiveSyncIntervalMinutes()) * time.Minute)
		}
		f.Accounts[pend.OwnerID] = primary

		// Deduplicate if the same email previously lived in ExtraAccounts.
		if emailAddr != "" && len(f.ExtraAccounts[pend.OwnerID]) > 0 {
			kept := f.ExtraAccounts[pend.OwnerID][:0]
			for _, ex := range f.ExtraAccounts[pend.OwnerID] {
				if !strings.EqualFold(ex.Email, emailAddr) {
					kept = append(kept, ex)
				}
			}
			f.ExtraAccounts[pend.OwnerID] = kept
		}
	}

	if err := m.writeFileLocked(f); err != nil {
		return "", "", err
	}
	return pend.OwnerID, emailAddr, nil
}

func (m *GoogleGmailManager) fetchUserEmail(ctx context.Context, accessToken string) (string, error) {
	return googleUserEmail(ctx, m.httpClient(), m.userInfoURL(), accessToken)
}

func googleUserEmail(ctx context.Context, client *http.Client, endpoint, accessToken string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := client.Do(req)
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

func findAccountLocked(f googleOAuthFile, ownerID, email string) (GoogleAccount, int, bool) {
	primary := f.Accounts[ownerID]
	email = strings.TrimSpace(email)
	if email == "" || strings.EqualFold(primary.Email, email) {
		return primary, -1, true
	}
	for i, ex := range f.ExtraAccounts[ownerID] {
		if strings.EqualFold(ex.Email, email) {
			return ex, i, true
		}
	}
	return GoogleAccount{}, -1, false
}

// ValidAccessToken returns a fresh Bearer access token for the owner's primary account.
func (m *GoogleGmailManager) ValidAccessToken(ctx context.Context, ownerID string) (string, GoogleAccount, error) {
	return m.ValidAccessTokenForAccount(ctx, ownerID, "")
}

// ValidAccessTokenForAccount returns a fresh Bearer access token for the given account
// (empty email selects the owner's primary connected account).
func (m *GoogleGmailManager) ValidAccessTokenForAccount(ctx context.Context, ownerID, email string) (string, GoogleAccount, error) {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()

	m.mu.Lock()
	f, err := m.readFileLocked()
	if err != nil {
		m.mu.Unlock()
		return "", GoogleAccount{}, err
	}
	acc, extraIdx, found := findAccountLocked(f, ownerID, email)
	cid, sec, _ := m.resolveCredentialsLocked(f)
	m.mu.Unlock()

	if !found || slices.Contains(acc.Scopes, googleScopeSend) || (acc.AccessToken == "" && acc.RefreshToken == "") {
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
		Scope       string `json:"scope"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &refreshed); err != nil || refreshed.AccessToken == "" || slices.Contains(strings.Fields(refreshed.Scope), googleScopeSend) {
		return "", acc, errors.New("google_invalid_refresh_response")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	f, err = m.readFileLocked()
	if err != nil {
		return "", acc, err
	}
	cur, curIdx, curFound := findAccountLocked(f, ownerID, email)
	if !curFound || cur.RefreshToken == "" || cur.RefreshToken != origRefresh {
		return "", cur, ErrGoogleNotConnected
	}
	cur.AccessToken = refreshed.AccessToken
	ttl := refreshed.ExpiresIn
	if ttl <= 0 {
		ttl = 3600
	}
	cur.ExpiresAt = time.Now().Add(time.Duration(ttl) * time.Second)
	if curIdx < 0 {
		f.Accounts[ownerID] = cur
	} else {
		_ = extraIdx
		f.ExtraAccounts[ownerID][curIdx] = cur
	}
	if err := m.writeFileLocked(f); err != nil {
		return "", cur, err
	}
	return cur.AccessToken, cur, nil
}

// Disconnect revokes all stored Google tokens for ownerID without touching imported memories.
func (m *GoogleGmailManager) Disconnect(ctx context.Context, ownerID string) error {
	return m.DisconnectAccount(ctx, ownerID, "")
}

// DisconnectAccount revokes and removes either one specified account (when email != "")
// or all accounts for ownerID (when email == "").
func (m *GoogleGmailManager) DisconnectAccount(ctx context.Context, ownerID, email string) error {
	email = strings.TrimSpace(email)
	m.mu.Lock()
	f, err := m.readFileLocked()
	if err != nil {
		m.mu.Unlock()
		return err
	}
	var tokensToRevoke []string
	collectTok := func(a GoogleAccount) {
		if a.RefreshToken != "" {
			tokensToRevoke = append(tokensToRevoke, a.RefreshToken)
		} else if a.AccessToken != "" {
			tokensToRevoke = append(tokensToRevoke, a.AccessToken)
		}
	}

	if email == "" {
		acc := f.Accounts[ownerID]
		collectTok(acc)
		acc.AccessToken = ""
		acc.RefreshToken = ""
		acc.Email = ""
		acc.copyBackfillFrom(GoogleAccount{})
		acc.Scopes = nil
		acc.ExpiresAt = time.Time{}
		acc.NextSyncAt = time.Time{}
		acc.LastError = ""
		f.Accounts[ownerID] = acc

		for _, ex := range f.ExtraAccounts[ownerID] {
			collectTok(ex)
		}
		delete(f.ExtraAccounts, ownerID)
	} else {
		primary := f.Accounts[ownerID]
		extras := f.ExtraAccounts[ownerID]
		if strings.EqualFold(primary.Email, email) {
			collectTok(primary)
			if len(extras) > 0 {
				promoted := extras[0]
				if promoted.GmailQuery == "" {
					promoted.GmailQuery = primary.GmailQuery
				}
				f.Accounts[ownerID] = promoted
				f.ExtraAccounts[ownerID] = extras[1:]
			} else {
				primary.AccessToken = ""
				primary.RefreshToken = ""
				primary.Email = ""
				primary.copyBackfillFrom(GoogleAccount{})
				primary.Scopes = nil
				primary.ExpiresAt = time.Time{}
				primary.NextSyncAt = time.Time{}
				primary.LastError = ""
				f.Accounts[ownerID] = primary
			}
		} else {
			kept := make([]GoogleAccount, 0, len(extras))
			for _, ex := range extras {
				if strings.EqualFold(ex.Email, email) {
					collectTok(ex)
					continue
				}
				kept = append(kept, ex)
			}
			f.ExtraAccounts[ownerID] = kept
		}
	}
	err = m.writeFileLocked(f)
	m.mu.Unlock()
	if err != nil {
		return err
	}

	for _, tok := range tokensToRevoke {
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
