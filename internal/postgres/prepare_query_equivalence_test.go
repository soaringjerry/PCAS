package postgres

import (
	"bytes"
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/claimstore"
	"github.com/soaringjerry/PCAS/internal/postgres/intakestore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
)

func TestPrepareQueryRewritesMatchReferenceSemantics(t *testing.T) {
	s, scope := p2Fixture(t, 150)
	ctx := context.Background()

	// Seed entity mentions, unrestricted + scoped rules, withdrawn sources,
	// a handover row, and a persona mirror to exercise all prepare rewrites.
	var topicID, personID string
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		id, err := claimstore.EntityTx(ctx, tx, scope.OwnerID, "topic", "虚构主题甲")
		if err != nil {
			return err
		}
		topicID = string(id)
		pid, err := claimstore.EntityTx(ctx, tx, scope.OwnerID, "person", "虚构人物霜叶")
		if err != nil {
			return err
		}
		personID = string(pid)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 10; i++ {
		b4Exec(t, s, `INSERT INTO claim_mentions(owner_id,claim_id,claim_version,entity_id,role) VALUES($1,$2,1,$3,'topic')`, scope.OwnerID, p2ID("claim", i), topicID)
	}
	for i := 5; i <= 15; i++ {
		b4Exec(t, s, `INSERT INTO claim_mentions(owner_id,claim_id,claim_version,entity_id,role) VALUES($1,$2,1,$3,'person')`, scope.OwnerID, p2ID("claim", i), personID)
	}
	// Mark some claims as rules (both unrestricted and scoped), withdraw one source,
	// and mark one claim inferred + one excluded on task 4.
	for i := 20; i <= 25; i++ {
		b4Exec(t, s, `UPDATE claim_revisions SET category='rule' WHERE owner_id=$1 AND claim_id=$2`, scope.OwnerID, p2ID("claim", i))
		b4Exec(t, s, `INSERT INTO assistant_requirements(owner_id,claim_id,claim_version,unrestricted,scope) VALUES($1,$2,1,$3,$4)`, scope.OwnerID, p2ID("claim", i), i <= 21, "虚构范围")
	}
	b4Exec(t, s, `UPDATE memory_records SET state='withdrawn' WHERE owner_id=$1 AND id=$2`, scope.OwnerID, p2ID("source", 2))
	b4Exec(t, s, `UPDATE memory_records SET state='withdrawn' WHERE owner_id=$1 AND id=$2`, scope.OwnerID, p2ID("source", 22))
	b4Exec(t, s, `UPDATE claim_revisions SET acquisition='inferred' WHERE owner_id=$1 AND claim_id=$2`, scope.OwnerID, p2ID("claim", 3))
	b4Exec(t, s, `INSERT INTO context_exclusions VALUES($1,$2,$3)`, scope.OwnerID, p2ID("task", 4), p2ID("claim", 4))

	// 1. AssistantRequirementsTx matches status_current_members WHERE key='self:rule'.
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		gotReqs, err := s.AssistantRequirementsTx(ctx, tx, scope)
		if err != nil {
			return err
		}
		wantReqs := []workspace.AssistantRequirement{}
		rows, err := tx.Query(ctx, `SELECT m.claim_id::text,c.value #>> '{}',coalesce(a.unrestricted,false),coalesce(a.scope,$2)
 FROM status_current_members m JOIN claim_revisions c ON(c.owner_id,c.claim_id,c.version)=(m.owner_id,m.claim_id,m.claim_version)
 LEFT JOIN assistant_requirements a ON(a.owner_id,a.claim_id,a.claim_version)=(m.owner_id,m.claim_id,m.claim_version)
 WHERE m.owner_id=$1 AND m.key='self:rule' ORDER BY m.claim_id`, string(scope.OwnerID), workspace.UnclassifiedScope)
		if err != nil {
			return err
		}
		for rows.Next() {
			var r workspace.AssistantRequirement
			if err := rows.Scan(&r.MemoryID, &r.Text, &r.Unrestricted, &r.Scope); err != nil {
				rows.Close()
				return err
			}
			wantReqs = append(wantReqs, r)
		}
		rows.Close()
		if !bytes.Equal(kernel.JSON(wantReqs), kernel.JSON(gotReqs.Items)) {
			t.Fatalf("AssistantRequirementsTx mismatch: want=%s got=%s", kernel.JSON(wantReqs), kernel.JSON(gotReqs.Items))
		}

		// 2. VisibleGroups matches status_current_members across both global and task-scoped views.
		agent := workspace.Agent{ID: "model", Enabled: true}
		for _, thing := range []*string{nil, strPtr(p2ID("task", 4))} {
			var use contextbuilder.UseContext
			use.Installed = true
			if err := s.FinishUseContextTx(ctx, tx, scope, agent, thing, "", nil, &use); err != nil {
				return err
			}
			wantGroups, err := kernel.QueryDocuments[workspace.StatusCardRef](ctx, tx, `WITH members AS MATERIALIZED(SELECT * FROM status_current_members WHERE owner_id=$1),
 grouped AS (
  SELECT m.owner_id, m.key, m.kind, m.name, m.entity_id, count(*) AS cnt
  FROM members m JOIN claim_revisions c ON(c.owner_id,c.claim_id,c.version)=(m.owner_id,m.claim_id,m.claim_version)
  WHERE m.owner_id=$1 AND ($2 OR c.acquisition!='inferred')
  AND EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=m.owner_id AND g.record_id=m.claim_id AND g.principal_id=$3)
  AND NOT EXISTS(SELECT 1 FROM context_exclusions ex WHERE ex.owner_id=m.owner_id AND ex.thing_id=$4::uuid AND ex.memory_id=m.claim_id)
  AND ($4::uuid IS NULL OR coalesce(c.scope->>'project_id','')='' OR c.scope->>'project_id'=coalesce((SELECT CASE WHEN w.kind='project' THEN w.id::text ELSE w.project_id::text END FROM work_items w WHERE w.owner_id=$1 AND w.id=$4),''))
  GROUP BY m.owner_id, m.key, m.kind, m.name, m.entity_id
 )
 SELECT jsonb_build_object('key', g.key, 'kind', g.kind, 'name', g.name, 'count', g.cnt)
 FROM grouped g ORDER BY g.kind, g.name, g.key`, string(scope.OwnerID), agent.IncludeInferred, agent.ID, thing)
			if err != nil {
				return err
			}
			gotSimple := make([]workspace.StatusCardRef, len(use.Index))
			for i, g := range use.Index {
				gotSimple[i] = workspace.StatusCardRef{Key: g.Key, Kind: g.Kind, Name: g.Name, Count: g.Count}
			}
			if !bytes.Equal(kernel.JSON(wantGroups), kernel.JSON(gotSimple)) {
				t.Fatalf("VisibleGroups mismatch (thing=%v): want=%s got=%s", thing, kernel.JSON(wantGroups), kernel.JSON(gotSimple))
			}
		}

		// 3. HandoverTx staleness matches library_handover_hash(owner_id) for both clean and stale rows.
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var dbHash string
	if err := s.Pool.QueryRow(ctx, "SELECT library_handover_hash($1)", string(scope.OwnerID)).Scan(&dbHash); err != nil {
		t.Fatal(err)
	}
	b4Exec(t, s, `INSERT INTO handovers(owner_id,body,rule,built_at,stale,depends,input_hash) VALUES($1,'虚构交接正文',$2,now(),false,'[]',$3)
 ON CONFLICT(owner_id) DO UPDATE SET body=excluded.body,rule=excluded.rule,built_at=excluded.built_at,stale=false,input_hash=excluded.input_hash`,
		scope.OwnerID, statestore.HandoverVersion, dbHash)
	h, err := s.ReadHandover(ctx, scope)
	if err != nil || h.Stale || h.Body != "虚构交接正文" {
		t.Fatalf("expected clean handover, got %+v err=%v", h, err)
	}
	b4Exec(t, s, `UPDATE handovers SET input_hash='mismatch' WHERE owner_id=$1`, scope.OwnerID)
	h, err = s.ReadHandover(ctx, scope)
	if err != nil || !h.Stale {
		t.Fatalf("expected stale handover on hash mismatch, got %+v err=%v", h, err)
	}
	b4Exec(t, s, `UPDATE handovers SET input_hash=$2, stale=true WHERE owner_id=$1`, scope.OwnerID, dbHash)
	h, err = s.ReadHandover(ctx, scope)
	if err != nil || !h.Stale {
		t.Fatalf("expected stale handover on stale=true short-circuit, got %+v err=%v", h, err)
	}

	// 4. PersonaQuery{CheckOnly: true} matches full ReadPersonaTx readiness/staleness.
	builtAt := time.Now().UTC()
	mirror := persona.PersonaMirror{
		Headline: "虚构画像标题",
		CoreMotifs: []persona.MirrorInsight{{
			Title:    "虚构主题",
			Insight:  "虚构特征",
			Evidence: []string{"E1"},
		}},
	}
	refs := []memory.Ref{{ID: memory.ID(p2ID("claim", 1)), Version: 1, Kind: memory.ClaimKind}}
	b4Exec(t, s, `INSERT INTO owner_personas(owner_id,rule,mirror_json,dossier_stats,evidence_refs,input_hash,model,built_at,stale) VALUES($1,$2,$3,'{}',$4,'hash','model',$5,false)`,
		scope.OwnerID, persona.RuleVersion, kernel.JSON(mirror), kernel.JSON(refs), builtAt)
	err = pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		f := statestore.GraphSensitivityFilter{}
		agent := workspace.Agent{ID: "model", Enabled: true}
		full, err := statestore.ReadPersonaTx(ctx, tx, scope.OwnerID, f, statestore.PersonaQuery{DB: s.DB, AgentID: agent.ID, Agent: &agent})
		if err != nil {
			return err
		}
		check, err := statestore.ReadPersonaTx(ctx, tx, scope.OwnerID, f, statestore.PersonaQuery{DB: s.DB, AgentID: agent.ID, Agent: &agent, CheckOnly: true})
		if err != nil {
			return err
		}
		if full.Ready != check.Ready || full.Stale != check.Stale || (full.Mirror == nil) != (check.Mirror == nil) {
			t.Fatalf("ReadPersonaTx CheckOnly mismatch: full=(ready=%t stale=%t) check=(ready=%t stale=%t)", full.Ready, full.Stale, check.Ready, check.Stale)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// 5. Batch DeskTurnsFullyUndoneTx matches single-turn DeskTurnFullyUndoneTx.
	reqID := string(memory.NewID())
	secretaryModel(t, s, func(w http.ResponseWriter, _ *http.Request) {
		secretaryModelReply(w, `{"reply":"已记下。","actions":[{"op":"create","kind":"task","title":"虚构任务"}]}`)
	})
	resp, err := s.DeskTurn(ctx, scope, workspace.DeskTurnRequest{RequestID: reqID, Text: "记一个虚构任务"})
	if err != nil || len(resp.Turn.Receipts) == 0 {
		t.Fatalf("turn failed: %+v err=%v", resp, err)
	}
	err = pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		single, err := intakestore.DeskTurnFullyUndoneTx(ctx, tx, scope.OwnerID, reqID)
		if err != nil {
			return err
		}
		batch, err := intakestore.DeskTurnsFullyUndoneTx(ctx, tx, scope.OwnerID, []string{reqID, "not-a-uuid"})
		if err != nil {
			return err
		}
		if single != batch[reqID] || single {
			t.Fatalf("expected not undone: single=%t batch=%v", single, batch)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// 6. FinishUseContextCachedTx with PrefetchStaticUseTx and preloaded hydrated claims
	// matches uncached FinishUseContextTx byte-for-byte.
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		agent := workspace.Agent{ID: "model", Enabled: true}
		recalledIDs := []string{p2ID("claim", 1), p2ID("claim", 20), p2ID("claim", 21), p2ID("claim", 22)}
		ranked, err := s.ReadMemoriesTx(ctx, tx, memory.Scope{OwnerID: scope.OwnerID, PrincipalID: agent.ID}, true, memoryread.MemoryReadOptions{IDs: recalledIDs, UseCurrent: true})
		if err != nil {
			return err
		}
		preloaded := make(map[string]workspace.Memory, len(ranked))
		for _, m := range ranked {
			preloaded[m.ID] = m
		}
		for _, thing := range []*string{nil, strPtr(p2ID("task", 4))} {
			var want, got contextbuilder.UseContext
			want.Installed, got.Installed = true, true
			if err := s.FinishUseContextTx(ctx, tx, scope, agent, thing, "", ranked, &want); err != nil {
				return err
			}
			cache, err := s.PrefetchStaticUseTx(ctx, tx, scope, agent, thing)
			if err != nil {
				return err
			}
			cache.Preloaded = preloaded
			if err := s.FinishUseContextCachedTx(ctx, tx, scope, agent, thing, "", ranked, &got, cache); err != nil {
				return err
			}
			if !bytes.Equal(kernel.JSON(want), kernel.JSON(got)) {
				t.Fatalf("FinishUseContextCachedTx mismatch (thing=%v):\nwant=%s\ngot=%s", thing, kernel.JSON(want), kernel.JSON(got))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func strPtr(s string) *string { return &s }
