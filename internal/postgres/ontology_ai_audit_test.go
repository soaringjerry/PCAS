package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type fakeOntologyModel struct {
	provider ai.Provider
	replyFn  func(input string) (ai.Result, error)
}

func (f fakeOntologyModel) SelectOntologyProvider() (ai.Provider, bool) {
	return f.provider, true
}

func (f fakeOntologyModel) GenerateOntology(_ context.Context, _ ai.Provider, _, input string) (ai.Result, error) {
	return f.replyFn(input)
}

func TestOntologyAIDeepAuditSavesValidatedProposalsAndLogsUsage(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	scope := owner()
	now := time.Now().UTC().Truncate(time.Second)

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.Pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}

	// Create source & claims for 3 entities where pure string matching cannot link them:
	// "防晒信息图" (project) and "SCI1000" (project) and "莫纳什" vs "Monash" (place/topic synonym).
	sid := memory.NewID()
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO memory_records(owner_id, id, kind, version, state) VALUES ($1,$2,'source',1,'active')`, []any{string(scope.OwnerID), string(sid)}},
		{`INSERT INTO record_versions(owner_id, record_id, version, expressed_at, recorded_at, state, actor) VALUES ($1,$2,1,$3,$3,'active','user')`, []any{string(scope.OwnerID), string(sid), now}},
		{`INSERT INTO sources(owner_id, id, connector, external_id) VALUES ($1,$2,'desk','ext-ai-audit')`, []any{string(scope.OwnerID), string(sid)}},
		{`INSERT INTO source_versions(owner_id, source_id, version, external_version, content_hash, title, body, media_type) VALUES ($1,$2,1,'v1',decode(repeat('ef',32),'hex'),'Science Poster','Science communication infographic work','text/plain')`, []any{string(scope.OwnerID), string(sid)}},
	} {
		if _, err := tx.Exec(ctx, stmt.q, stmt.args...); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	sci1000 := b3Entity(t, s, scope, "project", "SCI1000")
	poster := b3Entity(t, s, scope, "project", "防晒信息图")
	monashCN := b3Entity(t, s, scope, "topic", "莫纳什")
	monashEN := b3Entity(t, s, scope, "place", "Monash")

	insertClaim := func(eid memory.ID, role, text string) {
		cid := memory.NewID()
		cTx, err := s.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range []struct {
			q    string
			args []any
		}{
			{`INSERT INTO memory_records(owner_id, id, kind, version, state) VALUES ($1,$2,'claim',1,'active')`, []any{string(scope.OwnerID), string(cid)}},
			{`INSERT INTO record_versions(owner_id, record_id, version, expressed_at, recorded_at, state, actor) VALUES ($1,$2,1,$3,$3,'active','user')`, []any{string(scope.OwnerID), string(cid), now}},
			{`INSERT INTO claims(owner_id, id, organized) VALUES ($1,$2,1)`, []any{string(scope.OwnerID), string(cid)}},
			{`INSERT INTO claim_revisions(owner_id, claim_id, version, subject_id, predicate, value, scope, nature, acquisition, confirmation, change_type, category, durable, memory_layer) VALUES ($1,$2,1,$3,'statement',to_jsonb($4::text),'{}'::jsonb,'fact','direct','adopted','initial','progress',true,'semantic')`, []any{string(scope.OwnerID), string(cid), string(eid), text}},
			{`INSERT INTO evidence(owner_id, id, source_id, source_version, target_id, target_version, locator, acquisition, stance) VALUES ($1,$2,$3,1,$4,1,'{}'::jsonb,'direct','supports')`, []any{string(scope.OwnerID), string(memory.NewID()), string(sid), string(cid)}},
		} {
			if _, err := cTx.Exec(ctx, stmt.q, stmt.args...); err != nil {
				_ = cTx.Rollback(ctx)
				t.Fatal(err)
			}
		}
		if err := cTx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO claim_mentions(owner_id, claim_id, claim_version, entity_id, role) VALUES ($1,$2,1,$3,$4) ON CONFLICT DO NOTHING`,
			string(scope.OwnerID), string(cid), string(eid), role)
	}

	insertClaim(sci1000, "project", "SCI1000 science communication unit")
	insertClaim(poster, "project", "防晒信息图需要按科学传播评分标准排版")
	insertClaim(monashCN, "topic", "莫纳什大学开学时间")
	insertClaim(monashEN, "place", "Monash Clayton campus")

	// Read digest first to learn exact entity indices for our fake model response.
	digest, err := s.ReadOntologyDigest(ctx, scope, 50)
	if err != nil {
		t.Fatalf("ReadOntologyDigest: %v", err)
	}
	idxByID := map[string]int{}
	for _, e := range digest.Entities {
		idxByID[e.EntityID] = e.N
	}
	if idxByID[string(poster)] == 0 || idxByID[string(sci1000)] == 0 {
		t.Fatalf("expected poster and sci1000 in digest, got %+v", digest.Entities)
	}

	fake := fakeOntologyModel{
		provider: ai.Provider{ID: "fast-test", Model: "gpt-test-mini"},
		replyFn: func(string) (ai.Result, error) {
			return ai.Result{
				Text: fmt.Sprintf(`{"proposals":[
					{"action":"reparent","source":%d,"target":%d,"relationType":"belongs_to","confidence":0.93,"reason":"防晒信息图是 SCI1000 科学传播课程的具体作业"},
					{"action":"merge","source":%d,"target":%d,"confidence":0.91,"reason":"莫纳什与 Monash 指代同一所大学"},
					{"action":"reparent","source":%d,"target":%d,"confidence":0.50,"reason":"低置信度应被过滤"}
				]}`, idxByID[string(poster)], idxByID[string(sci1000)],
					idxByID[string(monashCN)], idxByID[string(monashEN)],
					idxByID[string(sci1000)], idxByID[string(poster)]),
				InputTokens:  1200,
				OutputTokens: 180,
				Cost:         0.0024,
			}, nil
		},
	}

	res, err := workspace.RunOntologyAIAudit(ctx, scope, s, fake)
	if err != nil {
		t.Fatalf("RunOntologyAIAudit: %v", err)
	}
	if res.Added != 2 || res.Model != "gpt-test-mini" || res.InputTokens != 1200 {
		t.Fatalf("expected 2 validated AI proposals (filtering low confidence), got %+v", res)
	}

	// Verify both proposals persisted with origin='llm_curator'.
	llmCount := 0
	for _, p := range res.Report.Pending {
		if p.Origin == "llm_curator" {
			llmCount++
		}
	}
	if llmCount != 2 {
		t.Fatalf("expected 2 llm_curator pending proposals, got %d", llmCount)
	}

	// Verify usage was logged cleanly to model_usage for /observe!
	var usageRows int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM model_usage WHERE owner_id = $1 AND purpose = 'organize' AND model = 'gpt-test-mini'`, string(scope.OwnerID)).Scan(&usageRows); err != nil {
		t.Fatal(err)
	}
	if usageRows != 1 {
		t.Fatalf("expected 1 model_usage row for AI ontology audit, got %d", usageRows)
	}
}
