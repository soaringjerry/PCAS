package versionstore

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/callstore"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace"
	v "github.com/soaringjerry/PCAS/internal/workspace/versioning"
)

// BackgroundResultTx holds the owner lock while comparing the version at
// call preparation with the live one. A recovered job uses the original call.
func handoverPair(ctx context.Context, tx pgx.Tx, j worker.Job, k v.ObjectKind, id string) (base, head v.VersionEntry, err error) {
	at, err := callstore.ResultPreparedAtTx(ctx, tx, j)
	if err != nil || at == nil {
		return
	}
	owner := string(j.OwnerID)
	head, err = versionTx(ctx, tx, memory.Scope{OwnerID: j.OwnerID}, k, id, 0)
	if errors.Is(err, memory.ErrNotFound) {
		err = nil
		return
	}
	if err != nil || !head.CreatedAt.After(*at) {
		return
	}
	base, err = scanVersion(tx.QueryRow(ctx, "SELECT "+versionColumns+stream+" AND created_at<=$4 ORDER BY version DESC LIMIT 1", owner, k, id, at), k, id)
	if errors.Is(err, memory.ErrNotFound) {
		err = nil
	}
	return
}

func MergeGlobalRefresh(ctx context.Context, tx pgx.Tx, j worker.Job, body string) (string, error) {
	base, head, err := handoverPair(ctx, tx, j, v.GlobalHandover, string(j.OwnerID))
	if err != nil || base.Version == 0 {
		return body, err
	}
	before, current := v.RenderSnapshot(base.ObjectKind, base.Snapshot), v.RenderSnapshot(head.ObjectKind, head.Snapshot)
	result := v.MergeHandover3Way(before, current, body)
	if result.HasConflicts {
		a := v.ConflictCandidate{VersionMeta: head.VersionMeta, Text: result.MergedText}
		b := v.ConflictCandidate{VersionMeta: v.VersionMeta{Actor: "system", Reason: "handover_refresh"}, Text: v.MergeHandover3Way(before, body, current).MergedText}
		err = recordConflictTx(ctx, tx, j.OwnerID, base, head, "body", before, a, b)
	}
	return result.MergedText, err
}

func MergeProjectRefresh(ctx context.Context, tx pgx.Tx, j worker.Job, id string, h workspace.ProjectHandover) (workspace.ProjectHandover, error) {
	base, head, err := handoverPair(ctx, tx, j, v.ProjectHandover, id)
	if err != nil || base.Version == 0 {
		return h, err
	}
	var x, y struct{ Body workspace.ProjectHandover }
	if err = json.Unmarshal(base.Snapshot, &x); err != nil {
		return h, err
	}
	if err = json.Unmarshal(head.Snapshot, &y); err != nil {
		return h, err
	}
	a, b, conflict := v.MergeProjectHandover(x.Body, y.Body, h)
	if conflict {
		err = recordConflictTx(ctx, tx, j.OwnerID, base, head, "body", v.RenderSnapshot(base.ObjectKind, base.Snapshot),
			v.ProjectCandidate(head.VersionMeta, a), v.ProjectCandidate(v.VersionMeta{Actor: "system", Reason: "handover_refresh"}, b))
	}
	return a, err
}
