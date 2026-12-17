package versioning

import (
	"encoding/json"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/itemcommand"
)

// ResolveSnapshot accepts editable content only. Identity, provenance and
// revision numbers always come from the live snapshot.
func ResolveSnapshot(head VersionEntry, c ConflictRecord, choice, custom string) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(head.Snapshot, &fields); err != nil {
		return nil, err
	}
	text := c.IncomingCandidate.Text
	if choice == "custom" {
		text = custom
	}
	field := c.FieldPath
	switch head.ObjectKind {
	case GlobalHandover:
		if RenderSnapshot(GlobalHandover, head.Snapshot) != c.CurrentCandidate.Text {
			return nil, memory.ErrConflict
		}
		if field != "body" {
			return nil, memory.ErrInvalid
		}
	case ProjectHandover:
		if field != "body" {
			return nil, memory.ErrInvalid
		}
		body, err := resolveProject(fields[field], c, choice, text)
		if err != nil {
			return nil, err
		}
		fields[field] = body
		return json.Marshal(fields)
	case Entity:
		if field != "name" && field != "entityType" || field == "entityType" && !workspace.ValidEntityKind(text) || text == "" {
			return nil, memory.ErrInvalid
		}
	case Claim:
		if field != "value" && field != "predicate" || itemcommand.RequireText(text) != nil {
			return nil, memory.ErrInvalid
		}
	default:
		return nil, memory.ErrInvalid
	}
	var current string
	if json.Unmarshal(fields[field], &current) != nil || current != c.CurrentCandidate.Text {
		return nil, memory.ErrConflict
	}
	fields[field], _ = json.Marshal(text)
	return json.Marshal(fields)
}
