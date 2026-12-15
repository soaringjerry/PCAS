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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	FullBackfillGmailQuery          = "-in:spam -in:trash"
	DefaultGmailQuery               = "newer_than:30d " + FullBackfillGmailQuery
	legacyGmailQuery                = "newer_than:30d -category:promotions -category:social"
	DefaultGmailBackfillWindowDays  = 365
	DefaultGmailBackfillMaxImports  = 300
	MaxGmailBackfillMaxImports      = 5000
	DefaultGmailMaxResults          = 100
	MaxGmailMaxResults              = 1000
	DefaultGmailSyncIntervalMinutes = 15
	MinGmailSyncIntervalMinutes     = 5
	MaxGmailSyncIntervalMinutes     = 1440
	MaxGmailAttachmentBytes         = 15 << 20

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
	ErrGoogleSyncRunning   = errors.New("google_sync_already_running")

	gmailCategoryExclusion = regexp.MustCompile(`(?i)(^|\s)-category:(promotions|social)\b`)
	reReplyPrefix          = regexp.MustCompile(`(?i)^\s*((re|fwd?|aw|sv|回复|答复|转发)\s*[:：]\s*)+`)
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

// GmailBackfill belongs to one mailbox. Interrupted batches count imports
// against the cap but keep the previous cursor for replay.
type GmailBackfill struct {
	BackfillPageToken     string `json:"backfillPageToken"`
	BackfillCompletedAt   string `json:"backfillCompletedAt"`
	BackfillListed        int    `json:"backfillListed"`
	BackfillImported      int    `json:"backfillImported"`
	BackfillDuplicates    int    `json:"backfillDuplicates"`
	BackfillFilteredNoise int    `json:"backfillFilteredNoise"`
	BackfillFailed        int    `json:"backfillFailed"`
}

// GoogleConfigInput updates OAuth client credentials and Gmail sync preferences.
type GoogleConfigInput struct {
	// Progress fields are read-only if a client sends a status snapshot back.
	GmailBackfill
	Account                string `json:"account,omitempty"`
	FullBackfill           *bool  `json:"fullBackfill,omitempty"`
	BackfillWindowDays     int    `json:"backfillWindowDays"`
	BackfillMaxImports     int    `json:"backfillMaxImports"`
	BackfillAttachments    bool   `json:"backfillAttachments"`
	BackfillAttachmentsSet bool   `json:"-"` // Distinguish an explicit false from an omitted preference.
	ResetBackfill          bool   `json:"resetBackfill,omitempty"`

	ClientID            string   `json:"clientId"`
	ClientSecret        string   `json:"clientSecret,omitempty"`
	GmailQuery          string   `json:"gmailQuery,omitempty"`
	MaxResults          *int     `json:"maxResults,omitempty"`
	AutoSync            *bool    `json:"autoSync,omitempty"`
	SyncIntervalMinutes *int     `json:"syncIntervalMinutes,omitempty"`
	SyncAttachments     *bool    `json:"syncAttachments,omitempty"`
	SyncCalendar        *bool    `json:"syncCalendar,omitempty"`
	CalendarIDs         []string `json:"calendarIds,omitempty"`
	AutoCreateStudio    *bool    `json:"autoCreateStudio,omitempty"`
}

// GoogleAccountSummary is a secret-free per-account summary returned in GoogleStatusView.
type GoogleAccountSummary struct {
	GmailBackfill
	FullBackfill        bool `json:"fullBackfill"`
	BackfillWindowDays  int  `json:"backfillWindowDays"`
	BackfillMaxImports  int  `json:"backfillMaxImports"`
	BackfillAttachments bool `json:"backfillAttachments"`
	BackfillCapReached  bool `json:"backfillCapReached"`

	Email              string   `json:"email"`
	Connected          bool     `json:"connected"`
	Primary            bool     `json:"primary"`
	Scopes             []string `json:"scopes,omitempty"`
	LastSyncAt         string   `json:"lastSyncAt,omitempty"`
	NextSyncAt         string   `json:"nextSyncAt,omitempty"`
	LastSyncFetched    int      `json:"lastSyncFetched"`
	LastSyncImported   int      `json:"lastSyncImported"`
	LastSyncDuplicates int      `json:"lastSyncDuplicates"`
	LastSyncFailed     int      `json:"lastSyncFailed"`
	LastSyncDurationMs int64    `json:"lastSyncDurationMs"`
	LastError          string   `json:"lastError,omitempty"`
}

// GoogleStatusView is the safe, secret-free view returned to the UI.
type GoogleStatusView struct {
	GmailBackfill
	FullBackfill        bool                   `json:"fullBackfill"`
	BackfillWindowDays  int                    `json:"backfillWindowDays"`
	BackfillMaxImports  int                    `json:"backfillMaxImports"`
	BackfillAttachments bool                   `json:"backfillAttachments"`
	BackfillCapReached  bool                   `json:"backfillCapReached"`
	Configured          bool                   `json:"configured"`
	EnvConfigured       bool                   `json:"envConfigured"`
	ClientID            string                 `json:"clientId,omitempty"`
	SecretConfigured    bool                   `json:"secretConfigured"`
	Connected           bool                   `json:"connected"`
	Email               string                 `json:"email,omitempty"`
	Scopes              []string               `json:"scopes,omitempty"`
	GmailQuery          string                 `json:"gmailQuery"`
	MaxResults          int                    `json:"maxResults"`
	AutoSync            bool                   `json:"autoSync"`
	SyncIntervalMinutes int                    `json:"syncIntervalMinutes"`
	SyncAttachments     bool                   `json:"syncAttachments"`
	SyncCalendar        bool                   `json:"syncCalendar"`
	CalendarIDs         []string               `json:"calendarIds,omitempty"`
	AutoCreateStudio    bool                   `json:"autoCreateStudio"`
	LastSyncAt          string                 `json:"lastSyncAt,omitempty"`
	NextSyncAt          string                 `json:"nextSyncAt,omitempty"`
	LastSyncFetched     int                    `json:"lastSyncFetched"`
	LastSyncImported    int                    `json:"lastSyncImported"`
	LastSyncDuplicates  int                    `json:"lastSyncDuplicates"`
	LastSyncFailed      int                    `json:"lastSyncFailed"`
	LastSyncDurationMs  int64                  `json:"lastSyncDurationMs"`
	LastError           string                 `json:"lastError,omitempty"`
	RedirectURI         string                 `json:"redirectUri"`
	Accounts            []GoogleAccountSummary `json:"accounts,omitempty"`
}

