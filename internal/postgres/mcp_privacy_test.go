package postgres

import (
	"errors"
	"testing"

	"github.com/soaringjerry/PCAS/internal/mcp"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/mcpstore"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestMCPScopedKeyAuditsAndUndoesWrites(t *testing.T) {
	db, scope, ctx := testStore(t), owner(), t.Context()
	adapter := mcpstore.Adapter{Commands: db.Commands}
	key, token, err := adapter.CreateMCPKey(ctx, scope, mcp.KeyInput{Name: "Fixture", AllowedDrawers: []string{"work"}, AllowWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	auth, err := adapter.AuthenticateMCPKey(ctx, token)
	if err != nil || auth.LastUsedAt == nil || auth.OwnerID != scope.OwnerID {
		t.Fatal(err)
	}
	if err := adapter.RevokeMCPKey(ctx, owner(), string(key.ID)); !errors.Is(err, memory.ErrNotFound) {
		t.Fatal(err)
	}
	for _, c := range []workspace.Command{
		{Type: "addTask", ID: string(memory.NewID()), Title: "Check fixtures", Summary: "MCP create_task"},
		{Type: "saveMCPMemory", Text: "Check fixtures", Kind: "fact", Drawer: "work", Summary: "MCP save_memory"},
	} {
		c.RequestID = string(memory.NewID())
		id, err := adapter.Execute(ctx, auth, c)
		if err != nil {
			t.Fatal(err)
		}
		var actor string
		if err := db.Pool.QueryRow(ctx, `SELECT actor FROM object_versions WHERE owner_id=$1 AND object_id=$2 ORDER BY version DESC LIMIT 1`, string(scope.OwnerID), id).Scan(&actor); err != nil || actor != "mcp" {
			t.Fatal(actor, err)
		}
		visible := func() int {
			if c.Type == "addTask" {
				tasks, err := adapter.Items(ctx, auth, "task", id, mcp.Arguments{Limit: 10})
				if err != nil {
					t.Fatal(err)
				}
				return len(tasks)
			}
			records, err := adapter.Memories(ctx, auth, mcp.Arguments{Query: "fixtures", Limit: 10}, true)
			if err != nil {
				t.Fatal(err)
			}
			return len(records)
		}
		if visible() != 1 {
			t.Fatal("missing write", c.Type)
		}
		if _, err := db.ExecuteWith(ctx, scope, workspace.Command{Type: "undoAction", ID: c.RequestID, RequestID: string(memory.NewID())}, nil); err != nil {
			t.Fatal(err)
		}
		if visible() != 0 {
			t.Fatal("write survived undo", c.Type)
		}
	}
	if err := adapter.RevokeMCPKey(ctx, scope, string(key.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.AuthenticateMCPKey(ctx, token); !errors.Is(err, memory.ErrForbidden) {
		t.Fatal(err)
	}
}

func TestManualVaultSurvivesSourceRevisionAndRejectsOtherOwner(t *testing.T) {
	db, scope, ctx := testStore(t), owner(), t.Context()
	in := memory.IngestRequest{Connector: "gmail", ExternalID: "fixture", ExternalVersion: "1", Text: "A short message", MediaType: "text/plain"}
	src := mustIngest(t, db, scope, in)
	set := workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(src.ID), Drawer: "vault", RequestID: string(memory.NewID())}
	if _, err := db.ExecuteWith(ctx, owner(), set, nil); !errors.Is(err, memory.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := db.ExecuteWith(ctx, scope, set, nil); err != nil {
		t.Fatal(err)
	}
	in.ExternalVersion = "2"
	in.Text = "A different message"
	next := mustIngest(t, db, scope, in)
	if ok, err := db.HasVaultRefs(ctx, scope.OwnerID, []memory.Ref{next.Ref}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, err := db.HasVaultRefs(ctx, owner().OwnerID, []memory.Ref{next.Ref}); err != nil || ok {
		t.Fatal(ok, err)
	}
}
