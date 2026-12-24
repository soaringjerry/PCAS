package teamtools

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestDispatchCapturesOnlyItsOwnReadsAcrossSharedAliases(t *testing.T) {
	claims := []memory.Ref{
		{Kind: memory.ClaimKind, ID: memory.NewID(), Version: 4},
		{Kind: memory.ClaimKind, ID: memory.NewID(), Version: 2},
	}
	refs := []memory.Ref{
		{Kind: memory.SourceKind, ID: memory.NewID(), Version: 1},
		{Kind: memory.SourceKind, ID: memory.NewID(), Version: 3},
	}
	st := &fakeToolsStore{claimSources: map[string][]SourceDetail{}, sources: map[string]SourceDetail{}}
	sent := map[string]workspace.Memory{}
	sources := map[string]workspace.DeskSourceItem{}
	for i, ref := range refs {
		claim := claims[i]
		src := SourceDetail{ID: string(ref.ID), Version: ref.Version, Title: "Project review"}
		st.claimSources[string(claim.ID)] = []SourceDetail{src}
		st.sources[src.ID] = src
		sent[fmt.Sprintf("M%d", i+1)] = workspace.Memory{ID: string(claim.ID), Version: claim.Version}
		sources[fmt.Sprintf("S%d", i+1)] = workspace.DeskSourceItem{SourceID: src.ID, SourceVersion: src.Version}
	}
	session := NewSession(SessionConfig{Deps: Dependencies{Store: st}, Sent: sent, Sources: sources})
	read := func(alias string) ai.ToolTrace {
		_, trace := session.Execute(t.Context(), ai.ToolCall{
			Name: "archivist_read_evidence", Arguments: json.RawMessage(fmt.Sprintf(`{"ref":%q}`, alias)),
		})
		return trace
	}
	var wg sync.WaitGroup
	for i, ref := range refs {
		for _, prefix := range []string{"M", "S"} {
			wg.Go(func() {
				want := []memory.Ref{ref}
				if prefix == "M" {
					want = []memory.Ref{claims[i], ref}
				}
				for range 3 {
					trace := read(fmt.Sprintf("%s%d", prefix, i+1))
					if trace.Error != "" || !slices.Equal(trace.MemoryRefs, want) {
						t.Errorf("incorrect read evidence for %s%d: %+v", prefix, i+1, trace)
					}
					raw, err := json.Marshal(trace)
					if err != nil || strings.Contains(string(raw), string(ref.ID)) || strings.Contains(string(raw), string(claims[i].ID)) {
						t.Error("internal dispatch ids must not appear in trace JSON", err)
					}
				}
			})
		}
	}
	wg.Wait()
	if tr := read("M404"); tr.Error == "" || tr.MemoryRefs != nil {
		t.Fatal("failed tool read retained evidence", tr)
	}
}
