package postgres

import (
	"archive/zip"
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestKnowledgeRepoTreeNodeAndExport(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	scope := owner()

	// Seed synthetic entities: person, project, area, topic, place (with geo).
	personID := b3Entity(t, s, scope, "person", "Lin Qi")
	projectID := b3Entity(t, s, scope, "project", "Studio Alpha")
	areaID := b3Entity(t, s, scope, "area", "Work")
	topicID := b3Entity(t, s, scope, "topic", "Architecture")
	placeID := b3Entity(t, s, scope, "place", "Central Library")

	// Attach P5 geofence coordinates to the place entity.
	lat, lng, rad := -37.8136, 144.9631, 120
	if _, err := s.Pool.Exec(ctx, `INSERT INTO entity_places(owner_id, entity_id, geo_lat, geo_lng, geo_radius_m, address) VALUES ($1,$2,$3,$4,$5,$6)`,
		string(scope.OwnerID), string(placeID), lat, lng, rad, "Swanston St"); err != nil {
		t.Fatal(err)
	}

	// Insert a zero-LLM multimodal signal & a P6 structured pattern.
	if _, err := s.Pool.Exec(ctx, `INSERT INTO memory_signals(owner_id, id, kind, occurred_at, place_id, payload) VALUES ($1,$2,'location',now(),$3,'{"event":"arrived"}'::jsonb)`,
		string(scope.OwnerID), string(memory.NewID()), string(placeID)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO memory_patterns(owner_id, id, kind, title, trigger_json, action_text, place_id, sample_count, window_days, confidence) VALUES ($1,$2,'place_habit','Library focus session','{"place":"Central Library"}'::jsonb,'Open study workspace',$3,6,30,0.85)`,
		string(scope.OwnerID), string(memory.NewID()), string(placeID)); err != nil {
		t.Fatal(err)
	}

	// Seed two active claims with mentions linking project + person + area + topic + place.
	srcID := memory.NewID()
	now := time.Now().UTC().Truncate(time.Second)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.Pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO memory_records(memory_origin,owner_id, id, kind, version, state) VALUES ('owner',$1,$2,'source',1,'active')`, []any{string(scope.OwnerID), string(srcID)}},
		{`INSERT INTO record_versions(owner_id, record_id, version, expressed_at, recorded_at, state, actor) VALUES ($1,$2,1,$3,$3,'active','user')`, []any{string(scope.OwnerID), string(srcID), now}},
		{`INSERT INTO sources(owner_id, id, connector, external_id) VALUES ($1,$2,'desk','ext-p45-1')`, []any{string(scope.OwnerID), string(srcID)}},
		{`INSERT INTO source_versions(owner_id, source_id, version, external_version, content_hash, title, body, media_type) VALUES ($1,$2,1,'v1',decode(repeat('ab',32),'hex'),'Desk Note','Discuss Studio Alpha with Lin Qi at Central Library','text/plain')`, []any{string(scope.OwnerID), string(srcID)}},
	} {
		if _, err := tx.Exec(ctx, stmt.q, stmt.args...); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	insertClaim := func(text, nature, category, layer string, mentions map[memory.ID]string) memory.ID {
		cid := memory.NewID()
		ctxTx, err := s.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range []struct {
			q    string
			args []any
		}{
			{`INSERT INTO memory_records(memory_origin,owner_id, id, kind, version, state) VALUES ('owner',$1,$2,'claim',1,'active')`, []any{string(scope.OwnerID), string(cid)}},
			{`INSERT INTO record_versions(owner_id, record_id, version, expressed_at, recorded_at, state, actor) VALUES ($1,$2,1,$3,$3,'active','user')`, []any{string(scope.OwnerID), string(cid), now}},
			{`INSERT INTO claims(owner_id, id, organized) VALUES ($1,$2,1)`, []any{string(scope.OwnerID), string(cid)}},
			{`INSERT INTO claim_revisions(owner_id, claim_id, version, subject_id, predicate, value, scope, nature, acquisition, confirmation, change_type, category, durable, memory_layer) VALUES ($1,$2,1,$3,'statement',to_jsonb($4::text),'{}'::jsonb,$5,'direct','adopted','initial',$6,true,$7)`, []any{string(scope.OwnerID), string(cid), string(personID), text, nature, category, layer}},
			{`INSERT INTO evidence(owner_id, id, source_id, source_version, target_id, target_version, locator, acquisition, stance) VALUES ($1,$2,$3,1,$4,1,'{}'::jsonb,'direct','supports')`, []any{string(scope.OwnerID), string(memory.NewID()), string(srcID), string(cid)}},
		} {
			if _, err := ctxTx.Exec(ctx, stmt.q, stmt.args...); err != nil {
				_ = ctxTx.Rollback(ctx)
				t.Fatal(err)
			}
		}
		if err := ctxTx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		for eid, role := range mentions {
			exec(`INSERT INTO claim_mentions(owner_id, claim_id, claim_version, entity_id, role) VALUES ($1,$2,1,$3,$4)`,
				string(scope.OwnerID), string(cid), string(eid), role)
		}
		return cid
	}

	insertClaim("Always share concise architecture specs before implementation", "preference", "rule", "semantic", map[memory.ID]string{
		projectID: "project",
		areaID:    "area",
		topicID:   "topic",
	})
	insertClaim("Met Lin Qi at Central Library to review Studio Alpha architecture", "fact", "event", "episodic", map[memory.ID]string{
		personID:  "person",
		projectID: "project",
		areaID:    "area",
		topicID:   "topic",
		placeID:   "place",
	})

	// 1. Verify ReadKnowledgeTree
	tree, err := s.ReadKnowledgeTree(ctx, scope)
	if err != nil {
		t.Fatalf("ReadKnowledgeTree: %v", err)
	}
	if tree.Stats.TotalMemories != 2 || tree.Stats.SemanticCount != 1 || tree.Stats.EpisodicCount != 1 {
		t.Fatalf("unexpected layer stats: %+v", tree.Stats)
	}
	if tree.Stats.SignalCount != 1 || tree.Stats.PatternCount != 1 {
		t.Fatalf("expected 1 signal and 1 pattern, got %+v", tree.Stats)
	}
	if len(tree.Projects) != 1 || tree.Projects[0].Name != "Studio Alpha" || tree.Projects[0].Count != 2 {
		t.Fatalf("unexpected projects branch: %+v", tree.Projects)
	}
	if len(tree.Areas) != 1 || len(tree.Areas[0].Children) != 1 || tree.Areas[0].Children[0].Name != "Architecture" {
		t.Fatalf("expected topic nested under area, got %+v", tree.Areas)
	}
	if len(tree.Places) != 1 || tree.Places[0].Geo == nil || tree.Places[0].Geo.Lat == nil || *tree.Places[0].Geo.Lat != lat {
		t.Fatalf("expected place with geo coordinates, got %+v", tree.Places)
	}

	// 2. Verify ReadKnowledgeNode (graph neighbors + layer breakdown + memories)
	dossier, err := s.ReadKnowledgeNode(ctx, scope, "entity:"+string(projectID), 20)
	if err != nil {
		t.Fatalf("ReadKnowledgeNode: %v", err)
	}
	if dossier.TotalMemories != 2 || dossier.LayerBreakdown.Semantic != 1 || dossier.LayerBreakdown.Episodic != 1 {
		t.Fatalf("unexpected dossier breakdown: %+v", dossier)
	}
	if len(dossier.RelatedNodes) < 3 {
		t.Fatalf("expected cross-linked neighbors (person, area, topic, place), got %+v", dossier.RelatedNodes)
	}
	foundPlaceNeighbor := false
	for _, rn := range dossier.RelatedNodes {
		if rn.Kind == "place" && rn.Name == "Central Library" && rn.SharedCount == 1 {
			foundPlaceNeighbor = true
		}
	}
	if !foundPlaceNeighbor {
		t.Fatalf("expected Central Library as graph neighbor, got %+v", dossier.RelatedNodes)
	}

	// 3. Verify ReadKnowledgeExport + ExportKnowledgeZip
	bundle, err := s.ReadKnowledgeExport(ctx, scope)
	if err != nil {
		t.Fatalf("ReadKnowledgeExport: %v", err)
	}
	rawZip, err := workspace.ExportKnowledgeZip(bundle)
	if err != nil {
		t.Fatalf("ExportKnowledgeZip: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	files := map[string]bool{}
	for _, f := range zr.File {
		files[f.Name] = true
	}
	for _, want := range []string{
		"pcas-knowledge-repo/README.md",
		"pcas-knowledge-repo/me/handover.md",
		"pcas-knowledge-repo/me/schedule.md",
		"pcas-knowledge-repo/me/rules.md",
		"pcas-knowledge-repo/projects/Studio Alpha.md",
		"pcas-knowledge-repo/people/Lin Qi.md",
		"pcas-knowledge-repo/areas/Work.md",
		"pcas-knowledge-repo/places/Central Library.md",
	} {
		if !files[want] {
			var got []string
			for k := range files {
				got = append(got, k)
			}
			t.Fatalf("missing %s in zip; got %s", want, strings.Join(got, ", "))
		}
	}

	// Verify ReadKnowledgeGraph returns the full co-occurrence constellation across projects, people, areas, places, topics.
	graph, err := s.ReadKnowledgeGraph(ctx, scope, 95)
	if err != nil {
		t.Fatalf("ReadKnowledgeGraph: %v", err)
	}
	if len(graph.Nodes) < 4 || len(graph.Edges) < 3 {
		t.Fatalf("expected >=4 graph nodes and >=3 co-occurrence edges, got nodes=%d edges=%d", len(graph.Nodes), len(graph.Edges))
	}
	if graph.Stats.TotalMemories < 2 || graph.MaxWeight < 1 {
		t.Fatalf("unexpected graph stats: %+v maxWeight=%d", graph.Stats, graph.MaxWeight)
	}
}
