package connectors

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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
