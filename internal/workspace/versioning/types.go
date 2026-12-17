// Package versioning compares snapshots and reconciles edits without storage.
package versioning

import (
	"context"
	"encoding/json"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type ObjectKind string

const (
	GlobalHandover  ObjectKind = "global_handover"
	ProjectHandover ObjectKind = "project_handover"
	WorkItem        ObjectKind = "work_item"
	Entity          ObjectKind = "entity"
	Claim           ObjectKind = "claim"
	SelfState       ObjectKind = "self_state"
)

func (k ObjectKind) Valid() bool {
	switch k {
	case GlobalHandover, ProjectHandover, WorkItem, Entity, Claim, SelfState:
		return true
	}
	return false
}

type VersionMeta struct {
	Actor           string `json:"actor"`
	Reason          string `json:"reason"`
	TriggerSourceID string `json:"triggerSourceId,omitempty"`
	TriggerTurnID   string `json:"triggerTurnId,omitempty"`
	TriggerQuote    string `json:"triggerQuote,omitempty"`
}

type VersionEntry struct {
	VersionMeta
	ObjectKind    ObjectKind      `json:"objectKind"`
	ObjectID      string          `json:"objectId"`
	Version       int             `json:"version"`
	ParentVersion *int            `json:"parentVersion"`
	Snapshot      json.RawMessage `json:"snapshot,omitempty"`
	CreatedAt     time.Time       `json:"createdAt"`
	Added         int             `json:"added"`
	Deleted       int             `json:"deleted"`
	Changed       int             `json:"changed"`
}

type DiffChange = workspace.ParagraphChange
type FieldConflict struct {
	FieldPath    string `json:"fieldPath"`
	BaseText     string `json:"baseText"`
	CurrentText  string `json:"currentText"`
	IncomingText string `json:"incomingText"`
}

type ConflictCandidate struct {
	Project *workspace.ProjectHandover `json:"project,omitempty"`
	VersionMeta
	Text string `json:"text"`
}

type ConflictRecord struct {
	ID                string            `json:"id"`
	ObjectKind        ObjectKind        `json:"objectKind"`
	ObjectID          string            `json:"objectId"`
	BaseVersion       int               `json:"baseVersion"`
	CurrentVersion    int               `json:"currentVersion"`
	FieldPath         string            `json:"fieldPath"`
	BaseText          string            `json:"baseText"`
	CurrentCandidate  ConflictCandidate `json:"currentCandidate"`
	IncomingCandidate ConflictCandidate `json:"incomingCandidate"`
	State             string            `json:"state"`
	ResolvedVersion   *int              `json:"resolvedVersion"`
	CreatedAt         time.Time         `json:"createdAt"`
	ResolvedAt        *time.Time        `json:"resolvedAt"`
}

type MergeResult struct {
	MergedText   string
	HasConflicts bool
	Conflicts    []FieldConflict
}

type API interface {
	ListVersions(context.Context, memory.Scope, ObjectKind, string, int) ([]VersionEntry, error)
	CompareVersions(context.Context, memory.Scope, ObjectKind, string, int, int) ([]DiffChange, error)
	RestoreVersion(context.Context, memory.Scope, ObjectKind, string, int, string) (VersionEntry, error)
	ListConflicts(context.Context, memory.Scope, ObjectKind, string, string) ([]ConflictRecord, error)
	ResolveConflict(context.Context, memory.Scope, string, string, string) (ConflictRecord, error)
}
