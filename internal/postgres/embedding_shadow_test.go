package postgres

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestEmbeddingCutoverRequiresCurrentCoverageAndRetainsLegacy(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	in := input()
	in.Text = "Synthetic source"
	ref := mustIngest(t, s, scope, in).Ref
	if err := s.ProcessChunks(ctx, leaseStage(t, s, scope, ref, "source.chunk")); err != nil {
		t.Fatal(err)
	}
	const model = "shadow:fixture"
	raw := "[1" + strings.Repeat(",0", 1535) + "]"
	if _, err := s.Pool.Exec(ctx, `INSERT INTO embeddings SELECT owner_id,id,version,'legacy:fixture',1536,$2::vector FROM chunks WHERE source_id=$1`, string(ref.ID), raw); err != nil {
		t.Fatal(err)
	}
	if err := s.StartEmbeddingShadow(ctx, scope, model); err != nil {
		t.Fatal(err)
	}
	if err := s.StartEmbeddingShadow(ctx, scope, model); !errors.Is(err, memory.ErrConflict) {
		t.Fatal("duplicate start", err)
	}
	if err := s.CutoverEmbeddingShadow(ctx, scope, "halfvec3072", model); !errors.Is(err, memory.ErrConflict) {
		t.Fatal("premature cutover", err)
	}
	batch, err := s.ClaimEmbeddingBatch(ctx)
	if err != nil || batch == nil || len(batch.Refs) != 1 || batch.Texts[0] != in.Text {
		t.Fatal(batch, err)
	}
	v := make([]float32, 3072)
	v[0] = 1
	if err := s.SaveEmbeddingBatch(ctx, *batch, ai.EmbeddingBatch{Name: "batches/sample", State: "completed", Vectors: []memory.Embedding{{Model: model, Values: v}}}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.CutoverEmbeddingShadow(ctx, scope, "halfvec3072", model); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"halfvec3072", "legacy"} {
		if target == "legacy" {
			if err := s.CutoverEmbeddingShadow(ctx, scope, target, ""); err != nil {
				t.Fatal(err)
			}
		}
		values, selected := v, model
		if target == "legacy" {
			values, selected = v[:1536], "legacy:fixture"
		}
		hits, err := s.RecallWith(ctx, scope, memory.RecallRequest{Query: "unrelated", Mode: memory.Remember}, func(context.Context, memory.Scope, string) ([]float32, string, string, error) {
			return values, selected, "", nil
		})
		if err != nil || !slices.Contains(hits.Memories, ref) {
			t.Fatalf("%s vector-only chunk hit missing: %v %v", target, hits.Memories, err)
		}
		status, err := s.EmbeddingStatus(ctx, scope)
		if err != nil || !status.Ready || status.ActiveStore != target || status.Half != 1 || status.Legacy != 1 {
			t.Fatal(status, err)
		}
	}
}
