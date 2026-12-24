// Package dream reviews one local day without revising existing owner claims.
package dream

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace"
	sm "github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

const (
	Stage       = "dream.review"
	HourlyCalls = 2
	Purpose     = "dream_review"
)

func ScheduleDecision(now time.Time, tz string, dreamHour int, lastReviewDate, ownerID string) (reviewDate string, due bool, dueAt time.Time) {
	loc := workspace.Settings{Timezone: tz}.Location()
	local := now.In(loc)
	reviewDate = local.Format(time.DateOnly)
	hash := sha256.Sum256([]byte(ownerID + ":" + reviewDate))
	jitter := time.Duration(binary.BigEndian.Uint64(hash[:8])%2700+1) * time.Second
	dueAt = time.Date(local.Year(), local.Month(), local.Day(), dreamHour, 0, 0, 0, loc)
	// A skipped hour can normalize backwards on the spring transition.
	if dueAt.Hour() < dreamHour {
		dueAt = dueAt.Add(time.Hour)
	}
	dueAt = dueAt.Add(jitter)
	return reviewDate, reviewDate != lastReviewDate && !now.Before(dueAt), dueAt
}

type Contradiction struct {
	Topic          string `json:"topic"`
	EarlierFact    string `json:"earlierFact"`
	TodayStatement string `json:"todayStatement"`
	Question       string `json:"question"`
}

type DiaryEntry struct {
	Kind              sm.SelfKind `json:"kind"`
	Text              string      `json:"text"`
	DraftExcerpt      string      `json:"draftExcerpt"`
	OwnerRevision     string      `json:"ownerRevision"`
	Lesson            string      `json:"lesson"`
	MentionedEntities []string    `json:"mentionedEntities"`
}

type Opinion struct {
	Topic  string `json:"topic"`
	Stance string `json:"stance"`
	Text   string `json:"text,omitempty"`
}

type Concern struct {
	Text      string `json:"text"`
	ProjectID string `json:"projectId"`
}

type StateCard struct {
	Mood           string    `json:"mood"`
	Concerns       []Concern `json:"concerns"`
	ActiveOpinions []Opinion `json:"activeOpinions"`
	RecentSpark    string    `json:"recentSpark"`
	BucketSummary  string    `json:"bucketSummary"`
}

type Output struct {
	OwnerLedger struct {
		DailySummary   string          `json:"dailySummary"`
		Contradictions []Contradiction `json:"contradictions"`
	} `json:"ownerLedger"`
	SelfLedger struct {
		DiaryEntries []DiaryEntry `json:"diaryEntries"`
		StateCard    StateCard    `json:"stateCard"`
	} `json:"selfLedger"`
}

func clip(raw string, n int) string {
	r := []rune(strings.TrimSpace(raw))
	return string(r[:min(n, len(r))])
}

func stripJSONFence(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if body, ok := strings.CutPrefix(raw, "```"); ok {
		body, ok = strings.CutSuffix(body, "```")
		if !ok {
			return "", false
		}
		raw = strings.TrimSpace(body)
		if len(raw) >= 4 && strings.EqualFold(raw[:4], "json") && (len(raw) == 4 || raw[4] == '\n' || raw[4] == '\r' || raw[4] == ' ' || raw[4] == '\t') {
			raw = strings.TrimSpace(raw[4:])
		}
	}
	return raw, true
}

