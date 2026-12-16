// Package persona derives descriptive, evidence-backed observations from a
// caller-supplied snapshot. The analysis functions are independent of storage and model calls.
package persona

import (
	"cmp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
)

type EntityTag struct{ ID, Name, Kind string }

type ObservationRecord struct {
	Ref                          memory.Ref
	Connector, SubKind, Modality string
	SignalTier, SpeakerRole      string
	Category, Nature             string
	Polarity                     Polarity
	Pinned                       bool // Only explicitly pinned rules bypass the recurrence filter.
	Title, Text, AuthorOrPeer    string
	ownerAccount                 string // Synced X account, never evidence of post authorship.
	Entities                     []EntityTag
	At                           time.Time
	ConversationID               string
	ConversationTurns            int
	EmbeddingModel               string
	Vector                       []float32
}

type WorkItemSignal struct {
	ID, Title, Kind, Status, ProjectID string
	CreatedAt, UpdatedAt               time.Time
	CompletedAt, DueAt                 *time.Time
}

type ActionStats struct {
	TotalActions, UndoCount, LateNightActions int
	RecentUndoExamples                        []string
}

type LocationStaySignal struct {
	PlaceName, Category string
	StartAt             time.Time
	DurationMinutes     int
}

type Dataset struct {
	Omitted                        int
	Now                            time.Time
	Timezone, ActiveEmbeddingModel string
	Records                        []ObservationRecord
	WorkItems                      []WorkItemSignal
	ActionStats                    ActionStats
	LocationStays                  []LocationStaySignal
	PreviousSummary                string
}

func location(zone string) *time.Location {
	if zone != "" && zone != "Local" {
		if loc, err := time.LoadLocation(zone); err == nil {
			return loc
		}
	}
	return time.UTC
}

func modality(s string) string {
	return cmp.Or(strings.ToLower(strings.TrimSpace(s)), "text")
}

func channel(r *ObservationRecord) string {
	switch r.Connector {
	case "x":
		return "x"
	case "gmail", "mail", "email", "imap", "email_imap", "email-import", "gmail-attachment":
		return "mail"
	case "desk", "telegram", "wechat", "chat", "archive-records", "archive", "capture", "yufolo-im", "desk-incomplete":
		return "chat"
	}
	switch r.SubKind {
	case "chat", "mail":
		return r.SubKind
	}
	return r.Connector
}

func clip(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

func excerpt(r *ObservationRecord, n int) string {
	if r.Connector != "x" {
		return clip(cmp.Or(strings.TrimSpace(r.Text), strings.TrimSpace(r.Title)), n)
	}
	body := observationText(r)
	author := r.AuthorOrPeer
	if r.ownerAccount == "" {
		author = cmp.Or(xBylineAuthor(r), author)
	}
	if author != "" {
		body = author + ": " + body
	}
	return clip(body, n)
}

func ratio(a, b int) float64 {
	if b <= 0 {
		return 0
	}
	return float64(a) / float64(b)
}

func day(t time.Time) int {
	if t.IsZero() {
		return 0
	}
	y, m, d := t.Date()
	return y*10000 + int(m)*100 + d
}

func late(t time.Time) bool { return !t.IsZero() && (t.Hour() >= 23 || t.Hour() < 5) }

func compareRef(a, b memory.Ref) int {
	return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Version, b.Version))
}

func bounded(s string, n int) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= n
}
