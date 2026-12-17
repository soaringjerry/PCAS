package versioning

import (
	"encoding/json"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/itemcommand"
)

// A record edit can both apply independent changes and leave a conflict.
type RecordEdit struct {
	Text     string
	Write    bool
	Conflict *FieldConflict
}

// MergeRecordField compares only the editable field. Later classification,
// retirement and other changes remain on the live revision.
func MergeRecordField(base, head VersionEntry, incoming string) (RecordEdit, error) {
	var a, b map[string]json.RawMessage
	var edit RecordEdit
	var field string
	switch head.ObjectKind {
	case Entity:
		field = "entityType"
		if !workspace.ValidEntityKind(incoming) {
			return edit, memory.ErrInvalid
		}
	case Claim:
		field = "value"
		if itemcommand.RequireText(incoming) != nil {
			return edit, memory.ErrInvalid
		}
	default:
		return edit, memory.ErrInvalid
	}
	if base.Version == head.Version {
		return RecordEdit{Text: incoming, Write: true}, nil
	}
	f := FieldConflict{FieldPath: field, IncomingText: incoming}
	if json.Unmarshal(base.Snapshot, &a) != nil || json.Unmarshal(head.Snapshot, &b) != nil ||
		json.Unmarshal(a[field], &f.BaseText) != nil || json.Unmarshal(b[field], &f.CurrentText) != nil {
		return edit, memory.ErrConflict
	}
	current := f.CurrentText
	if head.ObjectKind == Claim {
		result := MergeText3Way(f.BaseText, current, incoming)
		edit.Text = result.MergedText
		if result.HasConflicts {
			f.IncomingText = MergeText3Way(f.BaseText, incoming, current).MergedText
			f.CurrentText = result.MergedText
			edit.Conflict = &f
		}
	} else {
		edit.Text = current
		if f.BaseText == current {
			edit.Text = incoming
		} else if incoming != current && incoming != f.BaseText {
			edit.Conflict = &f
		}
	}
	edit.Write = edit.Text != current
	return edit, nil
}