func ParseOutput(raw string, knownEntities map[string]string) (Output, error) {
	cleaned, ok := stripJSONFence(raw)
	if !ok {
		return Output{}, memory.ErrInvalid
	}
	var wire struct {
		OwnerLedger *struct {
			DailySummary   string          `json:"dailySummary"`
			Contradictions []Contradiction `json:"contradictions"`
		} `json:"ownerLedger"`
		SelfLedger *struct {
			DiaryEntries []DiaryEntry `json:"diaryEntries"`
			StateCard    StateCard    `json:"stateCard"`
		} `json:"selfLedger"`
	}
	dec := json.NewDecoder(strings.NewReader(cleaned))
	dec.DisallowUnknownFields()
	if !json.Valid([]byte(cleaned)) || dec.Decode(&wire) != nil || wire.OwnerLedger == nil || wire.SelfLedger == nil {
		return Output{}, memory.ErrInvalid
	}
	var extra any
	if dec.Decode(&extra) == nil {
		return Output{}, memory.ErrInvalid
	}
	var out Output
	out.OwnerLedger.DailySummary = strings.TrimSpace(wire.OwnerLedger.DailySummary)
	out.OwnerLedger.Contradictions = wire.OwnerLedger.Contradictions
	if out.OwnerLedger.Contradictions == nil {
		out.OwnerLedger.Contradictions = []Contradiction{}
	}
	out.SelfLedger.DiaryEntries = wire.SelfLedger.DiaryEntries
	if out.SelfLedger.DiaryEntries == nil {
		out.SelfLedger.DiaryEntries = []DiaryEntry{}
	}
	out.SelfLedger.StateCard = wire.SelfLedger.StateCard
	for _, q := range out.OwnerLedger.Contradictions {
		if strings.TrimSpace(q.Question) == "" || strings.TrimSpace(q.Topic) == "" {
			return Output{}, memory.ErrInvalid
		}
	}
	knownLower := make(map[string]string, len(knownEntities))
	for k := range knownEntities {
		knownLower[strings.ToLower(strings.TrimSpace(k))] = k
	}
	self := &out.SelfLedger
	for i := range self.DiaryEntries {
		e := &self.DiaryEntries[i]
		if !e.Kind.Valid() || e.Kind == sm.CuriosityNote || strings.TrimSpace(e.Text) == "" {
			return Output{}, memory.ErrInvalid
		}
		names := []string{}
		seen := map[string]bool{}
		for _, name := range e.MentionedEntities {
			canonical, ok := knownEntities[name]
			if ok {
				_ = canonical
				if !seen[name] {
					seen[name] = true
					names = append(names, name)
				}
				continue
			}
			if canonKey, ok := knownLower[strings.ToLower(strings.TrimSpace(name))]; ok && !seen[canonKey] {
				seen[canonKey] = true
				names = append(names, canonKey)
			}
		}
		e.MentionedEntities = names
	}
	self.DiaryEntries = self.DiaryEntries[:min(3, len(self.DiaryEntries))]
	c := &self.StateCard
	if c.Concerns == nil {
		c.Concerns = []Concern{}
	}
	if c.ActiveOpinions == nil {
		c.ActiveOpinions = []Opinion{}
	}
	c.Mood = clip(c.Mood, 120)
	c.RecentSpark = clip(c.RecentSpark, 320)
	c.BucketSummary = clip(c.BucketSummary, 400)
	c.Concerns = c.Concerns[:min(4, len(c.Concerns))]
	for i := range c.Concerns {
		if c.Concerns[i].ProjectID != "" && !memory.ID(c.Concerns[i].ProjectID).Valid() {
			c.Concerns[i].ProjectID = ""
		}
	}
	c.ActiveOpinions = c.ActiveOpinions[:min(4, len(c.ActiveOpinions))]
	for i := range c.ActiveOpinions {
		if strings.TrimSpace(c.ActiveOpinions[i].Stance) == "" && strings.TrimSpace(c.ActiveOpinions[i].Text) != "" {
			c.ActiveOpinions[i].Stance = strings.TrimSpace(c.ActiveOpinions[i].Text)
		}
	}
	return out, nil
}

type Turn struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

type Edit struct {
	Draft    string `json:"draft"`
	Revision string `json:"revision"`
}

type XSignal struct {
	Stream string `json:"stream,omitempty"`
	Author string `json:"author,omitempty"`
	Title  string `json:"title,omitempty"`
	Text   string `json:"text"`
}

type MailSignal struct {
	From    string `json:"from,omitempty"`
	Subject string `json:"subject,omitempty"`
	Snippet string `json:"snippet"`
}

type Input struct {
	Date           string            `json:"reviewDate"`
	Turns          []Turn            `json:"turns"`
	Edits          []Edit            `json:"edits"`
	XSignals       []XSignal         `json:"xSignals,omitempty"`
	MailHighlights []MailSignal      `json:"mailHighlights,omitempty"`
	Card           sm.StateCard      `json:"stateCard"`
	Handover       string            `json:"ownerHandover"`
	Entities       map[string]string `json:"knownEntities"`
}

