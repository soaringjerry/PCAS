package workspace

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
)

// SignalInput is a 0-LLM multimodal telemetry/event payload pushed by phone, desktop, or connectors.
type SignalInput struct {
	Kind       string         `json:"kind"` // location, calendar, screen, spend, mood, audio_session, activity
	OccurredAt *time.Time     `json:"occurredAt,omitempty"`
	EndedAt    *time.Time     `json:"endedAt,omitempty"`
	EntityID   string         `json:"entityId,omitempty"`
	PlaceID    string         `json:"placeId,omitempty"`
	ProjectID  string         `json:"projectId,omitempty"`
	Payload    map[string]any `json:"payload"`
}

// SignalRecord is a persisted row from memory_signals.
type SignalRecord struct {
	ID         string         `json:"id"`
	Kind       string         `json:"kind"`
	OccurredAt string         `json:"occurredAt"`
	EndedAt    string         `json:"endedAt,omitempty"`
	EntityID   string         `json:"entityId,omitempty"`
	PlaceID    string         `json:"placeId,omitempty"`
	PlaceName  string         `json:"placeName,omitempty"`
	ProjectID  string         `json:"projectId,omitempty"`
	Payload    map[string]any `json:"payload"`
	CreatedAt  string         `json:"createdAt"`
}

// SignalTimeline bundles recent 0-LLM signals and per-kind totals.
type SignalTimeline struct {
	Counts map[string]int `json:"counts"`
	Total  int            `json:"total"`
	Items  []SignalRecord `json:"items"`
}

// GeofenceEntry represents a canonical place entity with coordinates and radius.
type GeofenceEntry struct {
	EntityID string  `json:"entityId"`
	Name     string  `json:"name"`
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
	RadiusM  int     `json:"radiusM"`
	Address  string  `json:"address,omitempty"`
	Category string  `json:"category,omitempty"` // study, work, home, gym, other
}

// GeofenceInput creates or updates a geofenced place.
type GeofenceInput struct {
	EntityID string  `json:"entityId,omitempty"`
	Name     string  `json:"name"`
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
	RadiusM  int     `json:"radiusM"`
	Address  string  `json:"address,omitempty"`
}

// ProactiveSuggestion is a context-aware suggestion generated from location arrival,
// email assignment detection, or calendar conflicts.
type ProactiveSuggestion struct {
	ID        string         `json:"id"`
	Kind      string         `json:"kind"` // arrival, assignment, calendar_conflict, habit, routine
	Title     string         `json:"title"`
	Reason    string         `json:"reason"`
	PlaceID   string         `json:"placeId,omitempty"`
	PlaceName string         `json:"placeName,omitempty"`
	ProjectID string         `json:"projectId,omitempty"`
	TaskID    string         `json:"taskId,omitempty"`
	SourceID  string         `json:"sourceId,omitempty"`
	DedupeKey string         `json:"dedupeKey,omitempty"`
	Status    string         `json:"status"` // active, accepted, dismissed
	Meta      map[string]any `json:"meta,omitempty"`
	CreatedAt string         `json:"createdAt"`
	ExpiresAt string         `json:"expiresAt,omitempty"`
}

// SignalRecordResult returns the recorded signal plus any geofence matches and triggered suggestions.
type SignalRecordResult struct {
	Signal         SignalRecord          `json:"signal"`
	MatchedPlaces  []GeofenceEntry       `json:"matchedPlaces"`
	NewSuggestions []ProactiveSuggestion `json:"newSuggestions"`
}

// CalendarEventView is a structured external calendar event returned to UI & conflict detector.
type CalendarEventView struct {
	ID          string `json:"id"`
	ConnectorID string `json:"connectorId,omitempty"`
	UID         string `json:"uid"`
	Title       string `json:"title"`
	Location    string `json:"location,omitempty"`
	Description string `json:"description,omitempty"`
	StartsAt    string `json:"startsAt"`
	EndsAt      string `json:"endsAt"`
	AllDay      bool   `json:"allDay"`
	Status      string `json:"status"`
}

