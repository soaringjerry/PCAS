package teamtools

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

type graphReceiptStore struct {
	*fakeToolsStore
	edge     workspace.KnowledgeGraphEdge
	insights []graphintel.Insight
}

func (f *graphReceiptStore) ResolveGraphEntityKey(_ context.Context, _ memory.Scope, _ workspace.Agent, name string) (string, error) {
	return name, nil
}

func (f *graphReceiptStore) ReadGraphSubgraph(_ context.Context, _ memory.Scope, _ workspace.Agent, _ *string, key string, _, _ int) (workspace.KnowledgeSubgraph, error) {
	return workspace.KnowledgeSubgraph{CenterKey: key, Edges: []workspace.KnowledgeGraphEdge{f.edge}}, nil
}

func (f *graphReceiptStore) ReadGraphPath(context.Context, memory.Scope, workspace.Agent, *string, string, string) (workspace.KnowledgePathResult, error) {
	return workspace.KnowledgePathResult{Found: true, Edges: []workspace.KnowledgeGraphEdge{f.edge}}, nil
}

func (f *graphReceiptStore) ListGraphInsights(context.Context, memory.Scope, workspace.Agent, *string, string) ([]graphintel.Insight, error) {
	return f.insights, nil
}

func TestGraphDispatchRecordsAuthorizedEvidenceIndependentOfPreviews(t *testing.T) {
	claim := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 3}
	focus := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 7}
	other := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 5}
	store := &graphReceiptStore{
		fakeToolsStore: &fakeToolsStore{sources: map[string]SourceDetail{}},
		insights: []graphintel.Insight{
			{EntityKey: "alpha", EntityName: "Alpha", EvidenceRefs: []memory.Ref{focus}},
			{EntityKey: "beta", EntityName: "Beta", EvidenceRefs: []memory.Ref{other}},
		},
	}
	evidence := []memory.Ref{claim}
	for i := 1; i <= 3; i++ {
		ref := memory.Ref{ID: memory.NewID(), Kind: memory.SourceKind, Version: i}
		store.sources[string(ref.ID)] = SourceDetail{ID: string(ref.ID), Version: i}
		evidence = append(evidence, ref)
	}
	store.edge = workspace.KnowledgeGraphEdge{
		EvidenceRefs: append(slices.Clone(evidence), claim),
		// Bare IDs, even valid ones, do not prove a versioned read.
		EvidenceClaimIDs: []string{string(other.ID)},
	}
	for _, shared := range []bool{false, true} {
		cfg := SessionConfig{Deps: Dependencies{Store: store}, Sources: map[string]workspace.DeskSourceItem{}}
		if shared {
			// Existing dependencies neither imply nor suppress a dispatch.
			cfg.Dependencies = &[]memory.Ref{other, claim}
		}
		s := NewSession(cfg)
		check := func(args string, want []memory.Ref) {
			t.Helper()
			raw, tr := s.Execute(t.Context(), ai.ToolCall{Name: "archivist_investigate_graph", Arguments: json.RawMessage(args)})
			if tr.Error != "" || tr.Count != 1 || !slices.Equal(tr.MemoryRefs, want) || tr.DiaryRefs != nil {
				t.Fatalf("unexpected graph evidence for %s: %+v", args, tr)
			}
			wire, err := json.Marshal(tr)
			if err != nil {
				t.Fatal(err)
			}
			for _, ref := range want {
				if strings.Contains(string(wire)+raw, string(ref.ID)) {
					t.Fatal("private receipt leaked to serialized trace or model")
				}
			}
		}
		check(`{"mode":"neighborhood","entity":"alpha"}`, append(slices.Clone(evidence), focus))
		if len(cfg.Sources) != 2 {
			t.Fatal("recording all evidence must not create more source previews")
		}
		check(`{"mode":"path","entity":"alpha","target":"beta"}`, evidence)
		check(`{"mode":"insights","entity":"beta"}`, []memory.Ref{other})
		if shared && !slices.Equal(*cfg.Dependencies, append(append([]memory.Ref{other}, evidence...), focus)) {
			t.Fatal("unexpected change to shared dependency collection")
		}
	}
}
