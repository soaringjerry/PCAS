package deskstore

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// Supply the rows in read order. Any unexpected round trip fails the test.
type inputReads struct {
	pgx.Tx
	results [][][]any
}

func (r *inputReads) Query(context.Context, string, ...any) (pgx.Rows, error) {
	if len(r.results) == 0 {
		return nil, errors.New("unexpected additional query")
	}
	rows := &inputRows{data: r.results[0]}
	r.results = r.results[1:]
	return rows, nil
}

type inputRows struct {
	pgx.Rows
	data [][]any
}

func (r *inputRows) Close()     {}
func (r *inputRows) Err() error { return nil }
func (r *inputRows) Next() bool { return len(r.data) != 0 }
func (r *inputRows) Scan(dest ...any) error {
	row := r.data[0]
	r.data = r.data[1:]
	if len(row) != len(dest) {
		return errors.New("unexpected column count")
	}
	for i, value := range row {
		reflect.ValueOf(dest[i]).Elem().Set(reflect.ValueOf(value))
	}
	return nil
}

func TestOpenTasksKeepRawTargetsAndFilterEachAliasInBatches(t *testing.T) {
	ctx := t.Context()
	var tasks, fields, artifacts [][]any
	var originals []workspace.Item
	var refs []memory.Ref
	for range 40 {
		item := workspace.Item{ID: string(memory.NewID()), Kind: "task", Notes: "public private"}
		ref := memory.Ref{ID: memory.NewID(), Version: 1, Kind: memory.ClaimKind}
		originals = append(originals, item)
		refs = append(refs, ref)
		tasks = append(tasks, []any{kernel.JSON(item)})
		fields = append(fields, []any{kernel.JSON(map[string]any{"id": item.ID, "field": "notes", "blocks": []workspace.TextBlock{
			{Text: "public", Runs: []string{"allowed"}}, {Text: " private", Runs: []string{"denied"}},
		}})})
		artifacts = append(artifacts, []any{item.ID, "notes", "", "allowed", true, []memory.Ref{ref}},
			[]any{item.ID, "notes", "", "denied", false, []memory.Ref{}})
	}
	slices.Reverse(artifacts)
	tx := &inputReads{results: [][][]any{tasks, fields, artifacts, nil}}
	u := &inputUnit{store: &Desk{}, tx: tx}
	open, dependencies, err := u.OpenTasks(ctx, "agent", 40)
	if err != nil || len(open) != len(originals) || !slices.Equal(dependencies, refs) {
		t.Fatalf("tasks=%d dependencies=%v err=%v", len(open), dependencies, err)
	}
	for i, task := range open {
		raw, err := u.Item(ctx, task.ID)
		if err != nil || !reflect.DeepEqual(raw, originals[i]) || task.Notes != "public" {
			t.Fatalf("task %d raw=%+v visible=%+v err=%v", i, raw, task, err)
		}
		for _, alias := range []workspace.Item{task, raw} {
			clean, got, err := u.Sanitize(ctx, "agent", alias)
			if err != nil || clean.Notes != "public" || !slices.Equal(got, refs[i:i+1]) {
				t.Fatalf("alias %d notes=%q refs=%v err=%v", i, clean.Notes, got, err)
			}
		}
	}
}

func TestDocumentCatalogReusesVersionsAndStoredProjectGoals(t *testing.T) {
	ctx := t.Context()
	project := workspace.Item{ID: string(memory.NewID()), Kind: "project"}
	doc := workspace.Doc{ID: string(memory.NewID()), ThingID: project.ID}
	missing := string(memory.NewID())
	tx := &inputReads{results: [][][]any{
		{{doc, []int{3, 2, 1}}}, {{kernel.JSON(project)}}, nil, nil, nil,
	}}
	u := &inputUnit{store: &Desk{}, tx: tx, agent: "agent"}
	docs, err := u.Documents(ctx, nil)
	if err != nil || len(docs) != 1 {
		t.Fatal(docs, err)
	}
	for range 2 {
		versions, err := u.DocumentVersions(ctx, doc.ID)
		if err != nil || !slices.Equal(versions, []int{3, 2, 1}) {
			t.Fatal(versions, err)
		}
		raw, err := u.Item(ctx, project.ID)
		if err != nil || raw.Goal != "" {
			t.Fatal(raw, err)
		}
		raw.Goal = "from evidence"
		visible, _, err := u.Sanitize(ctx, "agent", raw)
		if err != nil || visible.Goal != raw.Goal {
			t.Fatal(visible, err)
		}
		if _, err := u.Item(ctx, missing); !errors.Is(err, memory.ErrNotFound) {
			t.Fatal(err)
		}
	}
}

func TestOpenTasksWithholdVaultArtifactsAndDirectSourceContent(t *testing.T) {
	hidden := memory.Ref{ID: memory.NewID(), Version: 1, Kind: memory.SourceKind}
	adopted := workspace.Item{ID: string(memory.NewID()), Kind: "task", Title: "Visible", Notes: "Restricted draft"}
	direct := workspace.Item{ID: string(memory.NewID()), Kind: "task", Title: "Restricted title", Sources: []workspace.SourceRef{{SourceID: string(hidden.ID), Excerpt: "Restricted excerpt"}}}
	tx := &inputReads{results: [][][]any{
		{{kernel.JSON(adopted)}, {kernel.JSON(direct)}}, nil,
		{{adopted.ID, "notes", "", "run", true, []memory.Ref{hidden}}},
		{{hidden.ID}},
	}}
	u := &inputUnit{store: &Desk{}, tx: tx}
	tasks, refs, err := u.OpenTasks(t.Context(), "cloud", 2)
	if err != nil || len(refs) != 0 || len(tasks) != 2 || tasks[0].Title != adopted.Title || tasks[0].Notes != "" || tasks[1].Title != workspace.ReauthorizeTitle || len(tasks[1].Sources) != 0 {
		t.Fatal(tasks, refs, err)
	}
}
