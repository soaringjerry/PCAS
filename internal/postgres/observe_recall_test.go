package postgres

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/claimstore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/secretary"
)

func observeRecallFixture(t *testing.T, s *Store, scope memory.Scope) (memory.Ref, memory.Ref, memory.ID, func(context.Context, memory.Scope, memory.RecallRequest) (memory.RecallResult, error)) {
	t.Helper()
	ctx := t.Context()
	subject := b3Entity(t, s, scope, "person", "Sample reviewer")
	parent := b3Claim(t, s, scope, b3ClaimSpec{Subject: subject, Text: "Sample project"})
	child := b3Claim(t, s, scope, b3ClaimSpec{Subject: subject, Text: "Reschedule"})
	// The stored relation points from child to parent. The traversal must
	// instead start with the one record selected by the vector query.
	edge := memory.NewID()
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := claimstore.CreateRecord(ctx, tx, scope.OwnerID, edge, memory.RelationKind, "ai"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO relations(owner_id,id,version,from_id,from_version,to_id,to_version,relation_type)
 VALUES($1,$2,1,$3,1,$4,1,'depends_on')`, scope.OwnerID, edge, child.ID, parent.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO record_grants(owner_id,record_id,principal_id) VALUES($1,$2,'model')", scope.OwnerID, edge)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	b3Exec(t, s, `INSERT INTO embeddings(owner_id,record_id,record_version,model,dimensions,embedding)
 VALUES($1,$2,1,'sample',2,'[1,0]'), ($1,$3,1,'sample',2,'[0,1]')`, scope.OwnerID, parent.ID, child.ID)
	recall := func(ctx context.Context, who memory.Scope, in memory.RecallRequest) (memory.RecallResult, error) {
		return s.RecallWith(ctx, who, in, func(context.Context, memory.Scope, string) ([]float32, string, string, error) {
			return []float32{1, 0}, "sample", "", nil
		})
	}
	return parent, child, edge, recall
}

func TestObserveReplaysOnlyActualRecallDiscoveries(t *testing.T) {
	ctx, s, scope := t.Context(), testStore(t), owner()
	model := b1Model(t, s, `{"reply":"Sample review","used":["M1"],"actions":[]}`)
	parent, child, edge, recall := observeRecallFixture(t, s, scope)
	team := memory.Scope{OwnerID: scope.OwnerID, PrincipalID: "model", Team: true}
	want := []memory.RecallLink{{To: parent, Via: "vector"}, {From: parent, To: child, Via: "hop"}}
	for _, tc := range []struct {
		query string
		limit int
		hops  int
	}{{"unmatched", 5, 1}, {"unmatched", 1, 0}, {"Reschedule", 5, 0}} {
		for _, fusion := range []bool{false, true} {
			in := memory.RecallRequest{Query: tc.query, Mode: memory.Remember, Budget: memory.Budget{Candidates: tc.limit}, Team: &memory.TeamRecall{RankFusion: fusion, TraceLinks: true}}
			result, err := recall(ctx, team, in)
			if err != nil || !slices.Equal(result.Links, want[:1+tc.hops]) || slices.Contains(result.Memories, child) != (tc.limit > 1) {
				t.Fatal(tc, result.Memories, result.Links, err)
			}
			in.Team.TraceLinks = false
			previous, err := recall(ctx, team, in)
			if err != nil || len(previous.Links) != 0 || !b1SameJSON(t, result, previous) {
				t.Fatal("tracing changed recall", tc, err)
			}
		}
	}
	for _, hidden := range []memory.ID{parent.ID, child.ID, edge} {
		b3Exec(t, s, `UPDATE memory_records SET privacy_drawer='private' WHERE owner_id=$1 AND id=$2`, scope.OwnerID, hidden)
		in := memory.RecallRequest{Query: "unmatched", Mode: memory.Remember, Team: &memory.TeamRecall{TraceLinks: true}}
		result, err := recall(ctx, team, in)
		if err != nil || !slices.Contains(result.Memories, child) || slices.Contains(result.Links, want[1]) ||
			hidden == parent.ID && len(result.Links) != 0 {
			t.Fatal("private relationship was recorded or retrieval changed", result.Memories, result.Links, err)
		}
		b3Exec(t, s, `UPDATE memory_records SET privacy_drawer='work' WHERE owner_id=$1 AND id=$2`, scope.OwnerID, hidden)
	}
	service := secretary.Service{Store: s.DeskStore(), Calls: s.Gateway(), Stages: s.stageCalls(), Reader: s.memoryReader(), Recall: recall}
	if _, err := service.DeskTurn(ctx, scope, turnRequest("unmatched")); err != nil {
		t.Fatal(err)
	}
	var usage string
	var saved []memory.RecallLink
	if err := s.Pool.QueryRow(ctx, `SELECT usage_id::text,input_manifest->'recallLinks' FROM model_calls WHERE owner_id=$1 AND stage='answer'`, scope.OwnerID).Scan(&usage, &saved); err != nil || !slices.Equal(saved, want) {
		t.Fatal("wrong recorded discovery", saved, err)
	}
	for _, call := range model.all() {
		b1Absent(t, call.Raw, string(parent.ID), string(child.ID), "recallLinks", "inputMarks", "reviewPaths", "contextEvents", "vector_seed", "graph_hop", "summary_anchor")
	}
	trace, err := s.UsageCallTrace(ctx, scope, usage)
	if err != nil {
		t.Fatal(err)
	}
	b1Absent(t, string(trace), "recallLinks", "RecallLinks", "inputMarks", "InputMarks", "reviewPaths", "ReviewPaths")
	// Replaying the invocation must not re-run the graph traversal.
	b3Exec(t, s, `DELETE FROM relations WHERE owner_id=$1 AND id=$2`, scope.OwnerID, edge)
	check := func(expectPath bool) {
		t.Helper()
		bundle, err := s.UsageCallReplay(ctx, scope, usage)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(bundle)
		if err != nil {
			t.Fatal(err)
		}
		b1Absent(t, string(raw), string(parent.ID), string(child.ID), "recallLinks", "inputMarks", "graphKey", "detailKey", "parentRef", "preview")
		if len(bundle.ContextEvents) == 0 {
			t.Fatal("missing native ledger")
		}
		var fromSeed string
		hasHop := false
		for _, e := range bundle.ContextEvents {
			if e.Source == "vector_seed" {
				fromSeed = e.MemoryID
			}
			if e.Source == "graph_hop" && e.ParentID == fromSeed && fromSeed != "" {
				hasHop = true
			}
		}
		if !hasHop {
			t.Fatal("missing native change of line", bundle.ContextEvents)
		}
		confirmed := 0
		for _, item := range bundle.WithGraphKeys().MemoryDetails {
			if item.Kind == "claim" && item.Source == "reference" {
				if item.InputForm != "other" || item.InputSegmentID == "" || item.ReviewPath != "direct" {
					t.Fatal("missing directly assembled claim", item, bundle.Assembly.Segments)
				}
				confirmed++
			}
		}
		if confirmed == 0 {
			t.Fatal("no traceable claim in a direct answer")
		}
		ids := map[string]string{}
		for _, node := range bundle.WithGraphKeys().Nodes {
			ids[node.GraphKey] = node.ID
		}
		from, to := ids["claim:"+string(parent.ID)], ids["claim:"+string(child.ID)]
		vector, hop := false, false
		for _, e := range bundle.Edges {
			if e.Via == "vector" {
				vector = e.From == "origin" && e.To == from && e.Basis == "recorded"
			}
			if e.To == to && e.Via == "hop" {
				if e.From != from || e.Basis != "recorded" {
					t.Fatal(e)
				}
				hop = true
			}
		}
		if !vector || hop != expectPath || (to != "") != expectPath {
			t.Fatal(bundle.Nodes, bundle.Edges)
		}
	}
	check(true)
	workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(child.ID), Drawer: "private"})
	check(false)
	// A changed dependency sequence must not shift the receipt onto other
	// records, whether those records are still readable or not.
	b3Exec(t, s, `UPDATE model_calls SET input_manifest=input_manifest || '{"memoryRefs":[]}'::jsonb WHERE owner_id=$1 AND usage_id=$2`, scope.OwnerID, usage)
	bundle, err := s.UsageCallReplay(ctx, scope, usage)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range bundle.WithGraphKeys().MemoryDetails {
		if item.Source == "reference" && (item.ReviewPath != "" || item.InputSegmentID != "") {
			t.Fatal("conflicting journal retained a positional assignment", item)
		}
	}
}
