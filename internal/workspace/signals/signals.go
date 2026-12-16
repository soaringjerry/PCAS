// Package signals validates companion inputs and selects the place for an arrival suggestion.
package signals

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

var validSignalKinds = map[string]bool{
	"location":      true,
	"calendar":      true,
	"screen":        true,
	"spend":         true,
	"mood":          true,
	"audio_session": true,
	"activity":      true,
}

func ValidKind(kind string) bool { return validSignalKinds[kind] }

func Prepare(in workspace.SignalInput, now time.Time) (workspace.SignalInput, time.Time, error) {
	if !validSignalKinds[in.Kind] {
		return in, time.Time{}, memory.ErrInvalid
	}
	if in.Payload == nil {
		in.Payload = map[string]any{}
	}
	occurred := now.UTC()
	if in.OccurredAt != nil && !in.OccurredAt.IsZero() {
		occurred = in.OccurredAt.UTC()
	}
	if in.EndedAt != nil && in.EndedAt.Before(occurred) {
		return in, time.Time{}, memory.ErrInvalid
	}

	return in, occurred, nil
}

// Coordinates reports whether the signal needs a geofence lookup.
func Coordinates(in workspace.SignalInput) (float64, float64, bool) {
	if in.Kind != "location" {
		return 0, 0, false
	}
	lat, okLat := floatFromAny(in.Payload["lat"])
	lng, okLng := floatFromAny(in.Payload["lng"])

	return lat, lng, okLat && okLng
}

func floatFromAny(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

// Arrival preserves an explicit place ID on the signal. The closest matching
// fence supplies the display name and suggestion even if its ID differs.
type Arrival struct {
	PlaceID string
	Matches []workspace.GeofenceEntry
	Closest *workspace.GeofenceEntry
}

func MatchArrival(placeID string, lat, lng float64, fences []workspace.GeofenceEntry) Arrival {
	a := Arrival{PlaceID: placeID, Matches: workspace.MatchGeofences(lat, lng, fences)}
	if len(a.Matches) > 0 {
		a.Closest = &a.Matches[0]
		if a.PlaceID == "" {
			a.PlaceID = a.Closest.EntityID
		}
	}
	return a
}

func NormalizeGeofence(in workspace.GeofenceInput) (workspace.GeofenceInput, error) {
	name := strings.TrimSpace(in.Name)
	if (in.EntityID == "" && name == "") || in.Lat < -90 || in.Lat > 90 || in.Lng < -180 || in.Lng > 180 {
		return in, memory.ErrInvalid
	}
	rad := in.RadiusM
	if rad <= 0 {
		rad = 150
	}
	if rad > 100000 {
		return in, memory.ErrInvalid
	}

	in.Name, in.RadiusM, in.Address = name, rad, strings.TrimSpace(in.Address)
	return in, nil
}

func ValidStatus(status string) bool {
	return status == "accepted" || status == "dismissed" || status == "active"
}

func PrepareSuggestion(in workspace.ProactiveSuggestion) (workspace.ProactiveSuggestion, *time.Time, error) {
	if in.Kind == "" || strings.TrimSpace(in.Title) == "" {
		return in, nil, memory.ErrInvalid
	}
	if in.Meta == nil {
		in.Meta = map[string]any{}
	}
	var exp *time.Time
	if in.ExpiresAt != "" {
		if t, err := time.Parse(time.RFC3339, in.ExpiresAt); err == nil {
			exp = &t
		}
	}

	return in, exp, nil
}

// CalendarConflicts excludes date-only deadlines unless a task also has a scheduled time.
func CalendarConflicts(events []workspace.CalendarEventView, tasks []workspace.Item) []workspace.CalendarConflict {
	timed := make([]workspace.ScheduleEntry, 0, len(tasks))
	for _, t := range tasks {
		at := t.Scheduled
		if at == "" {
			at = t.Due
		}
		if at == "" || (t.DueDateOnly != nil && *t.DueDateOnly && t.Scheduled == "") {
			continue
		}
		atCopy := at
		timed = append(timed, workspace.ScheduleEntry{
			ID:     t.ID,
			Title:  t.Title,
			Kind:   "task",
			At:     &atCopy,
			Source: workspace.ScheduleSource{Kind: "task", ItemID: t.ID},
		})
	}
	return workspace.DetectCalendarConflicts(events, timed)
}
