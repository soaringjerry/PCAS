// Package bench implements isolated memory evaluations. Only session data
// crosses the ingestion boundary. Reference answers are for judges only.
package bench

import (
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/cmd/pcas-eval/doing"
)

type Session struct {
	At   time.Time
	Text string
}

type Question struct {
	ID, Category, Text, Gold string
	At                       time.Time
	Abstain                  bool
	History                  string // hash of chronological, unlabeled sessions
	// Re-read one conversation at a time, even for LongMemEval_M.
	load func() ([]Session, error)
}

func (q Question) Sessions() ([]Session, error) { return q.load() }

type turn struct {
	Role, Content, Speaker, Text string
	Caption                      string `json:"blip_caption"`
}
type record struct {
	ID           string `json:"question_id"`
	Type         string `json:"question_type"`
	Question     string
	Answer       json.RawMessage
	Date         string   `json:"question_date"`
	Dates        []string `json:"haystack_dates"`
	Sessions     [][]turn `json:"haystack_sessions"`
	Sample       string   `json:"sample_id"`
	Conversation map[string]json.RawMessage
	QA           []struct {
		Question    string
		Answer      json.RawMessage
		Category    int
		Adversarial json.RawMessage `json:"adversarial_answer"`
	}
}

func parseDate(s string) (time.Time, error) {
	for _, format := range []string{time.RFC3339Nano, "2006/01/02 (Mon) 15:04", "2006/01/02 (Mon) 15:04:05", "2006/01/02 15:04", "2006-01-02 15:04:05", "2006-01-02 15:04", time.DateOnly, "2006/01/02", "3:04 pm on 2 January, 2006", "3:04 PM on 2 January, 2006", "3:04 pm on 2 Jan, 2006", "2 January, 2006"} {
		if t, err := time.Parse(format, strings.TrimSpace(s)); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported session or question date %q", s)
}

func answer(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var value string
	if json.Unmarshal(raw, &value) == nil {
		return strings.TrimSpace(value)
	}
	return string(raw)
}

func (r record) decode(index int) ([]Question, []Session, error) {
	loco := r.Conversation != nil
	if loco {
		// Map order cannot determine the order of sessions with equal timestamps.
		for i := 1; ; i++ {
			key := fmt.Sprintf("session_%d", i)
			data, ok := r.Conversation[key]
			if !ok {
				break
			}
			var date string
			var turns []turn
			if json.Unmarshal(r.Conversation[key+"_date_time"], &date) != nil || json.Unmarshal(data, &turns) != nil {
				return nil, nil, fmt.Errorf("invalid %s", key)
			}
			r.Dates = append(r.Dates, date)
			r.Sessions = append(r.Sessions, turns)
		}
		for k := range r.Conversation {
			if n, err := strconv.Atoi(strings.TrimPrefix(k, "session_")); err == nil && n > len(r.Sessions) {
				return nil, nil, fmt.Errorf("non-contiguous sessions")
			}
		}
	}
	if len(r.Sessions) == 0 || len(r.Sessions) != len(r.Dates) {
		return nil, nil, fmt.Errorf("missing sessions or mismatched dates")
	}
	sessions := make([]Session, len(r.Dates))
	for i, turns := range r.Sessions {
		at, err := parseDate(r.Dates[i])
		if err != nil {
			return nil, nil, err
		}
		var b strings.Builder
		for _, t := range turns {
			who, body := t.Role, t.Content
			if loco {
				who, body = t.Speaker, t.Text
				if t.Caption != "" {
					body += " [image: " + t.Caption + "]"
				}
			}
			if strings.TrimSpace(who) == "" || strings.TrimSpace(body) == "" {
				return nil, nil, fmt.Errorf("invalid turn in session %d", i+1)
			}
			fmt.Fprintf(&b, "%s: %s\n", who, body)
		}
		if b.Len() == 0 {
			return nil, nil, fmt.Errorf("empty session")
		}
		sessions[i] = Session{at, b.String()}
	}
	slices.SortStableFunc(sessions, func(a, b Session) int { return a.At.Compare(b.At) })
	if !loco {
		at, err := parseDate(r.Date)
		if err != nil {
			return nil, nil, err
		}
		return []Question{{ID: r.ID, Category: r.Type, Text: r.Question, Gold: answer(r.Answer), At: at, Abstain: strings.HasSuffix(r.ID, "_abs")}}, sessions, nil
	}
	if r.Sample == "" {
		r.Sample = strconv.Itoa(index)
	}
	var qs []Question
	for i, qa := range r.QA {
		if qa.Category < 1 || qa.Category > 5 {
			return nil, nil, fmt.Errorf("invalid LoCoMo category")
		}
		gold := answer(qa.Answer)
		abstain := qa.Category == 5
		if abstain && gold == "" && answer(qa.Adversarial) != "" {
			gold = "Insufficient information"
		}
		qs = append(qs, Question{ID: fmt.Sprintf("%s/%d", r.Sample, i+1), Category: strconv.Itoa(qa.Category), Text: qa.Question, Gold: gold, At: sessions[len(sessions)-1].At, Abstain: abstain})
	}
	return qs, sessions, nil
}

// Read indexes a JSON array without retaining all haystacks. The caller keeps
// the input open until all selected histories have been consumed.
func Read(input interface {
	io.Reader
	io.ReaderAt
}) ([]Question, error) {
	d := json.NewDecoder(input)
	if first, err := d.Token(); err != nil || first != json.Delim('[') {
		return nil, fmt.Errorf("expected dataset array")
	}
	var out []Question
	seen := map[string]bool{}
	for i := 1; d.More(); i++ {
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return nil, err
		}
		size := int64(len(raw))
		start := d.InputOffset() - size
		var r record
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		qs, sessions, err := r.decode(i)
		if err != nil {
			return nil, fmt.Errorf("record %d: %w", i, err)
		}
		if len(qs) == 0 {
			return nil, fmt.Errorf("record %d has no questions", i)
		}
		b, _ := json.Marshal(sessions)
		history := doing.SHA(string(b))
		digest := doing.SHA(string(raw))
		load := func() ([]Session, error) {
			data := make([]byte, size)
			if _, err := input.ReadAt(data, start); err != nil {
				return nil, err
			}
			if doing.SHA(string(data)) != digest {
				return nil, fmt.Errorf("input changed during evaluation")
			}
			var row record
			if err := json.Unmarshal(data, &row); err != nil {
				return nil, err
			}
			_, s, err := row.decode(i)
			return s, err
		}
		for _, q := range qs {
			if seen[q.ID] || strings.TrimSpace(q.ID) == "" || strings.TrimSpace(q.Text) == "" || q.Gold == "" || strings.TrimSpace(q.Category) == "" {
				return nil, fmt.Errorf("duplicate or incomplete question in record %d", i)
			}
			seen[q.ID] = true
			q.History, q.load = history, load
			out = append(out, q)
		}
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if len(out) == 0 || d.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("empty dataset or trailing data")
	}
	return out, nil
}

// Sample draws without replacement and redistributes exhausted strata.
func Sample(qs []Question, n int, seed int64) ([]Question, error) {
	if n < 0 || n > len(qs) {
		return nil, fmt.Errorf("sample must be in 0..%d", len(qs))
	}
	if n == 0 || n == len(qs) {
		return qs, nil
	}
	groups := map[string][]Question{}
	var keys []string
	for _, q := range qs {
		if groups[q.Category] == nil {
			keys = append(keys, q.Category)
		}
		groups[q.Category] = append(groups[q.Category], q)
	}
	rng := rand.New(rand.NewSource(seed))
	rng.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
	for _, key := range keys {
		g := groups[key]
		rng.Shuffle(len(g), func(i, j int) { g[i], g[j] = g[j], g[i] })
	}
	out := make([]Question, 0, n)
	for i := 0; len(out) < n; i++ {
		for _, key := range keys {
			if g := groups[key]; i < len(g) && len(out) < n {
				out = append(out, g[i])
			}
		}
	}
	return out, nil
}
