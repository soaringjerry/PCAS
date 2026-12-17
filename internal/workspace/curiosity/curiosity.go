// Package curiosity reads public material and produces private assistant notes.
package curiosity

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
	sm "github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

const (
	Stage       = "curiosity.explore"
	HourlyCalls = 4
	Purpose     = "curiosity"
	// Require one cent of headroom before discovery. The gateway also checks
	// the selected provider's reservation against the remaining balance.
	Estimate = 0.01
)

type Budget struct {
	Enabled     bool    `json:"enabled"`
	DailyBudget float64 `json:"dailyBudget"`
	SpentToday  float64 `json:"spentToday"`
	RunsToday   int     `json:"runsToday"`
	MaxRuns     int     `json:"maxRuns"`
}

func (b Budget) Check(estimate float64) error {
	if !b.Enabled {
		return ErrDisabled
	}
	return CheckBudget(b.SpentToday, estimate, b.DailyBudget, b.RunsToday, b.MaxRuns)
}

func Day(now time.Time, loc *time.Location) (time.Time, time.Time) {
	t := now.In(loc)
	start := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	return start, start.AddDate(0, 0, 1)
}

type Input struct {
	Budget
	Topic        string
	PrivateTerms []string
}

type Source struct {
	URL  string `json:"url"`
	Text string `json:"text"`
}

type Result struct {
	Status, ErrorCode string
	SourceURL         string
	Digest            DigestOutput
}

func (r Result) Note() sm.SelfMemory {
	d := r.Digest
	return sm.SelfMemory{Kind: sm.CuriosityNote, Text: strings.Join([]string{d.Topic, d.KeyTakeaway, d.Limitations, d.WhyInteresting}, "\n"), SourceTitle: d.Title, SourceURL: r.SourceURL, Sanitized: true}
}

func (r Result) ShouldNudge(today int) bool {
	return today == 0 && r.Digest.RelevanceScore >= 0.75 && r.Digest.CasualShareLine != ""
}

func Feedback(title, state string) sm.SelfMemory {
	return sm.SelfMemory{Kind: sm.FeedbackTaste, Text: "Curiosity: " + title + " (" + state + ")", DraftExcerpt: title, OwnerRevision: state}
}

type Store interface {
	CuriosityInput(context.Context, worker.Job) (Input, error)
	LocalXHighlights(context.Context, memory.ID) ([]string, error)
	FinishCuriosity(context.Context, worker.Job, Result) error
}

type Generator interface {
	HasSavedResult(context.Context, worker.Job) (bool, error)
	GenerateForJob(context.Context, worker.Job, string, prompts.Definition, string, json.RawMessage, []memory.Ref) (json.RawMessage, string, error)
}

type Service struct {
	Store           Store
	Generator       Generator
	SearchPublicWeb func(context.Context, worker.Job, string) ([]string, error)
	FetchPublicURL  func(context.Context, string) (Source, error)
	EstimateCost    func(string) float64
}

var xLink = regexp.MustCompile(`https://x\.com/i/status/[0-9]+`)

var publicTag = regexp.MustCompile(`(?:^|\s)#([\pL][\pL\pN_]{1,47})(?:\s|$)`)

func (s Service) discover(ctx context.Context, j worker.Job, in Input) (Source, error) {
	query := SanitizeQuery(in.Topic, in.PrivateTerms)
	var highlights []string
	if query == "" {
		var err error
		highlights, err = s.Store.LocalXHighlights(ctx, j.OwnerID)
		if err != nil {
			return Source{}, err
		}
		// Only a public hashtag can seed automatic search. Never send a
		// conversation, post body, account name or project description.
		for _, body := range highlights {
			if tag := publicTag.FindStringSubmatch(body); tag != nil {
				query = SanitizeQuery(tag[1], in.PrivateTerms)
				if query != "" {
					break
				}
			}
		}
	}
	if query != "" && s.SearchPublicWeb != nil && s.FetchPublicURL != nil {
		urls, err := s.SearchPublicWeb(ctx, j, query)
		if err != nil && !errors.Is(err, memory.ErrUnavailable) {
			return Source{}, err
		}
		for _, link := range urls {
			if !publicURL(link) {
				continue
			}
			page, err := s.FetchPublicURL(ctx, link)
			if err == nil && publicURL(page.URL) && page.Text != "" {
				return page, nil
			}
		}
	}
	for _, body := range highlights {
		if link := xLink.FindString(body); link != "" {
			return Source{link, body}, nil
		}
	}
	return Source{}, nil
}