type Review struct {
	Date, Status, ErrorCode, Hash, Summary string
	Questions                              []Contradiction
	Diary                                  []sm.SelfMemory
	Card                                   sm.StateCard
	PreviousUpdate                         *time.Time
}

func (r Review) FrozenCard(prior sm.StateCard, now time.Time, loc *time.Location) sm.StateCard {
	card := r.Card.Freeze(prior, now, loc)
	if sm.ShouldRefreshBucket(prior.BucketFrozenAt, now, loc) {
		card.BucketSummary = clip(card.BucketSummary, 400)
	}
	return card
}

type Store interface {
	DreamInput(context.Context, worker.Job) (Input, error)
	FinishDream(context.Context, worker.Job, Review) error
}

type Generator interface {
	GenerateForJob(context.Context, worker.Job, string, prompts.Definition, string, json.RawMessage, []memory.Ref) (json.RawMessage, string, error)
}

type Service struct {
	Store     Store
	Generator Generator
}

func (s Service) Process(ctx context.Context, j worker.Job) error {
	in, err := s.Store.DreamInput(ctx, j)
	if err != nil {
		return err
	}
	r := Review{Date: in.Date, Status: "skipped"}
	if len(in.Turns)+len(in.Edits)+len(in.XSignals)+len(in.MailHighlights) == 0 {
		return s.Store.FinishDream(ctx, j, r)
	}
	data, err := json.Marshal(in)
	if err != nil {
		return err
	}
	saved, raw, err := s.Generator.GenerateForJob(ctx, j, Purpose, prompts.Must("dream-review"), "", data, []memory.Ref{j.Record})
	if err != nil {
		return err
	}
	// Replay uses exactly the names and card version shown to the model.
	if len(saved) > 0 {
		in = Input{}
		if err = json.Unmarshal(saved, &in); err != nil || in.Date != r.Date {
			return memory.ErrInvalid
		}
		data = saved
	}
	r.Hash = fmt.Sprintf("%x", sha256.Sum256(data))
	out, err := ParseOutput(raw, in.Entities)
	if err != nil {
		r.Status, r.ErrorCode = "failed", "invalid_output"
		return s.Store.FinishDream(ctx, j, r)
	}
	r.Status = "done"
	r.Summary, r.Questions = out.OwnerLedger.DailySummary, out.OwnerLedger.Contradictions
	for _, e := range out.SelfLedger.DiaryEntries {
		m := sm.SelfMemory{Kind: e.Kind, Text: e.Text, DraftExcerpt: e.DraftExcerpt, OwnerRevision: e.OwnerRevision, Lesson: e.Lesson}
		for _, name := range e.MentionedEntities {
			m.EntityIDs = append(m.EntityIDs, memory.ID(in.Entities[name]))
		}
		r.Diary = append(r.Diary, m)
	}
	c := out.SelfLedger.StateCard
	r.PreviousUpdate = in.Card.UpdatedAt
	r.Card = sm.StateCard{Mood: c.Mood, RecentSpark: c.RecentSpark, BucketSummary: c.BucketSummary}
	for _, concern := range c.Concerns {
		r.Card.Concerns = append(r.Card.Concerns, sm.Concern{Text: concern.Text, ProjectID: concern.ProjectID})
	}
	for _, op := range c.ActiveOpinions {
		r.Card.ActiveOpinions = append(r.Card.ActiveOpinions, sm.Opinion{Topic: op.Topic, Stance: op.Stance})
	}
	return s.Store.FinishDream(ctx, j, r)
}

type Clarification struct {
	ID         memory.ID `json:"id"`
	ReviewDate string    `json:"reviewDate"`
	Contradiction
	State string `json:"state"`
}

type Status struct {
	ReviewDate         string          `json:"reviewDate"`
	Status             string          `json:"status"`
	ErrorCode          string          `json:"errorCode"`
	DailySummary       string          `json:"dailySummary"`
	DiaryCount         int             `json:"diaryCount"`
	ContradictionCount int             `json:"contradictionCount"`
	Clarifications     []Clarification `json:"clarifications"`
}

type API interface {
	ListDreamStatus(context.Context, memory.Scope) (Status, error)
	EnqueueManualDreamReview(context.Context, memory.Scope) (int, error)
	ResolveDreamClarification(context.Context, memory.Scope, memory.ID, string) error
}