// GoogleSyncStats holds observability counters persisted after each Gmail sync.
type GoogleSyncStats struct {
	// A nil checkpoint identifies an incremental sync.
	Backfill            *GmailBackfill
	BackfillWindowDays  int
	BackfillInterrupted bool

	NextPageToken string
	FilteredNoise int
	Fetched       int
	Imported      int
	Duplicates    int
	Failed        int
	DurationMs    int64
	Error         string
}

// GmailSyncProgress represents live in-flight progress of a Gmail sync.
type GmailSyncProgress struct {
	Running       bool   `json:"running"`
	AccountEmail  string `json:"accountEmail,omitempty"`
	Phase         string `json:"phase,omitempty"`
	Listed        int    `json:"listed"`
	Skipped       int    `json:"skipped"`
	Fetched       int    `json:"fetched"`
	Imported      int    `json:"imported"`
	Duplicates    int    `json:"duplicates"`
	Attachments   int    `json:"attachments"`
	Errors        int    `json:"errors"`
	TotalEstimate int    `json:"totalEstimate"`
	StartedAt     string `json:"startedAt,omitempty"`
	UpdatedAt     string `json:"updatedAt,omitempty"`
	Message       string `json:"message,omitempty"`
}

// DueGoogleAccount identifies a connected account that is due for background auto-sync.
type DueGoogleAccount struct {
	OwnerID string
	Email   string
}

// GoogleAuthOptions customizes BeginAuth behavior.
type GoogleAuthOptions struct {
	IncludeCalendar bool
	AddAccount      bool
}

type GoogleAccount struct {
	GmailBackfill
	FullBackfill        bool      `json:"fullBackfill"`
	BackfillWindowDays  int       `json:"backfillWindowDays"`
	BackfillMaxImports  int       `json:"backfillMaxImports"`
	BackfillAttachments bool      `json:"backfillAttachments"`
	Email               string    `json:"email,omitempty"`
	AccessToken         string    `json:"access_token,omitempty"`
	RefreshToken        string    `json:"refresh_token,omitempty"`
	ExpiresAt           time.Time `json:"expires_at,omitempty"`
	Scopes              []string  `json:"scopes,omitempty"`
	GmailQuery          string    `json:"gmail_query,omitempty"`
	MaxResults          int       `json:"max_results,omitempty"`
	AutoSync            *bool     `json:"auto_sync,omitempty"`
	SyncIntervalMinutes int       `json:"sync_interval_minutes,omitempty"`
	SyncAttachments     *bool     `json:"sync_attachments,omitempty"`
	SyncCalendar        bool      `json:"sync_calendar"`
	CalendarIDs         []string  `json:"calendar_ids,omitempty"`
	AutoCreateStudio    bool      `json:"auto_create_studio"`
	LastSyncAt          string    `json:"last_sync_at,omitempty"`
	NextSyncAt          time.Time `json:"next_sync_at,omitempty"`
	LastSyncFetched     int       `json:"last_sync_fetched,omitempty"`
	LastSyncImported    int       `json:"last_sync_imported"`
	LastSyncDuplicates  int       `json:"last_sync_duplicates,omitempty"`
	LastSyncFailed      int       `json:"last_sync_failed,omitempty"`
	LastSyncDurationMs  int64     `json:"last_sync_duration_ms,omitempty"`
	LastError           string    `json:"last_error,omitempty"`
}

// A cursor from before bounded backfill belongs to an all-time query.
// Keep the import count so an upgrade cannot grant another full allowance.
func (a *GoogleAccount) UnmarshalJSON(data []byte) error {
	type account GoogleAccount
	stored := struct {
		*account
		Window *int `json:"backfillWindowDays"`
	}{account: (*account)(a)}
	if err := json.Unmarshal(data, &stored); err != nil {
		return err
	}
	if stored.Window == nil {
		a.BackfillPageToken = ""
	} else {
		a.BackfillWindowDays = *stored.Window
	}
	return nil
}

func (a GoogleAccount) EffectiveBackfillWindowDays() int {
	return ClampGmailBackfillWindowDays(a.BackfillWindowDays)
}

func ClampGmailBackfillWindowDays(days int) int {
	if days == -1 {
		return -1
	}
	if days <= 0 {
		return DefaultGmailBackfillWindowDays
	}
	return min(3650, max(30, days))
}

func (a GoogleAccount) BackfillQuery() string {
	days := a.EffectiveBackfillWindowDays()
	if days == -1 {
		return FullBackfillGmailQuery
	}
	return fmt.Sprintf("newer_than:%dd %s", days, FullBackfillGmailQuery)
}

func (a GoogleAccount) EffectiveBackfillMaxImports() int {
	return ClampGmailBackfillMaxImports(a.BackfillMaxImports)
}

func ClampGmailBackfillMaxImports(limit int) int {
	if limit <= 0 {
		return DefaultGmailBackfillMaxImports
	}
	return min(MaxGmailBackfillMaxImports, limit)
}