// CalendarConflict flags an overlap between two scheduled entries (external calendar <-> PCAS task/deadline or event <-> event).
type CalendarConflict struct {
	ID             string `json:"id"`
	LeftTitle      string `json:"leftTitle"`
	LeftKind       string `json:"leftKind"` // calendar, task, deadline
	LeftID         string `json:"leftId"`
	RightTitle     string `json:"rightTitle"`
	RightKind      string `json:"rightKind"`
	RightID        string `json:"rightId"`
	OverlapStart   string `json:"overlapStart"`
	OverlapEnd     string `json:"overlapEnd"`
	OverlapMinutes int    `json:"overlapMinutes"`
	Summary        string `json:"summary"`
}

// CalendarView bundles upcoming external calendar events and detected conflicts.
type CalendarView struct {
	From      string              `json:"from"`
	To        string              `json:"to"`
	Events    []CalendarEventView `json:"events"`
	Conflicts []CalendarConflict  `json:"conflicts"`
}

// Phase5Store defines the storage contract for Phase 5 signals, geofences, calendar events, and suggestions.
type Phase5Store interface {
	RecordSignal(context.Context, memory.Scope, SignalInput) (SignalRecordResult, error)
	ListSignals(context.Context, memory.Scope, string, int) (SignalTimeline, error)
	ListGeofences(context.Context, memory.Scope) ([]GeofenceEntry, error)
	UpsertGeofence(context.Context, memory.Scope, GeofenceInput) (GeofenceEntry, error)
	ListSuggestions(context.Context, memory.Scope, string) ([]ProactiveSuggestion, error)
	CreateSuggestion(context.Context, memory.Scope, ProactiveSuggestion) (ProactiveSuggestion, error)
	SetSuggestionStatus(context.Context, memory.Scope, string, string) (ProactiveSuggestion, error)
	UpsertCalendarEvents(context.Context, memory.Scope, string, []connectors.CalendarEvent) (int, error)
	ListCalendarView(context.Context, memory.Scope, time.Time, time.Time) (CalendarView, error)
}

// DistanceMeters computes the Haversine distance in meters between two WGS-84 coordinates.
func DistanceMeters(lat1, lng1, lat2, lng2 float64) float64 {
	const earthRadiusM = 6371000.0
	rad := func(deg float64) float64 { return deg * math.Pi / 180.0 }
	dLat := rad(lat2 - lat1)
	dLng := rad(lng2 - lng1)
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(rad(lat1))*math.Cos(rad(lat2))*math.Sin(dLng/2)*math.Sin(dLng/2)
	if a > 1.0 {
		a = 1.0
	} else if a < 0 {
		a = 0
	}
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return earthRadiusM * c
}

// MatchGeofences returns all geofences containing (lat, lng), ordered closest first.
func MatchGeofences(lat, lng float64, fences []GeofenceEntry) []GeofenceEntry {
	type hit struct {
		f    GeofenceEntry
		dist float64
	}
	var hits []hit
	for _, f := range fences {
		r := f.RadiusM
		if r <= 0 {
			r = 150
		}
		d := DistanceMeters(lat, lng, f.Lat, f.Lng)
		if d <= float64(r) {
			hits = append(hits, hit{f: f, dist: d})
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].dist < hits[j].dist })
	out := make([]GeofenceEntry, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.f)
	}
	return out
}

