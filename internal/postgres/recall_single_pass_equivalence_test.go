package postgres

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/retrieval"
)

func TestRecallSinglePassMatchesLegacyAcrossEdgeCases(t *testing.T) {
	s, scope := p2Fixture(t, 120)
	ctx := context.Background()

	// Seed metacharacter text, non-ASCII cased Latin text, high + sub-threshold
	// vectors, a chunk embedding, and use_events to exercise every single-pass branch.
	b4Exec(t, s, `UPDATE claim_revisions SET value=to_jsonb('虚构规则 [alpha+beta]*(gamma|delta)? 审批记录'::text) WHERE owner_id=$1 AND claim_id=$2`, scope.OwnerID, p2ID("claim", 10))
	b4Exec(t, s, `UPDATE claim_revisions SET value=to_jsonb('虚构地点 Café 会议纪要与季度安排'::text) WHERE owner_id=$1 AND claim_id=$2`, scope.OwnerID, p2ID("claim", 11))
	b4Exec(t, s, `UPDATE source_versions SET body='虚构原话 [ALPHA+BETA]*(gamma|delta)? 与 café 备注' WHERE owner_id=$1 AND source_id=$2`, scope.OwnerID, p2ID("source", 12))

	const embModel = "synthetic-4d"
	// Query vector is [1,0,0,0].
	// claim 10: cosine similarity 0.30 (sub-threshold boost on text hit!)
	// claim 11: cosine similarity 0.90 (above >0.50 threshold, vector-only candidate!)
	// source 12: cosine similarity 0.85
	// chunk on source 13: cosine similarity 0.95 (must expand to source 13 and exclude chunk itself!)
	b4Exec(t, s, `INSERT INTO embeddings(owner_id,record_id,record_version,model,dimensions,embedding) VALUES
 ($1,$2,1,$5,4,'[0.3,0.9539,0,0]'),
 ($1,$3,1,$5,4,'[0.9,0.4359,0,0]'),
 ($1,$4,1,$5,4,'[0.85,0.5268,0,0]')
 ON CONFLICT DO NOTHING`, scope.OwnerID, p2ID("claim", 10), p2ID("claim", 11), p2ID("source", 12), embModel)
	chunkID := p2ID("chunk", 13)
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO memory_records(owner_id,id,kind,version,state,privacy_drawer,memory_origin) VALUES($1,$2,'chunk',1,'active','work','owner')`, scope.OwnerID, chunkID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO record_versions(owner_id,record_id,version,actor,state) VALUES($1,$2,1,'system','active')`, scope.OwnerID, chunkID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO chunks(owner_id,id,version,source_id,source_version,ordinal,start_rune,end_rune,body) VALUES($1,$2,1,$3,1,0,0,12,'虚构片段向量命中测试')`, scope.OwnerID, chunkID, p2ID("source", 13)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO embeddings(owner_id,record_id,record_version,model,dimensions,embedding) VALUES($1,$2,1,$3,4,'[0.95,0.3122,0,0]')`, scope.OwnerID, chunkID, embModel)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	b4Exec(t, s, `INSERT INTO use_events(owner_id,event_key,record_id,record_version,kind,occurred_at) VALUES($1,'k1',$2,1,'confirmation',now()),($1,'k2',$3,1,'user_mention',now())`, scope.OwnerID, p2ID("claim", 10), p2ID("claim", 11))

	vec := kernel.JSON([]float32{1, 0, 0, 0})
	queries := []string{
		"[alpha+beta]*(gamma|delta)?",
		"CAFÉ",
		"季度汇报",
		"完全不存在的词条",
		"a",
	}

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		for _, rs := range []memory.Scope{
			scope,
			{OwnerID: scope.OwnerID, PrincipalID: "model", Team: true},
		} {
			for _, withVec := range []bool{false, true} {
				for _, q := range queries {
					in := memory.RecallRequest{
						Query:   q,
						Mode:    memory.Remember,
						Context: memory.WorkingContext{Objects: []memory.ID{memory.ID(p2ID("claim", 5))}},
					}
					if rs.Team {
						in.Team = &memory.TeamRecall{}
					}
					budget := memory.Budget{Candidates: 15, Tokens: 4000, Edges: 15, Hops: 1}
					tokens := memory.SearchTokens(q)
					terms := make([]string, 0, len(tokens))
					for _, token := range tokens {
						if len([]rune(token)) > 1 || len(tokens) == 1 {
							terms = append(terms, "'"+strings.ReplaceAll(token, "'", "''")+"'")
						}
					}
					fts := strings.Join(terms, " | ")
					var v []byte
					var m string
					if withVec {
						v, m = vec, embModel
					}
					want := memory.RecallResult{Memories: []memory.Ref{}, Evidence: []memory.Evidence{}, Coverage: retrieval.NewCoverage()}
					got := want
					if err := s.p2LegacyRecallTx(ctx, tx, rs, in, budget, q, fts, v, m, 0, "edge-snapshot", tokens, &want); err != nil {
						return err
					}
					if err := s.RecallTx(ctx, tx, rs, in, budget, q, fts, v, m, 0, "edge-snapshot", tokens, &got); err != nil {
						return err
					}
					p2Bytes(t, fmt.Sprintf("team=%t vec=%t q=%q", rs.Team, withVec, q), want, got)
				}
			}
		}

		// Also verify RankFusion (RRF) with vectors, chunk expansion, and sub-threshold boosts.
		rrfScope := memory.Scope{OwnerID: scope.OwnerID, PrincipalID: "model", Team: true}
		rrfIn := memory.RecallRequest{
			Query: "季度汇报",
			Mode:  memory.Remember,
			Team:  &memory.TeamRecall{RankFusion: true},
		}
		rrfTokens := memory.SearchTokens(rrfIn.Query)
		rrfOut := memory.RecallResult{Memories: []memory.Ref{}, Evidence: []memory.Evidence{}, Coverage: retrieval.NewCoverage()}
		if err := s.RecallTx(ctx, tx, rrfScope, rrfIn, memory.Budget{Candidates: 15, Tokens: 4000, Edges: 15, Hops: 1}, rrfIn.Query, "'季度' | '度汇' | '汇报'", vec, embModel, 0, "rrf-snapshot", rrfTokens, &rrfOut); err != nil {
			return err
		}
		if len(rrfOut.Memories) == 0 || string(rrfOut.Memories[0].ID) != p2ID("claim", 11) {
			t.Fatalf("expected dual lexical+vector claim 11 first under RRF, got %+v", rrfOut.Memories)
		}
		var sawSource13 bool
		for _, ref := range rrfOut.Memories {
			if ref.Kind == memory.ChunkKind {
				t.Fatalf("chunk record leaked into recall hits: %+v", ref)
			}
			if string(ref.ID) == p2ID("source", 13) {
				sawSource13 = true
			}
		}
		if !sawSource13 {
			t.Fatalf("expected chunk 13 vector match to expand to source 13, got %+v", rrfOut.Memories)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
