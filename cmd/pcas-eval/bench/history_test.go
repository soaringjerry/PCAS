package bench

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

const longHistory = `[{"question_id":"temporal_abs","question_type":"temporal-reasoning","question":"Where?","answer":7,
"question_date":"2023/05/23 (Tue) 10:45","haystack_dates":["2023/05/22 (Mon) 09:10","2023/05/21 (Sun) 12:30"],
"haystack_sessions":[[{"role":"assistant","content":"Later"}],[{"role":"user","content":"Earlier","has_answer":true}]]}]`

func TestLongMemEvalPreservesDatesAndSeparatesGold(t *testing.T) {
	qs, err := Read(strings.NewReader(longHistory))
	if err != nil {
		t.Fatal(err)
	}
	q := qs[0]
	s, err := q.Sessions()
	if err != nil || len(s) != 2 || s[0].At.Format(time.RFC3339) != "2023-05-21T12:30:00Z" || s[0].Text != "user: Earlier\n" || q.At.Hour() != 10 || q.Gold != "7" || !q.Abstain {
		t.Fatalf("%+v %+v %v", q, s, err)
	}
	raw, err := RawContext(q, 1)
	if err != nil || !strings.Contains(raw.Text, "Later") || strings.Contains(raw.Text, "Earlier") {
		t.Fatal(raw, err)
	}
	for _, data := range []string{strings.Replace(longHistory, "2023/05/21", "oops", 1), strings.Replace(longHistory, `"2023/05/22 (Mon) 09:10",`, "", 1), longHistory + "[]", "[]"} {
		if _, err = Read(strings.NewReader(data)); err == nil {
			t.Error("accepted bad dataset", data)
		}
	}
}

func TestLoCoMoSharesConversationAndRejectsAdversarialAnswer(t *testing.T) {
	input := `[{"sample_id":"a","conversation":{"speaker_a":"Lee","session_1_date_time":"1:56 pm on 8 May, 2023","session_1":[{"speaker":"Lee","text":"hello","blip_caption":"greeting"}]},
 "qa":[{"question":"a","answer":"a","category":1},{"question":"b","answer":2,"category":2},{"question":"c","answer":"c","category":3},{"question":"d","answer":"d","category":4},{"question":"e","adversarial_answer":"bait","category":5}]}]`
	qs, err := Read(strings.NewReader(input))
	if err != nil || len(qs) != 5 {
		t.Fatal(err)
	}
	for i, q := range qs {
		if q.Category != fmt.Sprint(i+1) || q.History != qs[0].History || q.At.Hour() != 13 || q.ID != fmt.Sprintf("a/%d", i+1) {
			t.Fatal(q)
		}
	}
	s, err := qs[0].Sessions()
	if err != nil || !strings.Contains(s[0].Text, "Lee: hello") || !qs[4].Abstain || qs[4].Gold == "bait" {
		t.Fatal(s, err)
	}
}

func TestSeededHundredQuestionsBalanceAcrossUnequalCategories(t *testing.T) {
	var qs []Question
	for i := range 500 {
		qs = append(qs, Question{ID: fmt.Sprint(i), Category: fmt.Sprint(i % 6)})
	}
	draw := func(seed int64) []string {
		got, err := Sample(qs, 100, seed)
		if err != nil || len(got) != 100 {
			t.Fatal(err, len(got))
		}
		counts := map[string]int{}
		var ids []string
		for _, q := range got {
			if slices.Contains(ids, q.ID) {
				t.Fatal("duplicate")
			}
			ids = append(ids, q.ID)
			counts[q.Category]++
		}
		for _, n := range counts {
			if n < 16 || n > 17 {
				t.Fatal(counts)
			}
		}
		return ids
	}
	a := draw(42)
	if !slices.Equal(a, draw(42)) || slices.Equal(a, draw(43)) {
		t.Fatal("seed is not reproducible")
	}
	if all, err := Sample(qs, 0, 1); err != nil || len(all) != 500 {
		t.Fatal(err)
	}
	qs[0].Category = "rare"
	drawSmall, err := Sample(qs, 100, 42)
	if err != nil || len(drawSmall) != 100 {
		t.Fatal(err)
	}
}
