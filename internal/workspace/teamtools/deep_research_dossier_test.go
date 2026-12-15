package teamtools

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestDeepResearchReturnsCitableDossierWithoutConsultingSpecialist(t *testing.T) {
	owner := memory.NewID()
	at := time.Date(2026, 7, 14, 21, 0, 0, 0, time.UTC)
	store := &fakeToolsStore{
		memories: []workspace.Memory{{ID: string(memory.NewID()), Version: 1, Text: "AirAsia flight D7223", Trust: "stated"}},
		searchSrc: []SourceDetail{
			{ID: string(memory.NewID()), Version: 1, Connector: "gmail", Title: "AirAsia Big Sale", Body: "Limited time offer", ExpressedAt: &at, RecordedAt: at.Add(48 * time.Hour)},
			{ID: string(memory.NewID()), Version: 1, Connector: "file-import", Title: "AirAsia itinerary", Body: "Booking reference ABC123", RecordedAt: at},
		},
	}
	calls := 0
	gateway := modelcall.New(&stubProviders{}, &stubAccounting{}, &stubResults{}, &stubJournal{onPrepare: func(modelcall.Request) { calls++ }})
	ctx := modelcall.WithExecution(t.Context(), modelcall.Request{
		OwnerID: owner, ExecutionID: memory.NewID(), RootExecutionID: memory.NewID(),
		Function: "secretary", Policy: modelcall.InteractivePolicy{Kind: "secretary"},
	})
	sess := NewSession(SessionConfig{
		Deps: Dependencies{Store: store, Gateway: gateway}, AllowConsult: true,
		Scope: memory.Scope{OwnerID: owner, PrincipalID: "secretary", IsOwner: true},
		Agent: workspace.Agent{ID: "secretary"}, TurnID: string(memory.NewID()),
		Location: time.FixedZone("UTC+8", 8*60*60),
	})
	defs := sess.Tools()
	index := slices.IndexFunc(defs, func(d ai.ToolDef) bool { return d.Name == "archivist_deep_research" })
	if index < 0 {
		t.Fatal("missing deep research tool")
	}
	params := defs[index].Parameters
	props := params["properties"].(map[string]any)
	synthesize, _ := props["synthesize"].(map[string]any)
	if synthesize["type"] != "boolean" || synthesize["default"] != false || slices.Contains(params["required"].([]string), "synthesize") {
		t.Fatal("synthesis must be an optional boolean defaulting to false")
	}
	for _, args := range []string{
		`{"question":"Which flights?","queries":["AirAsia"]}`,
		`{"question":"Which flights?","queries":["AirAsia"],"synthesize":false}`,
	} {
		out, trace := sess.Execute(ctx, ai.ToolCall{Name: "archivist_deep_research", Arguments: json.RawMessage(args)})
		var got struct {
			Notice, Specialist, Report                    string
			MemoriesChecked, SourcesChecked, TotalScanned int
			ChannelCoverage                               map[string]int
			Citations                                     []string
			InventoryHeaders                              []struct {
				Ref, Channel, Date, Title, Snippet string
				LikelyPromo                        bool
			}
			Memories []struct{ Ref, Text string }
			Sources  []struct{ Ref, Excerpt string }
		}
		if calls != 0 || trace.Error != "" || json.Unmarshal([]byte(out), &got) != nil || got.Report != "" {
			t.Fatalf("calls=%d trace=%+v out=%s", calls, trace, out)
		}
		if got.Notice == "" || got.Specialist != "司卷" || got.MemoriesChecked != 1 || got.SourcesChecked != 2 || got.TotalScanned != 2 ||
			got.ChannelCoverage["Gmail 邮件"] != 1 || got.ChannelCoverage["文件导入"] != 1 || len(got.InventoryHeaders) != 2 {
			t.Fatal(out)
		}
		promo, ticket := got.InventoryHeaders[0], got.InventoryHeaders[1]
		if !promo.LikelyPromo || ticket.LikelyPromo || promo.Channel != "Gmail 邮件" || promo.Date != "2026-07-15 05:00" ||
			promo.Title != store.searchSrc[0].Title || promo.Snippet != store.searchSrc[0].Body || ticket.Date != promo.Date {
			t.Fatal(out)
		}
		if len(got.Memories) != 1 || got.Memories[0].Text != store.memories[0].Text || len(got.Sources) != 2 ||
			got.Sources[0].Ref != ticket.Ref || got.Sources[0].Excerpt != store.searchSrc[1].Body ||
			sess.cfg.Sent[got.Memories[0].Ref].ID != store.memories[0].ID || sess.cfg.Sources[ticket.Ref].SourceID != store.searchSrc[1].ID {
			t.Fatal(out)
		}
		if len(got.Citations) != 3 || !slices.Contains(got.Citations, got.Memories[0].Ref) ||
			!slices.Contains(got.Citations, promo.Ref) || !slices.Contains(got.Citations, ticket.Ref) {
			t.Fatal(out)
		}
	}
}

