package connectors

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type googleOAuthFile struct {
	ClientID      string                     `json:"client_id,omitempty"`
	ClientSecret  string                     `json:"client_secret,omitempty"`
	Accounts      map[string]GoogleAccount   `json:"accounts,omitempty"`
	ExtraAccounts map[string][]GoogleAccount `json:"extra_accounts,omitempty"`
}

type pendingGoogleAuth struct {
	OwnerID         string
	RedirectURI     string
	CodeVerifier    string
	IncludeCalendar bool
	AddAccount      bool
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

	mu         sync.Mutex
	refreshMu  sync.Mutex
	pending    map[string]pendingGoogleAuth
	progressMu sync.Mutex
	progress   map[string]GmailSyncProgress
	activeSync map[string]bool
}

func NewGoogleGmailManager(path string) *GoogleGmailManager {
	if path == "" {
		path = GoogleSettingsPath()
	}
	return &GoogleGmailManager{
		Path:        path,
		HTTP:        &http.Client{Timeout: 30 * time.Second},
		AuthURL:     googleDefaultAuth,
		TokenURL:    googleDefaultToken,
		RevokeURL:   googleDefaultRevoke,
		UserInfoURL: googleDefaultUser,
		GmailBase:   googleDefaultGmail,
		CalBase:     googleDefaultCal,
		pending:     map[string]pendingGoogleAuth{},
		progress:    map[string]GmailSyncProgress{},
		activeSync:  map[string]bool{},
	}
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

func (m *GoogleGmailManager) readFileLocked() (googleOAuthFile, error) {
	f := googleOAuthFile{
		Accounts:      map[string]GoogleAccount{},
		ExtraAccounts: map[string][]GoogleAccount{},
	}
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
	if f.ExtraAccounts == nil {
		f.ExtraAccounts = map[string][]GoogleAccount{}
	}
	return f, nil
}

func (m *GoogleGmailManager) writeFileLocked(f googleOAuthFile) error {
	return writeGoogleCredentials(m.Path, f)
}

func writeGoogleCredentials(path string, f any) error {
	if path == "" {
		return errors.New("google_oauth_path_unset")
	}
	dir := filepath.Dir(path)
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
	return os.Rename(tmpName, path)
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
	applyPrefs := func(acc *GoogleAccount) {
		if strings.TrimSpace(in.GmailQuery) != "" {
			acc.GmailQuery = strings.TrimSpace(in.GmailQuery)
		}
		if in.MaxResults != nil {
			acc.MaxResults = ClampGmailMaxResults(*in.MaxResults)
		}
		if in.AutoSync != nil {
			v := *in.AutoSync
			acc.AutoSync = &v
			if v && acc.isConnected() && acc.NextSyncAt.IsZero() {
				acc.NextSyncAt = time.Now().UTC().Add(time.Duration(acc.EffectiveSyncIntervalMinutes()) * time.Minute)
			}
		}
		if in.SyncIntervalMinutes != nil {
			acc.SyncIntervalMinutes = ClampGmailSyncInterval(*in.SyncIntervalMinutes)
			if acc.EffectiveAutoSync() && acc.isConnected() {
				acc.NextSyncAt = time.Now().UTC().Add(time.Duration(acc.SyncIntervalMinutes) * time.Minute)
			}
		}
		if in.SyncAttachments != nil {
			v := *in.SyncAttachments
			acc.SyncAttachments = &v
		}
		if in.SyncCalendar != nil {
			acc.SyncCalendar = *in.SyncCalendar
		}
		if in.CalendarIDs != nil {
			clean := make([]string, 0, len(in.CalendarIDs))
			seen := map[string]bool{}
			for _, id := range in.CalendarIDs {
				id = strings.TrimSpace(id)
				if id != "" && !seen[id] {
					seen[id] = true
					clean = append(clean, id)
				}
			}
			acc.CalendarIDs = clean
		}
		if in.AutoCreateStudio != nil {
			acc.AutoCreateStudio = *in.AutoCreateStudio
		}
	}

	// Unlike shared preferences, a sweep is always scoped to one account.
	if in.FullBackfill != nil || in.ResetBackfill || in.BackfillWindowDays != 0 || in.BackfillMaxImports != 0 ||
		in.BackfillAttachments || in.BackfillAttachmentsSet {
		acc, idx, found := findAccountLocked(f, ownerID, in.Account)
		if !found {
			return GoogleStatusView{}, ErrGoogleNotConnected
		}
		acc.ApplyBackfillConfig(in)
		if idx < 0 {
			f.Accounts[ownerID] = acc
		} else {
			f.ExtraAccounts[ownerID][idx] = acc
		}
	}

	acc := f.Accounts[ownerID]
	applyPrefs(&acc)
	f.Accounts[ownerID] = acc

	if extras := f.ExtraAccounts[ownerID]; len(extras) > 0 {
		for i := range extras {
			applyPrefs(&extras[i])
		}
		f.ExtraAccounts[ownerID] = extras
	}

	if err := m.writeFileLocked(f); err != nil {
		return GoogleStatusView{}, err
	}
	return m.buildStatusViewLocked(f, ownerID, redirectURI), nil
}

// RecordSyncResult persists the last Gmail sync status for UI observability.
func (m *GoogleGmailManager) RecordSyncResult(ownerID string, imported int, syncErr string) {
	m.RecordAccountSyncStats(ownerID, "", GoogleSyncStats{
		Imported: imported,
		Error:    syncErr,
	})
}

// RecordAccountSyncStats persists detailed sync metrics and schedules the next auto-sync.
func (m *GoogleGmailManager) RecordAccountSyncStats(ownerID, email string, stats GoogleSyncStats) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := m.readFileLocked()
	if err != nil {
		return err
	}
	acc, idx, found := findAccountLocked(f, ownerID, email)
	if !found {
		return ErrGoogleNotConnected
	}
	now := time.Now().UTC()
	if stats.Backfill != nil {
		// An intervening reset, disconnect or toggle wins over an old batch.
		if !acc.FullBackfill || acc.GmailBackfill != *stats.Backfill ||
			(stats.BackfillWindowDays != 0 && stats.BackfillWindowDays != acc.EffectiveBackfillWindowDays()) ||
			stats.Imported > acc.EffectiveBackfillMaxImports()-acc.BackfillImported {
			return errors.New("gmail_backfill_changed")
		}
		if stats.Fetched != stats.Imported+stats.Duplicates+stats.FilteredNoise+stats.Failed {
			return errors.New("gmail_backfill_unaccounted_messages")
		}
		acc.BackfillListed += stats.Fetched
		acc.BackfillImported += stats.Imported
		acc.BackfillDuplicates += stats.Duplicates
		acc.BackfillFilteredNoise += stats.FilteredNoise
		acc.BackfillFailed += stats.Failed
		if !stats.BackfillInterrupted {
			acc.BackfillPageToken = stats.NextPageToken
			if stats.NextPageToken == "" {
				acc.BackfillCompletedAt = now.Format(time.RFC3339)
			}
		}
	}
	acc.LastSyncAt = now.Format(time.RFC3339)
	acc.LastSyncFetched = stats.Fetched
	acc.LastSyncImported = stats.Imported
	acc.LastSyncDuplicates = stats.Duplicates
	acc.LastSyncFailed = stats.Failed
	acc.LastSyncDurationMs = stats.DurationMs
	acc.LastError = stats.Error
	if acc.EffectiveAutoSync() && acc.isConnected() {
		acc.NextSyncAt = now.Add(time.Duration(acc.EffectiveSyncIntervalMinutes()) * time.Minute)
	}
	if idx < 0 {
		f.Accounts[ownerID] = acc
	} else {
		f.ExtraAccounts[ownerID][idx] = acc
	}
	return m.writeFileLocked(f)
}

