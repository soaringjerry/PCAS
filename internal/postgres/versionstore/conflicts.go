package versionstore

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/secretary"
	v "github.com/soaringjerry/PCAS/internal/workspace/versioning"
)

// ItemBaseTx distinguishes an object history number from the live item's
// revision. A migration can seed history 1 from an already edited item.
// Bookkeeping-only saves can advance recordVersion without adding history.
func ItemBaseTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, id string, base, expected int) (v.VersionEntry, error) {
	if base > 0 {
		return versionTx(ctx, tx, scope, v.WorkItem, id, base)
	}
	return scanVersion(tx.QueryRow(ctx, "SELECT "+versionColumns+stream+` AND (snapshot->>'recordVersion')::integer<=$4 ORDER BY version DESC LIMIT 1`, string(scope.OwnerID), v.WorkItem, id, expected), v.WorkItem, id)
}

func MergeOrRecordConflict(ctx context.Context, tx pgx.Tx, scope memory.Scope, base v.VersionEntry, current, incoming workspace.Item, meta v.VersionMeta) (workspace.Item, error) {
	var original workspace.Item
	if err := json.Unmarshal(base.Snapshot, &original); err != nil {
		return current, err
	}
	merged, conflicts := v.MergeWorkItem3Way(original, current, incoming)
	if len(conflicts) == 0 {
		return merged, nil
	}
	head, err := versionTx(ctx, tx, scope, v.WorkItem, current.ID, 0)
	if err != nil {
		return current, err
	}
	for _, f := range conflicts {
		err = recordConflictTx(ctx, tx, scope.OwnerID, base, head, f.FieldPath, f.BaseText,
			v.ConflictCandidate{VersionMeta: head.VersionMeta, Text: f.CurrentText}, v.ConflictCandidate{VersionMeta: meta, Text: f.IncomingText})
		if err != nil {
			return current, err
		}
	}
	return merged, nil
}

func recordConflictTx(ctx context.Context, tx pgx.Tx, owner memory.ID, base, head v.VersionEntry, path, before string, a, b v.ConflictCandidate) error {
	_, err := tx.Exec(ctx, `INSERT INTO version_conflicts(owner_id,id,object_kind,object_id,base_version,current_version,field_path,base_text,current_candidate,incoming_candidate)
 VALUES($1,gen_random_uuid(),$2,$3,$4,$5,$6,$7,$8,$9)`, string(owner), head.ObjectKind, head.ObjectID, base.Version, head.Version, path, before, kernel.JSON(a), kernel.JSON(b))
	return err
}

const conflictColumns = `id::text,object_kind,object_id::text,base_version,current_version,field_path,base_text,current_candidate,incoming_candidate,state,resolved_version,created_at,resolved_at`

func scanConflict(row pgx.Row) (v.ConflictRecord, error) {
	var c v.ConflictRecord
	err := row.Scan(&c.ID, &c.ObjectKind, &c.ObjectID, &c.BaseVersion, &c.CurrentVersion, &c.FieldPath, &c.BaseText, &c.CurrentCandidate, &c.IncomingCandidate, &c.State, &c.ResolvedVersion, &c.CreatedAt, &c.ResolvedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = memory.ErrNotFound
	}
	return c, err
}

