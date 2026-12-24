package modelcall

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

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
