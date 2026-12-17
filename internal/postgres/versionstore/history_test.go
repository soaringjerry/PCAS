package versionstore_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
	v "github.com/soaringjerry/PCAS/internal/workspace/versioning"
)

// The root package's testStore is private to its tests. Use the same isolated
// search path here so no fixtures or cleanup touch another workspace.
func historyStore(t *testing.T) (*postgres.Store, memory.Scope) {
	t.Helper()
	dsn := os.Getenv("PCAS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires a disposable PostgreSQL database with pgvector")
	}
	ctx := t.Context()
	admin, err := postgres.Open(ctx, dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := "history_" + strings.ReplaceAll(string(memory.NewID()), "-", "")
	if _, err := admin.Pool.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA public"); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema+",public")
	u.RawQuery = q.Encode()
	s, err := postgres.Open(ctx, u.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err = s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	scope := memory.Scope{OwnerID: memory.NewID(), IsOwner: true, PrincipalID: "synthetic"}
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error { return s.EnsureOwner(ctx, tx, scope) }); err != nil {
		t.Fatal(err)
	}
	return s, scope
}

func TestStaleEditsMergeAndPreserveBothCandidates(t *testing.T) {
	s, scope := historyStore(t)
	ctx := t.Context()
	item := workspace.NewItem("task", "Draft")
	item.Notes = "one\ntwo"
	turn, source := string(memory.NewID()), string(memory.NewID())
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.SetVersionMetaTx(ctx, tx, "secretary", "create", "Draft the example", source, turn); err != nil {
			return err
		}
		return itemstore.SaveItem(ctx, tx, scope, item)
	}); err != nil {
		t.Fatal(err)
	}
	edit := func(c workspace.Command) {
		t.Helper()
		c.RequestID = string(memory.NewID())
		c.ID = item.ID
		if _, err := s.ExecuteWith(ctx, scope, c, nil); err != nil {
			t.Fatal(err)
		}
	}
	edit(workspace.Command{Type: "setNotes", Text: "ONE\ntwo"})
	edit(workspace.Command{Type: "setNotes", Text: "one\nTWO", ExpectedItemVersion: 1})
	edit(workspace.Command{Type: "setNotes", Text: "other\ntwo", BaseVersion: 1})
	history, err := s.ListVersions(ctx, scope, v.WorkItem, item.ID, 10)
	if err != nil || len(history) != 3 || history[0].Actor != "user" || history[0].TriggerQuote != "" || history[2].TriggerTurnID != turn || history[2].TriggerSourceID != source || history[2].TriggerQuote != "Draft the example" {
		t.Fatal(history, err)
	}
	cs, err := s.ListConflicts(ctx, scope, v.WorkItem, item.ID, "open")
	if err != nil || len(cs) != 1 || cs[0].CurrentCandidate.Text != "ONE\nTWO" || cs[0].IncomingCandidate.Text != "other\nTWO" {
		t.Fatal(cs, err)
	}
	edit(workspace.Command{Type: "renameThing", Title: "Renamed"})
	resolved, err := s.ResolveConflict(ctx, scope, cs[0].ID, "incoming", "")
	if err != nil || resolved.State != "resolved_incoming" || resolved.ResolvedVersion == nil || *resolved.ResolvedVersion != 5 {
		t.Fatal(resolved, err)
	}
	if _, err = s.ResolveConflict(ctx, scope, cs[0].ID, "current", ""); !errors.Is(err, memory.ErrConflict) {
		t.Fatal(err)
	}
	var title, notes string
	if err = s.Pool.QueryRow(ctx, "SELECT title,document->>'notes' FROM work_items WHERE owner_id=$1 AND id=$2", scope.OwnerID, item.ID).Scan(&title, &notes); err != nil || title != "Renamed" || notes != "other\nTWO" {
		t.Fatal(title, notes, err)
	}
	restored, err := s.RestoreVersion(ctx, scope, v.WorkItem, item.ID, 1, "recover original")
	if err != nil || restored.Version != 6 || restored.ParentVersion == nil || *restored.ParentVersion != 5 {
		t.Fatal(restored, err)
	}
	d, err := s.CompareVersions(ctx, scope, v.WorkItem, item.ID, 1, 6)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range d {
		if change.Kind != "equal" {
			t.Fatal(change)
		}
	}
	edit(workspace.Command{Type: "renameThing", Title: "A"})
	for _, choice := range []string{"current", "custom"} {
		edit(workspace.Command{Type: "renameThing", Title: "B", BaseVersion: 1})
		cs, err = s.ListConflicts(ctx, scope, v.WorkItem, item.ID, "open")
		if err != nil || len(cs) != 1 {
			t.Fatal(cs, err)
		}
		got, err := s.ResolveConflict(ctx, scope, cs[0].ID, choice, "combined")
		if err != nil || got.State != "resolved_"+choice {
			t.Fatal(got, err)
		}
	}
	if err = s.Pool.QueryRow(ctx, "SELECT title FROM work_items WHERE owner_id=$1 AND id=$2", scope.OwnerID, item.ID).Scan(&title); err != nil || title != "combined" {
		t.Fatal(title, err)
	}
	other := scope
	other.OwnerID = memory.NewID()
	if rows, err := s.ListVersions(ctx, other, v.WorkItem, item.ID, 1); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	scope.IsOwner = false
	if _, err := s.RestoreVersion(ctx, scope, v.WorkItem, item.ID, 1, ""); !errors.Is(err, memory.ErrForbidden) {
		t.Fatal(err)
	}
}

