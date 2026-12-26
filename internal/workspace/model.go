// Package workspace owns action state and presents memory-backed working views.
// It never becomes a second canonical store for facts or memory revisions.
package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// SelfNoteRef is a terminal reference. It has no graph endpoints.
type SelfNoteRef struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
}

var ErrNewerAction = errors.New("newer action")
var ErrChangedSince = errors.New("changed since action")
var ErrWorkStarted = errors.New("work started")
var ErrAlreadyUndone = errors.New("already undone")
var ErrExpired = errors.New("action expired")

var ErrBudget = errors.New("daily budget exceeded")

type SourceRef struct {
	ShortID   int64  `json:"shortId,omitempty"`
	ShortCode string `json:"shortCode,omitempty"`
	SourceID  string `json:"sourceId"`
	Version   int    `json:"version,omitempty"`
	Label     string `json:"label"`
	Excerpt   string `json:"excerpt,omitempty"`
	At        string `json:"at"`
}
type Revision struct {
	SourceID string `json:"sourceId,omitempty"`
	At       string `json:"at"`
	By       string `json:"by"`
	Summary  string `json:"summary"`
}
type Check struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Done bool   `json:"done"`
}
type Trigger struct {
	Offset      string `json:"offset,omitempty"`
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	Guard       string `json:"guard,omitempty"`
	NextAt      string `json:"nextAt,omitempty"`
	Active      bool   `json:"active"`
}
type Condition struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Description string     `json:"description"`
	DueAt       string     `json:"dueAt,omitempty"`
	Met         bool       `json:"met"`
	MetAt       string     `json:"metAt,omitempty"`
	MetBy       *SourceRef `json:"metBy,omitempty"`
}
type Wake struct {
	At           string `json:"at"`
	Reason       string `json:"reason"`
	ConditionID  string `json:"conditionId,omitempty"`
	SnoozedUntil string `json:"snoozedUntil,omitempty"`
}
type Owed struct {
	Who   string `json:"who"`
	Since string `json:"since"`
}

// Item is action-module data. Kind-specific input validation precedes writes;
// frequently queried fields have explicit SQL columns and constraints.
type Item struct {
	DueDateOnly        *bool            `json:"dueDateOnly,omitempty"`
	Creation           *ItemCreation    `json:"creation,omitempty"`
	EstimatedHours     *float64         `json:"estimatedHours"`
	StartDate          *string          `json:"startDate"`
	EffortReason       string           `json:"effortReason,omitempty"`
	EffortSource       string           `json:"effortSource,omitempty"`
	ProjectHandover    *ProjectHandover `json:"projectHandover,omitempty"`
	HasRetainedWriting bool             `json:"hasRetainedWriting,omitempty"`
	ID                 string           `json:"id"`
	Kind               string           `json:"itemKind"`
	Version            int              `json:"recordVersion"`
	Title              string           `json:"title"`
	Name               string           `json:"name"`
	Status             string           `json:"status"`
	Notes              string           `json:"notes,omitempty"`
	Body               string           `json:"body"`
	Goal               string           `json:"goal"`
	Progress           string           `json:"progress"`
	ProjectID          string           `json:"projectId,omitempty"`
	IdeaID             string           `json:"ideaId,omitempty"`
	Due                string           `json:"due,omitempty"`
	Scheduled          string           `json:"scheduled,omitempty"`
	WaitingFor         string           `json:"waitingFor,omitempty"`
	OwedTo             *Owed            `json:"owedTo,omitempty"`
	// Urgent marks a to-do the user said cannot wait; while it has no time it
	// leads the home timeline.
	Urgent        bool        `json:"urgent,omitempty"`
	DependsOn     []string    `json:"dependsOn"`
	Checklist     []Check     `json:"checklist"`
	Triggers      []Trigger   `json:"triggers"`
	Sources       []SourceRef `json:"sources"`
	History       []Revision  `json:"history"`
	Evolution     []Revision  `json:"evolution"`
	Conditions    []Condition `json:"conditions"`
	RemindersOn   bool        `json:"remindersOn"`
	ShelvedReason string      `json:"shelvedReason,omitempty"`
	Wake          *Wake       `json:"wake,omitempty"`
	NextSteps     []string    `json:"nextSteps"`
	CreatedAt     string      `json:"createdAt"`
	UpdatedAt     string      `json:"updatedAt"`
}