func (s Service) Process(ctx context.Context, j worker.Job) error {
	finish := func(status, code string) error {
		return s.Store.FinishCuriosity(ctx, j, Result{Status: status, ErrorCode: code})
	}
	refused := func(err error) error {
		switch {
		case errors.Is(err, ErrBudgetExhausted):
			return finish("budget_exhausted", ErrBudgetExhausted.Error())
		case errors.Is(err, ErrMaxRunsReached):
			return finish("skipped", ErrMaxRunsReached.Error())
		case errors.Is(err, ErrDisabled):
			return finish("skipped", ErrDisabled.Error())
		}
		return err
	}
	in, err := s.Store.CuriosityInput(ctx, j)
	if err != nil {
		return refused(err)
	}
	if !in.Enabled {
		return refused(ErrDisabled)
	}
	var record json.RawMessage
	var source Source
	saved, err := s.Generator.HasSavedResult(ctx, j)
	if err != nil {
		return err
	}
	if !saved {
		estimate := Estimate
		if s.EstimateCost != nil {
			estimate = max(estimate, s.EstimateCost(prompts.Must("curiosity-digest").Text()))
		}
		if err = in.Check(estimate); err != nil {
			return refused(err)
		}
		source, err = s.discover(ctx, j, in)
		if err != nil {
			return refused(err)
		}
		source.Text = SanitizeExternalText(source.Text, 3200)
		if source.Text == "" {
			return finish("skipped", "no_public_content")
		}
		record, err = json.Marshal(source)
		if err != nil {
			return err
		}
		if s.EstimateCost != nil {
			if err = in.Check(s.EstimateCost(prompts.Must("curiosity-digest").Text() + string(record))); err != nil {
				return refused(err)
			}
		}
	}
	prompt, raw, err := s.Generator.GenerateForJob(ctx, j, Purpose, prompts.Must("curiosity-digest"), "", record, []memory.Ref{j.Record})
	if err != nil {
		return refused(err)
	}
	if (saved || len(prompt) > 0) && json.Unmarshal(prompt, &source) != nil {
		return memory.ErrInvalid
	}
	cleaned, ok := stripJSONFence(raw)
	var out DigestOutput
	dec := json.NewDecoder(strings.NewReader(cleaned))
	dec.DisallowUnknownFields()
	if !ok || !json.Valid([]byte(cleaned)) || dec.Decode(&out) != nil || ValidateDigest(out, source.URL) != nil {
		return finish("failed", ErrUnsafeOutput.Error())
	}
	return s.Store.FinishCuriosity(ctx, j, Result{Status: "done", SourceURL: source.URL, Digest: out.Normalize()})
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

type Nudge struct {
	ID        memory.ID `json:"id"`
	Title     string    `json:"title"`
	ShareLine string    `json:"shareLine"`
	SourceURL string    `json:"sourceUrl"`
	Relevance float64   `json:"relevance"`
	State     string    `json:"state"`
}

type Status struct {
	Budget
	Status    string  `json:"status"`
	ErrorCode string  `json:"errorCode"`
	Nudges    []Nudge `json:"nudges"`
}

type API interface {
	EnqueueManualCuriosity(context.Context, memory.Scope, string) (int, error)
	GetCuriosityStatus(context.Context, memory.Scope) (Status, error)
	RespondCuriosityNudge(context.Context, memory.Scope, memory.ID, string) error
}
