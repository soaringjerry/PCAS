package teamtools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
)

func TestChannelOverviewFitsToolBudgetAndResolvesTopicSamples(t *testing.T) {
	ds := persona.Dataset{Now: time.Now(), Timezone: "Asia/Shanghai"}
	topics := []string{"爵士钢琴", "森林徒步", "夜景摄影", "游戏设计", "solar power", "tasty noodles", "science fiction", "mountain biking"}
	for i := range 1000 {
		ds.Records = append(ds.Records, persona.ObservationRecord{Ref: memory.Ref{Kind: memory.SourceKind, ID: memory.NewID(), Version: 1}, Connector: "x", SubKind: "like", AuthorOrPeer: fmt.Sprintf("@person%d", i%12), At: ds.Now.AddDate(0, 0, -i%100), Text: strings.Repeat(topics[i%8]+" ", 100)})
	}
	src := map[string]workspace.DeskSourceItem{}
	sess := NewSession(SessionConfig{Sources: src, Deps: Dependencies{Store: &fakeToolsStore{overview: ds}}})
	out, tr := sess.Execute(t.Context(), ai.ToolCall{Name: "scout_check_x", Arguments: json.RawMessage(`{"query":" "}`)})
	var v struct {
		Clusters []struct {
			Trend   string
			Samples []struct{ Ref string }
		}
		TopAuthors []struct{ SampleRef string }
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || len(out) > MaxToolOutputBytes || tr.Count != 1000 || len(v.Clusters) < 6 || len(v.Clusters) > 8 || len(v.TopAuthors) == 0 || uuidRe.MatchString(out) {
		t.Fatal(err, len(out), len(v.Clusters), tr)
	}
	for _, c := range v.Clusters {
		if len(c.Samples) == 0 || c.Trend == "" {
			t.Fatal(c)
		}
		for _, item := range c.Samples {
			if src[item.Ref].SourceID == "" {
				t.Fatal(item)
			}
		}
	}
	for _, a := range v.TopAuthors {
		if src[a.SampleRef].SourceID == "" {
			t.Fatal(a)
		}
	}
}

func TestPersonaCitationUsesCurrentClaimVersion(t *testing.T) {
	ref := memory.Ref{ID: memory.NewID(), Version: 2, Kind: memory.ClaimKind}
	sent := map[string]workspace.Memory{"M1": {ID: string(ref.ID), Version: 1}}
	var deps []memory.Ref
	data := PersonaData{
		Mirror:   &persona.PersonaMirror{Headline: "Practice [E4]"},
		Evidence: []persona.PersonaEvidencePreview{{Ref: ref, Alias: "E4", Excerpt: "drawing", Current: true}},
		Memories: map[memory.Ref]workspace.Memory{ref: {ID: string(ref.ID), Version: ref.Version}},
	}
	sess := NewSession(SessionConfig{Sent: sent, Dependencies: &deps, Deps: Dependencies{Store: &fakeToolsStore{persona: data}}})
	for range 2 {
		out, tr := sess.Execute(t.Context(), ai.ToolCall{Name: "archivist_read_persona"})
		if tr.Count != 1 || !strings.Contains(out, "Practice [M2]") || sent["M2"].Version != 2 || len(deps) != 1 || deps[0] != ref {
			t.Fatal(out, sent, deps)
		}
	}
}