func TestHandoverRefreshSkipsStaleFlagsAndRestoresBothFormats(t *testing.T) {
	s, scope := historyStore(t)
	ctx := t.Context()
	owner := string(scope.OwnerID)
	project := workspace.NewItem("project", "Demo")
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error { return itemstore.SaveItem(ctx, tx, scope, project) }); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"INSERT INTO handovers(owner_id,body,rule) VALUES($1,'original',1)",
		"UPDATE handovers SET stale=false WHERE owner_id=$1",
		"UPDATE handovers SET body='updated' WHERE owner_id=$1",
	} {
		if _, err := s.Pool.Exec(ctx, stmt, owner); err != nil {
			t.Fatal(err)
		}
	}
	for _, text := range []string{"original", "updated"} {
		if _, err := s.Pool.Exec(ctx, `INSERT INTO project_handovers(owner_id,project_id,body,written_at,input_events,input_hash)
 VALUES($1,$2,$3,now(),0,'test') ON CONFLICT(owner_id,project_id) DO UPDATE SET body=excluded.body`, owner, project.ID, kernel.JSON(workspace.ProjectHandover{ProjectID: project.ID, Conclusion: []workspace.ProjectSentence{{Text: text}}})); err != nil {
			t.Fatal(err)
		}
	}
	for k, id := range map[v.ObjectKind]string{v.GlobalHandover: owner, v.ProjectHandover: project.ID} {
		got, err := s.RestoreVersion(ctx, scope, k, id, 1, "recover")
		if err != nil || got.Version != 3 || !strings.Contains(v.RenderSnapshot(k, got.Snapshot), "original") {
			t.Fatal(k, got, err)
		}
	}
}

