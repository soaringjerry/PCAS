package persona

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestInvestmentAcrossAttitudesAndStalledIntentions(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	past := now.AddDate(0, 0, -15)
	rs := []ObservationRecord{
		{Text: "I hate ceramics", Nature: "preference", Connector: "desk", SignalTier: "direct_self", At: past},
		{Text: "ceramics", Connector: "x", SubKind: "bookmark", SpeakerRole: "x_reference", At: now},
		{Text: "ceramics", Connector: "x", SubKind: "like", SpeakerRole: "x_reference", At: past},
		{Text: "ceramics", Connector: "gmail", SubKind: "receipt", At: past},
		{Text: "ceramics", Connector: "wechat", ConversationTurns: 8, ConversationID: "chat", At: now},
		{Text: "ceramics", Connector: "wechat", ConversationTurns: 12, ConversationID: "chat", At: now},
		{Text: "marathon", Nature: "plan", SignalTier: "direct_self", At: past},
		{Text: "marathon", Category: "goal", Nature: "intention", SignalTier: "direct_self", At: now},
		{Text: "marathon", Nature: "intention", SignalTier: "direct_self", SpeakerRole: "group_bystander", At: now},
	}
	for i := range rs {
		rs[i].Ref = ref(i)
	}
	ds := Dataset{Now: now, Records: rs, WorkItems: []WorkItemSignal{
		{Title: "marathon", Status: "open", CreatedAt: past},
		{Title: "ceramics", Status: "done", CompletedAt: &past, DueAt: &past},
	}, ActionStats: ActionStats{TotalActions: 4, UndoCount: 1, RecentUndoExamples: []string{"marathon"}}}
	d := BuildConceptualizationDossier(ds)
	if len(d.StatedVsRevealed) != 2 {
		t.Fatal(d.PromptJSON)
	}
	for _, row := range d.StatedVsRevealed {
		switch row.Kind {
		case "implicit_love":
			if row.Revealed != 4 || row.Aversions != 1 || row.Completed != 1 || row.Stated != 1 || len(row.Evidence) < 2 {
				t.Fatal(row)
			}
		case "resistance_gap":
			if row.Stated != 2 || row.Stale != 1 || row.Undos != 1 || row.Intentions != 2 || row.Completed != 0 {
				t.Fatal(row)
			}
		default:
			t.Fatal(row)
		}
	}
	if f := d.DecisionFingerprint; f.CompletionRatio != 0.5 || f.DeadlineBurstiness != 1 || f.UndoRatio != 0.25 {
		t.Fatal(f)
	}
	ds.WorkItems[0].Status = "done"
	if rows := BuildConceptualizationDossier(ds).StatedVsRevealed; len(rows) != 1 || rows[0].Kind != "implicit_love" {
		t.Fatalf("completed intention flagged %+v", rows)
	}
}

func TestLocalVisibilityWindowsAndDaylightSaving(t *testing.T) {
	rs := []ObservationRecord{
		{Ref: ref(0), Connector: "gmail", Text: "contracts", At: time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)},
		{Ref: ref(1), Connector: "x", SubKind: "post", SpeakerRole: "owner", Text: "contracts", At: time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)},
		{Ref: ref(2), Connector: "desk", Text: "sleeping", At: time.Date(2026, 7, 10, 3, 0, 0, 0, time.UTC)},
		{Ref: ref(3), Connector: "x", SubKind: "like", Text: "sleeping", At: time.Date(2026, 1, 10, 3, 0, 0, 0, time.UTC)},
		{Ref: ref(4), Connector: "wechat", SpeakerRole: "group_bystander", Text: "sleeping", At: time.Date(2026, 7, 10, 3, 0, 0, 0, time.UTC)},
	}
	ny := BuildConceptualizationDossier(Dataset{Records: rs, Timezone: "America/New_York"})
	f := ny.PersonaVsCore
	if f.DaytimeCount != 1 || f.LateNightCount != 1 || f.LateNightShare != 0.25 || f.TopicDivergence != 1 || len(f.Daytime) != 1 || len(f.LateNight) != 1 {
		t.Fatal(ny.PromptJSON)
	}
	if ny.EvidenceMap[f.Daytime[0].Evidence[0]] != ref(0) || ny.EvidenceMap[f.LateNight[0].Evidence[0]] != ref(2) || !strings.Contains(ny.PromptJSON, "2026-07-09") {
		t.Fatal(ny.PromptJSON)
	}
	utc := BuildConceptualizationDossier(Dataset{Records: rs}).PersonaVsCore
	if utc.DaytimeCount != 2 || utc.LateNightCount != 2 || utc.LateNightShare != 0.5 {
		t.Fatal(utc)
	}
}

