package postgres

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/interpretation/comparison"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/claimstore"
	"github.com/soaringjerry/PCAS/internal/postgres/interpstore"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/postgres/memorystore"
	sm "github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
	v "github.com/soaringjerry/PCAS/internal/workspace/versioning"
)

func TestMemoryOriginRequiredAndImmutable(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	reject := func(code, stmt string, args ...any) {
		t.Helper()
		_, err := s.Pool.Exec(ctx, stmt, args...)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != code {
			t.Fatalf("want SQLSTATE %s, got %v", code, err)
		}
	}
	// Check the actual constraint, not just a deferred missing-version failure.
	reject("23502", "INSERT INTO memory_records(owner_id,id,kind,version) VALUES($1,$2,'claim',1)", scope.OwnerID, memory.NewID())
	for _, origin := range []string{"", "invalid"} {
		reject("23514", "INSERT INTO memory_records(owner_id,id,kind,version,memory_origin) VALUES($1,$2,'claim',1,$3)", scope.OwnerID, memory.NewID(), origin)
	}
	note, err := s.CreateSelfMemory(ctx, scope, sm.SelfMemory{Kind: sm.DreamJournal, Text: "synthetic journal"})
	if err != nil {
		t.Fatal(err)
	}
	reject("23514", "UPDATE memory_records SET memory_origin='owner' WHERE owner_id=$1 AND id=$2", scope.OwnerID, note.ID)
	var origin string
	if err = s.Pool.QueryRow(ctx, `SELECT snapshot->>'memoryOrigin' FROM object_versions WHERE owner_id=$1 AND object_kind='claim' AND object_id=$2 AND actor='ai'`, scope.OwnerID, note.ID).Scan(&origin); err != nil || origin != sm.OriginSystemSelf {
		t.Fatal(origin, err)
	}
}

