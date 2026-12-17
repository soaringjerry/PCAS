package versioning

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// The same allowlist controls both candidate generation and manual resolution.
// History, provenance, identity and computed planning fields stay server-owned.
func fields(i *workspace.Item) map[string]any {
	return map[string]any{
		"title": &i.Title, "status": &i.Status, "due": &i.Due, "scheduled": &i.Scheduled, "projectId": &i.ProjectID,
		"urgent": &i.Urgent, "estimatedHours": &i.EstimatedHours, "notes": &i.Notes, "body": &i.Body,
		"goal": &i.Goal, "progress": &i.Progress, "waitingFor": &i.WaitingFor, "owedTo": &i.OwedTo,
		"remindersOn": &i.RemindersOn, "dependsOn": &i.DependsOn, "dueDateOnly": &i.DueDateOnly,
	}
}

func encoded(v any) string {
	if p, ok := v.(*string); ok {
		return *p
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func equalField(key string, a, b any) bool {
	if key == "due" || key == "scheduled" {
		x, e := time.Parse(time.RFC3339, encoded(a))
		y, f := time.Parse(time.RFC3339, encoded(b))
		if e == nil && f == nil {
			return x.Equal(y)
		}
	}
	return reflect.DeepEqual(a, b)
}

func checks(i workspace.Item) map[string]*workspace.Check {
	out := map[string]*workspace.Check{}
	for _, c := range i.Checklist {
		out[c.ID] = &c
	}
	return out
}

func MergeWorkItem3Way(base, current, incoming workspace.Item) (workspace.Item, []FieldConflict) {
	out := current
	var conflicts []FieldConflict
	b, c, i, dst := fields(&base), fields(&current), fields(&incoming), fields(&out)
	var keys []string
	for k := range b {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if equalField(k, b[k], i[k]) || equalField(k, c[k], i[k]) {
			continue
		}
		if equalField(k, b[k], c[k]) {
			reflect.ValueOf(dst[k]).Elem().Set(reflect.ValueOf(i[k]).Elem())
			if k == "estimatedHours" {
				out.EffortReason, out.EffortSource = incoming.EffortReason, incoming.EffortSource
			}
			continue
		}
		f := FieldConflict{k, encoded(b[k]), encoded(c[k]), encoded(i[k])}
		switch k {
		case "notes", "body", "goal", "progress":
			r := MergeText3Way(f.BaseText, f.CurrentText, f.IncomingText)
			*dst[k].(*string) = r.MergedText
			if !r.HasConflicts {
				continue
			}
			// Each candidate includes all uncontested edits, even within this field.
			f.IncomingText = MergeText3Way(f.BaseText, f.IncomingText, f.CurrentText).MergedText
			f.CurrentText = r.MergedText
		}
		conflicts = append(conflicts, f)
	}
	if out.Kind == "project" {
		out.Name = out.Title
	}
	bc, cc, ic := checks(base), checks(current), checks(incoming)
	seen := map[string]bool{}
	out.Checklist = nil
	for _, list := range [][]workspace.Check{current.Checklist, incoming.Checklist} {
		for _, entry := range list {
			id := entry.ID
			if seen[id] {
				continue
			}
			seen[id] = true
			x, y, z := bc[id], cc[id], ic[id]
			chosen := y
			if reflect.DeepEqual(x, y) {
				chosen = z
			} else if !reflect.DeepEqual(x, z) && !reflect.DeepEqual(y, z) {
				conflicts = append(conflicts, FieldConflict{"checklist." + id, encoded(x), encoded(y), encoded(z)})
			}
			if chosen != nil {
				out.Checklist = append(out.Checklist, *chosen)
			}
		}
	}
	if out.Checklist == nil && current.Checklist != nil {
		out.Checklist = []workspace.Check{}
	}
	return out, conflicts
}

// ResolveItem changes only the disputed field. A later edit to that field
// requires a fresh review, while other changes survive resolution.
func ResolveItem(item *workspace.Item, f ConflictRecord, choice, custom string) error {
	text := f.IncomingCandidate.Text
	if choice == "custom" {
		text = custom
	}
	if id, ok := strings.CutPrefix(f.FieldPath, "checklist."); ok {
		old := checks(*item)[id]
		if encoded(old) != f.CurrentCandidate.Text {
			return memory.ErrConflict
		}
		var next *workspace.Check
		if json.Unmarshal([]byte(text), &next) != nil || next != nil && (next.ID != id || strings.TrimSpace(next.Text) == "") {
			return memory.ErrInvalid
		}
		n := slices.IndexFunc(item.Checklist, func(c workspace.Check) bool { return c.ID == id })
		switch {
		case next == nil && n >= 0:
			item.Checklist = slices.Delete(item.Checklist, n, n+1)
		case next != nil && n >= 0:
			item.Checklist[n] = *next
		case next != nil:
			item.Checklist = append(item.Checklist, *next)
		}
		return nil
	}
	target, ok := fields(item)[f.FieldPath]
	if !ok {
		return memory.ErrInvalid
	}
	if encoded(target) != f.CurrentCandidate.Text {
		return memory.ErrConflict
	}
	if s, ok := target.(*string); ok {
		*s = text
	} else if json.Unmarshal([]byte(text), target) != nil {
		return memory.ErrInvalid
	}
	if item.Kind == "project" {
		item.Name = item.Title
	}
	if f.FieldPath == "estimatedHours" {
		item.EffortSource = "user"
		item.EffortReason = "用户设定"
	}
	return nil
}
