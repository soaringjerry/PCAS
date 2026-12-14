package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

type sweepStore struct {
	entities []OntologyDigestEntity
	report   OntologyAuditReport
	saves    int
	limit    int
}

func (s *sweepStore) ReadUnknownOntologyDigest(_ context.Context, _ memory.Scope, limit int) (OntologyDigest, error) {
	s.limit = limit
	return OntologyDigest{Entities: s.entities}, nil
}

func (s *sweepStore) ReadOntologyReport(context.Context, memory.Scope) (OntologyAuditReport, error) {
	return s.report, nil
}

func (s *sweepStore) SaveLLMOntologyProposals(_ context.Context, _ memory.Scope, items []OntologyLLMProposalInput) (int, error) {
	s.saves++
	for _, p := range items {
		s.report.Pending = append(s.report.Pending, OntologyProposal{ID: "proposal-" + p.SourceEntityID, SourceEntityID: p.SourceEntityID,
			SourceKind: "unknown", Action: p.Action, Origin: p.Origin, TargetEntityID: p.TargetEntityID, Confidence: p.Confidence, Payload: OntologyProposalPayload{NewType: p.NewType}})
	}
	return len(items), nil
}

func (s *sweepStore) ApplyOntologyProposal(_ context.Context, _ memory.Scope, id string) (OntologyProposal, error) {
	for i, p := range s.report.Pending {
		if p.ID == id {
			s.report.Pending = append(s.report.Pending[:i], s.report.Pending[i+1:]...)
			p.State = "applied"
			s.report.Applied = append(s.report.Applied, p)
			s.report.Metrics.UnknownEntities--
			return p, nil
		}
	}
	return OntologyProposal{}, memory.ErrNotFound
}

type sweepModel func([]OntologyDigestEntity) (*modelcall.PaidResult, error)

func (m sweepModel) SelectOntologyProvider() (ai.Provider, bool) {
	return ai.Provider{ID: "fake"}, true
}
func (m sweepModel) CallOntologyModel(_ context.Context, _ memory.Scope, _ ai.Provider, _ prompts.Definition, raw json.RawMessage) (*modelcall.PaidResult, error) {
	var in OntologyDigest
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	return m(in.Entities)
}

func TestUnknownSweepPreviewsAndAppliesUniqueTwinsWithoutAI(t *testing.T) {
	scope := memory.Scope{OwnerID: memory.NewID(), PrincipalID: "owner", IsOwner: true}
	s := &sweepStore{entities: []OntologyDigestEntity{
		{EntityID: "org", Name: "星桥科技", Kind: "unknown"},
		{EntityID: "city", Name: "广州市", Kind: "unknown"},
		{EntityID: "email", Name: "jane.doe@example.com", Kind: "unknown"},
		{EntityID: "dup", Name: "ACME   INC.", Kind: "unknown"},
		{EntityID: "main", Name: "艾克米", Kind: "organization", Aliases: []string{"Acme Ltd"}},
		{EntityID: "blank", Name: "对方", Kind: "unknown"},
	}}
	s.report.Metrics.UnknownEntities = 5
	s.report.Pending = []OntologyProposal{{ID: "external", SourceEntityID: "other", SourceKind: "unknown", Action: "retype", Confidence: 0.99}}
	opts := OntologyUnknownSweepOptions{DryRun: true, AutoApply: true, UseAI: true}
	preview, err := RunOntologyUnknownSweep(t.Context(), scope, s, nil, opts)
	if err != nil || preview.ScannedUnknowns != 5 || preview.ProposedRetypes != 3 || preview.ProposedMerges != 1 || preview.RemainingUnknowns != 5 ||
		len(preview.SampleProposals) != 4 || s.saves != 0 || preview.AutoApplied != 0 || len(s.report.Applied) != 0 || s.limit != 528 {
		t.Fatal(preview, err)
	}
	opts.DryRun = false
	opts.UseAI = false
	model := sweepModel(func([]OntologyDigestEntity) (*modelcall.PaidResult, error) { t.Fatal("AI disabled"); return nil, nil })
	got, err := RunOntologyUnknownSweep(t.Context(), scope, s, model, opts)
	if err != nil || got.AutoApplied != 4 || len(got.AppliedProposalIDs) != 4 || got.RemainingUnknowns != 1 || len(got.Report.Pending) != 1 || got.Report.Pending[0].ID != "external" {
		t.Fatal(got, err)
	}
	for _, p := range got.Report.Applied {
		if p.Confidence < 0.92 || p.Origin != "auto_audit" {
			t.Fatal(p)
		}
		want := map[string]string{"city": "place", "org": "organization", "email": "person"}
		if p.SourceEntityID == "dup" {
			if p.TargetEntityID != "main" || p.Action != "merge" {
				t.Fatal(p)
			}
		} else if p.Payload.NewType != want[p.SourceEntityID] {
			t.Fatal(p)
		}
	}
}

