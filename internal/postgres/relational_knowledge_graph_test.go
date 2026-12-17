package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

type fakeGraphJobGen struct {
	reply func(purpose, input string) string
}

func (f fakeGraphJobGen) GenerateForJob(_ context.Context, _ worker.Job, purpose string, _ prompts.Definition, modelInput string, record json.RawMessage, _ []memory.Ref) (json.RawMessage, string, error) {
	return record, f.reply(purpose, modelInput), nil
}

func insertGraphTestSource(t *testing.T, s *Store, scope memory.Scope, connector, extID, convKey, title, body string, at time.Time) memory.ID {
	t.Helper()
	ctx := context.Background()
	sid := memory.NewID()
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO memory_records(memory_origin,owner_id, id, kind, version, state) VALUES ('owner',$1,$2,'source',1,'active')`, []any{string(scope.OwnerID), string(sid)}},
		{`INSERT INTO record_versions(owner_id, record_id, version, expressed_at, recorded_at, state, actor) VALUES ($1,$2,1,$3,$3,'active','user')`, []any{string(scope.OwnerID), string(sid), at}},
		{`INSERT INTO sources(owner_id, id, connector, external_id) VALUES ($1,$2,$3,$4)`, []any{string(scope.OwnerID), string(sid), connector, extID}},
		{`INSERT INTO source_versions(owner_id, source_id, version, external_version, content_hash, title, body, media_type) VALUES ($1,$2,1,'v1',decode(repeat('ab',32),'hex'),$3,$4,'text/plain')`, []any{string(scope.OwnerID), string(sid), title, body}},
	} {
		if _, err := tx.Exec(ctx, stmt.q, stmt.args...); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
	}
	if convKey != "" {
		if _, err := tx.Exec(ctx, `INSERT INTO source_contexts(owner_id, source_id, source_version, conversation_key, role, branch) VALUES ($1,$2,1,$3,'user','main')`, string(scope.OwnerID), string(sid), convKey); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return sid
}

func insertGraphTestClaim(t *testing.T, s *Store, scope memory.Scope, sid memory.ID, subjectID memory.ID, nature, text string, at time.Time, mentions []struct {
	ID   memory.ID
	Role string
}) memory.ID {
	t.Helper()
	ctx := context.Background()
	cid := memory.NewID()
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO memory_records(memory_origin,owner_id, id, kind, version, state) VALUES ('owner',$1,$2,'claim',1,'active')`, []any{string(scope.OwnerID), string(cid)}},
		{`INSERT INTO record_versions(owner_id, record_id, version, expressed_at, recorded_at, state, actor) VALUES ($1,$2,1,$3,$3,'active','user')`, []any{string(scope.OwnerID), string(cid), at}},
		{`INSERT INTO claims(owner_id, id, organized) VALUES ($1,$2,1)`, []any{string(scope.OwnerID), string(cid)}},
		{`INSERT INTO claim_revisions(owner_id, claim_id, version, subject_id, predicate, value, scope, nature, acquisition, confirmation, change_type, category, durable, memory_layer) VALUES ($1,$2,1,$3,'statement',to_jsonb($4::text),'{}'::jsonb,$5,'direct','adopted','initial','progress',true,'episodic')`, []any{string(scope.OwnerID), string(cid), string(subjectID), text, nature}},
		{`INSERT INTO evidence(owner_id, id, source_id, source_version, target_id, target_version, locator, acquisition, stance) VALUES ($1,$2,$3,1,$4,1,'{}'::jsonb,'direct','supports')`, []any{string(scope.OwnerID), string(memory.NewID()), string(sid), string(cid)}},
	} {
		if _, err := tx.Exec(ctx, stmt.q, stmt.args...); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
	}
	for _, m := range mentions {
		if _, err := tx.Exec(ctx, `INSERT INTO claim_mentions(owner_id, claim_id, claim_version, entity_id, role) VALUES ($1,$2,1,$3,$4) ON CONFLICT DO NOTHING`, string(scope.OwnerID), string(cid), string(m.ID), m.Role); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return cid
}

