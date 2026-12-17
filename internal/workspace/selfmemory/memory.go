// Package selfmemory describes the assistant's private memories and state.
package selfmemory

import (
	"context"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
)

const (
	OriginOwner      = "owner"
	OriginExternal   = "external"
	OriginSystemSelf = "system_self"
)

func SourceOrigin(connector string) string {
	switch connector {
	case "x", "curiosity", "web", "rss":
		return OriginExternal
	}
	return OriginOwner
}

func ClaimOrigin(supports []string) string {
	if len(supports) == 0 {
		return OriginOwner
	}
	for _, origin := range supports {
		if origin != OriginExternal {
			return OriginOwner
		}
	}
	return OriginExternal
}

type SelfKind string

const (
	SharedExperience SelfKind = "shared_experience"
	FeedbackTaste    SelfKind = "feedback_taste"
	IndependentView  SelfKind = "independent_view"
	DreamJournal     SelfKind = "dream_journal"
	CuriosityNote    SelfKind = "curiosity_note"
)

func (k SelfKind) Valid() bool {
	switch k {
	case SharedExperience, FeedbackTaste, IndependentView, DreamJournal, CuriosityNote:
		return true
	}
	return false
}

type SelfMemory struct {
	ID                 memory.ID   `json:"id"`
	Version            int         `json:"version"`
	Kind               SelfKind    `json:"kind"`
	Text               string      `json:"text"`
	DraftExcerpt       string      `json:"draftExcerpt,omitempty"`
	OwnerRevision      string      `json:"ownerRevision,omitempty"`
	Lesson             string      `json:"lesson,omitempty"`
	SourceURL          string      `json:"sourceUrl,omitempty"`
	SourceTitle        string      `json:"sourceTitle,omitempty"`
	Sanitized          bool        `json:"sanitized"`
	WorldlineProjectID memory.ID   `json:"worldlineProjectId,omitempty"`
	EntityIDs          []memory.ID `json:"entityIds,omitempty"`
	CreatedAt          time.Time   `json:"createdAt"`
	UpdatedAt          time.Time   `json:"updatedAt"`
}

func (m SelfMemory) Valid() bool {
	if !m.Kind.Valid() || strings.TrimSpace(m.Text) == "" || (m.WorldlineProjectID != "" && !m.WorldlineProjectID.Valid()) {
		return false
	}
	for _, id := range m.EntityIDs {
		if !id.Valid() {
			return false
		}
	}
	return true
}

type Query struct {
	Text                string
	Kind                SelfKind
	EntityID, ProjectID memory.ID
	Since               *time.Time
	Embedding           memory.Embedding
	Limit               int
}

func (q Query) Valid() bool {
	if q.Kind != "" && !q.Kind.Valid() || q.EntityID != "" && !q.EntityID.Valid() || q.ProjectID != "" && !q.ProjectID.Valid() || q.Limit < 0 || q.Limit > 500 {
		return false
	}
	if len(q.Embedding.Values) == 0 {
		return true
	}
	positive := false
	for _, v := range q.Embedding.Values {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return false
		}
		positive = positive || v != 0
	}
	return positive && q.Embedding.Model != ""
}

type SelfSettings struct {
	MoodTailEnabled      bool              `json:"moodTailEnabled"`
	DreamEnabled         bool              `json:"dreamEnabled"`
	DreamHour            int               `json:"dreamHour"`
	CuriosityEnabled     bool              `json:"curiosityEnabled"`
	CuriosityDailyBudget float64           `json:"curiosityDailyBudget"`
	CuriosityMaxRuns     int               `json:"curiosityMaxRuns"`
	ActiveSkinID         string            `json:"activeSkinId"`
	WorldlineSkins       map[string]string `json:"worldlineSkins"`
}

func DefaultSettings() SelfSettings {
	return SelfSettings{DreamEnabled: true, DreamHour: 3, CuriosityDailyBudget: 0.05, CuriosityMaxRuns: 2, ActiveSkinID: "default-minimal", WorldlineSkins: map[string]string{}}
}
func (s SelfSettings) Valid() bool {
	return s.DreamHour >= 0 && s.DreamHour <= 23 && s.CuriosityMaxRuns >= 0 && s.CuriosityMaxRuns <= 10 && s.CuriosityDailyBudget >= 0 && s.CuriosityDailyBudget <= 2 && strings.TrimSpace(s.ActiveSkinID) != "" && utf8.RuneCountInString(s.ActiveSkinID) <= 80
}

type ResetResult struct {
	Withdrawn       int64 `json:"withdrawn"`
	RestoredVersion int   `json:"restoredVersion"`
}

func ValidReset(mode string, since *time.Time) bool {
	return mode == "all" || mode == "since" && since != nil && !since.IsZero()
}

type API interface {
	CreateSelfMemory(context.Context, memory.Scope, SelfMemory) (SelfMemory, error)
	SearchSelfMemories(context.Context, memory.Scope, Query) ([]SelfMemory, error)
	GetStateCard(context.Context, memory.Scope) (StateCard, error)
	UpsertStateCard(context.Context, memory.Scope, StateCard) (StateCard, error)
	GetSelfSettings(context.Context, memory.Scope) (SelfSettings, error)
	UpsertSelfSettings(context.Context, memory.Scope, SelfSettings) (SelfSettings, error)
	ResetSelfMemory(context.Context, memory.Scope, string, *time.Time) (ResetResult, error)
}
