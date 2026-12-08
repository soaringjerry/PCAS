package connectors

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// CalendarEvent is a structured VEVENT parsed from an RFC 5545 iCalendar feed or file.
type CalendarEvent struct {
	UID         string    `json:"uid"`
	Title       string    `json:"title"`
	Location    string    `json:"location,omitempty"`
	Description string    `json:"description,omitempty"`
	StartsAt    time.Time `json:"startsAt"`
	EndsAt      time.Time `json:"endsAt"`
	AllDay      bool      `json:"allDay"`
	Status      string    `json:"status"` // confirmed, tentative, cancelled
}

// ParseICS decodes an RFC 5545 iCalendar document into structured CalendarEvents
// and canonical connector Records (for optional source archival).
func ParseICS(data []byte, fallbackZone string) ([]CalendarEvent, Batch, error) {
	loc := time.UTC
	if fallbackZone != "" {
		if l, err := time.LoadLocation(fallbackZone); err == nil {
			loc = l
		}
	}

	// RFC 5545 line unfolding: CRLF/LF followed by single space or tab continues previous line.
	unfolded := unfoldICS(data)
	events := []CalendarEvent{}
	batch := Batch{Records: []Record{}, Gaps: []string{}}

	inEvent := false
	subDepth := 0
	var cur map[string]icsProp
	scanner := bufio.NewScanner(strings.NewReader(unfolded))
	scanner.Buffer(make([]byte, 0, 64*1024), 2<<20)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		upper := strings.ToUpper(line)
		if upper == "BEGIN:VEVENT" {
			inEvent = true
			subDepth = 0
			cur = map[string]icsProp{}
			continue
		}
		if upper == "END:VEVENT" && inEvent {
			inEvent = false
			subDepth = 0
			if ev, ok := buildICSEvent(cur, loc); ok {
				events = append(events, ev)
				batch.Records = append(batch.Records, icsEventToRecord(ev, loc))
			}
			cur = nil
			continue
		}
		if !inEvent {
			continue
		}
		if strings.HasPrefix(upper, "BEGIN:") {
			subDepth++
			continue
		}
		if strings.HasPrefix(upper, "END:") {
			if subDepth > 0 {
				subDepth--
			}
			continue
		}
		if subDepth > 0 {
			continue
		}
		name, params, val, ok := parseICSLine(line)
		if !ok {
			continue
		}
		cur[name] = icsProp{params: params, value: val}
	}
	if err := scanner.Err(); err != nil {
		return nil, batch, err
	}
	return events, batch, nil
}

type icsProp struct {
	params map[string]string
	value  string
}

func unfoldICS(data []byte) string {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\n ", "")
	s = strings.ReplaceAll(s, "\n\t", "")
	return s
}

func parseICSLine(line string) (string, map[string]string, string, bool) {
	colon := -1
	inQuote := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '"':
			inQuote = !inQuote
		case ':':
			if !inQuote {
				colon = i
			}
		}
		if colon >= 0 {
			break
		}
	}
	if colon <= 0 {
		return "", nil, "", false
	}
	head := line[:colon]
	val := unescapeICS(line[colon+1:])
	parts := splitICSParams(head)
	name := strings.ToUpper(strings.TrimSpace(parts[0]))
	params := map[string]string{}
	for _, p := range parts[1:] {
		if eq := strings.IndexByte(p, '='); eq > 0 {
			params[strings.ToUpper(strings.TrimSpace(p[:eq]))] = strings.Trim(strings.TrimSpace(p[eq+1:]), `"`)
		}
	}
	return name, params, val, true
}