func TestRelationalKnowledgeGraphOrganizationsSelectorsZeroOrphansSubgraphAndPath(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	scope := owner()
	now := time.Now().UTC().Truncate(time.Second)

	alex := b3Entity(t, s, scope, "person", "Alex Chen")
	novavoice := b3Entity(t, s, scope, "organization", "NovaVoice")
	acmelabs := b3Entity(t, s, scope, "project", "AcmeLabs")
	Pulse := b3Entity(t, s, scope, "project", "Pulse")

	emailSrc := insertGraphTestSource(
		t, s, scope, "gmail", "ext-sm-1", "gmail-thread:sm-credits-1",
		"Re: NovaVoice Startup Program Credits",
		"From: Alex Chen <alex@novavoice.example>\nTo: Jordan Lin <jordan@acmelabs.example>\nConfirming 2,000 NovaVoice credits for AcmeLabs Pulse valid until 2026-12-13.",
		now.AddDate(0, 0, -2),
	)
	deskSrc := insertGraphTestSource(
		t, s, scope, "desk", "ext-desk-1", "desk:acmelabs",
		"Pulse 语音项目笔记",
		"Pulse 属于 AcmeLabs，正在测试 NovaVoice 实时语音接口。",
		now.AddDate(0, 0, -1),
	)

	insertGraphTestClaim(t, s, scope, emailSrc, alex, "fact",
		"Alex Chen 确认向 jordan@acmelabs.example 充值 2,000 NovaVoice credits，有效至 2026-12-13",
		now.AddDate(0, 0, -2),
		[]struct {
			ID   memory.ID
			Role string
		}{
			{alex, "person"},
			{novavoice, "organization"},
			{acmelabs, "project"},
		},
	)
	insertGraphTestClaim(t, s, scope, deskSrc, acmelabs, "fact",
		"AcmeLabs 旗下 Pulse 正在接入 NovaVoice 实时语音转录",
		now.AddDate(0, 0, -1),
		[]struct {
			ID   memory.ID
			Role string
		}{
			{acmelabs, "project"},
			{Pulse, "project"},
			{novavoice, "organization"},
		},
	)

	// Add 25 high-frequency hub entities to verify that heavy global hubs NEVER starve low-count Alex!
	hubSrc := insertGraphTestSource(t, s, scope, "desk", "ext-hubs", "", "Daily Hubs", "Daily routine hub records", now.AddDate(0, 0, -5))
	hubIDs := make([]memory.ID, 0, 25)
	for i := 0; i < 25; i++ {
		hubIDs = append(hubIDs, b3Entity(t, s, scope, "topic", fmt.Sprintf("高频主题-%02d", i)))
	}
	for i := 0; i < 24; i++ {
		for rep := 0; rep < 4; rep++ {
			insertGraphTestClaim(t, s, scope, hubSrc, hubIDs[i], "fact",
				fmt.Sprintf("高频主题 %d 和 %d 同步记录 #%d", i, i+1, rep),
				now.AddDate(0, 0, -5),
				[]struct {
					ID   memory.ID
					Role string
				}{
					{hubIDs[i], "topic"},
					{hubIDs[i+1], "topic"},
				},
			)
		}
	}

	// 1. Run zero-LLM selector sync.
	selEdges, err := s.SyncSelectorsForOwner(ctx, scope.OwnerID)
	if err != nil {
		t.Fatalf("SyncSelectorsForOwner: %v", err)
	}
	if selEdges == 0 {
		t.Fatal("expected SyncSelectorsForOwner to create at least one selector edge (Alex -> NovaVoice)")
	}

	// 2. Tree must include organization folder.
	tree, err := s.ReadKnowledgeTree(ctx, scope)
	if err != nil {
		t.Fatalf("ReadKnowledgeTree: %v", err)
	}
	if tree.Stats.OrganizationCount < 1 || len(tree.Organizations) < 1 {
		t.Fatalf("expected NovaVoice in tree.Organizations, got count=%d len=%d", tree.Stats.OrganizationCount, len(tree.Organizations))
	}

	// 3. Global Graph must display NovaVoice (organization) and give Alex degree >= 1 (0 false orphans!).
	graph, err := s.ReadKnowledgeGraphWithOptions(ctx, scope, workspace.KnowledgeGraphOptions{MaxNodes: 90})
	if err != nil {
		t.Fatalf("ReadKnowledgeGraphWithOptions: %v", err)
	}
	nodeByKey := map[string]workspace.KnowledgeGraphNode{}
	for _, n := range graph.Nodes {
		nodeByKey[n.Key] = n
	}
	smKey := "entity:" + string(novavoice)
	alexKey := "entity:" + string(alex)
	PulseKey := "entity:" + string(Pulse)
	if _, ok := nodeByKey[smKey]; !ok {
		t.Fatalf("expected NovaVoice (organization) node on graph; got %d nodes", len(graph.Nodes))
	}
	kn, ok := nodeByKey[alexKey]
	if !ok {
		t.Fatalf("expected Alex node on graph")
	}
	if kn.Degree < 1 {
		t.Fatalf("Alex must NOT be a false orphan on graph; got degree=%d", kn.Degree)
	}

	// 4. Node Dossier must expose Selectors and TypedRelations.
	dossier, err := s.ReadKnowledgeNode(ctx, scope, alexKey, 20)
	if err != nil {
		t.Fatalf("ReadKnowledgeNode: %v", err)
	}
	if len(dossier.Selectors) == 0 {
		t.Fatal("expected Alex dossier to include extracted email/domain selectors")
	}
	if len(dossier.TypedRelations) == 0 {
		t.Fatal("expected Alex dossier to include typed selector relation to NovaVoice")
	}

	// 5. Subgraph 2-hop expansion around Alex must reach NovaVoice, AcmeLabs, and Pulse.
	sub, err := s.ReadKnowledgeSubgraph(ctx, scope, alexKey, 2, 60)
	if err != nil {
		t.Fatalf("ReadKnowledgeSubgraph: %v", err)
	}
	subSet := map[string]bool{}
	for _, n := range sub.Nodes {
		subSet[n.Key] = true
	}
	for _, want := range []string{alexKey, smKey, "entity:" + string(acmelabs), PulseKey} {
		if !subSet[want] {
			t.Fatalf("expected 2-hop subgraph around Alex to include %s; got %+v", want, subSet)
		}
	}

	// 6. Shortest path between Alex and Pulse must connect in <= 2 hops.
	pathRes, err := s.ReadKnowledgePath(ctx, scope, alexKey, PulseKey)
	if err != nil {
		t.Fatalf("ReadKnowledgePath: %v", err)
	}
	if !pathRes.Found || pathRes.Hops == 0 || pathRes.Hops > 2 {
		t.Fatalf("expected path Alex -> Pulse in 1..2 hops, got found=%v hops=%d", pathRes.Found, pathRes.Hops)
	}

	// 7. TeamTools GraphInvestigator adapter resolves entity names cleanly.
	inv, ok := s.TeamToolsStore().(teamtools.GraphInvestigator)
	if !ok {
		t.Fatal("TeamToolsStore must implement teamtools.GraphInvestigator")
	}
	resolved, err := inv.ResolveGraphEntityKey(ctx, scope, workspace.Agent{ID: "secretary", Channel: "api"}, "NovaVoice")
	if err != nil || resolved != smKey {
		t.Fatalf("ResolveGraphEntityKey(NovaVoice) = (%q, %v), want %q", resolved, err, smKey)
	}
}

