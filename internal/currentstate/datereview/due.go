package datereview

import (
	"slices"
	"strings"
	"time"
)

// Open is a row of an open date of a current memory, with the classes that
// a review already judged for this memory version.
type Open struct {
	Claim   string
	Version int
	Kind    string
	At      *time.Time
	// Clock is the hour of a recurring arrangement.
	Clock string
	// HasSameTitle is true when another open deadline of a different memory
	// shares the same normalized title.
	HasSameTitle bool
	Judged       []string
	Entry        Entry
}

// Due is a date to review.
type Due struct {
	Claim   string
	Version int
	Class   string
	Entry   Entry
}

// Class is what a review judges of a date: "unclear" for one never pinned
// down, "habit" for a fixed arrangement with no hour, "past" for a dated row
// over for PastAfter. ok is false for a date that is a time to show.
func Class(kind string, at *time.Time, clock string, now time.Time) (class string, ok bool) {
	switch kind {
	case "unclear":
		return "unclear", true
	case "recurring":
		return "habit", clock == ""
	case "deadline", "appointment":
		return "past", at != nil && at.Before(now.Add(-PastAfter))
	}
	return "", false
}

// Pick is one date per memory to review, in the rows' order: the memory's
// first row that a review judges and has not judged in its class for this
// memory version. Future dated rows that share a normalized title with another
// open memory are picked under class "duplicate" so repeated reminders (such as
// multiple subscription notices) are deduplicated before expiry.
func Pick(rows []Open, now time.Time) []Due {
	titleClaims := map[string]map[string]bool{}
	for _, r := range rows {
		title := strings.ToLower(strings.TrimSpace(r.Entry.Title))
		if title == "" {
			continue
		}
		if titleClaims[title] == nil {
			titleClaims[title] = map[string]bool{}
		}
		titleClaims[title][r.Claim] = true
	}
	out := []Due{}
	seen := map[string]bool{}
	for _, r := range rows {
		if seen[r.Claim] {
			continue
		}
		class, ok := Class(r.Kind, r.At, r.Clock, now)
		if !ok && (r.Kind == "deadline" || r.Kind == "appointment") {
			title := strings.ToLower(strings.TrimSpace(r.Entry.Title))
			if r.HasSameTitle || (title != "" && len(titleClaims[title]) >= 2) {
				class, ok = "duplicate", true
			}
		}
		if !ok || slices.Contains(r.Judged, class) {
			continue
		}
		seen[r.Claim] = true
		out = append(out, Due{Claim: r.Claim, Version: r.Version, Class: class, Entry: r.Entry})
	}
	return out
}