// DueAutoSyncAccounts returns all connected accounts across owners whose auto-sync is due.
func (m *GoogleGmailManager) DueAutoSyncAccounts(now time.Time) []DueGoogleAccount {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := m.readFileLocked()
	if err != nil {
		return nil
	}
	var due []DueGoogleAccount
	check := func(ownerID string, acc GoogleAccount) {
		if !acc.isConnected() || !acc.EffectiveAutoSync() {
			return
		}
		if acc.NextSyncAt.IsZero() || !now.Before(acc.NextSyncAt) {
			due = append(due, DueGoogleAccount{OwnerID: ownerID, Email: acc.Email})
		}
	}
	for ownerID, acc := range f.Accounts {
		check(ownerID, acc)
	}
	for ownerID, extras := range f.ExtraAccounts {
		for _, acc := range extras {
			check(ownerID, acc)
		}
	}
	return due
}

// ConnectedAccountEmails returns all connected emails for ownerID (primary first).
func (m *GoogleGmailManager) ConnectedAccountEmails(ownerID string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := m.readFileLocked()
	if err != nil {
		return nil
	}
	var out []string
	if acc := f.Accounts[ownerID]; acc.isConnected() {
		out = append(out, acc.Email)
	}
	for _, ex := range f.ExtraAccounts[ownerID] {
		if ex.isConnected() {
			out = append(out, ex.Email)
		}
	}
	return out
}
