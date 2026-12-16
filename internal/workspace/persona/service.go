package persona

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

const (
	Stage                  = "memory.persona"
	HourlyCalls            = 2
	InteractiveHourlyCalls = 6
	MinimumInterval        = 6 * time.Hour
	RuleVersion            = 1
)

var (
	ErrPersonaAIUnavailable = errors.New("persona_ai_unavailable")
	ErrPersonaRunInFlight   = errors.New("persona_run_in_flight")
	ErrPersonaRateLimited   = errors.New("persona_rate_limited")
)

type PersonaEvidencePreview struct {
	Ref       memory.Ref `json:"ref"`
	Alias     string     `json:"alias"`
	Kind      string     `json:"kind"`
	Connector string     `json:"connector"`
	Title     string     `json:"title"`
	Excerpt   string     `json:"excerpt"`
	At        *time.Time `json:"at,omitempty"`
	Current   bool       `json:"current"`
}

type PersonaStatsSummary struct {
	TotalCount    int            `json:"totalCount"`
	ByConnector   map[string]int `json:"byConnector"`
	Claims        int            `json:"claims"`
	Sources       int            `json:"sources"`
	WorkItems     int            `json:"workItems"`
	UndoCount     int            `json:"undoCount"`
	LocationStays int            `json:"locationStays"`
	Omitted       int            `json:"omittedRows,omitempty"`
}

type PersonaView struct {
	Ready    bool                     `json:"ready"`
	Stale    bool                     `json:"stale"`
	BuiltAt  *time.Time               `json:"builtAt,omitempty"`
	Model    string                   `json:"model,omitempty"`
	Mirror   *PersonaMirror           `json:"mirror,omitempty"`
	Stats    PersonaStatsSummary      `json:"stats"`
	Evidence []PersonaEvidencePreview `json:"evidence"`
}

type Snapshot struct {
	PersonaView
	InputHash string
	Refs      []memory.Ref
}

type Store interface {
	LoadPersonaDataset(context.Context, memory.ID, time.Time) (Dataset, string, error)
	LoadPersonaStats(context.Context, memory.ID) (PersonaStatsSummary, error)
	ReadPersona(context.Context, memory.ID) (Snapshot, error)
	SavePersona(context.Context, memory.ID, Snapshot, *worker.Job) error
	FinishPersonaJob(context.Context, worker.Job, bool) error
}

type Service struct {
	Store     Store
	Generator graphintel.JobGenerator
	Results   interface {
		SavedResult(context.Context, worker.Job) (*modelcall.PaidResult, error)
	}
	Gateway *modelcall.Gateway
	Now     func() time.Time
}

func (s Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}

func Summarize(ds Dataset) PersonaStatsSummary {
	stats := PersonaStatsSummary{
		TotalCount: len(ds.Records), ByConnector: map[string]int{}, Omitted: ds.Omitted,
		WorkItems: len(ds.WorkItems), UndoCount: ds.ActionStats.UndoCount, LocationStays: len(ds.LocationStays),
	}
	for _, r := range ds.Records {
		stats.ByConnector[r.Connector]++
		if r.Ref.Kind == memory.ClaimKind {
			stats.Claims++
		} else {
			stats.Sources++
		}
	}
	return stats
}

