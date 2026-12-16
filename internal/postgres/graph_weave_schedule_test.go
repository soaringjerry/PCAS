package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

func TestGraphWeaveSchedulesOnlyStaleEntitiesWithEligibleNeighbors(t *testing.T) {
	ctx := context.Background()
	s, scope := testStore(t), owner()
	now := time.Now()
	src := insertGraphTestSource(t, s, scope, "desk", "weave", "", "Projects", "Project activities", now)
	var entities []memory.ID
	for i := range 21 {
		entities = append(entities, b3Entity(t, s, scope, "project", fmt.Sprintf("Project %d", i)))
	}
	anchor := memory.Ref{Kind: memory.EntityKind, ID: entities[0], Version: 1}
	// Keep the scheduler's six-claim minimum satisfied even when one claim retires.
	for range 6 {
		insertGraphTestClaim(t, s, scope, src, anchor.ID, "fact", "Single project", now, nil)
	}
	claim := insertGraphTestClaim(t, s, scope, src, anchor.ID, "fact", "Shared work", now, []struct {
		ID   memory.ID
		Role string
	}{{anchor.ID, "project"}, {anchor.ID, "topic"}})

	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, append([]any{scope.OwnerID}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name string, want int) {
		t.Helper()
		// Roll back each enqueue so the pending job guard cannot mask a later check.
		probe, err := tx.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got, err := statestore.EnqueueGraphWeaveTx(ctx, probe, scope.OwnerID, anchor, now)
		if err != nil || got != want {
			t.Fatalf("%s: queued %d, want %d, err=%v", name, got, want, err)
		}
		if err := probe.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
	check("two roles for one entity", 0)
	mention := `INSERT INTO claim_mentions(owner_id,claim_id,claim_version,entity_id,role) VALUES($1,$2,1,$3,'project')`
	exec(mention, claim, entities[1])
	check("two entities", 1)
	exec(`INSERT INTO entity_merges(owner_id,merged_id,kept_id,rule) VALUES($1,$2,$3,1)`, entities[1], anchor.ID)
	check("merged neighbor", 0)
	exec(`UPDATE entity_merges SET undone_at=now() WHERE owner_id=$1`)
	check("undone merge", 1)
	exec(`UPDATE claims SET retired='noise' WHERE owner_id=$1 AND id=$2`, claim)
	check("retired claim", 0)
	exec(`UPDATE claims SET retired='' WHERE owner_id=$1 AND id=$2`, claim)
	for _, id := range entities[2:20] {
		exec(mention, claim, id)
	}
	check("twenty distinct entities", 1)
	exec(mention, claim, entities[20])
	check("twenty-one entities", 0)
	exec(`UPDATE entity_versions SET disambiguation='{"hidden_in_graph":true}' WHERE owner_id=$1 AND entity_id=$2`, entities[20])
	check("hidden entity excluded", 1)
	exec(`INSERT INTO graph_weaver_state(owner_id,entity_id,rule_version,woven_at)
 SELECT owner_id,id,$2,now() FROM entities WHERE owner_id=$1`, graphintel.WeaveRuleVersion)
	check("all current", 0)
	exec(`UPDATE graph_weaver_state SET rule_version=$2 WHERE owner_id=$1 AND entity_id=$3`, graphintel.WeaveRuleVersion-1, anchor.ID)
	check("one obsolete rule", 1)
	exec(`UPDATE graph_weaver_state SET rule_version=$2, woven_at=now()-interval '1 day' WHERE owner_id=$1 AND entity_id=$3`, graphintel.WeaveRuleVersion, anchor.ID)
	check("one newer claim", 1)
}