// OpenWork reports whether the item can move between the two kinds of work.
func (i Item) OpenWork() bool {
	switch i.Kind {
	case "task":
		return i.Status == "todo" || i.Status == "doing" || i.Status == "waiting"
	case "idea":
		return i.Status == "active" || i.Status == "shelved" || i.Status == "awakened"
	}
	return false
}

const StaleAfter = 14 * 24 * time.Hour

// IsStale uses elapsed days. The schedule owns dated and urgent tasks.
func (i Item) IsStale(now time.Time) bool {
	updated, err := time.Parse(time.RFC3339, i.UpdatedAt)
	if err != nil || now.Sub(updated) < StaleAfter || !i.OpenWork() || i.Status == "awakened" {
		return false
	}
	future := func(value string) bool {
		at, err := time.Parse(time.RFC3339, value)
		return err == nil && at.After(now)
	}
	if i.Kind == "task" && (i.Due != "" || future(i.Scheduled) || i.Urgent) {
		return false
	}
	if future(i.Due) || future(i.Scheduled) || i.Wake != nil && future(i.Wake.SnoozedUntil) {
		return false
	}
	if i.Kind == "idea" {
		for _, c := range i.Conditions {
			if c.Kind == "time" && !c.Met && future(c.DueAt) {
				return false
			}
		}
	}
	for _, t := range i.Triggers {
		if t.Active && future(t.NextAt) {
			return false
		}
	}
	return true
}

type Candidate struct {
	Reasons      []string  `json:"reasons,omitempty"`
	Reason       string    `json:"reason,omitempty"`
	ID           string    `json:"id"`
	Kind         string    `json:"kind"`
	Text         string    `json:"text"`
	MemoryKind   string    `json:"memoryKind,omitempty"`
	ProjectID    string    `json:"projectId,omitempty"`
	Due          string    `json:"due,omitempty"`
	Confidence   float64   `json:"confidence"`
	Source       SourceRef `json:"source"`
	State        string    `json:"state"`
	ResolvedInto string    `json:"resolvedInto,omitempty"`
	CreatedAt    string    `json:"createdAt"`
}
type MemoryVersion struct {
	At     string `json:"at"`
	By     string `json:"by"`
	Text   string `json:"text"`
	Reason string `json:"reason,omitempty"`
}
type MemoryMention struct {
	EntityID string `json:"entityId"`
	Name     string `json:"name"`
	Role     string `json:"role"`
}
type MemoryGroup struct {
	EntityID string `json:"entityId"`
	Name     string `json:"name"`
	Type     string `json:"type"`
}
type Memory struct {
	SensitivityScore   float64         `json:"sensitivityScore"`
	PrivacyDrawer      string          `json:"privacyDrawer"`
	PrivacyManual      bool            `json:"privacyManual"`
	Completed          bool            `json:"completed,omitempty"`
	AppliesTo          string          `json:"appliesTo,omitempty"`
	Trust              string          `json:"trust"`
	Retired            string          `json:"retired,omitempty"`
	RetiredBy          string          `json:"retiredBy,omitempty"`
	MergedFrom         int             `json:"mergedFrom,omitempty"`
	Category           string          `json:"category"`
	Durable            *bool           `json:"durable,omitempty"`
	Groups             []MemoryGroup   `json:"groups"`
	ContextDependent   bool            `json:"contextDependent,omitempty"`
	ExpressedAt        string          `json:"expressedAt,omitempty"`
	EventFrom          string          `json:"eventFrom,omitempty"`
	EventTo            string          `json:"eventTo,omitempty"`
	EventPrecision     string          `json:"eventPrecision,omitempty"`
	Mentions           []MemoryMention `json:"mentions"`
	HalfLifeDays       float64         `json:"halfLifeDays"`
	ReinforcementLimit float64         `json:"reinforcementLimit"`
	ShortID            int64           `json:"shortId,omitempty"`
	ShortCode          string          `json:"shortCode,omitempty"`
	ID                 string          `json:"id"`
	Version            int             `json:"recordVersion"`
	Kind               string          `json:"kind"`
	Text               string          `json:"text"`
	Epistemic          string          `json:"epistemic"`
	Confirmation       string          `json:"confirmation"`
	Acquisition        string          `json:"acquisition"`
	ProjectID          string          `json:"projectId,omitempty"`
	Sources            []SourceRef     `json:"sources"`
	Versions           []MemoryVersion `json:"versions"`
	VisibleTo          []string        `json:"visibleTo"`
	Exposure           float64         `json:"exposure"`
	LastUsedAt         string          `json:"lastUsedAt"`
	Pinned             bool            `json:"pinned"`
}

