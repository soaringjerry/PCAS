package postgres

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/intakestore"
	"github.com/soaringjerry/PCAS/internal/worker"
)

type association struct {
	Kind, Surface, Question, Answer, Text string
	Entities                              []struct{ Name, Type string }
}

func extractionAssociations(t *testing.T, f *b1Fake) []association {
	t.Helper()
	var payload struct {
		Context []association `json:"associative_context"`
	}
	if err := json.Unmarshal([]byte(f.last(t).Prompt), &payload); err != nil {
		t.Fatal(err)
	}
	return payload.Context
}

func TestAssociativeExtractionResolvesHomophoneToExistingOrganization(t *testing.T) {
	s, scope := testStore(t), owner()
	f := b1Model(t, s, nil)
	// Outside the focus window, so only the committed memory and entity can help.
	earlier := time.Now().Add(-24 * time.Hour)
	const prior = "Youfoodz 每周三自动扣款送餐"
	seed := b2Source(t, s, scope, "capture", "", prior, &earlier)
	item := b2Item(prior, prior, "fact")
	item["organizations"] = []string{"Youfoodz"}
	first := b2One(t, b2Extract(t, s, scope, f, seed, item))
	id := b2MentionID(t, first, "Youfoodz", "organization")

	const note = "我忘关了那个优付的Z的自动扣款，下周记得暂停"
	const resolved = "我忘关了 Youfoodz 的自动扣款，下周要暂停"
	src := b2Source(t, s, scope, "capture", "", note, nil)
	item = b2Item(resolved, note, "fact")
	item["organizations"] = []string{"Youfoodz"}
	memories := b2Extract(t, s, scope, f, src, item)
	var known, related bool
	entries := extractionAssociations(t, f)
	for _, entry := range entries {
		switch entry.Kind {
		case "known_entities":
			for _, entity := range entry.Entities {
				if entity.Name == "Youfoodz" && entity.Type == "organization" {
					known = true
				}
			}
		case "related_memory":
			if entry.Text == prior {
				related = true
			}
		case "recent_focus":
			t.Errorf("unexpected recent focus: %+v", entry)
		}
	}
	if !known || !related {
		t.Fatalf("missing organization or committed memory: %+v", entries)
	}
	got := b2Detail(t, s, scope, string(b1MemoryRef(t, memories, resolved).ID))
	b2Names(t, got, "organization", []string{"Youfoodz"})
	b2Equal(t, b2MentionID(t, got, "Youfoodz", "organization"), id)
	b2E3NoSyntheticContext(t, s, scope)
}

func TestAssociativeExtractionResolvesCaptureFromRecentSecretaryTurn(t *testing.T) {
	s, scope := testStore(t), owner()
	f := b1Model(t, s, nil)
	// Leave the desk source unprocessed so the exchange is the only grounding.
	_, exchange, _ := b2E3Turn(t, s, scope, f, "", "帮我看看 Youfoodz 订单扣款", "Youfoodz 订单每周三扣款。")
	at, err := time.Parse(time.RFC3339Nano, exchange.Turn.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	at = at.Add(2 * time.Minute)
	const note = "以后它的消费限额设成 50 SGD"
	src := b2Source(t, s, scope, "capture", "", note, &at)
	item := b2Item("以后 Youfoodz 的消费限额设成 50 SGD", note, "decision")
	item["organizations"] = []string{"Youfoodz"}
	got := b2One(t, b2Extract(t, s, scope, f, src, item))
	entries := extractionAssociations(t, f)
	if len(entries) != 1 || entries[0].Kind != "recent_focus" || entries[0].Surface != "secretary" ||
		entries[0].Question != exchange.Turn.Text || entries[0].Answer != exchange.Turn.Reply {
		t.Fatalf("expected only the recent exchange, got %+v", entries)
	}
	b2Names(t, got, "organization", []string{"Youfoodz"})
	if len(got.Sources) != 1 || got.Sources[0].SourceID != string(src.ID) || got.Sources[0].Excerpt != note {
		t.Fatalf("expected only current note as evidence, got %+v", got.Sources)
	}
	b2E3NoSyntheticContext(t, s, scope)
}

func TestAssociativeFocusUsesOnlyNearbyOwnerNotesOutsideConversations(t *testing.T) {
	s, scope := testStore(t), owner()
	at := time.Now().UTC().Truncate(time.Second).Add(-24 * time.Hour)
	start, end := at.Add(-45*time.Minute), at.Add(5*time.Second)
	late := end.Add(time.Second)
	b2Source(t, s, scope, "memory-input", "", "First", &start)
	b2Source(t, s, scope, "capture", "", "Last", &end)
	b2Source(t, s, scope, "capture", "", "Too late", &late)
	b2Source(t, s, owner(), "capture", "", "Another owner", &at)
	ref := b2Source(t, s, scope, "capture", "", "它的限额", &at)
	src, err := s.GetSource(t.Context(), scope, ref.ID, ref.Version)
	if err != nil {
		t.Fatal(err)
	}
	job := worker.Job{OwnerID: scope.OwnerID, Record: ref}
	read := func() []string {
		t.Helper()
		in, err := s.ExtractionStore().Input(t.Context(), job, src)
		if err != nil {
			t.Fatal(err)
		}
		if len(in.Associative) != len(in.KnownEntities) {
			t.Fatalf("unexpected focus entries %+v for %+v", in.Associative, in.KnownEntities)
		}
		return in.KnownEntities
	}
	b2Equal(t, read(), []string{"Last", "First"})
	for _, ctx := range []*memory.SourceContext{
		{Role: "user", Conversation: "other"},
		{Role: "assistant"},
		{Role: "user", Branch: "historical"},
	} {
		src.Context = ctx
		b2Equal(t, len(read()), 0)
	}
	src.Context = nil
	archive := b2Source(t, s, scope, "archive", "", "Imported notes", &at)
	b2Exec(t, s, `INSERT INTO archive_entries(owner_id,archive_id,archive_version,source_id,source_version)
		VALUES($1,$2,$3,$4,$5)`, scope.OwnerID, archive.ID, archive.Version, ref.ID, ref.Version)
	b2Equal(t, len(read()), 0)
	b2E3NoSyntheticContext(t, s, scope)
}

func TestAssociativeFocusWithholdsOutdatedSecretaryAnswer(t *testing.T) {
	s, scope, _, claim, _, exchange := b1AnsweredClaim(t)
	b1Correct(t, s, scope, claim, "成都陈述新说法红灯")
	ref := b2Source(t, s, scope, "capture", "", "它的限额", nil)
	job := worker.Job{OwnerID: scope.OwnerID, Record: ref}
	store := s.ExtractionStore()
	src, _, err := store.Source(t.Context(), job)
	if err != nil {
		t.Fatal(err)
	}
	in, err := store.Input(t.Context(), job, src)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Associative) == 0 || in.Associative[0]["question"] != exchange.Turn.Text ||
		in.Associative[0]["answer"] != intakestore.OutdatedDeskAnswer {
		t.Fatalf("missing redacted exchange: %+v", in.Associative)
	}
	if slices.Contains(in.KnownEntities, exchange.Turn.Reply) || slices.Contains(in.KnownEntities, intakestore.OutdatedDeskAnswer) {
		t.Fatalf("outdated answer supplied grounding: %+v", in.KnownEntities)
	}
}
