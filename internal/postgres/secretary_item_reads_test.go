package postgres

import (
	"fmt"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/accessstore"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestSecretaryRepairsPromotedNotesAndRespectsEachDestination(t *testing.T) {
	ctx := t.Context()
	s, scope := testStore(t), owner()
	b1Model(t, s, nil)
	source := b1Source(t, s, scope, "coffee", "FictionalCoffee", "manual")
	claim := b1Claim(t, s, scope, "FictionalCoffee", "fact", "confirmed", source)
	trace := &b2QueryTrace{}
	config := s.Pool.Config()
	config.ConnConfig.Tracer = trace
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	stamp := kernel.Stamp()
	idea := workspace.Item{ID: string(memory.NewID()), Kind: "idea", Title: "idea", Status: "promoted",
		Body: "manual private", Version: 1, CreatedAt: stamp, UpdatedAt: stamp}
	if err := itemstore.SaveItem(ctx, tx, scope, idea); err != nil {
		t.Fatal(err)
	}
	run := string(memory.NewID())
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO agent_runs(owner_id,id,thing_id,agent_id,status,reserved_cost,created_at,document)
 VALUES($1,$2,$3,'model','done',0,now(),$4)`, scope.OwnerID, run, idea.ID, kernel.JSON(workspace.Run{ID: run, ThingID: idea.ID, AgentID: "model", Status: "done"}))
	exec("INSERT INTO run_dependencies(owner_id,run_id,memory_id,memory_version) VALUES($1,$2,$3,1)", scope.OwnerID, run, source.ID)
	exec("INSERT INTO adopted_artifacts(owner_id,run_id,thing_id,kind,artifact_id,body) VALUES($1,$2,$3,'body','',' private')", scope.OwnerID, run, idea.ID)
	if err := itemstore.SaveBlocksTx(ctx, tx, scope, idea.ID, "body", []workspace.TextBlock{{Text: "manual"}, {Text: " private", Runs: []string{run}}}); err != nil {
		t.Fatal(err)
	}
	var tasks []workspace.Item
	var small int64
	for _, size := range []int{2, 40} {
		for len(tasks) < size {
			task := workspace.Item{ID: string(memory.NewID()), Kind: "task", Title: "copy", Status: "todo",
				IdeaID: idea.ID, Notes: idea.Body, Version: 1, CreatedAt: stamp, UpdatedAt: stamp}
			if err := itemstore.SaveItem(ctx, tx, scope, task); err != nil {
				t.Fatal(err)
			}
			if len(tasks) == 0 {
				// Only the evidenced claim is excluded. The run refers to the source.
				exec("INSERT INTO context_exclusions(owner_id,thing_id,memory_id) VALUES($1,$2,$3)", scope.OwnerID, task.ID, claim.ID)
			}
			tasks = append(tasks, task)
		}
		req := turnRequest("review")
		req.ThingID = &tasks[0].ID
		trace.Count.Store(0)
		c, err := s.SecretaryContextTx(ctx, tx, scope, req, string(memory.NewID()))
		if err != nil {
			t.Fatal(err)
		}
		queries := trace.Count.Load()
		if small == 0 {
			small = queries
		}
		if queries == 0 || queries != small {
			t.Fatalf("queries for two tasks=%d, for %d tasks=%d", small, size, queries)
		}
		if c.Aliases["THIS"].Notes != "manual" || c.TargetItems[tasks[0].ID].Notes != idea.Body {
			t.Fatal("excluded copy was exposed or the original document was lost")
		}
		if len(c.Tasks) != size || len(c.Dependencies) != 2*(size-1)+1 {
			t.Fatalf("tasks=%d dependencies=%v", len(c.Tasks), c.Dependencies)
		}
		for i, task := range c.Tasks {
			if task.ID != tasks[0].ID && task.Notes != idea.Body || c.Aliases[fmt.Sprintf("T%d", i+1)].ID != task.ID {
				t.Fatalf("unexpected task alias %d: %+v", i+1, task)
			}
		}
		for _, ref := range c.Dependencies {
			if ref != source {
				t.Fatalf("unexpected dependency %+v", ref)
			}
		}
	}
	allowed, err := accessstore.VerifyReferenceSetsTx(ctx, tx, scope, "model", tasks[0].ID, [][]memory.Ref{{claim}, {source}})
	if err != nil || !slices.Equal(allowed, []bool{false, false}) {
		t.Fatalf("excluded checks=%v err=%v", allowed, err)
	}
	allowed, err = accessstore.VerifyReferenceSetsTx(ctx, tx, scope, "model", tasks[1].ID, [][]memory.Ref{{claim}, {source}})
	if err != nil || !slices.Equal(allowed, []bool{true, true}) {
		t.Fatalf("allowed checks=%v err=%v", allowed, err)
	}
}