func TestMemoryRestoreAppendsRecordAndReinstatesRetirement(t *testing.T) {
	s, scope := historyStore(t)
	ctx := t.Context()
	entity, claim := string(memory.NewID()), string(memory.NewID())
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, stmt := range []string{
			`INSERT INTO memory_records(memory_origin,owner_id,id,kind,version) VALUES('owner',@owner,@entity,'entity',1),('owner',@owner,@claim,'claim',1)`,
			`INSERT INTO record_versions(owner_id,record_id,version) VALUES(@owner,@entity,1),(@owner,@claim,1)`,
			`INSERT INTO entities(owner_id,id) VALUES(@owner,@entity)`,
			`INSERT INTO entity_versions(owner_id,entity_id,version,entity_type,name) VALUES(@owner,@entity,1,'topic','original')`,
			`UPDATE entity_versions SET name='updated' WHERE owner_id=@owner AND entity_id=@entity`,
			`INSERT INTO claims(owner_id,id) VALUES(@owner,@claim)`,
			`INSERT INTO claim_revisions(owner_id,claim_id,version,subject_id,predicate,value,nature,acquisition,confirmation,change_type)
 VALUES(@owner,@claim,1,@entity,'demo','"original"','fact','direct','confirmed','initial')`,
			`UPDATE claims SET retired='duplicate',retired_by=@entity,retired_reason='example' WHERE owner_id=@owner AND id=@claim`,
			`UPDATE claims SET retired='',retired_by=NULL,retired_reason='' WHERE owner_id=@owner AND id=@claim`,
		} {
			args := pgx.NamedArgs{"owner": scope.OwnerID, "entity": entity, "claim": claim}
			if _, err := tx.Exec(ctx, stmt, args); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for k, id := range map[v.ObjectKind]string{v.Entity: entity, v.Claim: claim} {
		target := 1
		if k == v.Claim {
			target = 2
		}
		e, err := s.RestoreVersion(ctx, scope, k, id, target, "revert")
		if err != nil || e.Version != target+2 {
			t.Fatal(k, e, err)
		}
		var snap struct {
			RecordVersion                int
			Retired, RetiredReason, Name string
		}
		if json.Unmarshal(e.Snapshot, &snap) != nil || snap.RecordVersion != 2 || k == v.Entity && snap.Name != "original" || k == v.Claim && (snap.Retired != "duplicate" || snap.RetiredReason != "example") {
			t.Fatal(k, snap)
		}
	}
}

func TestBookkeepingAndDeletionLeaveItemHistoryIntact(t *testing.T) {
	s, scope := historyStore(t)
	ctx := t.Context()
	item := workspace.NewItem("idea", "Example")
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := itemstore.SaveItem(ctx, tx, scope, item); err != nil {
			return err
		}
		item.Version++
		item.History = append(item.History, workspace.Revision{Summary: "unchanged"})
		if err := itemstore.SaveItem(ctx, tx, scope, item); err != nil {
			return err
		}
		return itemstore.DeleteItem(ctx, tx, scope.OwnerID, item.ID)
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListVersions(ctx, scope, v.WorkItem, item.ID, 50)
	if err != nil || len(rows) != 1 || rows[0].Version != 1 || rows[0].ParentVersion != nil {
		t.Fatal(rows, err)
	}
}

func TestRestoreRevertsInPlaceIdeaToTaskConversion(t *testing.T) {
	s, scope := historyStore(t)
	ctx := t.Context()
	item := workspace.NewItem("idea", "Explore idea")
	item.Body = "initial note"
	follower := workspace.NewItem("task", "Follow-up task")
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := itemstore.SaveItem(ctx, tx, scope, item); err != nil {
			return err
		}
		item.Kind = "task"
		item.Status = "todo"
		item.Notes = item.Body
		item.Version++
		if err := itemstore.SaveItem(ctx, tx, scope, item); err != nil {
			return err
		}
		follower.DependsOn = []string{item.ID}
		return itemstore.SaveItem(ctx, tx, scope, follower)
	}); err != nil {
		t.Fatal(err)
	}
	restored, err := s.RestoreVersion(ctx, scope, v.WorkItem, item.ID, 1, "back_to_idea")
	if err != nil || restored.Version != 3 {
		t.Fatal(restored, err)
	}
	var live, dep workspace.Item
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var err error
		live, err = itemstore.GetItem(ctx, tx, scope, item.ID)
		if err != nil {
			return err
		}
		dep, err = itemstore.GetItem(ctx, tx, scope, follower.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if live.Kind != "idea" || live.Status != "active" || live.Body != "initial note" {
		t.Fatalf("expected restored idea, got kind=%s status=%s body=%q", live.Kind, live.Status, live.Body)
	}
	if len(dep.DependsOn) != 0 {
		t.Fatalf("expected dependent task link removed on restore to idea, got %v", dep.DependsOn)
	}
}
