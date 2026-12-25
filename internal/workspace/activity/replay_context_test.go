package activity

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestNativeContextExportPreservesOriginalPrivacy(t *testing.T) {
	for _, drawer := range []string{"vault", "private", "system_self"} {
		ref := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 1}
		// The current drawer is less restrictive than the historical one.
		input := ReplayInput{ID: "example", Query: "sentinel owner question",
			ContextEvents: []memory.ContextEvent{{Seq: 1, Action: "admit", Drawer: drawer, Source: "vector_seed", Ref: ref, Layer: "L4a", Note: "sentinel observation", Role: "sentinel role"}},
			References:    []ReplayReference{(ReplayReference{RecallRef: ref, Privacy: "work", Kind: "claim", Alias: "M1", Source: "reference", DetailKey: "sentinel selector"}).WithPreview("sentinel body")},
		}
		b := BuildReplayBundle(input)
		raw, err := json.Marshal(b)
		if err != nil || strings.Contains(string(raw), "sentinel") || strings.Contains(string(raw), string(ref.ID)) || len(b.ContextEvents) != 1 || len(b.PrivacyBlocks) > 0 {
			t.Fatal(drawer, err, string(raw))
		}
		if b.WithGraphKeys().Query.Text != input.Query {
			t.Fatal("owner lost question")
		}
	}
}

func TestContextReplayRejectsBrokenOrderWithoutDroppingLegacyData(t *testing.T) {
	in := ReplayInput{RequestMeta: []byte(`{"contextEvents":[{"seq":7,"action":"block"}]}`), References: []ReplayReference{{Privacy: "work", Kind: "claim", Label: "Example"}}}
	in.ReadContextEvents()
	b := BuildReplayBundle(in).WithGraphKeys()
	if len(b.ContextEvents) != 0 || !b.Coverage.Partial || len(b.MemoryDetails) != 1 || b.MemoryDetails[0].Label != "Example" {
		t.Fatal("invalid journal damaged fallback")
	}
}

func TestReplayBundleProjectsAnchorSelfLeafContextEventsIntoGuardSelfNotes(t *testing.T) {
	leafRef := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 1}
	entityRef := memory.Ref{ID: memory.NewID(), Kind: memory.EntityKind, Version: 1}
	in := ReplayInput{
		ID:    "self-leaf-anchor",
		Query: "hello",
		ContextEvents: []memory.ContextEvent{
			{Seq: 1, Action: "admit", Ref: leafRef, ParentRef: entityRef, Source: "self_leaf", Drawer: "system_self", Round: 1, ToolIndex: 0},
		},
	}
	b := BuildReplayBundle(in)
	if len(b.SelfNotes) != 1 || b.SelfNotes[0].StageID != "guard" || b.SelfNotes[0].Source != "related" || b.SelfNotes[0].Hits != 1 {
		t.Fatalf("expected 1 guard self-leaf note from anchor ContextEvent, got %+v", b.SelfNotes)
	}
}
