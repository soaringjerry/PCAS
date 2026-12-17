package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestItemConversionKeepsDocumentAndUndoesInPlace(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), context.Background()
	id, docID := string(memory.NewID()), string(memory.NewID())
	workspaceCommand(t, s, scope, workspace.Command{Type: "addIdea", ID: id, Title: "Draft"})
	workspaceCommand(t, s, scope, workspace.Command{Type: "setNotes", ID: id, Text: "Draft details"})
	st := workspaceCommand(t, s, scope, workspace.Command{Type: "createDoc", Doc: &workspace.Doc{ID: docID, ThingID: id, Title: "Outline", Body: "Original", By: "user"}})
	check := func(kind, status string) {
		t.Helper()
		var count int
		if err := s.Pool.QueryRow(ctx, "SELECT count(*) FROM work_items WHERE owner_id=$1 AND id=$2 AND kind=$3 AND status=$4 AND document->>'itemKind'=kind AND document->>'status'=status", string(scope.OwnerID), id, kind, status).Scan(&count); err != nil || count != 1 {
			t.Fatal(count, err)
		}
		if len(st.Tasks)+len(st.Ideas) != 1 || len(st.Docs) != 1 || st.Docs[0].ID != docID || st.Docs[0].ThingID != id || st.Docs[0].Body != "Original" {
			t.Fatal("lost item or document")
		}
	}
	run := func(command string) string {
		t.Helper()
		req := string(memory.NewID())
		var err error
		st, err = s.Execute(ctx, scope, workspace.Command{Type: command, RequestID: req, ExpectedRevision: st.Revision, ID: id})
		if err != nil {
			t.Fatal(command, err)
		}
		return req
	}
	promote := run("ideaPromote")
	check("task", "todo")
	if st.Tasks[0].Notes != "Draft details" {
		t.Fatal(st.Tasks[0])
	}
	demote := run("taskDemoteToIdea")
	check("idea", "active")
	st = workspaceCommand(t, s, scope, workspace.Command{Type: "undoAction", ID: demote})
	check("task", "todo")
	st = workspaceCommand(t, s, scope, workspace.Command{Type: "undoAction", ID: promote})
	check("idea", "active")
	if st.Ideas[0].Body != "Draft details" || st.Ideas[0].Notes != "" {
		t.Fatal(st.Ideas[0])
	}

	item := st.Ideas[0]
	item.UpdatedAt = time.Now().Add(-15 * 24 * time.Hour).UTC().Format(time.RFC3339)
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error { return itemstore.SaveItem(ctx, tx, scope, item) }); err != nil {
		t.Fatal(err)
	}
	archive := run("archiveItem")
	check("idea", "dropped")
	st = workspaceCommand(t, s, scope, workspace.Command{Type: "undoAction", ID: archive})
	check("idea", "active")
}

func TestUndoDemotionRestoresTaskDependencies(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), context.Background()
	id, other := string(memory.NewID()), string(memory.NewID())
	workspaceCommand(t, s, scope, workspace.Command{Type: "addTask", ID: id, Title: "Draft", Due: "2099-04-10T10:00:00Z"})
	workspaceCommand(t, s, scope, workspace.Command{Type: "addTask", ID: other, Title: "Publish"})
	st := workspaceCommand(t, s, scope, workspace.Command{Type: "updateTask", ID: other, Patch: []byte(`{"dependsOn":["` + id + `"]}`)})
	req := string(memory.NewID())
	st, err := s.Execute(ctx, scope, workspace.Command{Type: "taskDemoteToIdea", ID: id, RequestID: req, ExpectedRevision: st.Revision})
	if err != nil || len(st.Tasks) != 1 || len(st.Tasks[0].DependsOn) != 0 || len(st.Ideas) != 1 || st.Ideas[0].Due != "" {
		t.Fatal(err, st.Tasks)
	}
	st = workspaceCommand(t, s, scope, workspace.Command{Type: "undoAction", ID: req})
	if len(st.Tasks) != 2 {
		t.Fatal(st.Tasks)
	}
	for _, item := range st.Tasks {
		if item.ID == other && (len(item.DependsOn) != 1 || item.DependsOn[0] != id) || item.ID == id && item.Due == "" {
			t.Fatal(item)
		}
	}
}