func TestLateNightImportedChatsNeedNoSubKind(t *testing.T) {
	at := time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC)
	for _, connector := range []string{"archive-records", "archive", "capture", "yufolo-im", "desk-incomplete"} {
		d := BuildConceptualizationDossier(Dataset{Records: []ObservationRecord{
			{Ref: ref(0), Connector: connector, At: at, Text: "ceramics"},
			{Ref: ref(1), Connector: connector, At: at, Text: "ceramics", SpeakerRole: "assistant"},
		}})
		f := d.PersonaVsCore
		if f.LateNightCount != 1 || f.LateNightShare != 1 || len(f.LateNight) != 1 ||
			len(f.LateNight[0].Evidence) != 1 || d.EvidenceMap[f.LateNight[0].Evidence[0]] != ref(0) {
			t.Errorf("%s: %+v", connector, f)
		}
	}
}

func TestInterpersonalPreferencesNeedASocialCue(t *testing.T) {
	for _, r := range []ObservationRecord{
		{Category: "opinion", Text: "前提是对方付钱或双方能友好交流"},
		{Category: "taste", Text: "喜欢真诚有锋芒的人"},
		{Category: "identity", Text: "Relationship boundaries"},
		{Nature: "preference", Text: "选择合作伙伴时看重人品"},
		{Category: "taste", Text: "我特别喜欢真诚坦率", Entities: []EntityTag{{Kind: "person", Name: "Rae"}}},
	} {
		r.Ref, r.SignalTier, r.Polarity = ref(1), "direct_self", PolarityPositive
		d := BuildConceptualizationDossier(Dataset{Records: []ObservationRecord{r}})
		if len(d.RelationalGravity.Standards) != 1 {
			t.Errorf("missing interpersonal standard for %+v", r)
		}
	}
	for _, r := range []ObservationRecord{
		{Category: "taste", Text: "喜欢摄影"},
		{Nature: "preference", Entities: []EntityTag{{Kind: "place"}}},
		{Category: "event", Text: "meeting a colleague"},
	} {
		if social(&r) {
			t.Errorf("unexpected interpersonal standard for %+v", r)
		}
	}
}

func TestSocialBoundariesAndAttentionHaveSeparateSources(t *testing.T) {
	now := time.Date(2026, 12, 15, 23, 10, 0, 0, time.UTC)
	people := []EntityTag{{ID: "p", Kind: "person", Name: "Rae"}}
	rs := []ObservationRecord{
		{Ref: ref(0), Connector: "desk", Text: "我很讨厌朋友迟到", Category: "rule", SignalTier: "direct_self", At: now, Entities: people},
		{Ref: ref(1), Connector: "wechat", Text: "我很欣赏守时的朋友", Category: "other_person", SignalTier: "direct_self", At: now.Add(-60 * time.Hour), Entities: people},
		{Ref: ref(2), Connector: "x", SubKind: "like", AuthorOrPeer: "@artist", Text: "love art", Category: "other_person", SpeakerRole: "x_reference", At: now},
		{Ref: ref(3), Connector: "x", SubKind: "bookmark", AuthorOrPeer: "@artist", Text: "love art", At: now},
		{Ref: ref(4), Connector: "x", SubKind: "post", AuthorOrPeer: "@artist", Text: "love art", At: now},
	}
	r := BuildConceptualizationDossier(Dataset{Records: rs}).RelationalGravity
	if len(r.Standards) != 2 || len(r.People) != 1 || len(r.Creators) != 1 {
		t.Fatal(r)
	}
	if p := r.People[0]; p.Name != "Rae" || p.Count != 2 || p.DistinctDays != 2 || p.SpanDays != 3 || p.LateNightRatio != 0.5 {
		t.Fatal(p)
	}
	if c := r.Creators[0]; c.Count != 2 || c.Name != "@artist" || !slices.Contains(c.Keywords, "art") {
		t.Fatal(c)
	}
}

