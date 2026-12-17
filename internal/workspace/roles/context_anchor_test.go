package roles

import (
	"slices"
	"strings"
	"testing"
)

func TestContextAnchorSeparatesStandingRulesAndPersonaFromLiveSignals(t *testing.T) {
	a := ContextAnchor{
		Pin:        SituationPin{IdentitySummary: "owner-summary", FocusPin: "active-focus"},
		CustomName: "custom-role", Rules: []string{"second-rule", "first-rule", "first-rule"},
		PersonaBrief: "persona-summary", LatestPlace: "recent-place", DynamicCues: []string{"detective-cue"},
	}
	stable, live := FormatContextAnchorStatic(a), FormatContextAnchorDynamic(a)
	for _, part := range []string{"owner-summary", "custom-role", "first-rule", "second-rule", "persona-summary"} {
		if strings.Count(stable, part) != 1 || strings.Contains(live, part) {
			t.Errorf("misplaced or repeated static information: %s", part)
		}
	}
	for _, part := range []string{"active-focus", "recent-place", "detective-cue"} {
		if !strings.Contains(live, part) || strings.Contains(stable, part) {
			t.Errorf("misplaced live information: %s", part)
		}
	}
	slices.Reverse(a.Rules)
	a.Pin.LocationPin, a.Pin.FocusPin = "pinned-place", ""
	a.DynamicCues = nil
	if FormatContextAnchorStatic(a) != stable {
		t.Error("reordering rules or updating signals changed the static anchor")
	}
	if got := FormatContextAnchorDynamic(a); !strings.Contains(got, "pinned-place") || strings.Contains(got, "recent-place") {
		t.Error("location pin did not take precedence")
	}
	if FormatContextAnchorDynamic(ContextAnchor{Rules: a.Rules}) != "" || FormatContextAnchorStatic(ContextAnchor{LatestPlace: a.LatestPlace}) != "" {
		t.Error("an empty layer added a heading")
	}
}