func TestDeepResearchFitsCompleteEvidenceEntriesWithinByteLimit(t *testing.T) {
	for _, extra := range []string{"", strings.Repeat("行程🛫<&\n\"", 120)} {
		store := &fakeToolsStore{}
		for range 25 {
			store.memories = append(store.memories, workspace.Memory{ID: string(memory.NewID()), Text: "trip" + extra})
		}
		for range 45 {
			store.searchSrc = append(store.searchSrc, SourceDetail{ID: string(memory.NewID()), Connector: "gmail", Title: "trip" + extra, Body: "trip" + extra})
		}
		sess := NewSession(SessionConfig{Deps: Dependencies{Store: store}})
		out, trace := sess.Execute(t.Context(), ai.ToolCall{Name: "archivist_deep_research", Arguments: json.RawMessage(`{"queries":["trip"]}`)})
		var got struct {
			MemoriesChecked, SourcesChecked, TotalScanned int
			Citations                                     []string
			InventoryHeaders, Memories, Sources           []json.RawMessage
		}
		if len(out) > MaxToolOutputBytes || json.Unmarshal([]byte(out), &got) != nil {
			t.Fatalf("invalid dossier (%d bytes)", len(out))
		}
		if trace.Count != 24+12+40 || got.MemoriesChecked != 24 || got.SourcesChecked != 12 || got.TotalScanned != 45 || len(got.Citations) != 24+40 {
			t.Fatalf("lost coverage or citations: %+v %s", trace, out)
		}
		if len(got.InventoryHeaders) == 0 || len(got.Memories) == 0 || len(got.Sources) == 0 || len(got.Memories) > 16 || len(got.Sources) > 10 {
			t.Fatalf("unbalanced dossier: %s", out)
		}
		if extra == "" && (len(got.Memories) != 16 || len(got.Sources) != 10) {
			t.Fatalf("short entries omitted: %s", out)
		}
	}
}

func TestDeepResearchKeepsEvidenceWhenChannelCountsOverflow(t *testing.T) {
	store := &fakeToolsStore{}
	for range 100 {
		store.searchSrc = append(store.searchSrc, SourceDetail{
			ID: string(memory.NewID()), Connector: strings.Repeat("x", 50) + string(memory.NewID()), Title: "trip", Body: "receipt",
		})
	}
	sess := NewSession(SessionConfig{Deps: Dependencies{Store: store}})
	out, _ := sess.Execute(t.Context(), ai.ToolCall{Name: "archivist_deep_research", Arguments: json.RawMessage(`{"queries":["trip"],"synthesize":true}`)})
	var got struct {
		TotalScanned, ChannelsOmitted int
		ChannelCoverage               map[string]int
		InventoryHeaders, Sources     []json.RawMessage
	}
	if len(out) > MaxToolOutputBytes || json.Unmarshal([]byte(out), &got) != nil ||
		got.TotalScanned != 100 || got.ChannelsOmitted+len(got.ChannelCoverage) != 100 ||
		len(got.InventoryHeaders) == 0 || len(got.Sources) == 0 {
		t.Fatal(out)
	}
}
