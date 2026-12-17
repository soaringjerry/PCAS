package postgres

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

func personaOwner(t *testing.T, s *Store) memory.Scope {
	t.Helper()
	scope := owner()
	if err := pgx.BeginFunc(t.Context(), s.Pool, func(tx pgx.Tx) error { return s.EnsureOwner(t.Context(), tx, scope) }); err != nil {
		t.Fatal(err)
	}
	return scope
}

func TestPersonaMigrationDefaultsAndUsage(t *testing.T) {
	s := testStore(t)
	scope := personaOwner(t, s)
	ctx := t.Context()
	var stale bool
	if err := s.Pool.QueryRow(ctx, `INSERT INTO owner_personas(owner_id) VALUES($1) RETURNING stale AND built_at IS NULL AND rule=1 AND mirror_json='{}' AND evidence_refs='[]' AND dossier_stats='{}'`, scope.OwnerID).Scan(&stale); err != nil || !stale {
		t.Fatal(stale, err)
	}
	if _, err := s.Pool.Exec(ctx, "UPDATE owner_personas SET evidence_refs='{}'"); err == nil {
		t.Fatal("accepted non-array references")
	}
	for _, purpose := range []string{"persona", "graph_detective", "butler", "specialist"} {
		if _, err := s.Pool.Exec(ctx, `INSERT INTO model_usage(owner_id,id,purpose,model,input_tokens,output_tokens,cost) VALUES($1,$2,$3,'test',1,1,0)`, scope.OwnerID, memory.NewID(), purpose); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPersonaDatasetAndTeamToolsOverviewRespectSensitivity(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	scope := personaOwner(t, s)
	now := time.Now().UTC()
	for _, kind := range []string{"like", "bookmark", "post", "retweet", "reference"} {
		id := insertGraphTestSource(t, s, scope, "x", "x:"+kind+":10", "thread", "X Drawing (@artist): sketchbook practice", kind+" sketchbook practice", now.Add(-time.Hour))
		if _, err := s.Pool.Exec(ctx, `UPDATE source_contexts SET branch='@owner',role='x_reference' WHERE source_id=$1`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Pool.Exec(ctx, `INSERT INTO embeddings VALUES($1,$2,1,'tiny',3,'[1,2,3]')`, scope.OwnerID, id); err != nil {
			t.Fatal(err)
		}
	}
	insertGraphTestSource(t, s, scope, "gmail", "mail", "", "secret", "hidden", now)
	src := insertGraphTestSource(t, s, scope, "desk", "private", "", "private", "hidden", now.Add(-time.Hour))
	entity := b3Entity(t, s, scope, "person", "Private")
	insertGraphTestClaim(t, s, scope, src, entity, "fact", "confidential", now.Add(-time.Minute), nil)
	ds, h, err := s.LoadPersonaDataset(ctx, scope.OwnerID, now)
	if err != nil || len(ds.Records) != 8 || len(h) != 64 {
		t.Fatal(err, len(ds.Records), h)
	}
	found := false
	for _, r := range ds.Records {
		if r.Ref.Kind == memory.ClaimKind && len(r.Entities) == 1 && r.Entities[0].Name == "Private" {
			found = true
		}
	}
	if !found {
		t.Fatal("claim entity missing")
	}
	for _, group := range []string{"entity:" + string(entity), "self:progress"} {
		pol := memorypolicy.DefaultPolicy()
		pol.Sensitivity.SensitiveGroups = []string{group}
		pol.Sensitivity.SensitiveConnectors = []string{"gmail"}
		pol.Sensitivity.AllowTrustedCloudSensitive = false
		if err := s.UpsertMemoryPolicy(ctx, scope, pol, false); err != nil {
			t.Fatal(err)
		}
		ds, hash, err := s.LoadPersonaDataset(ctx, scope.OwnerID, now)
		if err != nil || len(ds.Records) != 5 || hash == h {
			t.Fatal(err, len(ds.Records), hash)
		}
		_, again, err := s.LoadPersonaDataset(ctx, scope.OwnerID, now.Add(time.Minute))
		if err != nil || hash != again {
			t.Fatal("unstable input", err)
		}
		kinds := map[string]bool{}
		for _, r := range ds.Records {
			kinds[r.SubKind] = true
			if r.AuthorOrPeer != "@artist" || r.Connector != "x" || len(r.Vector) != 3 || r.EmbeddingModel != "tiny" {
				t.Fatal(r)
			}
		}
		if len(kinds) != 5 || !kinds["like"] || !kinds["bookmark"] || !kinds["retweet"] || !kinds["post"] {
			t.Fatal(kinds)
		}
	}
	svc := persona.Service{Store: s.State}
	view, err := svc.Get(ctx, scope)
	if err != nil || view.Ready || view.Stats.ByConnector["x"] != 5 || view.Evidence == nil {
		t.Fatal(view, err)
	}
	deps := []memory.Ref{}
	sess := teamtools.NewSession(teamtools.SessionConfig{Scope: scope, Agent: workspace.Agent{ID: "cloud", Channel: "api"}, Deps: teamtools.Dependencies{Store: s.TeamToolsStore()}, Dependencies: &deps})
	for args, count := range map[string]int{`{}`: 5, `{"mode":"overview","type":"likes","query":"ignored"}`: 1, `{"type":"posts"}`: 2, `{"type":"bookmarks"}`: 1} {
		out, tr := sess.Execute(ctx, ai.ToolCall{Name: "scout_check_x", Arguments: json.RawMessage(args)})
		var overview struct {
			TotalCount, Last7dCount, Last30dCount int
			BySubKind                             map[string]int
		}
		if json.Unmarshal([]byte(out), &overview) != nil || tr.Count != count || overview.Last7dCount != count || overview.Last30dCount != count || overview.TotalCount != count || !strings.Contains(out, "@artist") || !strings.Contains(out, `"S`) || len(deps) == 0 || strings.Contains(out, "hidden") {
			t.Fatal(tr, out)
		}
	}
	out, tr := sess.Execute(ctx, ai.ToolCall{Name: "archivist_read_persona"})
	if tr.Count == 0 || !strings.Contains(out, "dossier") || strings.Contains(out, "hidden") {
		t.Fatal(tr, out)
	}
}

func TestPersonaRetiredClaimVetoesBriefAndToolEvidence(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	scope := personaOwner(t, s)
	now := time.Now().UTC().Add(-time.Hour)
	sid := insertGraphTestSource(t, s, scope, "desk", "a", "thread", "Drawing", "drawing sketches", now)
	cid := insertGraphTestClaim(t, s, scope, sid, b3Entity(t, s, scope, "person", "Pat"), "fact", "drawing sketches", now, nil)
	if _, err := s.Pool.Exec(ctx, `INSERT INTO record_grants VALUES($1,$2,'cloud')`, scope.OwnerID, cid); err != nil {
		t.Fatal(err)
	}
	refs := []memory.Ref{{ID: cid, Version: 1, Kind: memory.ClaimKind}, {ID: sid, Version: 1, Kind: memory.SourceKind}}
	m := persona.PersonaMirror{Headline: "Drawing focus [E7]", CoreMotifs: []persona.MirrorInsight{{Title: "Drawing", Insight: "Practice", Evidence: []string{"E7", "E2"}}}, WorkingAdviceForTeam: []string{"Keep it simple"}}
	row := persona.Snapshot{PersonaView: persona.PersonaView{Mirror: &m, BuiltAt: &now, Model: "test"}, Refs: refs, InputHash: "abc"}
	if err := s.SavePersona(ctx, scope.OwnerID, row, nil); err != nil {
		t.Fatal(err)
	}
	svc := persona.Service{Store: s.State}
	brief := func(role string) bool {
		_, _, _, rules, err := s.ReadContextAnchorRaw(ctx, scope.OwnerID, role, "")
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(strings.Join(rules, " "), "Drawing focus")
	}
	view, err := svc.Get(ctx, scope)
	if err != nil || !view.Ready || view.Stale || len(view.Evidence) != 2 || !view.Evidence[0].Current || view.Evidence[0].Alias != "E7" || !brief("secretary") || !brief("deputy") || brief("scout") {
		t.Fatal(err, view)
	}
	read := func(id string) string {
		var deps []memory.Ref
		sess := teamtools.NewSession(teamtools.SessionConfig{Scope: scope, Agent: workspace.Agent{ID: id, Channel: "api", MemoryKinds: []string{"fact"}}, Deps: teamtools.Dependencies{Store: s.TeamToolsStore()}, Dependencies: &deps})
		out, tr := sess.Execute(ctx, ai.ToolCall{Name: "archivist_read_persona"})
		if tr.Error != "" || !json.Valid([]byte(out)) || strings.Contains(out, string(cid)) || strings.Contains(out, string(sid)) {
			t.Fatal(tr, out)
		}
		if strings.Contains(out, "Drawing focus") && (len(deps) != 2 || !strings.Contains(out, "M1") || !strings.Contains(out, "S1") || strings.Contains(out, "E7")) {
			t.Fatal(deps, out)
		}
		return out
	}
	if out := read("cloud"); !strings.Contains(out, "Drawing focus") {
		t.Fatal(out)
	}
	if out := read("denied"); strings.Contains(out, "Drawing focus") || strings.Contains(out, "drawing sketches") {
		t.Fatal(out)
	}
	pol := memorypolicy.DefaultPolicy()
	pol.Sensitivity.SensitiveConnectors = []string{"desk"}
	pol.Sensitivity.AllowTrustedCloudSensitive = false
	if err = s.UpsertMemoryPolicy(ctx, scope, pol, false); err != nil || brief("secretary") || strings.Contains(read("cloud"), "Drawing focus") {
		t.Fatal("blocked evidence exposed", err)
	}
	if err = s.UpsertMemoryPolicy(ctx, scope, memorypolicy.DefaultPolicy(), false); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Pool.Exec(ctx, `UPDATE claims SET retired='noise' WHERE id=$1`, cid); err != nil {
		t.Fatal(err)
	}
	view, err = svc.Get(ctx, scope)
	if err != nil || !view.Stale || view.Mirror != nil || view.Evidence[0].Current || brief("deputy") || strings.Contains(read("cloud"), "Drawing focus") {
		t.Fatal(view, err)
	}
	if err = s.Delete(ctx, scope, memory.DeleteRequest{Targets: []memory.Ref{{ID: sid, Version: 1, Kind: memory.SourceKind}}}); err != nil {
		t.Fatal(err)
	}
	var scrubbed bool
	if err = s.Pool.QueryRow(ctx, `SELECT mirror_json='{}'::jsonb AND evidence_refs='[]'::jsonb AND built_at IS NULL AND stale FROM owner_personas WHERE owner_id=$1`, scope.OwnerID).Scan(&scrubbed); err != nil || !scrubbed {
		t.Fatal("owner_personas retained erased evidence at rest", err, scrubbed)
	}
}

func TestPersonaJobPersistsGroundedOutputAndSkipsUnchangedInput(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	scope := personaOwner(t, s)
	now := time.Now().UTC()
	sid := insertGraphTestSource(t, s, scope, "desk", "a", "topic", "Art", "drawing sketches", now.Add(-time.Hour))
	anchor := memory.Ref{ID: sid, Version: 1, Kind: memory.SourceKind}
	enqueue := func(expected int) {
		err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
			n, err := statestore.EnqueuePersonaTx(ctx, tx, scope.OwnerID, anchor, now)
			if n != expected {
				t.Errorf("queued %d want %d: %v", n, expected, err)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	enqueue(1)
	enqueue(0)
	calls := 0
	svc := persona.Service{Store: s.State, Now: func() time.Time { return now }, Generator: fakeGraphJobGen{reply: func(purpose, input string) string {
		calls++
		if purpose != "persona" || !strings.Contains(input, "drawing sketches") || strings.Contains(input, string(sid)) {
			t.Fatal(purpose, input)
		}
		return `{"headline":"Art","coreMotifs":[{"title":"Art","insight":"sketches","evidence":["E1"]}],"workingAdviceForTeam":["ask","check","listen"]}`
	}}}
	run := func() {
		j, err := s.Claim(ctx, time.Minute)
		if err != nil || j == nil || !strings.HasPrefix(j.Stage, persona.Stage) {
			t.Fatal(j, err)
		}
		if err = svc.Process(ctx, *j); err != nil {
			t.Fatal(err)
		}
	}
	run()
	v, err := svc.Get(ctx, scope)
	if err != nil || !v.Ready || v.Evidence[0].Ref != anchor {
		t.Fatal(v, err)
	}
	enqueue(0)
	for _, age := range []time.Duration{time.Hour, 7 * time.Hour} {
		now = now.Add(age)
		if _, err = s.Pool.Exec(ctx, `INSERT INTO memory_jobs(id,owner_id,record_id,record_version,stage) VALUES($1,$2,$3,1,$4)`, memory.NewID(), scope.OwnerID, sid, persona.Stage+":"+string(memory.NewID())); err != nil {
			t.Fatal(err)
		}
		run()
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	if _, err = s.Pool.Exec(ctx, `UPDATE memory_records SET state='withdrawn' WHERE id=$1`, sid); err != nil {
		t.Fatal(err)
	}
	v, err = svc.Get(ctx, scope)
	if err != nil || !v.Stale || v.Evidence[0].Current {
		t.Fatal(v, err)
	}
	enqueue(1)
}

func TestPersonaSamplesSmallChannelsAndUsesChunkVectors(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	scope := personaOwner(t, s)
	now := time.Now().UTC()
	x := insertGraphTestSource(t, s, scope, "x", "x:like:23", "", "", "quiet topic", now.AddDate(0, 0, -30))
	insertGraphTestSource(t, s, scope, "desk", "old", "", "", "old notes", now.AddDate(0, 0, -15))
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, q := range []string{
			`INSERT INTO memory_records(memory_origin,owner_id,id,version,kind) SELECT 'owner',$1,gen_random_uuid(),1,'source' FROM generate_series(1,3300)`,
			`INSERT INTO record_versions(owner_id,record_id,version) SELECT owner_id,id,1 FROM memory_records WHERE owner_id=$1 ON CONFLICT DO NOTHING`,
			`INSERT INTO sources(owner_id,id,connector,external_id) SELECT owner_id,id,'archive-records',id::text FROM memory_records WHERE owner_id=$1 ON CONFLICT DO NOTHING`,
			`INSERT INTO source_versions(owner_id,source_id,version,external_version,content_hash,body,media_type) SELECT owner_id,id,1,'v1',decode(repeat('ab',32),'hex'),'old mail','text/plain' FROM sources WHERE owner_id=$1 AND connector='archive-records'`,
			`INSERT INTO memory_records(memory_origin,owner_id,id,version,kind) VALUES('owner',$1,gen_random_uuid(),1,'chunk')`,
			`INSERT INTO record_versions(owner_id,record_id,version) SELECT owner_id,id,1 FROM memory_records WHERE owner_id=$1 AND kind='chunk'`,
			`INSERT INTO chunks(owner_id,id,version,source_id,source_version,ordinal,start_rune,end_rune,body) SELECT r.owner_id,r.id,1,s.id,1,0,0,11,'quiet topic' FROM memory_records r JOIN sources s ON r.owner_id=s.owner_id AND s.connector='x' WHERE r.owner_id=$1 AND r.kind='chunk'`,
			`INSERT INTO embeddings SELECT owner_id,id,version,'small',3,'[0,1,2]' FROM chunks WHERE owner_id=$1`,
			`INSERT INTO action_log(owner_id,id,source,summary,changes,undone_at) VALUES($1,gen_random_uuid(),'desk','move','[]',now())`,
			`INSERT INTO memory_signals(owner_id,id,kind,occurred_at,ended_at,payload) VALUES($1,gen_random_uuid(),'location',now()-interval '30 minutes',now(),'{"placeName":"park"}')`,
		} {
			if _, err := tx.Exec(ctx, q, scope.OwnerID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ds, _, err := s.LoadPersonaDataset(ctx, scope.OwnerID, now)
	if err != nil || len(ds.Records) != 3200 || ds.Omitted != 102 || ds.ActionStats.UndoCount != 1 || len(ds.LocationStays) != 1 || ds.LocationStays[0].DurationMinutes != 30 {
		t.Fatal(err, len(ds.Records), ds.Omitted, ds.ActionStats, ds.LocationStays)
	}
	desk, vector := false, false
	for _, r := range ds.Records {
		desk = desk || r.Connector == "desk"
		vector = vector || r.Ref.ID == x && len(r.Vector) == 3 && r.Vector[2] == 2
	}
	if !desk || !vector {
		t.Fatal(desk, vector)
	}
}

func TestPersonaAnchorKeepsTransactionUsableBeforeMigration(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	scope := personaOwner(t, s)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "ALTER TABLE owner_personas RENAME TO hidden_personas"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err = statestore.ReadContextAnchorTx(ctx, tx, scope.OwnerID, "secretary", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "SELECT 1"); err != nil {
		t.Fatal(err)
	}
}

func TestPersonaSamplePrioritizesDirectSemanticClaimsWithoutAssistantReplies(t *testing.T) {
	s := testStore(t)
	scope := personaOwner(t, s)
	ctx := t.Context()
	now := time.Now().UTC()
	id := insertGraphTestSource(t, s, scope, "desk", "author", "thread", "", "我在大学同时学习设计和工程。", now.AddDate(-1, 0, 0))
	assistant := insertGraphTestSource(t, s, scope, "desk", "assistant", "thread", "", "我来帮你整理一下学习计划。", now)
	b4Exec(t, s, `UPDATE source_contexts SET role='assistant' WHERE source_id=$1`, assistant)
	person := b3Entity(t, s, scope, "self", "owner")
	identity := insertGraphTestClaim(t, s, scope, id, person, "fact", "我在大学同时学习设计和工程。", now.AddDate(-1, 0, 0), nil)
	b4Exec(t, s, `UPDATE claim_revisions SET category='identity',memory_layer='semantic' WHERE claim_id=$1`, identity)
	insertGraphTestClaim(t, s, scope, id, person, "fact", "I am working on a new project", now, nil)
	insertGraphTestClaim(t, s, scope, assistant, person, "fact", "An assistant reply attached to a claim", now, nil)
	var ds persona.Dataset
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		f, err := statestore.LoadGraphSensitivityFilterTx(ctx, tx, scope.OwnerID)
		if err != nil {
			return err
		}
		return statestore.PersonaRecordsTx(ctx, tx, scope.OwnerID, f, statestore.PersonaQuery{Limit: 2}, &ds)
	})
	if err != nil || len(ds.Records) != 2 || ds.Omitted != 1 {
		t.Fatal(ds, err)
	}
	for _, r := range ds.Records {
		if r.Ref.ID != id && r.Ref.ID != identity {
			t.Fatal("unexpected record", r)
		}
	}
}
