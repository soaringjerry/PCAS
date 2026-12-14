package postgres

import (
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestProjectInspectionChecksDocumentsAndHandoverBeyondOpenTaskLimit(t *testing.T) {
	for _, status := range []string{"todo", "done"} {
		t.Run(status, func(t *testing.T) {
			s, scope, ctx := testStore(t), owner(), t.Context()
			b1Model(t, s, nil)
			source := b1Source(t, s, scope, "Restricted", "restricted evidence", "manual")
			claim := b1Claim(t, s, scope, "restricted evidence", "fact", "confirmed", source)
			tx, err := s.Pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			stamp := kernel.Stamp()
			proj := workspace.Item{ID: string(memory.NewID()), Kind: "project", Title: "project", Status: "active", Version: 1, CreatedAt: stamp, UpdatedAt: stamp}
			if err = itemstore.SaveItem(ctx, tx, scope, proj); err != nil {
				t.Fatal(err)
			}
			var task workspace.Item
			for i := range 26 {
				task = workspace.Item{ID: string(memory.NewID()), Kind: "task", Title: "public", Status: "todo", ProjectID: proj.ID, Version: 1, CreatedAt: stamp, UpdatedAt: stamp, Due: time.Now().UTC().Add(time.Duration(i) * time.Hour).Format(time.RFC3339)}
				if i == 25 {
					task.Status, task.Title = status, "restricted"
					task.Sources = []workspace.SourceRef{{SourceID: string(source.ID), Version: source.Version}}
				}
				if err = itemstore.SaveItem(ctx, tx, scope, task); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = tx.Exec(ctx, "INSERT INTO context_exclusions(owner_id,thing_id,memory_id) VALUES($1,$2,$3)", scope.OwnerID, task.ID, claim.ID); err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{proj.ID, task.ID} {
				docID := memory.NewID()
				if _, err = tx.Exec(ctx, `INSERT INTO work_documents(owner_id,id,thing_id,document) VALUES($1,$2,$3,$4)`, scope.OwnerID, docID, id, kernel.JSON(workspace.Doc{ID: string(docID), Title: id, ThingID: id, Body: "content", Version: 1})); err != nil {
					t.Fatal(err)
				}
			}
			h := workspace.ProjectHandover{Conclusion: []workspace.ProjectSentence{{Text: "restricted", Evidence: []workspace.ProjectEvidence{{Kind: "item", ID: task.ID}}}}}
			if _, err = tx.Exec(ctx, `INSERT INTO project_handovers(owner_id,project_id,body,written_at,input_events,input_hash) VALUES($1,$2,$3,now(),0,'test')`, scope.OwnerID, proj.ID, kernel.JSON(h)); err != nil {
				t.Fatal(err)
			}
			if err = tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			view, err := s.TeamToolsStore().InspectProjectForAgent(ctx, scope, workspace.Agent{ID: "model", MemoryKinds: []string{"fact"}}, proj.ID)
			if err != nil || len(view.Tasks) != 25 || len(view.Docs) != 1 || view.Docs[0].Title != proj.ID || view.Handover != nil {
				t.Fatal(view, err)
			}
		})
	}
}