func splitICSParams(head string) []string {
	var parts []string
	start := 0
	inQuote := false
	for i := 0; i < len(head); i++ {
		switch head[i] {
		case '"':
			inQuote = !inQuote
		case ';':
			if !inQuote {
				parts = append(parts, head[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, head[start:])
	return parts
}

func unescapeICS(s string) string {
	r := strings.NewReplacer(`\n`, "\n", `\N`, "\n", `\,`, ",", `\;`, ";", `\\`, `\`)
	return r.Replace(s)
}

func buildICSEvent(props map[string]icsProp, fallbackLoc *time.Location) (CalendarEvent, bool) {
	startProp, ok := props["DTSTART"]
	if !ok {
		return CalendarEvent{}, false
	}
	startsAt, allDay, ok := parseICSTime(startProp, fallbackLoc)
	if !ok {
		return CalendarEvent{}, false
	}
	var endsAt time.Time
	if endProp, ok := props["DTEND"]; ok {
		if parsed, _, ok := parseICSTime(endProp, fallbackLoc); ok {
			endsAt = parsed
		}
	}
	if endsAt.IsZero() {
		if durProp, ok := props["DURATION"]; ok {
			if d, ok := parseICSDuration(durProp.value); ok {
				endsAt = startsAt.Add(d)
			}
		}
	}
	if endsAt.IsZero() || endsAt.Before(startsAt) {
		if allDay {
			endsAt = startsAt.Add(24 * time.Hour)
		} else {
			endsAt = startsAt.Add(time.Hour)
		}
	}

	title := strings.TrimSpace(props["SUMMARY"].value)
	if title == "" {
		title = "(未命名日程)"
	}
	uid := strings.TrimSpace(props["UID"].value)
	if uid == "" {
		sum := sha256.Sum256([]byte(title + "|" + startsAt.UTC().Format(time.RFC3339)))
		uid = hex.EncodeToString(sum[:12])
	}
	status := strings.ToLower(strings.TrimSpace(props["STATUS"].value))
	switch status {
	case "cancelled", "tentative", "confirmed":
	default:
		status = "confirmed"
	}

	return CalendarEvent{
		UID:         uid,
		Title:       title,
		Location:    strings.TrimSpace(props["LOCATION"].value),
		Description: strings.TrimSpace(props["DESCRIPTION"].value),
		StartsAt:    startsAt.UTC(),
		EndsAt:      endsAt.UTC(),
		AllDay:      allDay,
		Status:      status,
	}, true
}

var windowsTZMap = map[string]string{
	"CHINA STANDARD TIME":        "Asia/Shanghai",
	"TAIPEI STANDARD TIME":       "Asia/Taipei",
	"SINGAPORE STANDARD TIME":    "Asia/Singapore",
	"TOKYO STANDARD TIME":        "Asia/Tokyo",
	"KOREA STANDARD TIME":        "Asia/Seoul",
	"AUS EASTERN STANDARD TIME":  "Australia/Sydney",
	"E. AUSTRALIA STANDARD TIME": "Australia/Brisbane",
	"W. AUSTRALIA STANDARD TIME": "Australia/Perth",
	"EASTERN STANDARD TIME":      "America/New_York",
	"CENTRAL STANDARD TIME":      "America/Chicago",
	"MOUNTAIN STANDARD TIME":     "America/Denver",
	"PACIFIC STANDARD TIME":      "America/Los_Angeles",
	"GMT STANDARD TIME":          "Europe/London",
	"W. EUROPE STANDARD TIME":    "Europe/Berlin",
	"ROMANCE STANDARD TIME":      "Europe/Paris",
	"UTC":                        "UTC",
}

func loadICSTimezone(tzid string, fallback *time.Location) *time.Location {
	if tzid == "" {
		return fallback
	}
	if loaded, err := time.LoadLocation(tzid); err == nil {
		return loaded
	}
	if mapped, ok := windowsTZMap[strings.ToUpper(strings.TrimSpace(tzid))]; ok {
		if loaded, err := time.LoadLocation(mapped); err == nil {
			return loaded
		}
	}
	return fallback
}

func parseICSTime(p icsProp, fallbackLoc *time.Location) (time.Time, bool, bool) {
	v := strings.TrimSpace(p.value)
	if v == "" {
		return time.Time{}, false, false
	}
	loc := loadICSTimezone(p.params["TZID"], fallbackLoc)
	if strings.EqualFold(p.params["VALUE"], "DATE") || (len(v) == 8 && !strings.Contains(v, "T")) {
		if len(v) < 8 {
			return time.Time{}, false, false
		}
		t, err := time.ParseInLocation("20060102", v[:8], loc)
		if err != nil {
			return time.Time{}, false, false
		}
		return t, true, true
	}
	if strings.HasSuffix(v, "Z") {
		t, err := time.Parse("20060102T150405Z", v)
		if err != nil {
			return time.Time{}, false, false
		}
		return t, false, true
	}
	t, err := time.ParseInLocation("20060102T150405", v, loc)
	if err != nil {
		return time.Time{}, false, false
	}
	return t, false, true
}

func parseICSDuration(s string) (time.Duration, bool) {
	s = strings.TrimSpace(strings.ToUpper(s))
	if !strings.HasPrefix(s, "P") && !strings.HasPrefix(s, "+P") {
		return 0, false
	}
	s = strings.TrimPrefix(strings.TrimPrefix(s, "+"), "P")
	var total time.Duration
	inTime := false
	num := ""
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == 'T' {
			inTime = true
			continue
		}
		if ch >= '0' && ch <= '9' {
			num += string(ch)
			continue
		}
		n, err := strconv.Atoi(num)
		if err != nil {
			return 0, false
		}
		num = ""
		switch ch {
		case 'W':
			total += time.Duration(n) * 7 * 24 * time.Hour
		case 'D':
			total += time.Duration(n) * 24 * time.Hour
		case 'H':
			if inTime {
				total += time.Duration(n) * time.Hour
			}
		case 'M':
			if inTime {
				total += time.Duration(n) * time.Minute
			}
		case 'S':
			if inTime {
				total += time.Duration(n) * time.Second
			}
		}
	}
	return total, total > 0
}

func icsEventToRecord(ev CalendarEvent, loc *time.Location) Record {
	if loc == nil {
		loc = time.UTC
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "日历日程：%s\n", ev.Title)
	if ev.AllDay {
		fmt.Fprintf(&b, "日期：%s（全天）\n", ev.StartsAt.In(loc).Format("2006-01-02"))
	} else {
		fmt.Fprintf(&b, "时间：%s 至 %s\n", ev.StartsAt.Format(time.RFC3339), ev.EndsAt.Format(time.RFC3339))
	}
	if ev.Location != "" {
		fmt.Fprintf(&b, "地点：%s\n", ev.Location)
	}
	if ev.Status == "cancelled" {
		fmt.Fprintf(&b, "状态：已取消\n")
	}
	if ev.Description != "" {
		fmt.Fprintf(&b, "说明：%s\n", ev.Description)
	}
	t := ev.StartsAt
	return Record{
		ID:          "ics:" + ev.UID,
		Title:       ev.Title,
		Text:        strings.TrimSpace(b.String()),
		MediaType:   "text/calendar",
		ExpressedAt: &t,
		Role:        "calendar",
	}
}

// syncICS fetches an HTTP/HTTPS iCalendar subscription feed and commits parsed events.
func syncICS(ctx context.Context, store SyncStore, l Lease) error {
	rawURL := l.Connection.URL
	if strings.HasPrefix(strings.ToLower(rawURL), "webcal://") {
		rawURL = "https://" + rawURL[len("webcal://"):]
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return memory.ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/calendar, text/plain;q=0.8")
	if l.ETag != "" {
		req.Header.Set("If-None-Match", l.ETag)
	}
	if l.Connection.TokenEnv != "" {
		token := os.Getenv(l.Connection.TokenEnv)
		if token == "" {
			return memory.ErrForbidden
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := safeHTTPClient(30 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return store.Finish(ctx, l, Batch{}, l.ETag, nil)
	}
	if resp.StatusCode != http.StatusOK {
		return memory.ErrUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, readBytes+1))
	if err != nil || len(data) > readBytes {
		return memory.ErrInvalid
	}
	events, _, err := ParseICS(data, "UTC")
	if err != nil {
		return memory.ErrInvalid
	}
	if calStore, ok := store.(CalendarSyncStore); ok {
		if err := calStore.UpsertCalendarEvents(ctx, l, events); err != nil {
			return err
		}
	}
	// External calendar events are stored at 0-LLM cost in calendar_events + memory_signals;
	// avoid flooding LLM extraction with routine calendar entries.
	return store.Finish(ctx, l, Batch{Records: []Record{}, Gaps: []string{}}, resp.Header.Get("ETag"), nil)
}

// CalendarSyncStore is an optional SyncStore extension for writing structured calendar events.
type CalendarSyncStore interface {
	UpsertCalendarEvents(ctx context.Context, l Lease, events []CalendarEvent) error
}
