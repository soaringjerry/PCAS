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
	"sort"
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

const maxRRULEInstances = 250

type parsedVEvent struct {
	props        map[string]icsProp
	exdates      []icsProp
	recurrenceID *time.Time
}

// ParseICS decodes an RFC 5545 iCalendar document into structured CalendarEvents
// (including RRULE recurrence expansion and EXDATE exclusions) and canonical connector Records.
func ParseICS(data []byte, fallbackZone string) ([]CalendarEvent, Batch, error) {
	now := time.Now().UTC()
	return ParseICSInWindow(data, fallbackZone, now.AddDate(0, 0, -30), now.AddDate(0, 0, 180))
}

// ParseICSInWindow decodes an RFC 5545 iCalendar document, expanding recurring VEVENTs
// within [windowStart, windowEnd] (while keeping explicit finite COUNT/UNTIL events bounded).
func ParseICSInWindow(data []byte, fallbackZone string, windowStart, windowEnd time.Time) ([]CalendarEvent, Batch, error) {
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
	var cur *parsedVEvent
	var rawEvents []*parsedVEvent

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
			cur = &parsedVEvent{props: map[string]icsProp{}}
			continue
		}
		if upper == "END:VEVENT" && inEvent {
			inEvent = false
			subDepth = 0
			if cur != nil {
				rawEvents = append(rawEvents, cur)
			}
			cur = nil
			continue
		}
		if !inEvent || cur == nil {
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
		prop := icsProp{params: params, value: val}
		if name == "EXDATE" {
			cur.exdates = append(cur.exdates, prop)
			continue
		}
		cur.props[name] = prop
	}
	if err := scanner.Err(); err != nil {
		return nil, batch, err
	}

	// Collect RECURRENCE-ID overrides so master RRULE series skip overridden instances.
	overrides := map[string]map[int64]bool{}
	for _, ve := range rawEvents {
		uid := strings.TrimSpace(ve.props["UID"].value)
		if recProp, ok := ve.props["RECURRENCE-ID"]; ok && uid != "" {
			if rt, _, rok := parseICSTime(recProp, loc); rok {
				tCopy := rt.UTC()
				ve.recurrenceID = &tCopy
				if overrides[uid] == nil {
					overrides[uid] = map[int64]bool{}
				}
				overrides[uid][tCopy.Unix()] = true
			}
		}
	}

	for _, ve := range rawEvents {
		expanded := buildICSEvents(ve, loc, windowStart, windowEnd, overrides)
		for _, ev := range expanded {
			events = append(events, ev)
			batch.Records = append(batch.Records, icsEventToRecord(ev, loc))
		}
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

func buildICSEvents(ve *parsedVEvent, fallbackLoc *time.Location, windowStart, windowEnd time.Time, overrides map[string]map[int64]bool) []CalendarEvent {
	props := ve.props
	startProp, ok := props["DTSTART"]
	if !ok {
		return nil
	}
	startsAt, allDay, ok := parseICSTime(startProp, fallbackLoc)
	if !ok {
		return nil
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
	duration := endsAt.Sub(startsAt)

	title := strings.TrimSpace(props["SUMMARY"].value)
	if title == "" {
		title = "(未命名日程)"
	}
	uid := strings.TrimSpace(props["UID"].value)
	if uid == "" {
		sum := sha256.Sum256([]byte(title + "|" + startsAt.UTC().Format(time.RFC3339)))
		uid = hex.EncodeToString(sum[:12])
	}
	if ve.recurrenceID != nil {
		uid = uid + "#" + ve.recurrenceID.UTC().Format("20060102T150405Z")
	}
	status := strings.ToLower(strings.TrimSpace(props["STATUS"].value))
	switch status {
	case "cancelled", "tentative", "confirmed":
	default:
		status = "confirmed"
	}

	base := CalendarEvent{
		UID:         uid,
		Title:       title,
		Location:    strings.TrimSpace(props["LOCATION"].value),
		Description: strings.TrimSpace(props["DESCRIPTION"].value),
		StartsAt:    startsAt.UTC(),
		EndsAt:      endsAt.UTC(),
		AllDay:      allDay,
		Status:      status,
	}

	rruleProp, hasRRule := props["RRULE"]
	if !hasRRule || strings.TrimSpace(rruleProp.value) == "" || ve.recurrenceID != nil {
		return []CalendarEvent{base}
	}

	exSet := parseExdates(ve.exdates, fallbackLoc)
	if ov := overrides[uid]; len(ov) > 0 {
		for ts := range ov {
			exSet[ts] = true
		}
	}

	starts := expandRRULE(rruleProp.value, startsAt, allDay, fallbackLoc, windowStart, windowEnd, exSet)
	if len(starts) == 0 {
		// Always fall back to base event if RRULE had no valid occurrences in window and wasn't excluded.
		if exSet[startsAt.UTC().Unix()] {
			return nil
		}
		return []CalendarEvent{base}
	}

	out := make([]CalendarEvent, 0, len(starts))
	for _, st := range starts {
		ev := base
		ev.StartsAt = st.UTC()
		ev.EndsAt = st.Add(duration).UTC()
		ev.UID = uid + "#" + ev.StartsAt.Format("20060102T150405Z")
		out = append(out, ev)
	}
	return out
}

func parseExdates(props []icsProp, fallbackLoc *time.Location) map[int64]bool {
	out := map[int64]bool{}
	for _, p := range props {
		for _, tok := range strings.Split(p.value, ",") {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			if t, _, ok := parseICSTime(icsProp{params: p.params, value: tok}, fallbackLoc); ok {
				out[t.UTC().Unix()] = true
			}
		}
	}
	return out
}

type icsByDay struct {
	weekday time.Weekday
	nth     int // 0 = every matching weekday, >0 = Nth from start, <0 = Nth from end
}

func parseICSWeekday(s string) (icsByDay, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) < 2 {
		return icsByDay{}, false
	}
	code := s[len(s)-2:]
	prefix := s[:len(s)-2]
	nth := 0
	if prefix != "" {
		n, err := strconv.Atoi(prefix)
		if err != nil || n < -5 || n > 5 || n == 0 {
			return icsByDay{}, false
		}
		nth = n
	}
	var wd time.Weekday
	switch code {
	case "SU":
		wd = time.Sunday
	case "MO":
		wd = time.Monday
	case "TU":
		wd = time.Tuesday
	case "WE":
		wd = time.Wednesday
	case "TH":
		wd = time.Thursday
	case "FR":
		wd = time.Friday
	case "SA":
		wd = time.Saturday
	default:
		return icsByDay{}, false
	}
	return icsByDay{weekday: wd, nth: nth}, true
}

func expandRRULE(raw string, dtStart time.Time, allDay bool, fallbackLoc *time.Location, windowStart, windowEnd time.Time, exSet map[int64]bool) []time.Time {
	kv := map[string]string{}
	for _, part := range strings.Split(raw, ";") {
		if k, v, ok := strings.Cut(strings.TrimSpace(part), "="); ok {
			kv[strings.ToUpper(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	freq := strings.ToUpper(kv["FREQ"])
	if freq != "DAILY" && freq != "WEEKLY" && freq != "MONTHLY" && freq != "YEARLY" {
		return nil
	}
	interval := 1
	if iv, err := strconv.Atoi(kv["INTERVAL"]); err == nil && iv > 0 && iv <= 1000 {
		interval = iv
	}
	count := 0
	if c, err := strconv.Atoi(kv["COUNT"]); err == nil && c > 0 {
		count = c
		if count > maxRRULEInstances {
			count = maxRRULEInstances
		}
	}
	var until time.Time
	if u := kv["UNTIL"]; u != "" {
		if parsed, isDateOnly, ok := parseICSTime(icsProp{value: u}, fallbackLoc); ok {
			if isDateOnly {
				until = parsed.Add(24*time.Hour - time.Second).UTC()
			} else {
				until = parsed.UTC()
			}
		}
	}

	var byDays []icsByDay
	if bd := kv["BYDAY"]; bd != "" {
		for _, tok := range strings.Split(bd, ",") {
			if parsed, ok := parseICSWeekday(tok); ok {
				byDays = append(byDays, parsed)
			}
		}
	}
	var byMonthDays []int
	if bmd := kv["BYMONTHDAY"]; bmd != "" {
		for _, tok := range strings.Split(bmd, ",") {
			if d, err := strconv.Atoi(strings.TrimSpace(tok)); err == nil && d >= -31 && d <= 31 && d != 0 {
				byMonthDays = append(byMonthDays, d)
			}
		}
	}

	loc := dtStart.Location()
	if loc == nil {
		loc = time.UTC
	}
	// Effective horizon: if finite COUNT or UNTIL, honor them up to windowEnd (or dtStart + 1 year if in future/test).
	effStart := windowStart
	effEnd := windowEnd
	if count > 0 || !until.IsZero() {
		// Allow historical or far-future finite series (e.g. unit tests or semester timetables) to emit cleanly.
		effStart = dtStart.Add(-time.Second)
		if !until.IsZero() && until.After(effEnd) {
			maxSpan := dtStart.AddDate(2, 0, 0)
			if until.Before(maxSpan) {
				effEnd = until
			} else {
				effEnd = maxSpan
			}
		} else if count > 0 {
			far := dtStart.AddDate(5, 0, 0)
			if far.After(effEnd) {
				effEnd = far
			}
		}
	} else {
		if dtStart.After(effEnd) {
			effStart = dtStart
			effEnd = dtStart.AddDate(0, 6, 0)
		}
	}
	if !until.IsZero() && until.Before(effEnd) {
		effEnd = until
	}

	hr, mn, sc := dtStart.Hour(), dtStart.Minute(), dtStart.Second()
	if allDay {
		hr, mn, sc = 0, 0, 0
	}
	makeLocal := func(y int, m time.Month, d int) time.Time {
		return time.Date(y, m, d, hr, mn, sc, 0, loc)
	}

	var out []time.Time
	totalEmitted := 0 // counts all series instances (for COUNT) even if before effStart
	addCandidate := func(cand time.Time) (stop bool) {
		if cand.Before(dtStart) {
			return false
		}
		if !until.IsZero() && cand.UTC().After(until) {
			return true
		}
		if cand.After(effEnd) {
			return true
		}
		totalEmitted++
		if !cand.Before(effStart) && !exSet[cand.UTC().Unix()] {
			out = append(out, cand)
		}
		if count > 0 && totalEmitted >= count {
			return true
		}
		if len(out) >= maxRRULEInstances {
			return true
		}
		return false
	}

	const maxSteps = 5000
	switch freq {
	case "DAILY":
		cur := dtStart
		// Fast-forward unbounded series to near effStart.
		if count == 0 && cur.Before(effStart) {
			daysDiff := int(effStart.Sub(cur).Hours() / 24)
			steps := daysDiff / interval
			if steps > 1 {
				cur = makeLocal(cur.Year(), cur.Month(), cur.Day()+(steps-1)*interval)
			}
		}
		for step := 0; step < maxSteps; step++ {
			if addCandidate(cur) {
				break
			}
			cur = makeLocal(cur.Year(), cur.Month(), cur.Day()+interval)
		}

	case "WEEKLY":
		if len(byDays) == 0 {
			byDays = []icsByDay{{weekday: dtStart.Weekday()}}
		}
		// Anchor to Sunday of dtStart's week in local time.
		weekStart := makeLocal(dtStart.Year(), dtStart.Month(), dtStart.Day()-int(dtStart.Weekday()))
		if count == 0 && weekStart.Before(effStart.AddDate(0, 0, -7)) {
			weeksDiff := int(effStart.Sub(weekStart).Hours() / (24 * 7))
			steps := weeksDiff / interval
			if steps > 1 {
				weekStart = makeLocal(weekStart.Year(), weekStart.Month(), weekStart.Day()+(steps-1)*interval*7)
			}
		}
		// Sort target weekdays within a week for chronological order.
		weekdays := make([]int, 0, len(byDays))
		seenWD := map[time.Weekday]bool{}
		for _, bd := range byDays {
			if !seenWD[bd.weekday] {
				seenWD[bd.weekday] = true
				weekdays = append(weekdays, int(bd.weekday))
			}
		}
		sort.Ints(weekdays)

		for step := 0; step < maxSteps; step++ {
			stopped := false
			for _, wd := range weekdays {
				cand := makeLocal(weekStart.Year(), weekStart.Month(), weekStart.Day()+wd)
				if addCandidate(cand) {
					stopped = true
					break
				}
			}
			if stopped || weekStart.After(effEnd) {
				break
			}
			weekStart = makeLocal(weekStart.Year(), weekStart.Month(), weekStart.Day()+interval*7)
		}

	case "MONTHLY":
		y, m := dtStart.Year(), dtStart.Month()
		if count == 0 && dtStart.Before(effStart) {
			monthsDiff := (effStart.Year()-y)*12 + int(effStart.Month()-m)
			steps := monthsDiff / interval
			if steps > 1 {
				totalM := (y*12 + int(m-1)) + (steps-1)*interval
				y, m = totalM/12, time.Month(totalM%12+1)
			}
		}
		for step := 0; step < maxSteps; step++ {
			monthStart := time.Date(y, m, 1, 0, 0, 0, 0, loc)
			if monthStart.After(effEnd) {
				break
			}
			daysInMonth := time.Date(y, m+1, 0, 0, 0, 0, 0, loc).Day()
			var cands []time.Time
			if len(byDays) > 0 {
				for _, bd := range byDays {
					var matches []int
					for day := 1; day <= daysInMonth; day++ {
						if time.Date(y, m, day, 0, 0, 0, 0, loc).Weekday() == bd.weekday {
							matches = append(matches, day)
						}
					}
					if bd.nth == 0 {
						for _, d := range matches {
							cands = append(cands, makeLocal(y, m, d))
						}
					} else if bd.nth > 0 && bd.nth <= len(matches) {
						cands = append(cands, makeLocal(y, m, matches[bd.nth-1]))
					} else if bd.nth < 0 && -bd.nth <= len(matches) {
						cands = append(cands, makeLocal(y, m, matches[len(matches)+bd.nth]))
					}
				}
				sort.Slice(cands, func(i, j int) bool { return cands[i].Before(cands[j]) })
			} else if len(byMonthDays) > 0 {
				for _, d := range byMonthDays {
					actual := d
					if actual < 0 {
						actual = daysInMonth + 1 + actual
					}
					if actual >= 1 && actual <= daysInMonth {
						cands = append(cands, makeLocal(y, m, actual))
					}
				}
				sort.Slice(cands, func(i, j int) bool { return cands[i].Before(cands[j]) })
			} else {
				if dtStart.Day() <= daysInMonth {
					cands = append(cands, makeLocal(y, m, dtStart.Day()))
				}
			}
			stopped := false
			for _, cand := range cands {
				if addCandidate(cand) {
					stopped = true
					break
				}
			}
			if stopped {
				break
			}
			totalM := (y*12 + int(m-1)) + interval
			y, m = totalM/12, time.Month(totalM%12+1)
		}

	case "YEARLY":
		y := dtStart.Year()
		if count == 0 && y < effStart.Year() {
			steps := (effStart.Year() - y) / interval
			if steps > 1 {
				y += (steps - 1) * interval
			}
		}
		for step := 0; step < 500; step++ {
			cand := makeLocal(y, dtStart.Month(), dtStart.Day())
			if cand.Month() == dtStart.Month() && cand.Day() == dtStart.Day() {
				if addCandidate(cand) {
					break
				}
			}
			y += interval
			if time.Date(y, 1, 1, 0, 0, 0, 0, loc).After(effEnd) {
				break
			}
		}
	}
	return out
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
	tz := strings.TrimSpace(l.Timezone)
	if tz == "" {
		tz = "UTC"
	}
	events, _, err := ParseICS(data, tz)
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