func TestUnknownSweepUsesLocalIndicesAndOnlyAppliesAtThreshold(t *testing.T) {
	scope := memory.Scope{OwnerID: memory.NewID(), IsOwner: true, PrincipalID: "owner"}
	s := &sweepStore{entities: []OntologyDigestEntity{{EntityID: "rule", Name: "Example LLC", Kind: "unknown"}}}
	for i := 0; i < 161; i++ {
		name := fmt.Sprintf("unresolved-%d", i)
		s.entities = append(s.entities, OntologyDigestEntity{EntityID: name, Name: name, Kind: "unknown"})
	}
	s.report.Metrics.UnknownEntities = 162
	seen := map[string]bool{}
	calls := 0
	model := sweepModel(func(batch []OntologyDigestEntity) (*modelcall.PaidResult, error) {
		if len(batch) > 22 || len(batch) == 0 || s.saves == 0 {
			t.Fatal("invalid batch", len(batch))
		}
		calls++
		for i, e := range batch {
			if seen[e.Name] || e.N != i+1 || !strings.HasPrefix(e.Name, "unresolved-") {
				t.Fatal(e)
			}
			seen[e.Name] = true
		}
		return &modelcall.PaidResult{InputTokens: 8, OutputTokens: 3, Cost: 0.125, Output: `{"proposals":[
			{"action":"retype","source":1,"newType":"place","confidence":0.90,"reason":"place"},
			{"action":"retype","source":2,"newType":"topic","confidence":0.89,"reason":"topic"},
			{"action":"retype","source":1,"newType":"person","confidence":0.99,"reason":"duplicate"},
			{"action":"retype","source":99,"newType":"person","confidence":0.99,"reason":"missing"},
			{"action":"reparent","source":3,"target":4,"confidence":0.99,"reason":"outside sweep"}
		]}`}, nil
	})
	got, err := RunOntologyUnknownSweep(t.Context(), scope, s, model, OntologyUnknownSweepOptions{AutoApply: true, UseAI: true, MaxBatches: 8})
	if err != nil || calls != 8 || len(seen) != 161 || got.AIIncomplete || got.AutoApplied != 9 || len(got.Report.Pending) != 8 || got.ProposedRetypes != 17 || got.ProposedMerges != 0 ||
		got.Cost != 1 || got.InputTokens != 64 || got.OutputTokens != 24 || got.RemainingUnknowns != 153 || s.limit != 480 {
		t.Fatal(got, calls, err)
	}
	for _, p := range got.Report.Pending {
		if p.Confidence != 0.89 {
			t.Fatal(p)
		}
	}
}

func TestUnknownSweepBoundsAICallsAndReportsUnscannedSources(t *testing.T) {
	scope := memory.Scope{OwnerID: memory.NewID(), IsOwner: true}
	for _, tc := range []struct{ maxBatches, wantCalls, wantLimit int }{
		{0, 12, 528},
		{25, 24, 1056},
	} {
		s := &sweepStore{}
		for i := 0; i < tc.wantCalls*22+1; i++ {
			name := fmt.Sprintf("unresolved-%d", i)
			s.entities = append(s.entities, OntologyDigestEntity{EntityID: name, Name: name, Kind: "unknown"})
		}
		calls := 0
		model := sweepModel(func(batch []OntologyDigestEntity) (*modelcall.PaidResult, error) {
			calls++
			if len(batch) != 22 {
				t.Fatalf("batch %d has %d unknowns, want 22", calls, len(batch))
			}
			return &modelcall.PaidResult{Output: `{"proposals":[]}`}, nil
		})
		got, err := RunOntologyUnknownSweep(t.Context(), scope, s, model, OntologyUnknownSweepOptions{UseAI: true, MaxBatches: tc.maxBatches})
		if err != nil || calls != tc.wantCalls || s.limit != tc.wantLimit || !got.AIIncomplete {
			t.Fatalf("maxBatches=%d: calls=%d limit=%d incomplete=%t err=%v", tc.maxBatches, calls, s.limit, got.AIIncomplete, err)
		}
	}
}

