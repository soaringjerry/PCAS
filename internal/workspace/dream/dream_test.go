package dream

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
	sm "github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

func TestScheduleUsesLocalDateStableJitterAndOncePerDay(t *testing.T) {
	now := time.Date(2026, 1, 1, 19, 0, 0, 0, time.UTC)
	date, due, at := ScheduleDecision(now, "Asia/Shanghai", 3, "", "one")
	if date != "2026-01-02" || due || !at.After(now) || at.Sub(now) > 45*time.Minute {
		t.Fatal(date, due, at)
	}
	if _, due, same := ScheduleDecision(at, "Asia/Shanghai", 3, "", "one"); !due || !same.Equal(at) {
		t.Fatal(due, same)
	}
	if _, due, _ := ScheduleDecision(at.Add(time.Hour), "Asia/Shanghai", 3, date, "one"); due {
		t.Fatal("repeated today")
	}
	if _, _, other := ScheduleDecision(at, "Asia/Shanghai", 3, "", "two"); at.Equal(other) {
		t.Fatal("same jitter")
	}
	if d, ok, _ := ScheduleDecision(now, "unknown/zone", 3, "", "one"); !ok || d != "2026-01-01" {
		t.Fatal(d, ok)
	}
}

type fixture struct {
	input  Input
	review Review
	calls  int
	raw    string
}

func (f *fixture) DreamInput(context.Context, worker.Job) (Input, error) { return f.input, nil }
func (f *fixture) FinishDream(_ context.Context, _ worker.Job, r Review) error {
	f.review = r
	return nil
}

func (f *fixture) GenerateForJob(_ context.Context, _ worker.Job, _ string, _ prompts.Definition, _ string, record json.RawMessage, _ []memory.Ref) (json.RawMessage, string, error) {
	f.calls++
	return record, f.raw, nil
}

func TestQuietReviewAcknowledgesWithoutCallingModel(t *testing.T) {
	f := &fixture{}
	if err := (Service{f, f}).Process(t.Context(), worker.Job{}); err != nil || f.calls != 0 || f.review.Status != "skipped" {
		t.Fatal(err, f)
	}
}

func TestReviewSeparatesClarificationsAndLinksOnlyKnownEntities(t *testing.T) {
	id := memory.NewID()
	f := &fixture{input: Input{Edits: []Edit{{"draft", "revision"}}, Entities: map[string]string{"known": string(id)}},
		raw: `{"ownerLedger":{"dailySummary":"progress","contradictions":[{"topic":"date","earlierFact":"Tuesday","todayStatement":"Monday","question":"Which day?"}]},"selfLedger":{"diaryEntries":[{"kind":"feedback_taste","text":"I learned","draftExcerpt":"draft","ownerRevision":"revision","lesson":"concise","mentionedEntities":["known","invented"]}],"stateCard":{"mood":"calm","concerns":[],"activeOpinions":[],"recentSpark":"","bucketSummary":"summary"}}}`}
	if err := (Service{f, f}).Process(t.Context(), worker.Job{}); err != nil {
		t.Fatal(err)
	}
	r := f.review
	if f.calls != 1 || r.Status != "done" || r.Summary != "progress" || len(r.Questions) != 1 || r.Questions[0].EarlierFact != "Tuesday" || len(r.Diary) != 1 || len(r.Diary[0].EntityIDs) != 1 || r.Diary[0].EntityIDs[0] != id || r.Diary[0].Lesson != "concise" {
		t.Fatal(r)
	}
}

func TestParseRejectsOtherKindsAndLimitsDiaryAndCard(t *testing.T) {
	var o Output
	o.OwnerLedger.Contradictions = []Contradiction{}
	o.SelfLedger.DiaryEntries = make([]DiaryEntry, 5)
	for i := range o.SelfLedger.DiaryEntries {
		o.SelfLedger.DiaryEntries[i] = DiaryEntry{Kind: sm.DreamJournal, Text: "reflection"}
	}
	o.SelfLedger.StateCard = StateCard{Mood: strings.Repeat("花", 121), Concerns: make([]Concern, 5), ActiveOpinions: make([]Opinion, 5), BucketSummary: strings.Repeat("花", 401)}
	data, _ := json.Marshal(o)
	parsed, err := ParseOutput(string(data), nil)
	c := parsed.SelfLedger.StateCard
	if err != nil || len(parsed.SelfLedger.DiaryEntries) != 3 || utf8.RuneCountInString(c.Mood) != 120 || len(c.Concerns) != 4 || len(c.ActiveOpinions) != 4 || utf8.RuneCountInString(c.BucketSummary) != 400 {
		t.Fatal(parsed, err)
	}
	for _, bad := range []string{"{}", "null", string(data) + "{}", strings.Replace(string(data), "dream_journal", "curiosity_note", 1), "```json\n" + string(data), "```json\n" + string(data) + "\n``` extra"} {
		if _, err = ParseOutput(bad, nil); err == nil {
			t.Fatal("invalid output accepted")
		}
	}
	for _, fenced := range []string{"```json\n" + string(data) + "\n```", "  ```\r\n" + string(data) + "\n```  "} {
		if got, err := ParseOutput(fenced, nil); err != nil || len(got.SelfLedger.DiaryEntries) != 3 {
			t.Fatalf("fenced valid JSON rejected: err=%v got=%+v", err, got)
		}
	}
}