// MarshalJSON keeps absent mentions and groups empty, including for older values.
func (m Memory) MarshalJSON() ([]byte, error) {
	type wire Memory
	if m.Mentions == nil {
		m.Mentions = []MemoryMention{}
	}
	if m.Groups == nil {
		m.Groups = []MemoryGroup{}
	}
	if m.Category == "" {
		m.Category = "unknown"
	}
	if m.Trust == "" {
		m.Trust = "stated"
	}
	if m.ShortCode == "" && m.ShortID > 0 {
		m.ShortCode = memory.FormatPointer(memory.ClaimKind, m.ShortID)
	}
	m.ContextDependent = memory.ContextDependent(m.Text)
	return json.Marshal(wire(m))
}

type Agent struct {
	MemoryInitialized bool    `json:"memoryInitialized,omitempty"`
	Default           bool    `json:"default,omitempty"`
	Protocol          string  `json:"protocol,omitempty"`
	Available         bool    `json:"available"`
	InputPrice        float64 `json:"inputPrice"`
	OutputPrice       float64 `json:"outputPrice"`
	MaxOutput         int     `json:"maxOutput"`
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Channel           string  `json:"channel"`
	Note              string  `json:"note"`
	Enabled           bool    `json:"enabled"`
	IncludeInferred   bool    `json:"includeInferred"`
}
type Settings struct {
	AutoAccept    bool    `json:"autoAccept"`
	WakeIdeas     bool    `json:"wakeIdeas"`
	FollowUps     bool    `json:"followUps"`
	DailyReviewAt string  `json:"dailyReviewAt"`
	DailyBudget   float64 `json:"dailyBudget"`
	Timezone      string  `json:"timezone"`
	// City is where the owner usually is, for weather and "nearby" questions.
	City string `json:"city,omitempty"`
}

// Location is the time zone of the settings. A zone that cannot be loaded
// gives UTC.
func (s Settings) Location() *time.Location {
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

type Doc struct {
	Version   int    `json:"version"`
	BasedOn   *int   `json:"basedOn"`
	ID        string `json:"id"`
	ThingID   string `json:"thingId"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	By        string `json:"by"`
	RunID     string `json:"runId,omitempty"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}
type Adoption struct {
	ActionID string `json:"actionId,omitempty"`
	Auto     bool   `json:"auto,omitempty"`
	As       string `json:"as"`
	At       string `json:"at"`
	Edited   bool   `json:"edited"`
}

// DelegateHistoryTurns bounds both automatic and manual handoffs.
const DelegateHistoryTurns = 6

type Run struct {
	DocumentID               string               `json:"documentId,omitempty"`
	BaseVersion              int                  `json:"baseVersion,omitempty"`
	DocumentVersions         []RunDocumentVersion `json:"documentVersions"`
	ProjectHandoverWrittenAt *string              `json:"projectHandoverWrittenAt"`
	TargetHash               string               `json:"targetHash,omitempty"`
	CachePrefixBytes         int                  `json:"cachePrefixBytes,omitempty"`
	TaskContextBytes         int                  `json:"taskContextBytes,omitempty"`
	MemoryContextRange       *[2]int              `json:"memoryContextRange,omitempty"`
	MemoryTier               string               `json:"memoryTier,omitempty"`
	MemoryGroups             []string             `json:"memoryGroups,omitempty"`
	SmokeID                  string               `json:"smokeId,omitempty"`
	Outdated                 bool                 `json:"outdated,omitempty"`
	ID                       string               `json:"id"`
	ThingID                  string               `json:"thingId"`
	AgentID                  string               `json:"agentId"`
	Kind                     string               `json:"kind"`
	Prompt                   string               `json:"prompt"`
	Brief                    string               `json:"brief"`
	ContextMemoryIDs         []string             `json:"contextMemoryIds"`
	ContextVersions          []memory.Ref         `json:"contextVersions"`
	Status                   string               `json:"status"`
	Output                   string               `json:"output,omitempty"`
	// Searches are the web searches the agent made for this result.
	Searches      []string        `json:"searches,omitempty"`
	Error         string          `json:"error,omitempty"`
	ProviderError json.RawMessage `json:"providerError,omitempty"`
	Adopted       *Adoption       `json:"adopted,omitempty"`
	StaleContext  bool            `json:"staleContext"`
	Cost          float64         `json:"cost"`
	CreatedAt     string          `json:"createdAt"`
	FinishedAt    string          `json:"finishedAt,omitempty"`
}
type Origin struct {
	Label    string `json:"label"`
	RunID    string `json:"runId,omitempty"`
	MemoryID string `json:"memoryId,omitempty"`
}
type Sample struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Prompt    string `json:"prompt"`
	Response  string `json:"response"`
	Origin    Origin `json:"origin"`
	Version   int    `json:"version"`
	State     string `json:"state"`
	Epistemic string `json:"epistemic"`
	Stale     bool   `json:"stale"`
	CreatedAt string `json:"createdAt"`
}