func (a GoogleAccount) BackfillCapReached() bool {
	return a.FullBackfill && a.BackfillCompletedAt == "" && a.BackfillImported >= a.EffectiveBackfillMaxImports()
}

// ApplyBackfillConfig applies the same preferences to the saved mailbox and
// the current sync. Only a fresh start or a changed query resets progress.
func (acc *GoogleAccount) ApplyBackfillConfig(in GoogleConfigInput) {
	previousWindow := acc.EffectiveBackfillWindowDays()
	if in.BackfillWindowDays != 0 {
		acc.BackfillWindowDays = ClampGmailBackfillWindowDays(in.BackfillWindowDays)
	}
	if in.BackfillMaxImports != 0 {
		acc.BackfillMaxImports = ClampGmailBackfillMaxImports(in.BackfillMaxImports)
	}
	if in.BackfillAttachments || in.BackfillAttachmentsSet {
		acc.BackfillAttachments = in.BackfillAttachments
	}
	if in.ResetBackfill || previousWindow != acc.EffectiveBackfillWindowDays() || (in.FullBackfill != nil && *in.FullBackfill && !acc.FullBackfill) {
		acc.GmailBackfill = GmailBackfill{}
	}
	if in.FullBackfill != nil {
		acc.FullBackfill = *in.FullBackfill
	} else if in.ResetBackfill {
		acc.FullBackfill = true
	}
}

// Keep mailbox-specific choices with their cursor when switching OAuth accounts.
func (a *GoogleAccount) copyBackfillFrom(other GoogleAccount) {
	a.FullBackfill = other.FullBackfill
	a.GmailBackfill = other.GmailBackfill
	a.BackfillWindowDays = other.BackfillWindowDays
	a.BackfillMaxImports = other.BackfillMaxImports
	a.BackfillAttachments = other.BackfillAttachments
}

func (a GoogleAccount) isConnected() bool {
	return a.RefreshToken != "" || (a.AccessToken != "" && time.Now().Before(a.ExpiresAt))
}

// IncrementalQuery upgrades the previous default already saved by OAuth.
// Keep custom searches, removing category exclusions for opted-in mailboxes.
func (a GoogleAccount) IncrementalQuery(query string) string {
	if strings.TrimSpace(query) == "" {
		query = a.GmailQuery
	}
	query = strings.TrimSpace(query)
	if query == "" || query == legacyGmailQuery {
		return DefaultGmailQuery
	}
	if a.FullBackfill {
		query = strings.TrimSpace(gmailCategoryExclusion.ReplaceAllString(query, "$1"))
		if query == "" {
			return DefaultGmailQuery
		}
	}
	return query
}

func (a GoogleAccount) EffectiveMaxResults() int {
	return ClampGmailMaxResults(a.MaxResults)
}

func (a GoogleAccount) EffectiveAutoSync() bool {
	if a.AutoSync == nil {
		return true
	}
	return *a.AutoSync
}

func (a GoogleAccount) EffectiveSyncIntervalMinutes() int {
	return ClampGmailSyncInterval(a.SyncIntervalMinutes)
}

func (a GoogleAccount) EffectiveSyncAttachments() bool {
	if a.SyncAttachments == nil {
		return true
	}
	return *a.SyncAttachments
}

// ClampGmailMaxResults normalizes the requested batch size into [1, MaxGmailMaxResults].
func ClampGmailMaxResults(v int) int {
	if v <= 0 {
		return DefaultGmailMaxResults
	}
	if v > MaxGmailMaxResults {
		return MaxGmailMaxResults
	}
	return v
}

// ClampGmailSyncInterval normalizes auto-sync interval minutes into [5, 1440].
func ClampGmailSyncInterval(v int) int {
	if v <= 0 {
		return DefaultGmailSyncIntervalMinutes
	}
	if v < MinGmailSyncIntervalMinutes {
		return MinGmailSyncIntervalMinutes
	}
	if v > MaxGmailSyncIntervalMinutes {
		return MaxGmailSyncIntervalMinutes
	}
	return v
}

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

