package selfmemory

import (
	"github.com/soaringjerry/PCAS/internal/memory"
	"strings"
	"testing"
	"time"
)

func TestOriginsRequireOnlyExternalSupport(t *testing.T) {
	for _, name := range []string{"x", "curiosity", "rss", "web"} {
		if SourceOrigin(name) != OriginExternal {
			t.Fatal(name)
		}
	}
	if SourceOrigin("manual") != OriginOwner || ClaimOrigin(nil) != OriginOwner || ClaimOrigin([]string{OriginExternal, OriginOwner}) != OriginOwner || ClaimOrigin([]string{OriginExternal, OriginExternal}) != OriginExternal {
		t.Fatal("invalid origin")
	}
}

func TestSelfMemoryValidation(t *testing.T) {
	for _, k := range []SelfKind{SharedExperience, FeedbackTaste, IndependentView, DreamJournal, CuriosityNote} {
		if !(SelfMemory{Text: "valid", Kind: k}).Valid() {
			t.Fatal(k)
		}
	}
	for _, m := range []SelfMemory{{Kind: "other", Text: "text"}, {Kind: DreamJournal, Text: " "}, {Kind: CuriosityNote, Text: "text", EntityIDs: []memory.ID{"bad"}}} {
		if m.Valid() {
			t.Fatal(m)
		}
	}
	cfg := DefaultSettings()
	if !cfg.Valid() || !cfg.DreamEnabled || cfg.MoodTailEnabled || !cfg.CuriosityEnabled || cfg.CuriosityDailyBudget != 0.05 {
		t.Fatal(cfg)
	}
	cfg.CuriosityDailyBudget = 2.1
	if cfg.Valid() || (StateCard{Mood: strings.Repeat("m", 241)}).Valid() || (Query{Limit: 501}).Valid() {
		t.Fatal("invalid bound accepted")
	}
	if ValidReset("since", nil) || ValidReset("since", &time.Time{}) || ValidReset("", nil) || !ValidReset("all", nil) {
		t.Fatal("invalid reset validation")
	}
}

func TestBucketsUseLocalWallClockAcrossOffsetChanges(t *testing.T) {
	for _, zone := range []string{"America/New_York", "Asia/Kathmandu", "UTC"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		for _, day := range []time.Time{time.Date(2026, 3, 8, 0, 0, 0, 0, loc), time.Date(2026, 11, 1, 0, 0, 0, 0, loc)} {
			for h := 0; h < 24; h += 6 {
				at := time.Date(day.Year(), day.Month(), day.Day(), h, 0, 0, 0, loc)
				before := at.Add(-time.Second)
				if !ShouldRefreshBucket(&before, at.UTC(), loc) || !BucketFloor(at.Add(time.Minute).UTC(), loc).Equal(at) {
					t.Fatal(zone, at)
				}
				if h == 6 && ShouldRefreshBucket(&day, before.UTC(), loc) {
					t.Fatal("refreshed before local 06", zone)
				}
			}
		}
	}
}

func TestTailUsesOnlyFrozenSelfSummary(t *testing.T) {
	now := time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC)
	first := StateCard{Mood: "calm", Concerns: []Concern{{Text: "deadline"}}, ActiveOpinions: []Opinion{{Text: "experiment"}}, RecentSpark: "idea"}.Freeze(StateCard{}, now, time.UTC)
	latest := StateCard{Mood: "new"}.Freeze(first, now.Add(time.Minute), time.UTC)
	tail := FormatSelfTailBox(latest)
	for _, want := range []string{SelfMemoryBoxHeading, "calm", "deadline", "experiment", "idea"} {
		if !strings.Contains(tail, want) {
			t.Fatal(tail)
		}
	}
	if strings.Contains(tail, OwnerArchiveBoxHeading) || strings.Contains(tail, "new") || FormatSelfTailBox(StateCard{Mood: "live"}) != "" {
		t.Fatal(tail)
	}
	next := latest.Freeze(latest, now.Add(time.Hour), time.UTC)
	if !strings.Contains(next.BucketSummary, "new") || strings.Contains(next.BucketSummary, "calm") {
		t.Fatal(next)
	}
	if len([]rune(RenderBucketSummary(StateCard{Concerns: []Concern{{Text: strings.Repeat("字", 1001)}}}))) != 1000 {
		t.Fatal("summary size")
	}
}
