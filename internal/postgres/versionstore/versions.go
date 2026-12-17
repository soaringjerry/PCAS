// Package versionstore persists owner-scoped history and conflict decisions.
package versionstore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	v "github.com/soaringjerry/PCAS/internal/workspace/versioning"
)

type Versions struct{ *kernel.DB }

func check(scope memory.Scope, k v.ObjectKind, id string) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	if !k.Valid() || !memory.ID(id).Valid() || (k == v.GlobalHandover || k == v.SelfState) && id != string(scope.OwnerID) {
		return memory.ErrInvalid
	}
	return nil
}

const versionColumns = `version,parent_version,actor,reason,trigger_quote,
 coalesce(trigger_source_id::text,''),coalesce(trigger_turn_id::text,''),snapshot,created_at`
const stream = ` FROM object_versions WHERE owner_id=$1 AND object_kind=$2 AND object_id=$3`

func scanVersion(row pgx.Row, k v.ObjectKind, id string) (v.VersionEntry, error) {
	e := v.VersionEntry{ObjectKind: k, ObjectID: id}
	err := row.Scan(&e.Version, &e.ParentVersion, &e.Actor, &e.Reason, &e.TriggerQuote, &e.TriggerSourceID, &e.TriggerTurnID, &e.Snapshot, &e.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = memory.ErrNotFound
	}
	return e, err
}

func versionTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, k v.ObjectKind, id string, n int) (v.VersionEntry, error) {
	row := tx.QueryRow(ctx, "SELECT "+versionColumns+stream+` AND ($4::integer=0 OR version=$4) ORDER BY version DESC LIMIT 1`, string(scope.OwnerID), k, id, n)
	return scanVersion(row, k, id)
}

func (s *Versions) ListVersions(ctx context.Context, scope memory.Scope, k v.ObjectKind, id string, limit int) ([]v.VersionEntry, error) {
	if err := check(scope, k, id); err != nil {
		return nil, err
	}
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 500 {
		return nil, memory.ErrInvalid
	}
	rows, err := s.Pool.Query(ctx, "SELECT "+versionColumns+stream+" ORDER BY version DESC LIMIT $4", string(scope.OwnerID), k, id, limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []v.VersionEntry{}
	for rows.Next() {
		e, err := scanVersion(rows, k, id)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	before := ""
	for i := len(entries) - 1; i >= 0; i-- {
		e := &entries[i]
		after := v.RenderSnapshot(k, e.Snapshot)
		if i < limit {
			for _, change := range v.DiffText(before, after) {
				switch change.Kind {
				case "add":
					e.Added++
				case "delete":
					e.Deleted++
				case "change":
					e.Changed++
				}
			}
		}
		before = after
		e.Snapshot = nil
	}
	return entries[:min(limit, len(entries))], nil
}

func (s *Versions) CompareVersions(ctx context.Context, scope memory.Scope, k v.ObjectKind, id string, from, to int) ([]v.DiffChange, error) {
	if err := check(scope, k, id); err != nil {
		return nil, err
	}
	if from < 1 || to < 1 {
		return nil, memory.ErrInvalid
	}
	var a, b []byte
	err := s.Pool.QueryRow(ctx, `SELECT a.snapshot,b.snapshot FROM object_versions a JOIN object_versions b USING(owner_id,object_kind,object_id)
 WHERE a.owner_id=$1 AND a.object_kind=$2 AND a.object_id=$3 AND a.version=$4 AND b.version=$5`, string(scope.OwnerID), k, id, from, to).Scan(&a, &b)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, memory.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return v.DiffText(v.RenderSnapshot(k, a), v.RenderSnapshot(k, b)), nil
}