// Source is one entry in the library's list of where material came from. A
// single entry is one stored original, opened by ID; any other entry stands
// for many originals, read through SourceItems with ID as the key.
type Source struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Single     bool   `json:"single"`
	Status     string `json:"status"`
	Note       string `json:"note"`
	ItemCount  int    `json:"itemCount"`
	LastSyncAt string `json:"lastSyncAt,omitempty"`
}
type SourceItem struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Excerpt string `json:"excerpt"`
	Role    string `json:"role,omitempty"`
	At      string `json:"at"`
}
type SourceItems struct {
	Items []SourceItem `json:"items"`
	Next  string       `json:"next"`
}

// ChannelSourceQuery filters synced originals belonging to one ingestion channel.
type ChannelSourceQuery struct {
	Connector string
	Account   string
	Q         string
	Status    string // "", "done", "processing", "failed", "extracted"
	Cursor    string
	Limit     int
}

// ChannelSourceItem is one synced source item with extraction & memory observability.
type ChannelSourceItem struct {
	ID              string   `json:"id"`
	Version         int      `json:"version"`
	Connector       string   `json:"connector"`
	ExternalID      string   `json:"externalId"`
	Title           string   `json:"title"`
	Excerpt         string   `json:"excerpt"`
	From            string   `json:"from,omitempty"`
	To              string   `json:"to,omitempty"`
	Account         string   `json:"account,omitempty"`
	ConversationKey string   `json:"conversationKey,omitempty"`
	Attachments     []string `json:"attachments,omitempty"`
	Gaps            []string `json:"gaps,omitempty"`
	ExpressedAt     string   `json:"expressedAt"`
	RecordedAt      string   `json:"recordedAt"`
	JobState        string   `json:"jobState"`
	JobError        string   `json:"jobError,omitempty"`
	MemoryCount     int      `json:"memoryCount"`
	DerivedCount    int      `json:"derivedCount"`
}

// ChannelSourcePage holds paginated channel items plus channel-wide health counters.
type ChannelSourcePage struct {
	Total           int                 `json:"total"`
	ExtractedCount  int                 `json:"extractedCount"`
	ProcessingCount int                 `json:"processingCount"`
	FailedCount     int                 `json:"failedCount"`
	Items           []ChannelSourceItem `json:"items"`
	Next            string              `json:"next,omitempty"`
}
type Job struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Trigger   string `json:"trigger"`
	Status    string `json:"status"`
	Detail    string `json:"detail"`
	Recovery  string `json:"recovery,omitempty"`
	RecordID  string `json:"recordId,omitempty"`
	ErrorCode string `json:"errorCode,omitempty"`
	CreatedAt string `json:"createdAt"`
	NextRunAt string `json:"nextRunAt,omitempty"`
}