func (m *GoogleGmailManager) httpClient() *http.Client {
	if m.HTTP != nil {
		return m.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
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

func accountSummary(a GoogleAccount, primary bool) GoogleAccountSummary {
	nextAt := ""
	if !a.NextSyncAt.IsZero() {
		nextAt = a.NextSyncAt.UTC().Format(time.RFC3339)
	}
	return GoogleAccountSummary{
		FullBackfill:        a.FullBackfill,
		BackfillWindowDays:  a.EffectiveBackfillWindowDays(),
		BackfillMaxImports:  a.EffectiveBackfillMaxImports(),
		BackfillAttachments: a.BackfillAttachments,
		BackfillCapReached:  a.BackfillCapReached(),
		GmailBackfill:       a.GmailBackfill,

		Email:              a.Email,
		Connected:          a.isConnected(),
		Primary:            primary,
		Scopes:             a.Scopes,
		LastSyncAt:         a.LastSyncAt,
		NextSyncAt:         nextAt,
		LastSyncFetched:    a.LastSyncFetched,
		LastSyncImported:   a.LastSyncImported,
		LastSyncDuplicates: a.LastSyncDuplicates,
		LastSyncFailed:     a.LastSyncFailed,
		LastSyncDurationMs: a.LastSyncDurationMs,
		LastError:          a.LastError,
	}
}

func (m *GoogleGmailManager) buildStatusViewLocked(f googleOAuthFile, ownerID, redirectURI string) GoogleStatusView {
	cid, sec, fromEnv := m.resolveCredentialsLocked(f)
	acc := f.Accounts[ownerID]
	connected := acc.isConnected()
	var accounts []GoogleAccountSummary
	if connected || acc.Email != "" {
		accounts = append(accounts, accountSummary(acc, true))
	}
	for _, extra := range f.ExtraAccounts[ownerID] {
		if extra.isConnected() || extra.Email != "" {
			if extra.isConnected() {
				connected = true
			}
			accounts = append(accounts, accountSummary(extra, false))
		}
	}
	nextSyncAt := ""
	if !acc.NextSyncAt.IsZero() {
		nextSyncAt = acc.NextSyncAt.UTC().Format(time.RFC3339)
	}
	return GoogleStatusView{
		FullBackfill:        acc.FullBackfill,
		BackfillWindowDays:  acc.EffectiveBackfillWindowDays(),
		BackfillMaxImports:  acc.EffectiveBackfillMaxImports(),
		BackfillAttachments: acc.BackfillAttachments,
		BackfillCapReached:  acc.BackfillCapReached(),
		GmailBackfill:       acc.GmailBackfill,
		Configured:          cid != "" && sec != "",
		EnvConfigured:       fromEnv,
		ClientID:            cid,
		SecretConfigured:    sec != "",
		Connected:           connected,
		Email:               acc.Email,
		Scopes:              acc.Scopes,
		GmailQuery:          acc.IncrementalQuery(""),
		MaxResults:          acc.EffectiveMaxResults(),
		AutoSync:            acc.EffectiveAutoSync(),
		SyncIntervalMinutes: acc.EffectiveSyncIntervalMinutes(),
		SyncAttachments:     acc.EffectiveSyncAttachments(),
		SyncCalendar:        acc.SyncCalendar,
		CalendarIDs:         acc.CalendarIDs,
		AutoCreateStudio:    acc.AutoCreateStudio,
		LastSyncAt:          acc.LastSyncAt,
		NextSyncAt:          nextSyncAt,
		LastSyncFetched:     acc.LastSyncFetched,
		LastSyncImported:    acc.LastSyncImported,
		LastSyncDuplicates:  acc.LastSyncDuplicates,
		LastSyncFailed:      acc.LastSyncFailed,
		LastSyncDurationMs:  acc.LastSyncDurationMs,
		LastError:           acc.LastError,
		RedirectURI:         redirectURI,
		Accounts:            accounts,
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

// TryBeginSync acquires an exclusive sync slot for ownerID and initializes live progress.
func (m *GoogleGmailManager) TryBeginSync(ownerID, accountEmail string) (func(), bool) {
	m.progressMu.Lock()
	defer m.progressMu.Unlock()
	if m.activeSync == nil {
		m.activeSync = map[string]bool{}
	}
	if m.progress == nil {
		m.progress = map[string]GmailSyncProgress{}
	}
	if m.activeSync[ownerID] {
		return nil, false
	}
	m.activeSync[ownerID] = true
	now := time.Now().UTC().Format(time.RFC3339)
	m.progress[ownerID] = GmailSyncProgress{
		Running:      true,
		AccountEmail: accountEmail,
		Phase:        "listing",
		StartedAt:    now,
		UpdatedAt:    now,
		Message:      "正在连接 Gmail 并扫描邮件列表…",
	}
	return func() {
		m.progressMu.Lock()
		delete(m.activeSync, ownerID)
		p := m.progress[ownerID]
		p.Running = false
		p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		m.progress[ownerID] = p
		m.progressMu.Unlock()
	}, true
}

// UpdateSyncProgress updates the in-memory live progress snapshot for ownerID.
func (m *GoogleGmailManager) UpdateSyncProgress(ownerID string, fn func(*GmailSyncProgress)) {
	m.progressMu.Lock()
	defer m.progressMu.Unlock()
	if m.progress == nil {
		m.progress = map[string]GmailSyncProgress{}
	}
	p := m.progress[ownerID]
	fn(&p)
	p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.progress[ownerID] = p
}

// GetSyncProgress returns the latest live progress snapshot for ownerID.
func (m *GoogleGmailManager) GetSyncProgress(ownerID string) GmailSyncProgress {
	m.progressMu.Lock()
	defer m.progressMu.Unlock()
	if m.progress == nil {
		return GmailSyncProgress{}
	}
	return m.progress[ownerID]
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

// -----------------------------------------------------------------------------
// Gmail REST API v1 Message Fetcher (Paginated, Pre-Deduped, Resilient)
// -----------------------------------------------------------------------------

// GmailAttachmentRef describes a downloadable Gmail MIME attachment part.
type GmailAttachmentRef struct {
	MessageID    string `json:"messageId"`
	AttachmentID string `json:"attachmentId"`
	Filename     string `json:"filename"`
	MimeType     string `json:"mimeType"`
	Size         int    `json:"size"`
}

// GmailFetchOptions configures paginated, incremental Gmail retrieval.
type GmailFetchOptions struct {
	FullBackfill   bool
	Query          string
	MaxResults     int
	PageToken      string
	AccountEmail   string
	SkipIDs        map[string]bool
	FilterExisting func(ctx context.Context, externalIDs []string) (map[string]bool, error)
	OnProgress     func(phase string, listed, skipped, fetched, errs, totalEstimate int)
}

// GmailFetchResult reports both newly fetched emails and pagination/dedup/error counters.
type GmailFetchResult struct {
	Emails             []ParsedEmail
	Records            []Record
	Attachments        map[string][]GmailAttachmentRef
	ListedIDs          []string
	TotalListed        int
	SkippedExisting    int
	SkippedNoise       int
	FoldedCI           int
	FetchErrors        int
	NextPageToken      string
	HasMore            bool
	ResultSizeEstimate int
	Gaps               []string
}

type gmailMessagePart struct {
	MimeType string `json:"mimeType"`
	Filename string `json:"filename"`
	Headers  []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"headers"`
	Body struct {
		AttachmentID string `json:"attachmentId"`
		Size         int    `json:"size"`
		Data         string `json:"data"`
	} `json:"body"`
	Parts []gmailMessagePart `json:"parts"`
}

type gmailMessageResp struct {
	LabelIDs     []string         `json:"labelIds"`
	ID           string           `json:"id"`
	ThreadID     string           `json:"threadId"`
	Snippet      string           `json:"snippet"`
	InternalDate string           `json:"internalDate"`
	Payload      gmailMessagePart `json:"payload"`
}

func (m *GoogleGmailManager) doGoogleGetWithRetry(ctx context.Context, accessToken, rawURL string, maxBytes int64) ([]byte, int, error) {
	backoffs := []time.Duration{300 * time.Millisecond, 900 * time.Millisecond}
	var lastStatus int
	var lastErr error
	for attempt := 0; attempt <= len(backoffs); attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(backoffs[attempt-1])
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, lastStatus, ctx.Err()
			case <-timer.C:
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("Authorization", "Bearer "+accessToken)
		resp, err := m.httpClient().Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
		_ = resp.Body.Close()
		lastStatus = resp.StatusCode
		if rerr != nil {
			lastErr = rerr
			continue
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return body, resp.StatusCode, nil
		}
		lastErr = fmt.Errorf("google_api_status_%d", resp.StatusCode)
		if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
			return body, resp.StatusCode, lastErr
		}
	}
	return nil, lastStatus, lastErr
}

// FetchGmailMessages reads matching messages from Gmail REST API v1 and converts
// each into a structured ParsedEmail and canonical connector Record.
func (m *GoogleGmailManager) FetchGmailMessages(ctx context.Context, accessToken, query string, maxResults int) ([]ParsedEmail, []Record, error) {
	res, err := m.FetchGmailMessagesPaged(ctx, accessToken, GmailFetchOptions{
		Query:      query,
		MaxResults: maxResults,
	})
	if err != nil {
		return nil, nil, err
	}
	return res.Emails, res.Records, nil
}

// FetchGmailMessagesPaged paginates Gmail list API via nextPageToken up to MaxResults (up to 1000),
// pre-filters already-imported message IDs to skip redundant format=full calls, fetches new emails
// concurrently with retry, and tracks every fetch error transparently.
func (m *GoogleGmailManager) FetchGmailMessagesPaged(ctx context.Context, accessToken string, opts GmailFetchOptions) (GmailFetchResult, error) {
	query := strings.TrimSpace(opts.Query)
	if query == "" {
		query = DefaultGmailQuery
		if opts.FullBackfill {
			query = GoogleAccount{}.BackfillQuery()
		}
	}
	limit := ClampGmailMaxResults(opts.MaxResults)
	notify := func(phase string, listed, skipped, fetched, errs, est int) {
		if opts.OnProgress != nil {
			opts.OnProgress(phase, listed, skipped, fetched, errs, est)
		}
	}

	type msgStub struct {
		ID       string `json:"id"`
		ThreadID string `json:"threadId"`
	}
	var stubs []msgStub
	seenStub := map[string]bool{}
	pageToken := strings.TrimSpace(opts.PageToken)
	seenPages := map[string]bool{}
	resultEstimate := 0

	for len(stubs) < limit {
		seenPages[pageToken] = true
		remaining := limit - len(stubs)
		perPage := 100
		if remaining < perPage {
			perPage = remaining
		}
		listURL := fmt.Sprintf("%s/gmail/v1/users/me/messages?maxResults=%d&q=%s",
			m.gmailBase(), perPage, url.QueryEscape(query))
		if pageToken != "" {
			listURL += "&pageToken=" + url.QueryEscape(pageToken)
		}
		body, status, err := m.doGoogleGetWithRetry(ctx, accessToken, listURL, 4<<20)
		if err != nil {
			if status > 0 {
				return GmailFetchResult{}, fmt.Errorf("gmail_list_failed: status=%d", status)
			}
			return GmailFetchResult{}, err
		}
		var page struct {
			Messages           []msgStub `json:"messages"`
			NextPageToken      string    `json:"nextPageToken"`
			ResultSizeEstimate int       `json:"resultSizeEstimate"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return GmailFetchResult{}, err
		}
		if resultEstimate == 0 && page.ResultSizeEstimate > 0 {
			resultEstimate = page.ResultSizeEstimate
		}
		for _, st := range page.Messages {
			if st.ID == "" || seenStub[st.ID] {
				continue
			}
			seenStub[st.ID] = true
			stubs = append(stubs, st)
			if len(stubs) >= limit {
				break
			}
		}
		pageToken = strings.TrimSpace(page.NextPageToken)
		if pageToken != "" && seenPages[pageToken] {
			return GmailFetchResult{}, errors.New("gmail_repeated_page_token")
		}
		notify("listing", len(stubs), 0, 0, 0, resultEstimate)
		if pageToken == "" || len(page.Messages) == 0 {
			break
		}
	}

	out := GmailFetchResult{
		Attachments:        map[string][]GmailAttachmentRef{},
		ListedIDs:          make([]string, 0, len(stubs)),
		TotalListed:        len(stubs),
		NextPageToken:      pageToken,
		HasMore:            pageToken != "",
		ResultSizeEstimate: resultEstimate,
	}
	if len(stubs) == 0 {
		return out, nil
	}

	for _, st := range stubs {
		out.ListedIDs = append(out.ListedIDs, "gmail:"+st.ID)
	}

	skipSet := map[string]bool{}
	for k, v := range opts.SkipIDs {
		if v {
			skipSet[k] = true
		}
	}
	if opts.FilterExisting != nil {
		notify("deduping", len(stubs), 0, 0, 0, resultEstimate)
		if existing, err := opts.FilterExisting(ctx, out.ListedIDs); err == nil {
			for k, v := range existing {
				if v {
					skipSet[k] = true
				}
			}
		}
	}

	toFetch := make([]msgStub, 0, len(stubs))
	for _, st := range stubs {
		if skipSet["gmail:"+st.ID] {
			out.SkippedExisting++
			continue
		}
		toFetch = append(toFetch, st)
	}
	notify("fetching", len(stubs), out.SkippedExisting, 0, 0, resultEstimate)
	if len(toFetch) == 0 {
		return out, nil
	}

	type fetchedItem struct {
		ok          bool
		noise       bool
		errMsg      string
		parsed      ParsedEmail
		rec         Record
		attachments []GmailAttachmentRef
	}
	results := make([]fetchedItem, len(toFetch))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	var fetchedCount atomic.Int64
	var errCount atomic.Int64

	for i, stub := range toFetch {
		wg.Add(1)
		go func(idx int, msgID string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = fetchedItem{errMsg: fmt.Sprintf("gmail %s: cancelled", msgID)}
				errCount.Add(1)
				return
			}
			msgURL := fmt.Sprintf("%s/gmail/v1/users/me/messages/%s?format=full", m.gmailBase(), url.PathEscape(msgID))
			body, status, err := m.doGoogleGetWithRetry(ctx, accessToken, msgURL, 8<<20)
			if err != nil {
				ec := int(errCount.Add(1))
				if status > 0 {
					results[idx] = fetchedItem{errMsg: fmt.Sprintf("gmail %s: http %d", msgID, status)}
				} else {
					results[idx] = fetchedItem{errMsg: fmt.Sprintf("gmail %s: %v", msgID, err)}
				}
				notify("fetching", len(stubs), out.SkippedExisting, int(fetchedCount.Load()), ec, resultEstimate)
				return
			}
			var gm gmailMessageResp
			if err := json.Unmarshal(body, &gm); err != nil {
				ec := int(errCount.Add(1))
				results[idx] = fetchedItem{errMsg: fmt.Sprintf("gmail %s: decode failed", msgID)}
				notify("fetching", len(stubs), out.SkippedExisting, int(fetchedCount.Load()), ec, resultEstimate)
				return
			}
			parsed, rec, atts, isNoise := gmailRespToParsedWithAccountChecked(gm, opts.AccountEmail, opts.FullBackfill)
			if isNoise {
				results[idx] = fetchedItem{noise: true}
			} else {
				results[idx] = fetchedItem{ok: true, parsed: parsed, rec: rec, attachments: atts}
			}
			fc := int(fetchedCount.Add(1))
			if fc == len(toFetch) || fc%5 == 0 {
				notify("fetching", len(stubs), out.SkippedExisting, fc, int(errCount.Load()), resultEstimate)
			}
		}(i, stub.ID)
	}
	wg.Wait()

	out.Emails = make([]ParsedEmail, 0, len(results))
	out.Records = make([]Record, 0, len(results))
	for _, r := range results {
		if r.noise {
			out.SkippedNoise++
			continue
		}
		if r.ok {
			out.Emails = append(out.Emails, r.parsed)
			out.Records = append(out.Records, r.rec)
			if len(r.attachments) > 0 {
				out.Attachments[r.rec.ID] = r.attachments
			}
		} else if r.errMsg != "" {
			out.FetchErrors++
			if len(out.Gaps) < 20 {
				out.Gaps = append(out.Gaps, r.errMsg)
			}
		}
	}
	out.Emails, out.Records, out.FoldedCI = FoldCIMachineEmails(out.Emails, out.Records)
	if out.FetchErrors > 20 {
		out.Gaps = append(out.Gaps, fmt.Sprintf("...and %d more message fetch errors", out.FetchErrors-20))
	}
	return out, nil
}

// FetchGmailAttachment downloads a single Gmail attachment payload (bounded to MaxGmailAttachmentBytes).
func (m *GoogleGmailManager) FetchGmailAttachment(ctx context.Context, accessToken, msgID, attachmentID string) ([]byte, error) {
	if strings.TrimSpace(msgID) == "" || strings.TrimSpace(attachmentID) == "" {
		return nil, errors.New("gmail_attachment_invalid_id")
	}
	attURL := fmt.Sprintf("%s/gmail/v1/users/me/messages/%s/attachments/%s",
		m.gmailBase(), url.PathEscape(msgID), url.PathEscape(attachmentID))
	// Base64 expands raw bytes by ~4/3, so cap JSON response around 21 MiB.
	body, status, err := m.doGoogleGetWithRetry(ctx, accessToken, attURL, 21<<20)
	if err != nil {
		if status > 0 {
			return nil, fmt.Errorf("gmail_attachment_failed: status=%d", status)
		}
		return nil, err
	}
	var payload struct {
		Size int    `json:"size"`
		Data string `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if payload.Data == "" {
		return nil, errors.New("gmail_attachment_empty")
	}
	raw, err := decodeGmailBase64Bytes(payload.Data)
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxGmailAttachmentBytes {
		return nil, fmt.Errorf("gmail_attachment_too_large: %d bytes", len(raw))
	}
	return raw, nil
}

// IsSupportedGmailAttachment returns true when the attachment can be parsed into memories
// (PDF, images, audio, calendar ICS, or plain/markdown/CSV documents).
func IsSupportedGmailAttachment(filename, mimeType string) bool {
	mt := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	switch {
	case mt == "application/pdf" || ext == ".pdf":
		return true
	case strings.HasPrefix(mt, "image/") || ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".webp" || ext == ".gif":
		return true
	case strings.HasPrefix(mt, "audio/") || ext == ".mp3" || ext == ".wav" || ext == ".m4a" || ext == ".ogg" || ext == ".webm" || ext == ".aac" || ext == ".flac":
		return true
	case mt == "text/calendar" || ext == ".ics":
		return true
	case mt == "text/plain" || mt == "text/markdown" || mt == "text/csv" || ext == ".txt" || ext == ".md" || ext == ".csv":
		return true
	default:
		return false
	}
}

func cleanSubjectForEpisode(subject string) string {
	s := strings.TrimSpace(reReplyPrefix.ReplaceAllString(strings.TrimSpace(subject), ""))
	if s == "" {
		return strings.TrimSpace(subject)
	}
	return s
}

func gmailRespToParsed(gm gmailMessageResp) (ParsedEmail, Record) {
	parsed, rec, _ := gmailRespToParsedWithAccount(gm, "")
	return parsed, rec
}

func gmailRespToParsedWithAccount(gm gmailMessageResp, accountEmail string) (ParsedEmail, Record, []GmailAttachmentRef) {
	parsed, rec, atts, _ := gmailRespToParsedWithAccountChecked(gm, accountEmail, false)
	return parsed, rec, atts
}

func gmailRespToParsedWithAccountChecked(gm gmailMessageResp, accountEmail string, fullBackfill bool) (ParsedEmail, Record, []GmailAttachmentRef, bool) {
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

	var sentAt time.Time
	if rawDate := header("Date"); rawDate != "" {
		if parsedDate, err := mail.ParseDate(rawDate); err == nil {
			sentAt = parsedDate.UTC()
		}
	}
	if sentAt.IsZero() {
		if ms, err := strconv.ParseInt(strings.TrimSpace(gm.InternalDate), 10, 64); err == nil && ms > 0 {
			sentAt = time.UnixMilli(ms).UTC()
		}
	}
	if sentAt.IsZero() {
		sentAt = time.Now().UTC()
	}

	var plainParts []string
	var htmlParts []string
	var attachments []string
	var attRefs []GmailAttachmentRef
	var unsupportedAtts []string

	var walk func(part gmailMessagePart)
	walk = func(part gmailMessagePart) {
		if part.Filename != "" {
			attachments = append(attachments, part.Filename)
			if part.Body.AttachmentID != "" {
				if part.Body.Size > MaxGmailAttachmentBytes {
					unsupportedAtts = append(unsupportedAtts, fmt.Sprintf("%s (exceeds 15MB)", part.Filename))
				} else if IsSupportedGmailAttachment(part.Filename, part.MimeType) {
					attRefs = append(attRefs, GmailAttachmentRef{
						MessageID:    gm.ID,
						AttachmentID: part.Body.AttachmentID,
						Filename:     part.Filename,
						MimeType:     part.MimeType,
						Size:         part.Body.Size,
					})
				} else {
					unsupportedAtts = append(unsupportedAtts, part.Filename)
				}
			}
		}
		if part.Body.Data != "" && part.Filename == "" {
			if decoded, err := decodeGmailBase64(part.Body.Data); err == nil {
				trimmed := strings.TrimSpace(decoded)
				if trimmed != "" {
					switch strings.ToLower(strings.TrimSpace(strings.Split(part.MimeType, ";")[0])) {
					case "text/plain", "":
						plainParts = append(plainParts, trimmed)
					case "text/html":
						htmlParts = append(htmlParts, cleanEmailHTML(trimmed))
					}
				}
			}
		}
		for _, child := range part.Parts {
			walk(child)
		}
	}
	walk(gm.Payload)

	bodyText := chooseEmailBody(strings.Join(plainParts, "\n\n"), strings.Join(htmlParts, "\n\n"))
	if bodyText == "" {
		bodyText = strings.TrimSpace(gm.Snippet)
	}
	if bodyText == "" {
		bodyText = "[邮件正文为空]"
	}
	bodyText = CleanEmailBodyURLs(bodyText)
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

	convID := ""
	episodeKey := ""
	if strings.TrimSpace(gm.ThreadID) != "" {
		convID = "gmail-thread:" + gm.ThreadID
		episodeKey = convID
	}
	headers := mailHeaders(header)
	for _, label := range gm.LabelIDs {
		if label == "SENT" || label == "DRAFT" {
			headers.Sent = true
		}
	}
	rec := Record{
		Mail:               headers,
		ID:                 "gmail:" + gm.ID,
		Title:              subject,
		Text:               formatted.String(),
		MediaType:          "message/rfc822",
		ExpressedAt:        &sentAt,
		ConversationID:     convID,
		Role:               "email",
		Branch:             strings.TrimSpace(accountEmail),
		EpisodeKey:         episodeKey,
		EpisodeTitle:       cleanSubjectForEpisode(subject),
		MissingAttachments: unsupportedAtts,
	}
	value := ClassifyEmailValue(parsed, EmailSignals{
		Labels: gm.LabelIDs, ListUnsubscribe: header("List-Unsubscribe"), Precedence: header("Precedence"),
		InReplyTo: header("In-Reply-To"), References: header("References"),
	})
	if fullBackfill {
		return parsed, rec, attRefs, value == EmailBulkNoise
	}
	social := IsAutomatedSocialNoise(from, subject, header("Auto-Submitted"), header("Precedence"), header("List-Id"))
	return parsed, rec, attRefs, social && value != EmailHighValue
}

func decodeGmailBase64Bytes(data string) ([]byte, error) {
	if b, err := base64.RawURLEncoding.DecodeString(data); err == nil {
		return b, nil
	}
	if b, err := base64.URLEncoding.DecodeString(data); err == nil {
		return b, nil
	}
	return base64.StdEncoding.DecodeString(data)
}

func decodeGmailBase64(data string) (string, error) {
	b, err := decodeGmailBase64Bytes(data)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// -----------------------------------------------------------------------------
// Google Calendar REST API v3 Event Fetcher (Multi-Calendar + Paginated)
// -----------------------------------------------------------------------------

// GoogleCalendarInfo describes one calendar from the user's Google Calendar list.
type GoogleCalendarInfo struct {
	ID              string `json:"id"`
	Summary         string `json:"summary"`
	Description     string `json:"description,omitempty"`
	Primary         bool   `json:"primary"`
	BackgroundColor string `json:"backgroundColor,omitempty"`
	AccessRole      string `json:"accessRole,omitempty"`
	TimeZone        string `json:"timeZone,omitempty"`
	Selected        bool   `json:"selected"`
}

// ListGoogleCalendars lists all calendars visible to the authorized Google account.
func (m *GoogleGmailManager) ListGoogleCalendars(ctx context.Context, accessToken string) ([]GoogleCalendarInfo, error) {
	var all []GoogleCalendarInfo
	pageToken := ""
	for page := 0; page < 5; page++ {
		calListURL := fmt.Sprintf("%s/calendar/v3/users/me/calendarList?maxResults=100", m.calBase())
		if pageToken != "" {
			calListURL += "&pageToken=" + url.QueryEscape(pageToken)
		}
		body, status, err := m.doGoogleGetWithRetry(ctx, accessToken, calListURL, 4<<20)
		if err != nil {
			if status > 0 {
				return nil, fmt.Errorf("google_calendar_list_failed: status=%d", status)
			}
			return nil, err
		}
		var payload struct {
			NextPageToken string `json:"nextPageToken"`
			Items         []struct {
				ID              string `json:"id"`
				Summary         string `json:"summary"`
				Description     string `json:"description"`
				Primary         bool   `json:"primary"`
				BackgroundColor string `json:"backgroundColor"`
				AccessRole      string `json:"accessRole"`
				TimeZone        string `json:"timeZone"`
				Hidden          bool   `json:"hidden"`
			} `json:"items"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, err
		}
		for _, it := range payload.Items {
			if it.ID == "" || it.Hidden {
				continue
			}
			summary := strings.TrimSpace(it.Summary)
			if summary == "" {
				summary = it.ID
			}
			all = append(all, GoogleCalendarInfo{
				ID:              it.ID,
				Summary:         summary,
				Description:     strings.TrimSpace(it.Description),
				Primary:         it.Primary,
				BackgroundColor: it.BackgroundColor,
				AccessRole:      it.AccessRole,
				TimeZone:        it.TimeZone,
			})
		}
		pageToken = strings.TrimSpace(payload.NextPageToken)
		if pageToken == "" {
			break
		}
	}
	return all, nil
}

// FetchGoogleCalendarEvents reads upcoming events from the user's primary Google Calendar.
func (m *GoogleGmailManager) FetchGoogleCalendarEvents(ctx context.Context, accessToken string, days int) ([]CalendarEvent, error) {
	return m.FetchGoogleCalendarEventsForCalendars(ctx, accessToken, nil, days)
}

// FetchGoogleCalendarEventsForCalendars reads upcoming events across one or more Google Calendars
// with full nextPageToken pagination.
func (m *GoogleGmailManager) FetchGoogleCalendarEventsForCalendars(ctx context.Context, accessToken string, calendarIDs []string, days int) ([]CalendarEvent, error) {
	if days <= 0 {
		days = 60
	}
	if days > 180 {
		days = 180
	}
	targets := make([]string, 0, len(calendarIDs))
	seenCal := map[string]bool{}
	for _, cid := range calendarIDs {
		cid = strings.TrimSpace(cid)
		if cid != "" && !seenCal[cid] {
			seenCal[cid] = true
			targets = append(targets, cid)
		}
	}
	if len(targets) == 0 {
		targets = []string{"primary"}
	}

	now := time.Now().UTC()
	timeMin := now.Add(-7 * 24 * time.Hour).Format(time.RFC3339)
	timeMax := now.Add(time.Duration(days) * 24 * time.Hour).Format(time.RFC3339)

	var allEvents []CalendarEvent
	var firstErr error
	succeeded := 0

	for _, calID := range targets {
		pageToken := ""
		calOK := false
		for page := 0; page < 5; page++ {
			calURL := fmt.Sprintf("%s/calendar/v3/calendars/%s/events?singleEvents=true&orderBy=startTime&maxResults=100&timeMin=%s&timeMax=%s",
				m.calBase(), url.PathEscape(calID), url.QueryEscape(timeMin), url.QueryEscape(timeMax))
			if pageToken != "" {
				calURL += "&pageToken=" + url.QueryEscape(pageToken)
			}
			body, status, err := m.doGoogleGetWithRetry(ctx, accessToken, calURL, 4<<20)
			if err != nil {
				if firstErr == nil {
					if status > 0 {
						firstErr = fmt.Errorf("google_calendar_failed: status=%d", status)
					} else {
						firstErr = err
					}
				}
				break
			}
			var payload struct {
				NextPageToken string `json:"nextPageToken"`
				Items         []struct {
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
			if err := json.Unmarshal(body, &payload); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				break
			}
			calOK = true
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
				statusVal := it.Status
				if statusVal != "confirmed" && statusVal != "tentative" && statusVal != "cancelled" {
					statusVal = "confirmed"
				}
				title := strings.TrimSpace(it.Summary)
				if title == "" {
					title = "(未命名日程)"
				}
				uid := "gcal:" + it.ID
				if calID != "primary" {
					uid = "gcal:" + calID + ":" + it.ID
				}
				allEvents = append(allEvents, CalendarEvent{
					UID:         uid,
					Title:       title,
					Location:    strings.TrimSpace(it.Location),
					Description: strings.TrimSpace(it.Description),
					StartsAt:    startT,
					EndsAt:      endT,
					AllDay:      allDay,
					Status:      statusVal,
				})
			}
			pageToken = strings.TrimSpace(payload.NextPageToken)
			if pageToken == "" {
				break
			}
		}
		if calOK {
			succeeded++
		}
	}
	if succeeded == 0 && firstErr != nil {
		return nil, firstErr
	}
	return allEvents, nil
}