func (s *Versions) ListConflicts(ctx context.Context, scope memory.Scope, k v.ObjectKind, id, state string) ([]v.ConflictRecord, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return nil, err
	}
	if state == "" {
		state = "open"
	}
	if k != "" && !k.Valid() || id != "" && !memory.ID(id).Valid() || !kernel.OneOf(state, "open", "resolved_current", "resolved_incoming", "resolved_custom", "dismissed") {
		return nil, memory.ErrInvalid
	}
	rows, err := s.Pool.Query(ctx, "SELECT "+conflictColumns+` FROM version_conflicts WHERE owner_id=$1
 AND ($2='' OR object_kind=$2) AND ($3::uuid IS NULL OR object_id=$3) AND state=$4 ORDER BY created_at DESC,id`, string(scope.OwnerID), k, kernel.NullString(id), state)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []v.ConflictRecord{}
	for rows.Next() {
		c, err := scanConflict(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

func (s *Versions) ResolveConflict(ctx context.Context, scope memory.Scope, id, choice, custom string) (v.ConflictRecord, error) {
	var out v.ConflictRecord
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(id).Valid() || !kernel.OneOf(choice, "current", "incoming", "custom") {
		return out, memory.ErrInvalid
	}
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		owner := string(scope.OwnerID)
		c, err := scanConflict(tx.QueryRow(ctx, "SELECT "+conflictColumns+" FROM version_conflicts WHERE owner_id=$1 AND id=$2 FOR UPDATE", owner, id))
		if err != nil {
			return err
		}
		if c.State != "open" {
			return memory.ErrConflict
		}
		head, err := versionTx(ctx, tx, scope, c.ObjectKind, c.ObjectID, 0)
		if err != nil {
			return err
		}
		if choice == "current" {
			if _, err = tx.Exec(ctx, "UPDATE workspace_owners SET revision=revision+1 WHERE owner_id=$1", owner); err != nil {
				return err
			}
		} else {
			var edited *workspace.Item
			if c.ObjectKind == v.WorkItem {
				item, err := lockedItem(ctx, tx, scope, c.ObjectID)
				if err != nil {
					return err
				}
				if err = v.ResolveItem(&item, c, choice, custom); err != nil {
					return err
				}
				if c.FieldPath == "due" {
					settings, err := kernel.QueryDocument[workspace.Settings](ctx, tx, "SELECT settings FROM workspace_owners WHERE owner_id=$1", owner)
					if err != nil {
						return err
					}
					secretary.ApplyDueReminder(&item, "", settings.Location())
				}
				edited = &item
			} else {
				head.Snapshot, err = v.ResolveSnapshot(head, c, choice, custom)
				if err != nil {
					return err
				}
			}
			head, err = applyTx(ctx, tx, scope, head, "resolve_"+choice, edited)
			if err != nil {
				return err
			}
		}
		out, err = scanConflict(tx.QueryRow(ctx, `UPDATE version_conflicts SET state=$3,resolved_version=$4,resolved_at=clock_timestamp()
 WHERE owner_id=$1 AND id=$2 RETURNING `+conflictColumns, owner, id, "resolved_"+choice, head.Version))
		return err
	})
	return out, err
}

// MergeRecordTx handles the two single-field editors. An entity's type can
// change in place, so its record number alone does not identify the edit base.
func MergeRecordTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, k v.ObjectKind, id string, baseVersion, expectedRevision int, expectedType, incoming string, meta v.VersionMeta) (string, bool, error) {
	if baseVersion < 0 || expectedRevision < 0 || !memory.ID(id).Valid() {
		return "", false, memory.ErrInvalid
	}
	head, err := versionTx(ctx, tx, scope, k, id, 0)
	if err != nil {
		return "", false, err
	}
	var base v.VersionEntry
	switch {
	case baseVersion > 0:
		base, err = versionTx(ctx, tx, scope, k, id, baseVersion)
	case k == v.Entity:
		base, err = scanVersion(tx.QueryRow(ctx, "SELECT "+versionColumns+stream+" AND snapshot->>'entityType'=$4 ORDER BY version DESC LIMIT 1", string(scope.OwnerID), k, id, expectedType), k, id)
	default:
		base, err = scanVersion(tx.QueryRow(ctx, "SELECT "+versionColumns+stream+" AND (snapshot->>'recordVersion')::integer=$4 ORDER BY version DESC LIMIT 1", string(scope.OwnerID), k, id, expectedRevision), k, id)
	}
	if errors.Is(err, memory.ErrNotFound) {
		return "", false, memory.ErrConflict
	}
	if err != nil {
		return "", false, err
	}
	edit, err := v.MergeRecordField(base, head, incoming)
	if err != nil {
		return "", false, err
	}
	if f := edit.Conflict; f != nil {
		err = recordConflictTx(ctx, tx, scope.OwnerID, base, head, f.FieldPath, f.BaseText,
			v.ConflictCandidate{VersionMeta: head.VersionMeta, Text: f.CurrentText}, v.ConflictCandidate{VersionMeta: meta, Text: f.IncomingText})
	}
	return edit.Text, edit.Write, err
}