// BuildArrivalSuggestion generates a concise, high-signal Chinese suggestion when
// the user arrives at a geofenced place (e.g. Library -> study task with closest due date).
func BuildArrivalSuggestion(place GeofenceEntry, openTasks []Item, projects []Item, now time.Time) ProactiveSuggestion {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	lowerPlace := strings.ToLower(place.Name)
	isStudy := strings.Contains(lowerPlace, "图书馆") || strings.Contains(lowerPlace, "library") || strings.Contains(lowerPlace, "自习") || strings.Contains(lowerPlace, "教室") || strings.Contains(lowerPlace, "学校") || strings.Contains(lowerPlace, "campus")
	isWork := strings.Contains(lowerPlace, "公司") || strings.Contains(lowerPlace, "office") || strings.Contains(lowerPlace, "工作室") || strings.Contains(lowerPlace, "lab")

	// Rank open tasks: urgent or due soonest + matching study/work cues.
	type scoredTask struct {
		item  Item
		score int
		due   *time.Time
	}
	var ranked []scoredTask
	for _, it := range openTasks {
		if it.Kind != "task" || it.Status == "done" || it.Status == "cancelled" {
			continue
		}
		sc := 10
		if it.Urgent {
			sc += 25
		}
		if it.Status == "doing" {
			sc += 15
		}
		var duePtr *time.Time
		if it.Due != "" {
			if dt, err := time.Parse(time.RFC3339, it.Due); err == nil {
				duePtr = &dt
				days := dt.Sub(now).Hours() / 24.0
				if days <= 7 {
					sc += 35
				} else if days <= 14 {
					sc += 20
				}
			}
		}
		lt := strings.ToLower(it.Title + " " + it.Notes)
		if isStudy && (strings.Contains(lt, "作业") || strings.Contains(lt, "论文") || strings.Contains(lt, "复习") || strings.Contains(lt, "课") || strings.Contains(lt, "assignment") || strings.Contains(lt, "essay") || strings.Contains(lt, "study") || strings.Contains(lt, "exam")) {
			sc += 40
		}
		if isWork && (strings.Contains(lt, "项目") || strings.Contains(lt, "代码") || strings.Contains(lt, "会议") || strings.Contains(lt, "方案") || strings.Contains(lt, "pr") || strings.Contains(lt, "设计")) {
			sc += 30
		}
		ranked = append(ranked, scoredTask{item: it, score: sc, due: duePtr})
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		if ranked[i].due != nil && ranked[j].due != nil {
			return ranked[i].due.Before(*ranked[j].due)
		}
		return ranked[i].item.ID < ranked[j].item.ID
	})

	dedupe := fmt.Sprintf("arrival:%s:%s", place.EntityID, now.Format("2006-01-02"))
	exp := now.Add(6 * time.Hour).UTC().Format(time.RFC3339)

	if len(ranked) > 0 {
		best := ranked[0]
		dueHint := ""
		if best.due != nil {
			diffHours := best.due.Sub(now).Hours()
			if diffHours < 0 {
				dueHint = "（已逾期）"
			} else {
				days := int(math.Ceil(diffHours / 24.0))
				if days <= 1 {
					dueHint = "（今日截止）"
				} else if days <= 14 {
					dueHint = fmt.Sprintf("（距截止 %d 天）", days)
				}
			}
		}
		actionVerb := "推进"
		if isStudy {
			actionVerb = "专注学习"
		}
		title := fmt.Sprintf("已到达「%s」· 建议先%s《%s》%s", place.Name, actionVerb, best.item.Title, dueHint)
		reason := fmt.Sprintf("检测到你进入「%s」围栏，结合当前待办优先级与截止时间，优先推荐这项任务。", place.Name)
		if isStudy {
			reason = fmt.Sprintf("你刚到达「%s」，系统已从学习与近期截止待办中挑出最紧迫的一项，点一下即可进入工作区。", place.Name)
		}
		return ProactiveSuggestion{
			Kind:      "arrival",
			Title:     title,
			Reason:    reason,
			PlaceID:   place.EntityID,
			PlaceName: place.Name,
			ProjectID: best.item.ProjectID,
			TaskID:    best.item.ID,
			DedupeKey: dedupe,
			Status:    "active",
			Meta:      map[string]any{"placeName": place.Name, "taskTitle": best.item.Title, "isStudy": isStudy},
			ExpiresAt: exp,
		}
	}

	if len(projects) > 0 {
		p := projects[0]
		return ProactiveSuggestion{
			Kind:      "arrival",
			Title:     fmt.Sprintf("已到达「%s」· 继续推进工作室《%s》", place.Name, p.Title),
			Reason:    fmt.Sprintf("进入「%s」围栏，当前没有临期单项待办，可直达最近活跃的工作室。", place.Name),
			PlaceID:   place.EntityID,
			PlaceName: place.Name,
			ProjectID: p.ID,
			DedupeKey: dedupe,
			Status:    "active",
			Meta:      map[string]any{"placeName": place.Name, "projectTitle": p.Title},
			ExpiresAt: exp,
		}
	}

	return ProactiveSuggestion{
		Kind:      "arrival",
		Title:     fmt.Sprintf("已到达「%s」· 进入专注模式", place.Name),
		Reason:    fmt.Sprintf("已自动记录到达「%s」（0 Token 定位信号），随时可向秘书口述安排。", place.Name),
		PlaceID:   place.EntityID,
		PlaceName: place.Name,
		DedupeKey: dedupe,
		Status:    "active",
		Meta:      map[string]any{"placeName": place.Name},
		ExpiresAt: exp,
	}
}