func TestRelationalKnowledgeGraphAIWeaveAndDetectiveFeedbackLoop(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	scope := owner()
	now := time.Now().UTC().Truncate(time.Second)

	alex := b3Entity(t, s, scope, "person", "Alex Chen")
	novavoice := b3Entity(t, s, scope, "organization", "NovaVoice")
	acmelabs := b3Entity(t, s, scope, "project", "AcmeLabs")
	rust := b3Entity(t, s, scope, "project", "学习 Rust")

	src := insertGraphTestSource(t, s, scope, "gmail", "ext-weave-1", "", "NovaVoice Startup Program",
		"Alex Chen granted 2000 NovaVoice credits to AcmeLabs valid until 2026-12-13.", now.AddDate(0, 0, -2))
	insertGraphTestClaim(t, s, scope, src, alex, "fact",
		"Alex Chen 代表 NovaVoice 向 AcmeLabs 授予 2,000 credits，有效至 2026-12-13",
		now.AddDate(0, 0, -2),
		[]struct {
			ID   memory.ID
			Role string
		}{{alex, "person"}, {novavoice, "organization"}, {acmelabs, "project"}},
	)

	// Seed 10 claims total so EnqueueGraphDetectiveTx threshold (>=10) is met,
	// including 5 Say-Do Gap intention claims on "学习 Rust" across 40 days.
	for i := 0; i < 6; i++ {
		ts := now.AddDate(0, 0, -(42 - i*6))
		s2 := insertGraphTestSource(t, s, scope, "desk", fmt.Sprintf("ext-rust-%d", i), "", "Rust 计划", "打算开始学 Rust", ts)
		insertGraphTestClaim(t, s, scope, s2, rust, "intention",
			fmt.Sprintf("第 %d 次计划这周系统学 Rust 并写一个小工具", i+1),
			ts,
			[]struct {
				ID   memory.ID
				Role string
			}{{rust, "project"}},
		)
	}
	for i := 0; i < 4; i++ {
		ts := now.AddDate(0, 0, -(70 - i*5))
		s3 := insertGraphTestSource(t, s, scope, "gmail", fmt.Sprintf("ext-alex-old-%d", i), "", "NovaVoice 跟进", "跟进 credits", ts)
		insertGraphTestClaim(t, s, scope, s3, alex, "fact",
			fmt.Sprintf("与 Alex 讨论 NovaVoice 额度 #%d", i+1),
			ts,
			[]struct {
				ID   memory.ID
				Role string
			}{{alex, "person"}, {novavoice, "organization"}},
		)
	}

	// Enqueue & run AI Graph Weave job with deterministic fake model.
	anchor := memory.Ref{ID: alex, Version: 1, Kind: memory.EntityKind}
	var enqWeave int
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var e error
		enqWeave, e = statestore.EnqueueGraphWeaveTx(ctx, tx, scope.OwnerID, anchor, now)
		return e
	})
	if err != nil || enqWeave != 1 {
		t.Fatalf("EnqueueGraphWeaveTx = (%d, %v), want (1, nil)", enqWeave, err)
	}
	job, err := s.Claim(ctx, time.Minute)
	if err != nil || job == nil {
		t.Fatalf("Claim weave job = (%+v, %v)", job, err)
	}

	weaveSvc := graphintel.WeaveService{
		Store: s.State,
		Generator: fakeGraphJobGen{reply: func(purpose, input string) string {
			var p graphintel.WeaveClusterPayload
			_ = json.Unmarshal([]byte(input), &p)
			aliasOf := func(name string) string {
				for _, e := range p.Entities {
					if e.Name == name {
						return e.Alias
					}
				}
				return ""
			}
			cAlias := "C1"
			for _, c := range p.Claims {
				if len(c.Entities) >= 2 {
					cAlias = c.Alias
					break
				}
			}
			eSM, eCoy := aliasOf("NovaVoice"), aliasOf("AcmeLabs")
			if eSM != "" && eCoy != "" {
				return fmt.Sprintf(`{"relations":[{"from":"%s","to":"%s","relation":"funds_or_grants","label":"授额 2000 credits","validFrom":"2026-09-14","validTo":"2026-12-13","evidence":["%s"],"confidence":0.95}],"curations":[]}`, eSM, eCoy, cAlias)
			}
			return `{"relations":[],"curations":[]}`
		}},
	}
	if err := weaveSvc.Process(ctx, *job); err != nil {
		t.Fatalf("WeaveService.Process: %v", err)
	}

	// Verify graph_weaver_state watermark was saved and typed edge persisted.
	var wovenCount int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM graph_weaver_state WHERE owner_id = $1`, string(scope.OwnerID)).Scan(&wovenCount); err != nil || wovenCount == 0 {
		t.Fatalf("expected graph_weaver_state watermarks, got count=%d err=%v", wovenCount, err)
	}
	var validToStr, epistemicTier, edgeID string
	err = s.Pool.QueryRow(ctx, `SELECT id::text, epistemic_tier, to_char(valid_to AT TIME ZONE 'UTC', 'YYYY-MM-DD') FROM entity_relations WHERE owner_id=$1 AND from_entity_id=$2 AND to_entity_id=$3 AND relation_type='funds_or_grants' AND origin='graph_weaver'`,
		string(scope.OwnerID), string(novavoice), string(acmelabs)).Scan(&edgeID, &epistemicTier, &validToStr)
	if err != nil || validToStr != "2026-12-13" || epistemicTier != graphintel.TierInferred {
		t.Fatalf("expected AI-woven funds_or_grants edge with tier=inferred & valid_to=2026-12-13, got id=%q tier=%q validTo=%q err=%v", edgeID, epistemicTier, validToStr, err)
	}

	// Verify SearchKnowledgeEntities finds entities safely (and escapes LIKE wildcards).
	hits, err := s.SearchKnowledgeEntities(ctx, scope, "Nova%", 10)
	if err != nil {
		t.Fatalf("SearchKnowledgeEntities wildcard: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("literal %% must be escaped in SearchKnowledgeEntities, got %+v", hits)
	}
	hits, err = s.SearchKnowledgeEntities(ctx, scope, "NovaVoice", 10)
	if err != nil || len(hits) == 0 || hits[0].Name != "NovaVoice" {
		t.Fatalf("SearchKnowledgeEntities(NovaVoice) = (%+v, %v)", hits, err)
	}

	// Verify ReadEdgeEvidence returns grounded claim & source excerpts.
	var claimIDsJSON []byte
	if err := s.Pool.QueryRow(ctx, `SELECT evidence_claim_ids FROM entity_relations WHERE owner_id=$1 AND id=$2`, string(scope.OwnerID), edgeID).Scan(&claimIDsJSON); err != nil {
		t.Fatalf("load evidence_claim_ids: %v", err)
	}
	var claimIDs []string
	_ = json.Unmarshal(claimIDsJSON, &claimIDs)
	evItems, err := s.ReadEdgeEvidence(ctx, scope, claimIDs, nil)
	if err != nil || len(evItems) == 0 {
		t.Fatalf("ReadEdgeEvidence = (%+v, %v), want >=1 grounded claim excerpt", evItems, err)
	}

	// Verify CorrectGraphRelation: confirm promotes inferred -> fact, delete sets undone_at & prevents SaveRelations resurrection.
	if err := s.CorrectGraphRelation(ctx, scope, edgeID, "confirm", "", "", ""); err != nil {
		t.Fatalf("CorrectGraphRelation(confirm): %v", err)
	}
	if err := s.Pool.QueryRow(ctx, `SELECT epistemic_tier FROM entity_relations WHERE owner_id=$1 AND id=$2`, string(scope.OwnerID), edgeID).Scan(&epistemicTier); err != nil || epistemicTier != graphintel.TierFact {
		t.Fatalf("expected confirm to promote tier to fact, got %q err=%v", epistemicTier, err)
	}
	if err := s.CorrectGraphRelation(ctx, scope, edgeID, "delete", "", "", ""); err != nil {
		t.Fatalf("CorrectGraphRelation(delete): %v", err)
	}
	var undoneCount int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM entity_relations WHERE owner_id=$1 AND id=$2 AND undone_at IS NOT NULL`, string(scope.OwnerID), edgeID).Scan(&undoneCount); err != nil || undoneCount != 1 {
		t.Fatalf("expected deleted edge to have undone_at set, got count=%d err=%v", undoneCount, err)
	}
	// Deleted edge must NOT be resurrectable via confirm or reverse.
	if err := s.CorrectGraphRelation(ctx, scope, edgeID, "confirm", "", "", ""); err == nil {
		t.Fatal("expected CorrectGraphRelation(confirm) on deleted edge to fail")
	}

	// Enqueue & run AI Detective job with deterministic fake model.
	var enqDet int
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var e error
		enqDet, e = statestore.EnqueueGraphDetectiveTx(ctx, tx, scope.OwnerID, anchor, now)
		return e
	})
	if err != nil || enqDet != 1 {
		t.Fatalf("EnqueueGraphDetectiveTx = (%d, %v), want (1, nil)", enqDet, err)
	}
	detJob, err := s.Claim(ctx, time.Minute)
	if err != nil || detJob == nil {
		t.Fatalf("Claim detective job = (%+v, %v)", detJob, err)
	}

	detSvc := graphintel.DetectiveService{
		Store: s.State,
		Now:   func() time.Time { return now },
		Generator: fakeGraphJobGen{reply: func(purpose, input string) string {
			var env struct {
				Candidates []graphintel.DetectiveCandidate `json:"candidates"`
			}
			_ = json.Unmarshal([]byte(input), &env)
			if len(env.Candidates) == 0 {
				return `{"insights":[]}`
			}
			c := env.Candidates[0]
			return fmt.Sprintf(`{"insights":[{"candidate":"%s","title":"反复计划学习 Rust 却零落地","summary":"过去 42 天反复提及 6 次学习 Rust，但未记录任何已完成任务。","actionHint":"拆出 1 个 20 分钟最小起步动作或移入孵化池。","linkEntities":false,"confidence":0.91}]}`, c.Alias)
		}},
	}
	if err := detSvc.Process(ctx, *detJob); err != nil {
		t.Fatalf("DetectiveService.Process: %v", err)
	}

	insights, err := s.ListInsights(ctx, scope, "active")
	if err != nil || len(insights) == 0 {
		t.Fatalf("expected active detective insight, got len=%d err=%v", len(insights), err)
	}

	// Promote insight to a real workspace task and verify idempotent double-click returns the same item.
	promoted, taskItem, err := s.PromoteInsightToTask(ctx, scope, insights[0].ID)
	if err != nil || promoted.ActionItemID == "" || taskItem.ID != promoted.ActionItemID {
		t.Fatalf("PromoteInsightToTask = (%+v, %+v, %v)", promoted, taskItem, err)
	}
	promoted2, taskItem2, err := s.PromoteInsightToTask(ctx, scope, insights[0].ID)
	if err != nil || taskItem2.ID != taskItem.ID || promoted2.ActionItemID != promoted.ActionItemID {
		t.Fatalf("idempotent PromoteInsightToTask = (%+v, %+v, %v), want item %q", promoted2, taskItem2, err, taskItem.ID)
	}

	// Dismiss the insight and verify LoadDetectiveDataset permanently suppresses its dedupe_key.
	dismissed, err := s.SubmitInsightFeedback(ctx, scope, insights[0].ID, "dismiss", "只是随口提提")
	if err != nil || dismissed.State != "dismissed" {
		t.Fatalf("SubmitInsightFeedback(dismiss) = (%+v, %v)", dismissed, err)
	}
	ds, err := s.LoadDetectiveDataset(ctx, scope.OwnerID, now)
	if err != nil {
		t.Fatalf("LoadDetectiveDataset: %v", err)
	}
	if !ds.DismissedKeys[dismissed.DedupeKey] {
		t.Fatalf("expected dismissed dedupe_key %q to appear in DismissedKeys", dismissed.DedupeKey)
	}

	// Verify Delete (eraseUnit) cascades cleanly into entity_selectors, entity_relations (wiping quote/note/properties on surviving edges), and memory_patterns.
	if _, err := s.SyncSelectorsForOwner(ctx, scope.OwnerID); err != nil {
		t.Fatalf("SyncSelectorsForOwner: %v", err)
	}
	if _, err := s.Pool.Exec(ctx, `
		INSERT INTO entity_selectors(owner_id, entity_id, selector_kind, selector_value, source_id, confidence)
		VALUES ($1,$2,'email_address','alex@novavoice.example',$3,0.98)
		ON CONFLICT DO NOTHING
	`, string(scope.OwnerID), string(alex), string(src)); err != nil {
		t.Fatalf("seed selector: %v", err)
	}
	keepSrc := insertGraphTestSource(t, s, scope, "desk", "ext-keep-1", "", "Retained Note", "Kept source", now)
	if _, err := s.Pool.Exec(ctx, `
		INSERT INTO entity_relations(owner_id, from_entity_id, to_entity_id, relation_type, epistemic_tier, label, confidence, origin, evidence_source_ids, evidence_quote, evidence_note, properties)
		VALUES ($1,$2,$3,'represents','inferred','敏感标签',0.9,'graph_weaver',jsonb_build_array($4::text,$5::text),'敏感原文摘录','敏感备注',jsonb_build_object('quote','敏感原文摘录','selectorValue','alex@novavoice.example','keep','ok'))
		ON CONFLICT (owner_id, from_entity_id, to_entity_id, relation_type) DO UPDATE SET
		  evidence_source_ids = EXCLUDED.evidence_source_ids, evidence_quote = EXCLUDED.evidence_quote, evidence_note = EXCLUDED.evidence_note, properties = EXCLUDED.properties, undone_at = NULL
	`, string(scope.OwnerID), string(alex), string(novavoice), string(src), string(keepSrc)); err != nil {
		t.Fatalf("seed surviving relation: %v", err)
	}
	if err := s.Delete(ctx, scope, memory.DeleteRequest{
		Targets:        []memory.Ref{{ID: src, Version: 1, Kind: memory.SourceKind}},
		IncludeSources: true,
	}); err != nil {
		t.Fatalf("Delete(source): %v", err)
	}
	var leftoverSel int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM entity_selectors WHERE owner_id=$1 AND source_id=$2`, string(scope.OwnerID), string(src)).Scan(&leftoverSel); err != nil || leftoverSel != 0 {
		t.Fatalf("expected Delete to purge entity_selectors for erased source, got %d err=%v", leftoverSel, err)
	}
	var survQuote, survNote, survLabel, survProps string
	if err := s.Pool.QueryRow(ctx, `SELECT evidence_quote, evidence_note, label, properties::text FROM entity_relations WHERE owner_id=$1 AND from_entity_id=$2 AND to_entity_id=$3 AND relation_type='represents'`,
		string(scope.OwnerID), string(alex), string(novavoice)).Scan(&survQuote, &survNote, &survLabel, &survProps); err != nil {
		t.Fatalf("load surviving relation: %v", err)
	}
	if survQuote != "" || survNote != "" || survLabel != "" {
		t.Fatalf("expected erased source text fields to be scrubbed on surviving edge, got quote=%q note=%q label=%q", survQuote, survNote, survLabel)
	}
	if survProps != `{"keep": "ok"}` {
		t.Fatalf("expected quote/selectorValue stripped from surviving edge properties, got %s", survProps)
	}
}

func TestGraphV2SensitivityFirewallAndBackgroundEraseScrub(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	scope := owner()
	now := time.Now().UTC().Truncate(time.Second)

	pubA := b3Entity(t, s, scope, "project", "PublicProjectA")
	pubB := b3Entity(t, s, scope, "organization", "PublicOrgB")
	secretClinic := b3Entity(t, s, scope, "organization", "PrivateClinicX")
	secretPartner := b3Entity(t, s, scope, "person", "DrPrivateY")
	secretGroup := b3Entity(t, s, scope, "topic", "PrivateFinanceVault")

	pubSrc := insertGraphTestSource(t, s, scope, "desk", "ext-pub-1", "conv-pub", "Public Update", "PublicProjectA collaborates with PublicOrgB", now.AddDate(0, 0, -2))
	privSrc := insertGraphTestSource(t, s, scope, "private-diary", "ext-priv-1", "conv-priv", "Private Medical Entry", "Visited PrivateClinicX with DrPrivateY", now.AddDate(0, 0, -1))
	finSrc := insertGraphTestSource(t, s, scope, "desk", "ext-fin-1", "conv-fin", "Finance Note", "Reviewed PrivateFinanceVault balance", now.AddDate(0, 0, -1))

	pubClaim := insertGraphTestClaim(t, s, scope, pubSrc, pubA, "fact",
		"PublicProjectA 与 PublicOrgB 正式签约合作", now.AddDate(0, 0, -2),
		[]struct {
			ID   memory.ID
			Role string
		}{{pubA, "project"}, {pubB, "organization"}})
	privClaim := insertGraphTestClaim(t, s, scope, privSrc, secretClinic, "fact",
		"在 PrivateClinicX 找 DrPrivateY 复诊的私密记录", now.AddDate(0, 0, -1),
		[]struct {
			ID   memory.ID
			Role string
		}{{secretClinic, "organization"}, {secretPartner, "person"}})
	finClaim := insertGraphTestClaim(t, s, scope, finSrc, secretGroup, "fact",
		"PrivateFinanceVault 私密资产核对", now.AddDate(0, 0, -1),
		[]struct {
			ID   memory.ID
			Role string
		}{{secretGroup, "topic"}, {pubA, "project"}})
	_ = pubClaim

	// Configure owner_memory_policy: private-diary connector + PrivateFinanceVault group blocked from cloud.
	pol, err := memorypolicy.Validate(memorypolicy.UpdateInput{
		Decay: memorypolicy.DefaultPolicy().Decay,
		Trust: memorypolicy.DefaultPolicy().Trust,
		Sensitivity: memorypolicy.SensitivityPolicy{
			SensitiveConnectors:        []string{"private-diary"},
			SensitiveGroups:            []string{"entity:" + string(secretGroup)},
			AllowTrustedCloudSensitive: false,
			BlockSensitiveWebSearch:    true,
			ModelTrustTiers: map[string]string{
				"cloud-sec": "trusted_cloud",
				"local-llm": "local",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertMemoryPolicy(ctx, scope, pol, false); err != nil {
		t.Fatal(err)
	}

	// Seed 1 public + 2 sensitive active high-confidence detective insights.
	insertInsight := func(eid memory.ID, title, conn string, cid, sid memory.ID) {
		ev, _ := json.Marshal([]graphintel.InsightSource{{ClaimID: string(cid), SourceID: string(sid), Connector: conn, Excerpt: title}})
		if _, err := s.Pool.Exec(ctx, `
			INSERT INTO memory_patterns(owner_id, id, kind, title, trigger_json, action_text, entity_id, sample_count, window_days, confidence, state, evidence_refs, dedupe_key)
			VALUES ($1,$2,'say_do_gap',$3,'{"summary":"test"}'::jsonb,'跟进',$4,4,30,0.92,'active',$5::jsonb,$6)
		`, string(scope.OwnerID), string(memory.NewID()), title, string(eid), ev, "dk:"+title); err != nil {
			t.Fatalf("seed insight %s: %v", title, err)
		}
	}
	insertInsight(pubA, "PublicProjectA 公开线索", "desk", pubClaim, pubSrc)
	insertInsight(secretClinic, "PrivateClinicX 私密复诊线索", "private-diary", privClaim, privSrc)
	insertInsight(secretGroup, "PrivateFinanceVault 私密财务线索", "desk", finClaim, finSrc)

	// 1. PrepareWeaveCluster must NEVER include sensitive connector or sensitive group entities/claims.
	cluster, found, err := s.PrepareWeaveCluster(ctx, scope.OwnerID, "", 20)
	if err != nil {
		t.Fatalf("PrepareWeaveCluster: %v", err)
	}
	if !found {
		t.Fatal("expected public cluster to still be weaveable")
	}
	for _, e := range cluster.Payload.Entities {
		if e.EntityID == string(secretClinic) || e.EntityID == string(secretPartner) || e.EntityID == string(secretGroup) {
			t.Fatalf("sensitive entity leaked into PrepareWeaveCluster payload: %+v", e)
		}
	}
	for _, c := range cluster.Payload.Claims {
		if c.ClaimID == string(privClaim) || c.ClaimID == string(finClaim) {
			t.Fatalf("sensitive claim leaked into PrepareWeaveCluster payload: %+v", c)
		}
	}

	// 2. LoadDetectiveDataset must NEVER include sensitive entities or claims.
	ds, err := s.LoadDetectiveDataset(ctx, scope.OwnerID, now)
	if err != nil {
		t.Fatalf("LoadDetectiveDataset: %v", err)
	}
	for _, eid := range []string{string(secretClinic), string(secretPartner), string(secretGroup)} {
		if len(ds.ActivityByEntity[eid]) > 0 {
			t.Fatalf("sensitive entity %s leaked into LoadDetectiveDataset ActivityByEntity", eid)
		}
	}

	// 3. GraphInvestigator (archivist_investigate_graph) enforces agent trust circle: cloud blocked, local allowed.
	inv := s.TeamToolsStore().(teamtools.GraphInvestigator)
	cloudAgent := workspace.Agent{ID: "cloud-sec", Channel: "api", MemoryKinds: []string{"fact"}}
	localAgent := workspace.Agent{ID: "local-llm", Channel: "local", MemoryKinds: []string{"fact"}}
	// Grant both agents all fixture claims so the sensitivity policy alone distinguishes them.
	for _, id := range []memory.ID{pubClaim, privClaim, finClaim} {
		if _, err := s.Pool.Exec(ctx, `INSERT INTO record_grants VALUES($1,$2,$3),($1,$2,$4)`, scope.OwnerID, id, cloudAgent.ID, localAgent.ID); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := inv.ResolveGraphEntityKey(ctx, scope, cloudAgent, "PrivateClinicX"); err == nil {
		t.Fatal("cloud agent must NOT resolve sensitive-connector entity PrivateClinicX")
	}
	if _, err := inv.ResolveGraphEntityKey(ctx, scope, cloudAgent, "PrivateFinanceVault"); err == nil {
		t.Fatal("cloud agent must NOT resolve sensitive-group entity PrivateFinanceVault")
	}
	if key, err := inv.ResolveGraphEntityKey(ctx, scope, localAgent, "PrivateClinicX"); err != nil || key != "entity:"+string(secretClinic) {
		t.Fatalf("local agent must be allowed to resolve PrivateClinicX, got (%q, %v)", key, err)
	}

	cloudInsights, err := inv.ListGraphInsights(ctx, scope, cloudAgent, nil, "active")
	if err != nil {
		t.Fatalf("ListGraphInsights(cloud): %v", err)
	}
	if len(cloudInsights) != 1 || cloudInsights[0].Title != "PublicProjectA 公开线索" {
		t.Fatalf("cloud agent must only see public insight, got %+v", cloudInsights)
	}
	localInsights, err := inv.ListGraphInsights(ctx, scope, localAgent, nil, "active")
	if err != nil || len(localInsights) != 3 {
		t.Fatalf("local agent must see all 3 insights, got len=%d err=%v", len(localInsights), err)
	}

	// 4. Secretary situational anchor must NOT inject sensitive high-confidence insights.
	_, _, _, secRules, err := s.ReadContextAnchorRaw(ctx, scope.OwnerID, "secretary", "")
	if err != nil {
		t.Fatalf("ReadContextAnchorRaw: %v", err)
	}
	joinedRules := strings.Join(secRules, "\n")
	if strings.Contains(joinedRules, "PrivateClinicX") || strings.Contains(joinedRules, "PrivateFinanceVault") {
		t.Fatalf("sensitive detective insight leaked into Secretary situational anchor: %q", joinedRules)
	}
	if !strings.Contains(joinedRules, "PublicProjectA") {
		t.Fatalf("expected public detective insight cue in Secretary anchor, got %q", joinedRules)
	}

	// 5. Verify Delete scrubs background-input-v1 & direct-input-v1 model_call_payloads, background_model_results,
	// entity_curation_proposals, and memory_signals!
	bgCallID, bgExecID := memory.NewID(), memory.NewID()
	dirCallID, dirExecID := memory.NewID(), memory.NewID()
	manifestBG := fmt.Sprintf(`{"version":"background-input-v1","memoryRefs":[{"id":"%s","version":1,"kind":"claim"}]}`, privClaim)
	manifestDir := fmt.Sprintf(`{"version":"direct-input-v1","memoryRefs":[{"id":"%s","version":1,"kind":"source"}]}`, privSrc)
	for _, row := range []struct {
		cid, eid memory.ID
		fn, man  string
	}{
		{bgCallID, bgExecID, "graph_weave", manifestBG},
		{dirCallID, dirExecID, "specialist", manifestDir},
	} {
		if _, err := s.Pool.Exec(ctx, `
			INSERT INTO model_calls(owner_id, id, execution_id, root_execution_id, attempt_number, attempt_limit, function_name, stage, provider_id, model, prompt_name, instruction_hash, context_builder_version, input_manifest, required_capabilities, actual_mode, outcome, accounting_state, created_at, started_at, finished_at)
			VALUES ($1,$2,$3,$3,1,1,$4,'answer','p','m','graph-weave',repeat('a',64),'v2',$5::jsonb,'[]'::jsonb,'{}'::jsonb,'returned','settled',$6,$6,$6)
		`, string(scope.OwnerID), string(row.cid), string(row.eid), row.fn, row.man, now); err != nil {
			t.Fatalf("seed model_calls: %v", err)
		}
		if _, err := s.Pool.Exec(ctx, `
			INSERT INTO model_call_payloads(owner_id, call_id, instructions, model_input, raw_output)
			VALUES ($1,$2,'sys','PrivateClinicX secret prompt','secret output')
		`, string(scope.OwnerID), string(row.cid)); err != nil {
			t.Fatalf("seed model_call_payloads: %v", err)
		}
	}
	if _, err := s.Pool.Exec(ctx, `
		INSERT INTO background_model_results(owner_id, job_id, purpose, prompt, output, reservation_id, provider_id, model, input_tokens, output_tokens, cost, refs)
		VALUES ($1,$2,'graph_weave','{"secret":true}'::jsonb,'{}',$3,'p','m',10,5,0,$4::jsonb)
	`, string(scope.OwnerID), string(bgExecID), string(memory.NewID()), fmt.Sprintf(`[{"id":"%s","version":1,"kind":"claim"}]`, privClaim)); err != nil {
		t.Fatalf("seed background_model_results: %v", err)
	}
	if _, err := s.Pool.Exec(ctx, `
		INSERT INTO entity_curation_proposals(owner_id, id, dedupe_key, action, source_entity_id, reason, state)
		VALUES ($1,$2,'prop-priv','retype',$3,'PrivateClinicX secret reason','pending')
	`, string(scope.OwnerID), string(memory.NewID()), string(secretClinic)); err != nil {
		t.Fatalf("seed entity_curation_proposals: %v", err)
	}
	if _, err := s.Pool.Exec(ctx, `
		INSERT INTO memory_signals(owner_id, id, kind, entity_id, source_id, source_version, occurred_at, payload)
		VALUES ($1,$2,'location',$3,$4,1,$5,'{"note":"PrivateClinicX"}'::jsonb)
	`, string(scope.OwnerID), string(memory.NewID()), string(secretClinic), string(privSrc), now); err != nil {
		t.Fatalf("seed memory_signals: %v", err)
	}

	if err := s.Delete(ctx, scope, memory.DeleteRequest{
		Targets:        []memory.Ref{{ID: privSrc, Version: 1, Kind: memory.SourceKind}},
		IncludeSources: true,
	}); err != nil {
		t.Fatalf("Delete(privSrc): %v", err)
	}

	checkZero := func(label, q string, args ...any) {
		t.Helper()
		var cnt int
		if err := s.Pool.QueryRow(ctx, q, args...).Scan(&cnt); err != nil || cnt != 0 {
			t.Fatalf("expected 0 leftover rows in %s after erase, got %d (err=%v)", label, cnt, err)
		}
	}
	checkZero("model_call_payloads(bg+direct)", `SELECT count(*) FROM model_call_payloads WHERE owner_id=$1 AND call_id = ANY($2::uuid[])`,
		string(scope.OwnerID), []string{string(bgCallID), string(dirCallID)})
	checkZero("background_model_results", `SELECT count(*) FROM background_model_results WHERE owner_id=$1 AND job_id=$2`,
		string(scope.OwnerID), string(bgExecID))
	checkZero("entity_curation_proposals", `SELECT count(*) FROM entity_curation_proposals WHERE owner_id=$1 AND source_entity_id=$2`,
		string(scope.OwnerID), string(secretClinic))
	checkZero("memory_signals", `SELECT count(*) FROM memory_signals WHERE owner_id=$1 AND (source_id=$2 OR entity_id=$3)`,
		string(scope.OwnerID), string(privSrc), string(secretClinic))
}