func TestExternalOriginFollowsSourceIntoChunksAndClaims(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	src := b1Source(t, s, scope, "sample", "example text", "rss")
	j, err := s.Claim(ctx, time.Minute)
	if err != nil || j == nil || j.Stage != "source.chunk" {
		t.Fatal(j, err)
	}
	if err = s.ProcessChunks(ctx, *j); err != nil {
		t.Fatal(err)
	}
	if err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		_, err := s.RememberTx(ctx, tx, scope, claimstore.Statement{Source: src, Text: "example text", Nature: "fact", Actor: "ai", Confirmation: "adopted", Acquisition: "direct"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var kinds int
	if err = s.Pool.QueryRow(ctx, `SELECT count(DISTINCT kind) FROM owner_memory_records WHERE owner_id=$1 AND memory_origin='external' AND kind IN ('source','chunk','claim')`, scope.OwnerID).Scan(&kinds); err != nil || kinds != 3 {
		t.Fatal(kinds, err)
	}
}

func TestSelfMemoryOnlyAppearsInSeparateSearchAndTerminalNotes(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	s.SetModels(&ai.Registry{Config: ai.Configuration{Extraction: "model", Providers: []ai.Provider{{ID: "model", Name: "Model", Protocol: "openai", BaseURL: "https://unused.invalid", Model: "test", CostMode: "free"}}}})
	a := b3Entity(t, s, scope, "person", "Example A")
	b := b3Entity(t, s, scope, "person", "Example B")
	otherScope := owner()
	if _, err := s.UpsertSelfSettings(ctx, otherScope, sm.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	other := b3Entity(t, s, otherScope, "person", "Other")
	if _, err := s.Pool.Exec(ctx, "INSERT INTO handovers(owner_id,body,rule,stale) VALUES($1,'example',1,false)", scope.OwnerID); err != nil {
		t.Fatal(err)
	}
	project := memory.NewID()
	note, err := s.CreateSelfMemory(ctx, scope, sm.SelfMemory{Kind: sm.SharedExperience, Text: "orchid synthetic journal", WorldlineProjectID: project, EntityIDs: []memory.ID{a, b, a, other, memory.NewID()}, Lesson: "sample"})
	if err != nil || len(note.EntityIDs) != 2 {
		t.Fatal(note, err)
	}
	var ok bool
	if err = s.Pool.QueryRow(ctx, `SELECT
  NOT EXISTS(SELECT FROM owner_memory_records WHERE owner_id=$1 AND id=$2)
  AND NOT EXISTS(SELECT FROM owner_memory_text WHERE owner_id=$1 AND id=$2)
  AND NOT EXISTS(SELECT FROM owner_claims WHERE owner_id=$1 AND id=$2)
  AND NOT EXISTS(SELECT FROM owner_claim_revisions WHERE owner_id=$1 AND claim_id=$2)
  AND NOT EXISTS(SELECT FROM status_current_members WHERE owner_id=$1 AND claim_id=$2)
  AND NOT EXISTS(SELECT FROM library_handover_members($1) WHERE claim_id=$2)
  AND NOT EXISTS(SELECT FROM applicable_claim_versions($1,now(),now()) WHERE claim_id=$2)
  AND EXISTS(SELECT FROM applicable_self_claim_versions($1,now(),now()) WHERE claim_id=$2)
  AND EXISTS(SELECT FROM handovers WHERE owner_id=$1 AND NOT stale)
  AND 2=(SELECT count(*) FROM memory_jobs WHERE owner_id=$1 AND record_id=$2 AND stage IN ('memory.index','memory.embed'))`, scope.OwnerID, note.ID).Scan(&ok); err != nil || !ok {
		t.Fatal("origin isolation or indexing failed", err)
	}
	checkRecall := func() {
		t.Helper()
		for _, mode := range []memory.RecallMode{memory.Remember, memory.History} {
			result, err := s.Recall(ctx, scope, memory.RecallRequest{Mode: mode, Query: "orchid"})
			if err != nil || len(result.Memories) != 0 || slices.Contains(result.Coverage.PendingSources, note.ID) {
				t.Fatal(result, err)
			}
		}
	}
	checkRecall()
	if err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		rows, err := s.ReadMemoriesTx(ctx, tx, scope, false, memoryread.MemoryReadOptions{})
		if err != nil {
			return err
		}
		if len(rows) != 0 {
			t.Errorf("unexpected memories: %v", rows)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	graph, err := s.ReadKnowledgeGraph(ctx, scope, 100)
	if err != nil || graph.Stats.TotalMemories != 0 || len(graph.Edges) != 0 {
		t.Fatal(graph, err)
	}
	for _, id := range []memory.ID{a, b} {
		dossier, err := s.ReadKnowledgeNode(ctx, scope, "entity:"+string(id), 10)
		if err != nil || len(dossier.SelfNotes) != 1 || dossier.SelfNotes[0].ID != string(note.ID) || dossier.TotalMemories != 0 || len(dossier.Memories)+len(dossier.RelatedNodes) != 0 {
			t.Fatal(dossier, err)
		}
	}
	persona, _, err := s.LoadPersonaDataset(ctx, scope.OwnerID, time.Now())
	if err != nil || len(persona.Records) != 0 {
		t.Fatal(persona, err)
	}
	cluster, found, err := s.PrepareWeaveCluster(ctx, scope.OwnerID, "entity:"+string(a), 10)
	if err != nil || found || len(cluster.Refs) != 0 {
		t.Fatal(cluster, err)
	}
	ds, err := s.LoadDetectiveDataset(ctx, scope.OwnerID, time.Now())
	if err != nil || len(ds.ActivityByEntity)+len(ds.Edges)+len(ds.Centroids) != 0 {
		t.Fatal(ds, err)
	}
	// Exercise one pass of each scheduler used by RunCompare and RunOrganize.
	if _, ok := s.TextModel(); !ok {
		t.Fatal("scheduler disabled")
	}
	if count, err := s.ScheduleCompare(ctx, time.Now()); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	if _, err := s.ScheduleEntityCandidates(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		names, err := interpstore.EntityCandidateNamesTx(ctx, tx, scope.OwnerID, comparison.EntityRuleVersion)
		if err != nil {
			return err
		}
		for _, name := range names {
			if name.MemoryCount != 0 {
				t.Error(name)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// A future organizer rule must not pick up the note even if its bookkeeping is reset.
	if _, err = s.Pool.Exec(ctx, "UPDATE claims SET organized=0 WHERE owner_id=$1 AND id=$2", scope.OwnerID, note.ID); err != nil {
		t.Fatal(err)
	}
	if count, err := s.ScheduleOrganize(ctx, time.Now()); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	// Lease the real index job independently of the embedding worker.
	if _, err = s.Pool.Exec(ctx, "UPDATE memory_jobs SET available_at=now()+interval '1 hour' WHERE owner_id=$1 AND stage='memory.embed'", scope.OwnerID); err != nil {
		t.Fatal(err)
	}
	job, err := s.ClaimIndex(ctx, time.Minute)
	if err != nil || job == nil || job.Stage != "memory.index" {
		t.Fatal(job, err)
	}
	if err = s.ProcessIndex(ctx, *job); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Pool.Exec(ctx, "INSERT INTO embeddings(owner_id,record_id,record_version,model,dimensions,embedding) VALUES($1,$2,1,'sample',2,'[1,0]')", scope.OwnerID, note.ID); err != nil {
		t.Fatal(err)
	}
	checkRecall()
	for _, q := range []sm.Query{
		{Text: "journal orchid", Kind: sm.SharedExperience, EntityID: a, ProjectID: project, Since: &note.CreatedAt},
		{Text: "unrelated", Embedding: memory.Embedding{Model: "sample", Values: []float32{1, 0}}},
	} {
		hits, err := s.SearchSelfMemories(ctx, scope, q)
		if err != nil || len(hits) != 1 || hits[0].ID != note.ID || len(hits[0].EntityIDs) != 2 || hits[0].Lesson != "sample" {
			t.Fatal(hits, err)
		}
	}
	for _, q := range []sm.Query{{Kind: sm.FeedbackTaste}, {EntityID: other}, {ProjectID: memory.NewID()}, {Embedding: memory.Embedding{Model: "sample", Values: []float32{1, 0, 0}}}} {
		if hits, err := s.SearchSelfMemories(ctx, scope, q); err != nil || len(hits) != 0 {
			t.Fatal(hits, err)
		}
	}
	if hits, err := s.SearchSelfMemories(ctx, owner(), sm.Query{}); err != nil || len(hits) != 0 {
		t.Fatal(hits, err)
	}
	if _, err = s.ResetSelfMemory(ctx, scope, "all", nil); err != nil {
		t.Fatal(err)
	}
	dossier, err := s.ReadKnowledgeNode(ctx, scope, "entity:"+string(a), 10)
	if err != nil || len(dossier.SelfNotes) != 0 {
		t.Fatal(dossier, err)
	}
}

func TestGraphRejectsSelfRelationsAndSelfEndpointsEvenInHistory(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	a := b3Entity(t, s, scope, "person", "Example A")
	b := b3Entity(t, s, scope, "person", "Example B")
	note, err := s.CreateSelfMemory(ctx, scope, sm.SelfMemory{Kind: sm.IndependentView, Text: "synthetic", EntityIDs: []memory.ID{a, b}})
	if err != nil {
		t.Fatal(err)
	}
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, edge := range []struct {
			from, to memory.ID
			origin   string
		}{{a, note.ID, "owner"}, {note.ID, b, "owner"}, {a, b, "system_self"}} {
			id := memory.NewID()
			if err := claimstore.CreateRecordWithOrigin(ctx, tx, scope.OwnerID, id, memory.RelationKind, "ai", edge.origin); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO relations(owner_id,id,version,from_id,from_version,to_id,to_version,relation_type)
   VALUES($1,$2,1,$3,1,$4,1,'follows')`, scope.OwnerID, id, edge.from, edge.to); err != nil {
				return err
			}
		}
		for _, history := range []bool{false, true} {
			links, added, err := memorystore.GraphTx(ctx, tx, scope, []memory.Ref{{ID: a, Version: 1, Kind: memory.EntityKind}}, memory.Budget{Hops: 2, Edges: 20}, history, memory.WorkingContext{})
			if err != nil {
				return err
			}
			if len(links)+len(added) != 0 {
				t.Error(links, added)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSelfResetWithdrawsOnlyScopedNotesAndRestoresCardHistory(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	s.SetModels(&ai.Registry{Config: ai.Configuration{Extraction: "model", Providers: []ai.Provider{{ID: "model", Name: "Model", Protocol: "openai", BaseURL: "https://unused.invalid", Model: "test", CostMode: "free"}}}})
	src := b1Source(t, s, scope, "sample", "ordinary claim", "manual")
	claim := b1Claim(t, s, scope, "ordinary claim", "fact", "confirmed", src)
	old, err := s.CreateSelfMemory(ctx, scope, sm.SelfMemory{Kind: sm.FeedbackTaste, Text: "early note"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.UpsertStateCard(ctx, scope, sm.StateCard{Mood: "early", Concerns: []sm.Concern{{Text: "first"}}, RecentSpark: "spark"})
	if err != nil {
		t.Fatal(err)
	}
	recent, err := s.CreateSelfMemory(ctx, scope, sm.SelfMemory{Kind: sm.DreamJournal, Text: "later note"})
	if err != nil {
		t.Fatal(err)
	}
	other := owner()
	foreign, err := s.CreateSelfMemory(ctx, other, sm.SelfMemory{Kind: sm.DreamJournal, Text: "another owner"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.UpsertStateCard(ctx, scope, sm.StateCard{Mood: "later"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ResetSelfMemory(ctx, scope, "since", nil); !errors.Is(err, memory.ErrInvalid) {
		t.Fatal(err)
	}
	digest := func() string {
		t.Helper()
		var data string
		if err := s.Pool.QueryRow(ctx, `SELECT jsonb_agg(to_jsonb(r) ORDER BY id)::text FROM owner_memory_records r WHERE owner_id=$1`, scope.OwnerID).Scan(&data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	ownerData := digest()
	out, err := s.ResetSelfMemory(ctx, scope, "since", &recent.CreatedAt)
	if err != nil || out.Withdrawn != 1 || out.RestoredVersion != 1 {
		t.Fatal(out, err)
	}
	card, err := s.GetStateCard(ctx, scope)
	if err != nil || card.Mood != before.Mood || len(card.Concerns) != 1 || card.RecentSpark != before.RecentSpark || card.BucketSummary != before.BucketSummary || card.BucketFrozenAt == nil || !card.BucketFrozenAt.Equal(*before.BucketFrozenAt) {
		t.Fatal(card, err)
	}
	hits, err := s.SearchSelfMemories(ctx, scope, sm.Query{})
	if err != nil || len(hits) != 1 || hits[0].ID != old.ID || digest() != ownerData {
		t.Fatal(hits, err)
	}
	b1Active(t, s, scope, claim, true)
	out, err = s.ResetSelfMemory(ctx, scope, "all", nil)
	if err != nil || out.Withdrawn != 1 || out.RestoredVersion != 0 || digest() != ownerData {
		t.Fatal(out, err)
	}
	b1Active(t, s, scope, src, true)
	card, err = s.GetStateCard(ctx, scope)
	if err != nil || card.Mood != "" || len(card.Concerns) != 0 || card.BucketSummary != "" || card.BucketFrozenAt != nil {
		t.Fatal(card, err)
	}
	hits, err = s.SearchSelfMemories(ctx, scope, sm.Query{})
	if err != nil || len(hits) != 0 {
		t.Fatal(hits, err)
	}
	hits, err = s.SearchSelfMemories(ctx, other, sm.Query{})
	if err != nil || len(hits) != 1 || hits[0].ID != foreign.ID {
		t.Fatal(hits, err)
	}
	history, err := s.ListVersions(ctx, scope, v.SelfState, string(scope.OwnerID), 10)
	if err != nil || len(history) != 4 || history[0].Reason != "self_reset_all" || history[0].Actor != "user" {
		t.Fatal(history, err)
	}
	head, err := s.RestoreVersion(ctx, scope, v.SelfState, string(scope.OwnerID), 2, "restore")
	if err != nil || head.Version != 5 {
		t.Fatal(head, err)
	}
	card, err = s.GetStateCard(ctx, scope)
	if err != nil || card.Mood != "later" {
		t.Fatal(card, err)
	}
	out, err = s.ResetSelfMemory(ctx, scope, "since", &old.CreatedAt)
	if err != nil || out.Withdrawn != 0 || out.RestoredVersion != 0 {
		t.Fatal(out, err)
	}
	card, err = s.GetStateCard(ctx, scope)
	if err != nil || card.Mood != "" {
		t.Fatal(card, err)
	}
}

func TestSelfSettingsDefaultsValidationAndOwnerIsolation(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	cfg, err := s.GetSelfSettings(ctx, scope)
	if err != nil || cfg.DreamHour != 3 || !cfg.DreamEnabled || cfg.MoodTailEnabled || !cfg.CuriosityEnabled {
		t.Fatal(cfg, err)
	}
	cfg.DreamHour = 19
	cfg.CuriosityDailyBudget = 0.0123
	cfg.WorldlineSkins["sample"] = "blue"
	if _, err = s.UpsertSelfSettings(ctx, scope, cfg); err != nil {
		t.Fatal(err)
	}
	saved, err := s.GetSelfSettings(ctx, scope)
	if err != nil || saved.DreamHour != 19 || saved.CuriosityDailyBudget != cfg.CuriosityDailyBudget || saved.WorldlineSkins["sample"] != "blue" {
		t.Fatal(saved, err)
	}
	cfg.DreamHour = 25
	if _, err = s.UpsertSelfSettings(ctx, scope, cfg); !errors.Is(err, memory.ErrInvalid) {
		t.Fatal(err)
	}
	scope.IsOwner = false
	if _, err = s.ResetSelfMemory(ctx, scope, "all", nil); !errors.Is(err, memory.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err = s.GetSelfSettings(ctx, scope); !errors.Is(err, memory.ErrForbidden) {
		t.Fatal(err)
	}
}

func TestMemoryOriginUpgradePreservesCountsAndRequiresUnanimousSupport(t *testing.T) {
	s, ctx, scope := storeBeforeMigration(t, "081"), t.Context(), owner()
	finish := legacyMemoryFixture(t, s)
	s.SetModels(&ai.Registry{Config: ai.Configuration{Extraction: "model", Providers: []ai.Provider{{ID: "model", Name: "Model", Protocol: "openai", BaseURL: "https://unused.invalid", Model: "test", CostMode: "free"}}}})
	src := b1Source(t, s, scope, "example", "synthetic source", "web")
	j, err := s.Claim(ctx, time.Minute)
	if err != nil || j == nil || j.Stage != "source.chunk" {
		t.Fatal(j, err)
	}
	if err = s.ProcessChunks(ctx, *j); err != nil {
		t.Fatal(err)
	}
	manual := b1Source(t, s, scope, "example", "manual source", "manual")
	ext := b1Claim(t, s, scope, "external only", "fact", "confirmed", src)
	mixed := b1Claim(t, s, scope, "mixed", "fact", "confirmed", src, manual)
	finish()
	counts := func() [6]int64 {
		t.Helper()
		var c [6]int64
		if err := s.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM memory_records),(SELECT count(*) FROM claims),
   (SELECT count(*) FROM sources),(SELECT count(*) FROM work_items),(SELECT count(*) FROM model_calls),(SELECT count(*) FROM model_usage)`).Scan(&c[0], &c[1], &c[2], &c[3], &c[4], &c[5]); err != nil {
			t.Fatal(err)
		}
		return c
	}
	prior := counts()
	if err = s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if after := counts(); after != prior {
		t.Fatal(prior, after)
	}
	var ok bool
	if err = s.Pool.QueryRow(ctx, `SELECT
  (SELECT count(*)=3 FROM memory_records WHERE owner_id=$1 AND memory_origin='external' AND (id IN ($2,$3) OR kind='chunk'))
  AND (SELECT count(*)=2 FROM owner_memory_records WHERE owner_id=$1 AND id IN ($4,$5) AND memory_origin='owner')`,
		scope.OwnerID, src.ID, ext.ID, manual.ID, mixed.ID).Scan(&ok); err != nil || !ok {
		t.Fatal("incorrect backfill", err)
	}
}