// DetectCalendarConflicts compares external calendar events against each other and
// against timed PCAS schedule entries (tasks / deadlines) to flag exact overlaps.
func DetectCalendarConflicts(events []CalendarEventView, timedItems []ScheduleEntry) []CalendarConflict {
	type slot struct {
		id    string
		kind  string
		title string
		start time.Time
		end   time.Time
	}
	var slots []slot
	for _, ev := range events {
		if ev.Status == "cancelled" || ev.AllDay {
			continue
		}
		s, err1 := time.Parse(time.RFC3339, ev.StartsAt)
		e, err2 := time.Parse(time.RFC3339, ev.EndsAt)
		if err1 != nil || err2 != nil || !e.After(s) {
			continue
		}
		slots = append(slots, slot{id: ev.ID, kind: "calendar", title: ev.Title, start: s, end: e})
	}
	for _, entry := range timedItems {
		if entry.DateOnly || entry.At == nil || *entry.At == "" {
			continue
		}
		s, err := time.Parse(time.RFC3339, *entry.At)
		if err != nil {
			continue
		}
		kind := "deadline"
		if entry.Source.Kind == "task" || entry.Kind == "task" {
			kind = "task"
		}
		slots = append(slots, slot{id: entry.ID, kind: kind, title: entry.Title, start: s, end: s.Add(time.Hour)})
	}

	sort.Slice(slots, func(i, j int) bool {
		if !slots[i].start.Equal(slots[j].start) {
			return slots[i].start.Before(slots[j].start)
		}
		return slots[i].id < slots[j].id
	})

	conflicts := []CalendarConflict{}
	seen := map[string]bool{}
	for i := 0; i < len(slots); i++ {
		for j := i + 1; j < len(slots); j++ {
			if !slots[j].start.Before(slots[i].end) {
				break
			}
			// Only report conflicts involving at least one external calendar event.
			if slots[i].kind != "calendar" && slots[j].kind != "calendar" {
				continue
			}
			ovStart := slots[j].start
			ovEnd := slots[i].end
			if slots[j].end.Before(ovEnd) {
				ovEnd = slots[j].end
			}
			mins := int(ovEnd.Sub(ovStart).Minutes())
			if mins <= 0 {
				continue
			}
			cid := slots[i].id + "::" + slots[j].id
			if seen[cid] {
				continue
			}
			seen[cid] = true
			conflicts = append(conflicts, CalendarConflict{
				ID:             cid,
				LeftTitle:      slots[i].title,
				LeftKind:       slots[i].kind,
				LeftID:         slots[i].id,
				RightTitle:     slots[j].title,
				RightKind:      slots[j].kind,
				RightID:        slots[j].id,
				OverlapStart:   ovStart.UTC().Format(time.RFC3339),
				OverlapEnd:     ovEnd.UTC().Format(time.RFC3339),
				OverlapMinutes: mins,
				Summary:        fmt.Sprintf("《%s》与《%s》时间重叠 %d 分钟", slots[i].title, slots[j].title, mins),
			})
			if len(conflicts) >= 24 {
				return conflicts
			}
		}
	}
	return conflicts
}