// Activity is one line of "what the background did", already in the user's words.
type Activity struct {
	ID     string `json:"id"`
	At     string `json:"at"`
	Text   string `json:"text"`
	To     string `json:"to,omitempty"`
	Failed bool   `json:"failed,omitempty"`
	// What one line stands for when it reports several things done at once
	// (the dates the background stopped showing); each can be taken back.
	Items []ActivityItem `json:"items,omitempty"`
}

type ActivityItem struct {
	Text     string `json:"text"`
	Note     string `json:"note,omitempty"`
	ActionID string `json:"actionId"`
}
type Organize struct {
	Done    int `json:"done"`
	Total   int `json:"total"`
	Version int `json:"version"`
}
type BudgetBreakdown struct {
	Total           float64 `json:"total"`
	Settled         float64 `json:"settled"`
	Held            float64 `json:"held"`
	APISettled      float64 `json:"apiSettled"`
	SubscriptionEst float64 `json:"subscriptionEst"`
	CacheSavings    float64 `json:"cacheSavings"`
}
type State struct {
	Organize         Organize            `json:"organize"`
	MemoryTotal      int                 `json:"memoryTotal"`
	Notices          []Notice            `json:"notices"`
	BudgetUsage      float64             `json:"budgetUsage"`
	BudgetBreakdown  *BudgetBreakdown    `json:"budgetBreakdown,omitempty"`
	Version          int                 `json:"version"`
	Revision         int64               `json:"revision"`
	SnapshotRevision int64               `json:"-"`
	MemoryRevision   int64               `json:"memoryRevision"`
	Settings         Settings            `json:"settings"`
	Tasks            []Item              `json:"tasks"`
	Ideas            []Item              `json:"ideas"`
	Projects         []Item              `json:"projects"`
	Memories         []Memory            `json:"memories"`
	Candidates       []Candidate         `json:"candidates"`
	Agents           []Agent             `json:"agents"`
	Docs             []Doc               `json:"docs"`
	Runs             []Run               `json:"runs"`
	Samples          []Sample            `json:"samples"`
	Sources          []Source            `json:"sources"`
	Jobs             []Job               `json:"jobs"`
	Activity         []Activity          `json:"activity"`
	ExcludedMemories map[string][]string `json:"excludedMemories"`
}

// Commands are validated on the server; callers never submit an entire state.
type Command struct {
	Drawer               string `json:"drawer,omitempty"`
	ExpectedClaimVersion int    `json:"expectedClaimVersion,omitempty"`
	ExpectedItemVersion  int    `json:"expectedItemVersion,omitempty"`

	DocumentID       string          `json:"documentId,omitempty"`
	BaseVersion      int             `json:"baseVersion,omitempty"`
	DeskTurnIDs      []string        `json:"deskTurnIds,omitempty"`
	IncludeSources   bool            `json:"includeSources,omitempty"`
	RequestID        string          `json:"requestId"`
	ExpectedRevision int64           `json:"expectedRevision"`
	Type             string          `json:"type"`
	ID               string          `json:"id,omitempty"`
	IDs              []string        `json:"ids,omitempty"`
	Text             string          `json:"text,omitempty"`
	Title            string          `json:"title,omitempty"`
	Name             string          `json:"name,omitempty"`
	Note             string          `json:"note,omitempty"`
	Kind             string          `json:"kind,omitempty"`
	MemoryKind       string          `json:"memoryKind,omitempty"`
	ProjectID        string          `json:"projectId,omitempty"`
	Due              string          `json:"due,omitempty"`
	Status           string          `json:"status,omitempty"`
	State            string          `json:"state,omitempty"`
	Reason           string          `json:"reason,omitempty"`
	Summary          string          `json:"summary,omitempty"`
	TaskID           string          `json:"taskId,omitempty"`
	IdeaID           string          `json:"ideaId,omitempty"`
	ThingID          string          `json:"thingId,omitempty"`
	MemoryID         string          `json:"memoryId,omitempty"`
	ItemID           string          `json:"itemId,omitempty"`
	TriggerID        string          `json:"triggerId,omitempty"`
	ConditionID      string          `json:"conditionId,omitempty"`
	TargetID         string          `json:"targetId,omitempty"`
	Condition        string          `json:"condition,omitempty"`
	Description      string          `json:"description,omitempty"`
	Days             int             `json:"days,omitempty"`
	AgentIDs         []string        `json:"agentIds,omitempty"`
	AgentID          string          `json:"agentId,omitempty"`
	Prompt           string          `json:"prompt,omitempty"`
	Output           string          `json:"output,omitempty"`
	As               string          `json:"as,omitempty"`
	Patch            json.RawMessage `json:"patch,omitempty"`
	Doc              *Doc            `json:"doc,omitempty"`
}
type API interface {
	Snapshot(context.Context, memory.Scope) (State, error)
	Execute(context.Context, memory.Scope, Command) (State, error)
	Export(context.Context, memory.Scope, bool, bool) ([]byte, error)
}

