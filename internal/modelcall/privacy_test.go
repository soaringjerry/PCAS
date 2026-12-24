package modelcall

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

func TestPrivacyFilterEvidenceIsInternalAndBoundToTheCaptureTime(t *testing.T) {
	ctx := WithPrivacyTracking(t.Context())
	record := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 2}
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			CountFilteredRef(ctx, record)
			_ = privacyEvents(ctx, "concurrent")
		})
	}
	wg.Wait()
	CountFilteredRef(ctx, memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind})
	event := privacyEvents(ctx, "answer")[0]
	CountFilteredRef(ctx, memory.Ref{ID: memory.NewID(), Kind: memory.SourceKind, Version: 1})
	if event.Count != 13 || len(event.FilteredRefs) != 1 || event.FilteredRefs[0] != record ||
		len(privacyEvents(ctx, "next")[0].FilteredRefs) != 2 {
		t.Fatal(event)
	}
	raw, err := json.Marshal(event)
	if err != nil || strings.Contains(string(raw), string(record.ID)) || strings.Contains(string(raw), "Refs") {
		t.Fatal("filter evidence entered public event metadata", err)
	}
}

type vaultGuard struct{ blocks []PrivacyBlockEvent }

func (*vaultGuard) HasVaultRefs(context.Context, memory.ID, []memory.Ref) (bool, error) {
	return true, nil
}
func (g *vaultGuard) RecordPrivacyBlock(_ context.Context, r DirectRequest, events []PrivacyBlockEvent) error {
	if r.InputPreview != "" || len(r.Refs) > 0 {
		return errors.New("unexpected content")
	}
	g.blocks = append(g.blocks, events...)
	return nil
}
func TestVaultStopsBeforeReservationAndDisablesLocalSearch(t *testing.T) {
	f := &generationFixture{provider: ai.Provider{ID: "default", Protocol: "openai", Local: true, BaseURL: "https://example.org", Model: "test"}}
	guard := &vaultGuard{}
	g := New(f, f, f, f).WithPrivacyGuard(guard)
	r := generationRequest()
	r.Refs = []memory.Ref{{ID: memory.NewID()}}
	r.Search = true
	ctx := WithExecution(context.Background(), r)
	CountFiltered(ctx, 4)
	if _, err := g.Call(ctx, r); !errors.Is(err, ErrVaultCloudBlocked) || f.calls+f.reservations != 0 || len(guard.blocks) != 2 || guard.blocks[0].Count != 4 {
		t.Fatal(err, guard.blocks)
	}
	f.provider.BaseURL = "http://localhost:9090"
	if _, err := g.Call(ctx, r); err != nil || f.calls != 1 || f.mode.Search || f.prepared.Search {
		t.Fatal(err, f.calls)
	}
}
func TestVaultStopsAllDirectOperationsBeforeBegin(t *testing.T) {
	ctx := context.Background()
	f := &directFixture{}
	guard := &vaultGuard{}
	g := directGateway(f).WithPrivacyGuard(guard)
	r := directRequest(ai.Provider{Embedding: true, Transcription: true, Protocol: "openai", BaseURL: "https://example.org"})
	r.RequireLocal = true
	r.Instructions = prompts.Must("organize")
	_, e1 := g.CallEmbedding(ctx, r, []string{"fixture"})
	_, _, e2 := g.CallVision(ctx, r, ai.Image{})
	_, _, _, e3 := g.CallTranscription(ctx, r, strings.NewReader("test"), "test", 1)
	for _, err := range []error{e1, e2, e3} {
		if !errors.Is(err, ErrVaultCloudBlocked) {
			t.Fatal(err)
		}
	}
	if len(guard.blocks) != 3 || len(f.events) != 0 {
		t.Fatal(guard.blocks, f.events)
	}
}

func TestVaultSearchRejectedBeforeChoosingTargets(t *testing.T) {
	guard := &vaultGuard{}
	ctx := WithExecution(context.Background(), Request{OwnerID: "owner", RequireLocal: true})
	g := New(nil, nil, nil, nil).WithPrivacyGuard(guard)
	if _, err := g.CallWebSearch(ctx, "owner", "exec", "root", "", "test", 1); !errors.Is(err, ErrVaultCloudBlocked) || len(guard.blocks) != 1 {
		t.Fatal(err, guard.blocks)
	}
}