// InputHash excludes the read clock. Record content is immutable per version.
func InputHash(ds Dataset) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	enc.Encode([]any{RuleVersion, ds.Timezone, ds.ActiveEmbeddingModel, ds.WorkItems, ds.ActionStats, ds.LocationStays})
	for _, r := range ds.Records {
		enc.Encode([]any{r.Ref, r.Pinned, r.Entities, r.EmbeddingModel})
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// EvidenceAliases follows ParseMirrorOutput's first-citation order. E numbers
// refer to the original dossier and are not indexes into the used refs.
func (m PersonaMirror) EvidenceAliases() []string {
	seen := map[string]bool{}
	var ids []string
	add := func(list []string) {
		for _, id := range list {
			if !seen[id] {
				ids = append(ids, id)
				seen[id] = true
			}
		}
	}
	for _, x := range m.CoreMotifs {
		add(x.Evidence)
	}
	add(m.PersonaVsCore.Evidence)
	for _, x := range m.StatedVsRevealed {
		add(x.Evidence)
	}
	add(m.RelationalGravity.Evidence)
	add(m.RecentArc.Evidence)
	return ids
}

func (s Service) Get(ctx context.Context, scope memory.Scope) (PersonaView, error) {
	if !scope.IsOwner || !scope.OwnerID.Valid() {
		return PersonaView{}, memory.ErrForbidden
	}
	if s.Store == nil {
		return PersonaView{}, memory.ErrInvalid
	}
	row, err := s.Store.ReadPersona(ctx, scope.OwnerID)
	if err != nil {
		return PersonaView{}, err
	}
	if !row.Ready {
		row.Stats, err = s.Store.LoadPersonaStats(ctx, scope.OwnerID)
		if err != nil {
			return PersonaView{}, err
		}
	}
	if row.Evidence == nil {
		row.Evidence = []PersonaEvidencePreview{}
	}
	return row.PersonaView, nil
}

type manifest struct {
	InputHash string                `json:"inputHash"`
	Stats     PersonaStatsSummary   `json:"stats"`
	Aliases   map[string]memory.Ref `json:"aliases"`
	Dossier   json.RawMessage       `json:"dossier"`
}

func (s Service) Process(ctx context.Context, job worker.Job) error {
	if s.Store == nil {
		return &worker.JobError{Code: "provider_not_configured"}
	}
	return s.run(ctx, job.OwnerID, &job)
}

func (s Service) RefreshNow(ctx context.Context, scope memory.Scope) (PersonaView, error) {
	if !scope.IsOwner || !scope.OwnerID.Valid() {
		return PersonaView{}, memory.ErrForbidden
	}
	if s.Store == nil || s.Gateway == nil {
		return PersonaView{}, ErrPersonaAIUnavailable
	}
	release, err := graphintel.AcquireManualGuard("persona", scope.OwnerID, InteractiveHourlyCalls)
	if errors.Is(err, graphintel.ErrGraphRunInFlight) {
		return PersonaView{}, ErrPersonaRunInFlight
	}
	if err != nil {
		return PersonaView{}, ErrPersonaRateLimited
	}
	defer release()
	if err = s.run(ctx, scope.OwnerID, nil); err != nil {
		return PersonaView{}, err
	}
	return s.Get(ctx, scope)
}

func (s Service) run(ctx context.Context, owner memory.ID, job *worker.Job) error {
	now := s.now()
	var previous string
	if job != nil {
		old, err := s.Store.ReadPersona(ctx, owner)
		if err != nil {
			return err
		}
		if old.BuiltAt != nil && now.Sub(*old.BuiltAt) < MinimumInterval {
			return s.Store.FinishPersonaJob(ctx, *job, false)
		}
		if old.Ready && !old.Stale {
			previous = old.InputHash
		}
	}
	ds, hash, err := s.Store.LoadPersonaDataset(ctx, owner, now)
	if err != nil {
		return err
	}
	if job != nil && hash != "" && hash == previous {
		return s.Store.FinishPersonaJob(ctx, *job, false)
	}
	d := BuildConceptualizationDossier(ds)
	if len(d.EvidenceMap) == 0 {
		if job != nil {
			return s.Store.FinishPersonaJob(ctx, *job, false)
		}
		return nil
	}
	refs := make([]memory.Ref, 0, len(d.EvidenceMap))
	for i := 1; i <= len(d.EvidenceMap); i++ {
		refs = append(refs, d.EvidenceMap["E"+strconv.Itoa(i)])
	}
	input := manifest{hash, Summarize(ds), d.EvidenceMap, json.RawMessage(d.PromptJSON)}
	record, err := json.Marshal(input)
	if err != nil {
		return err
	}
	instructions := prompts.Must("persona-mirror")
	var output, model string
	if job != nil {
		if s.Generator == nil {
			return &worker.JobError{Code: "provider_not_configured"}
		}
		saved, raw, err := s.Generator.GenerateForJob(ctx, *job, "persona", instructions, d.PromptJSON, record, refs)
		if err != nil {
			return err
		}
		// Never reinterpret paid output using a later dossier's alias table.
		var original manifest
		if err = json.Unmarshal(saved, &original); err != nil {
			return err
		}
		if original.InputHash != hash {
			return s.Store.FinishPersonaJob(ctx, *job, false)
		}
		input = original
		output = raw
		if s.Results != nil {
			paid, err := s.Results.SavedResult(ctx, *job)
			if err != nil {
				return err
			}
			if paid != nil {
				model = paid.Model
			}
		}
	} else {
		id := memory.NewID()
		req := modelcall.Request{
			OwnerID: owner, ExecutionID: id, RootExecutionID: id,
			Function: "persona", Stage: "answer", ProviderID: "auto",
			Instructions: instructions, Schema: prompts.MustSchema("persona-mirror"), ModeFallback: true,
			ContextBuilderVersion: "persona-mirror-v1", Prompt: record, ModelInput: d.PromptJSON, Refs: refs,
			Policy: modelcall.InteractivePolicy{
				Kind: "ontology", Token: string(memory.NewID()), Origin: now.UTC().Format(time.RFC3339Nano), AgentID: "archivist",
				Usage: modelcall.Usage{Purpose: "persona", Tier: "light", MemoryRefs: refs},
			},
		}
		paid, err := s.Gateway.Call(modelcall.Timed(ctx, "persona"), req)
		if errors.Is(err, modelcall.ErrNotConfigured) || errors.Is(err, modelcall.ErrNotAvailable) {
			return ErrPersonaAIUnavailable
		}
		if errors.Is(err, modelcall.ErrRateLimited) {
			return ErrPersonaRateLimited
		}
		if err != nil {
			return err
		}
		output, model = paid.Output, paid.Model
	}
	mirror, used, ok := ParseMirrorOutput(output, input.Aliases)
	if !ok || len(mirror.WorkingAdviceForTeam) < 3 || len(mirror.WorkingAdviceForTeam) > 5 {
		if job != nil {
			if err := s.Store.FinishPersonaJob(ctx, *job, true); err != nil {
				return err
			}
			return &worker.JobError{Code: "persona_output_invalid", Retry: true}
		}
		return memory.ErrInvalid
	}
	row := Snapshot{PersonaView: PersonaView{Ready: true, BuiltAt: &now, Model: model, Mirror: &mirror, Stats: input.Stats}, Refs: used, InputHash: hash}
	return s.Store.SavePersona(ctx, owner, row, job)
}