// MemoryQuery combines list filters; cursors keep a stable insertion boundary.
type MemoryQuery struct {
	Drawer    string
	Trust     string
	RetiredBy string
	Retired   bool
	Group     string
	Category  string
	Q         string
	Entity    string
	Nature    string
	From      string
	To        string
	Project   string
	Epistemic string
	Agent     string
	Cursor    string
	Limit     int
}
type MemoryPage struct {
	Items []Memory `json:"items"`
	Next  string   `json:"next"`
	Total int      `json:"total"`
}
type MemoryFacet struct {
	EntityID string `json:"entityId"`
	Name     string `json:"name"`
	Count    int    `json:"count"`
}
type MemoryGroupFacet struct {
	EntityID string `json:"entityId"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Count    int    `json:"count"`
}
type MemoryFacets struct {
	Groups []MemoryGroupFacet `json:"groups"`
	People []MemoryFacet      `json:"people"`
	Places []MemoryFacet      `json:"places"`
}

// ContentHash identifies an item's business content. Provenance, history, and
// audit fields do not change it, so a write of those fields alone does not
// make an earlier reading of the item out of date.
func ContentHash(item Item) string {
	item.Version = 0
	item.Sources = nil
	item.History = nil
	item.Evolution = nil
	item.CreatedAt = ""
	item.UpdatedAt = ""
	item.HasRetainedWriting = false
	data, _ := json.Marshal(item)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// ValidTitle reports whether a title is not empty and has at most 200 characters.
func ValidTitle(title string) bool {
	return strings.TrimSpace(title) != "" && utf8.RuneCountInString(title) <= 200
}

// NewItem makes a project, task, or idea with the initial values of its kind.
// The first history entries name the user. A caller that creates the item for
// the user changes them.
func NewItem(kind, title string) Item {
	at := time.Now().UTC().Format(time.RFC3339Nano)
	status := "active"
	if kind == "task" {
		status = "todo"
	}
	return Item{ID: string(memory.NewID()), Kind: kind, Version: 1, Title: title, Name: title, Status: status, DependsOn: []string{}, Checklist: []Check{}, Triggers: []Trigger{}, Sources: []SourceRef{}, History: []Revision{{At: at, By: "user", Summary: "创建"}}, Evolution: []Revision{{At: at, By: "user", Summary: "提出"}}, Conditions: []Condition{}, RemindersOn: true, NextSteps: []string{}, CreatedAt: at, UpdatedAt: at}
}

// DeadlineClose is how a remembered date is closed: done, dropped, or turned
// into a task. An empty value means it was met.
func DeadlineClose(as string) (string, bool) {
	switch as {
	case "":
		return "done", true
	case "done", "dropped", "task":
		return as, true
	}
	return as, false
}

// ReauthorizeTitle is the title of an item whose content the reader may no
// longer see; it reaches the model and the owner in its place.
const ReauthorizeTitle = "事项内容需要重新授权或核验"

// UnclassifiedScope is the scope of a requirement that is not classified yet.
const UnclassifiedScope = "适用范围待归类"

// ExpiredNote is added to the time note of a date that passed without being closed.
const ExpiredNote = "已过期，不知是否完成"
