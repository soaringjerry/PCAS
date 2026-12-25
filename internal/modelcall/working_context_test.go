package modelcall

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
)

type stubVaultPrivacy struct {
	vault map[memory.ID]bool
}

func (s stubVaultPrivacy) HasVaultRefs(_ context.Context, _ memory.ID, refs []memory.Ref) (bool, error) {
	for _, r := range refs {
		if s.vault[r.ID] {
			return true, nil
		}
	}
	return false, nil
}

func (s stubVaultPrivacy) RecordPrivacyBlock(context.Context, DirectRequest, []PrivacyBlockEvent) error {
	return nil
}

func TestGuardProbeBlocksVaultCloudLeakEvenWithoutContextGateway(t *testing.T) {
	vaultRef := memory.Ref{ID: memory.NewID(), Version: 1, Kind: memory.ClaimKind}
	gw := New(nil, nil, nil, nil).WithPrivacyGuard(stubVaultPrivacy{
		vault: map[memory.ID]bool{vaultRef.ID: true},
	})
	exec := gw.guardProbe(
		Request{OwnerID: memory.NewID(), ContextGateway: nil},
		ai.Provider{ID: "cloud", Protocol: "openai", BaseURL: "https://api.example.org/v1"},
		func(context.Context, ai.ToolCall) (string, ai.ToolTrace) {
			return `{"secret":"sensitive"}`, ai.ToolTrace{
				Tool:       "archivist_search",
				Role:       "archivist",
				MemoryRefs: []memory.Ref{vaultRef},
			}
		},
	)
	out, tr := exec(t.Context(), ai.ToolCall{Name: "archivist_search"})
	if tr.Error != "access_denied" || out != `{"error":"access denied"}` {
		t.Fatalf("expected vault leak blocked without ContextGateway, got out=%q trace=%+v", out, tr)
	}
}

func TestBackgroundCuriositySearchSkipsCoolingProviderAndUsesBackgroundGate(t *testing.T) {
	reg := &ai.Registry{SettingsPath: filepath.Join(t.TempDir(), "search.json")}
	for _, cfg := range []ai.SearchConfig{
		{ID: "brave-1", Provider: "brave", BaseURL: "https://cooling.example.org/search", Enabled: true, APIKey: "k1"},
		{ID: "brave-2", Provider: "brave", BaseURL: "https://healthy.example.org/search", Enabled: true, APIKey: "k2"},
	} {
		if _, err := reg.UpsertSearchProvider(cfg); err != nil {
			t.Fatal(err)
		}
	}
	targets, err := reg.SearchTargets("")
	if err != nil || len(targets) != 2 {
		t.Fatalf("expected 2 search targets, got %v %v", len(targets), err)
	}
	f := &bgCoordinatedDirectFixture{
		directFixture: directFixture{},
		coolingIDs:    map[string]bool{targets[0].Provider().ID: true},
		targets:       targets,
		searchHits:    []ai.SearchHit{{Title: "ok", URL: "https://example.org/doc"}},
	}
	gw := New(f, nil, nil, nil).WithDirectCalls(f, &f.directFixture)
	hits, err := gw.CallWebSearch(t.Context(), memory.NewID(), memory.NewID(), memory.NewID(), "curiosity", "fictitious query", 3)
	if err != nil || len(hits) != 1 {
		t.Fatalf("expected healthy curiosity search hit, got hits=%v err=%v", hits, err)
	}
	if f.searchCalls.Load() != 1 {
		t.Fatalf("expected cooling provider skipped from parallel fan-out (1 call), got %d", f.searchCalls.Load())
	}
	if f.gateAcquired.Load() != 1 || f.prepareCalls.Load() != 1 {
		t.Fatalf("expected curiosity web_search to enforce background gate & pacing, got gate=%d prepare=%d", f.gateAcquired.Load(), f.prepareCalls.Load())
	}
}
