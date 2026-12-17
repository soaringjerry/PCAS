package command

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/versioning"
)

type concurrentEditor struct {
	*fakeUnit
	base      workspace.Item
	conflicts []versioning.FieldConflict
}

func (u *concurrentEditor) ItemBase(_ context.Context, id string, base, expected int) (versioning.VersionEntry, error) {
	if id != u.base.ID || base != 1 && expected != u.base.Version {
		return versioning.VersionEntry{}, memory.ErrNotFound
	}
	raw, err := json.Marshal(u.base)
	return versioning.VersionEntry{Snapshot: raw, Version: 1}, err
}

func (u *concurrentEditor) MergeOrRecordConflict(_ context.Context, _ versioning.VersionEntry, current, incoming workspace.Item, _ string) (workspace.Item, error) {
	merged, conflicts := versioning.MergeWorkItem3Way(u.base, current, incoming)
	u.conflicts = append(u.conflicts, conflicts...)
	return merged, nil
}

func TestStalePatchMergesOnceAndConflictingTextDoesNotReplaceLiveNotes(t *testing.T) {
	base := workspace.NewItem("task", "Example")
	base.Version, base.Notes = 7, "one\ntwo"
	u := &concurrentEditor{fakeUnit: newFake(), base: base}
	live := base
	live.Version, live.Notes, live.Status = 8, "ONE\ntwo", "doing"
	u.items[base.ID] = live
	cmd := workspace.Command{ID: base.ID, Type: "setNotes", ExpectedItemVersion: 7, Text: "one\nTWO"}
	if err := Apply(t.Context(), u, cmd, time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(u.saved) != 1 || u.saved[0].Version != 9 || u.saved[0].Notes != "ONE\nTWO" || u.saved[0].Status != "doing" || len(u.conflicts) != 0 {
		t.Fatal(u.saved, u.conflicts)
	}
	cmd.ExpectedItemVersion, cmd.BaseVersion, cmd.Text = 0, 1, "other\ntwo"
	if err := Apply(t.Context(), u, cmd, time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(u.saved) != 1 || len(u.conflicts) != 1 || u.conflicts[0].IncomingText != "other\nTWO" || u.conflicts[0].CurrentText != "ONE\nTWO" {
		t.Fatal(u.saved, u.conflicts)
	}
	cmd.ExpectedItemVersion, cmd.BaseVersion = 10, 0
	if err := Apply(t.Context(), u, cmd, time.Now()); !errors.Is(err, memory.ErrConflict) {
		t.Fatal(err)
	}
}