func TestUnknownSweepOnlyBlocksAutoApplyForHighConfidenceCompetitors(t *testing.T) {
	scope := memory.Scope{OwnerID: memory.NewID(), IsOwner: true}
	for _, tc := range []struct {
		confidence  float64
		wantApplied int
	}{
		{0.89, 1},
		{0.90, 0},
	} {
		s := &sweepStore{entities: []OntologyDigestEntity{{EntityID: "u", Kind: "unknown", Name: "Example LLC"}}}
		s.report.Metrics.UnknownEntities = 1
		s.report.Pending = []OntologyProposal{{
			ID: "older", SourceEntityID: "u", SourceKind: "unknown", Action: "merge",
			TargetEntityID: "other", TargetKind: "organization", Confidence: tc.confidence,
		}}
		got, err := RunOntologyUnknownSweep(t.Context(), scope, s, nil, OntologyUnknownSweepOptions{AutoApply: true})
		if err != nil || got.AutoApplied != tc.wantApplied || got.Skipped != 1-tc.wantApplied ||
			len(got.Report.Pending) != 2-tc.wantApplied || got.Report.Pending[0].ID != "older" {
			t.Fatalf("competing confidence %.2f: %+v, %v", tc.confidence, got, err)
		}
	}
}

func TestUnknownSweepIncludesCompetingAliasesAndRejectsTypedSources(t *testing.T) {
	scope := memory.Scope{OwnerID: memory.NewID(), IsOwner: true, PrincipalID: "owner"}
	s := &sweepStore{entities: []OntologyDigestEntity{
		{EntityID: "u", Kind: "unknown", Name: "Example", Aliases: []string{"North Bridge"}},
		{EntityID: "p", Kind: "person", Name: "EXAMPLE"},
		{EntityID: "t", Kind: "place", Name: "North", Aliases: []string{"north  bridge"}},
	}}
	// Typed candidates can use all remaining slots in the 80-entity context.
	for i := 0; i < 77; i++ {
		name := fmt.Sprintf("candidate-%d", i)
		s.entities = append(s.entities, OntologyDigestEntity{EntityID: name, Name: name, Kind: "person", Aliases: []string{"Example"}})
	}
	model := sweepModel(func(batch []OntologyDigestEntity) (*modelcall.PaidResult, error) {
		if len(batch) != 80 || batch[0].Kind != "unknown" {
			t.Fatal(batch)
		}
		return &modelcall.PaidResult{Output: `{"proposals":[
			{"action":"retype","source":2,"newType":"topic","confidence":0.99,"reason":"typed source"},
			{"action":"merge","source":1,"target":80,"confidence":0.93,"reason":"supported by context"}
		]}`}, nil
	})
	got, err := RunOntologyUnknownSweep(t.Context(), scope, s, model, OntologyUnknownSweepOptions{UseAI: true})
	if err != nil || got.ProposedMerges != 1 || got.ProposedRetypes != 0 || got.AutoApplied != 0 || len(got.Report.Pending) != 1 || got.Report.Pending[0].TargetEntityID != "t" {
		t.Fatal(got, err)
	}
}

func TestUnknownSweepKeepsRulesWhenModelFails(t *testing.T) {
	s := &sweepStore{entities: []OntologyDigestEntity{{EntityID: "u", Kind: "unknown", Name: "星桥集团"}, {EntityID: "v", Kind: "unknown", Name: "North"}}}
	scope := memory.Scope{OwnerID: memory.NewID(), IsOwner: true, PrincipalID: "owner"}
	s.report.Metrics.UnknownEntities = 2
	model := sweepModel(func([]OntologyDigestEntity) (*modelcall.PaidResult, error) { return nil, ErrOntologyAIUnavailable })
	got, err := RunOntologyUnknownSweep(t.Context(), scope, s, model, OntologyUnknownSweepOptions{UseAI: true, AutoApply: true})
	if err != nil || !got.AIIncomplete || got.AutoApplied != 1 || got.RemainingUnknowns != 1 {
		t.Fatal(got, err)
	}
}