func TestActivitySharesTrackRisingCoreAndCoolingTopics(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	ds := Dataset{Now: now, LocationStays: []LocationStaySignal{{"park", "outdoors", now, 45}, {"park", "outdoors", now, 25}, {"work", "office", now.AddDate(0, 0, -40), 100}}}
	for _, v := range []struct {
		word string
		days []int
	}{{"painting", []int{0, 1, 2}}, {"trekking", []int{31, 60, 180}}, {"literature", []int{15, 40}}} {
		for _, day := range v.days {
			ds.Records = append(ds.Records, ObservationRecord{Ref: ref(len(ds.Records)), Text: v.word, At: now.AddDate(0, 0, -day)})
		}
	}
	d := BuildConceptualizationDossier(ds)
	if len(d.CoreMotifs) != 2 || len(d.RecentDrift) != 3 || len(d.LocationStays) != 1 || d.LocationStays[0].DurationMinutes != 70 {
		t.Fatal(d.PromptJSON)
	}
	for _, x := range d.RecentDrift {
		want := map[string]string{"painting": "rising", "trekking": "cooling", "literature": "core"}
		if want[x.Keywords[0]] != x.Trend || x.Trend == "rising" && (x.Share7d != 1 || x.Share30d != 0.75 || x.BaselineShare != 0) {
			t.Fatal(x)
		}
	}
}

func TestEvidenceBudgetPreservesVerbatimTextAndVersionedAliases(t *testing.T) {
	rs := archive(800, 0)
	for i := range rs {
		rs[i].Text += strings.Repeat("<&雪", 200)
		rs[i].Ref.Version = 2
		rs[i].AuthorOrPeer = fmt.Sprintf("@artist-%d", i%20)
	}
	ds := Dataset{Records: rs, PreviousSummary: strings.Repeat("之前", 700)}
	d := BuildConceptualizationDossier(ds)
	if utf8.RuneCountInString(d.PromptJSON) > 26000 || len(d.EvidenceMap) == 0 || d.Omitted == 0 || d.PromptJSON != BuildConceptualizationDossier(ds).PromptJSON {
		t.Fatal("unstable or unbounded dossier")
	}
	var payload struct {
		Evidence []struct{ Alias, Date, Channel, Bucket, Excerpt string }
	}
	if err := json.Unmarshal([]byte(d.PromptJSON), &payload); err != nil || len(payload.Evidence) != len(d.EvidenceMap) {
		t.Fatalf("invalid table %v", err)
	}
	for j, e := range payload.Evidence {
		r := d.EvidenceMap[e.Alias]
		if e.Alias != fmt.Sprintf("E%d", j+1) || e.Channel != "x" || e.Bucket == "" || e.Date == "" || r.Version != 2 || !strings.Contains(e.Excerpt, "<&雪") {
			t.Fatal(e, r)
		}
		if !slices.ContainsFunc(rs, func(x ObservationRecord) bool {
			return x.Ref == r && strings.HasPrefix(x.AuthorOrPeer+": "+x.Text, e.Excerpt)
		}) {
			t.Fatal("excerpt lost provenance")
		}
	}
}
