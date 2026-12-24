package versionstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/interpretation/comparison"
	"github.com/soaringjerry/PCAS/internal/interpretation/organize"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/claimstore"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/selfstore"
	"github.com/soaringjerry/PCAS/internal/postgres/sourcestore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	v "github.com/soaringjerry/PCAS/internal/workspace/versioning"
)

func (s *Versions) RestoreVersion(ctx context.Context, scope memory.Scope, k v.ObjectKind, id string, target int, reason string) (v.VersionEntry, error) {
	var result v.VersionEntry
	if err := check(scope, k, id); err != nil {
		return result, err
	}
	if target < 1 {
		return result, memory.ErrInvalid
	}
	if reason == "" {
		reason = fmt.Sprintf("restore_version_%d", target)
	}
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		entry, err := versionTx(ctx, tx, scope, k, id, target)
		if err != nil {
			return err
		}
		result, err = applyTx(ctx, tx, scope, entry, reason, nil)
		return err
	})
	return result, err
}

func applyTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, entry v.VersionEntry, reason string, edited *workspace.Item) (v.VersionEntry, error) {
	k, id, owner := entry.ObjectKind, entry.ObjectID, string(scope.OwnerID)
	var out v.VersionEntry
	if err := kernel.SetVersionMetaTx(ctx, tx, "user", reason, "", "", ""); err != nil {
		return out, err
	}
	// An explicit restore is a decision even when its content matches the head.
	if _, err := tx.Exec(ctx, "SELECT set_config('pcas.force_object_version',$1,true)", id); err != nil {
		return out, err
	}
	var err error
	switch k {
	case v.WorkItem:
		var live workspace.Item
		live, err = lockedItem(ctx, tx, scope, id)
		if err != nil {
			return out, err
		}
		if edited == nil {
			edited = new(workspace.Item)
			if err = json.Unmarshal(entry.Snapshot, edited); err != nil {
				return out, err
			}
			kind := live.Kind
			if (live.Kind == "task" || live.Kind == "idea") && (edited.Kind == "task" || edited.Kind == "idea") {
				kind = edited.Kind
			}
			edited.ID, edited.Kind, edited.CreatedAt = live.ID, kind, live.CreatedAt
			edited.History, edited.Sources, edited.Evolution = live.History, live.Sources, live.Evolution
			if edited.ProjectID != "" {
				var projExists bool
				if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM work_items WHERE owner_id=$1 AND id=$2 AND kind='project')", owner, edited.ProjectID).Scan(&projExists); err != nil {
					return out, err
				}
				if !projExists {
					edited.ProjectID = ""
				}
			}
			if len(edited.DependsOn) > 0 {
				validDeps := make([]string, 0, len(edited.DependsOn))
				for _, depID := range edited.DependsOn {
					var depOK bool
					if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM work_items WHERE owner_id=$1 AND id=$2 AND kind='task')", owner, depID).Scan(&depOK); err != nil {
						return out, err
					}
					if depOK && depID != live.ID {
						validDeps = append(validDeps, depID)
					}
				}
				edited.DependsOn = validDeps
			}
			if live.Kind == "task" && edited.Kind == "idea" {
				depRows, err := kernel.QueryDocuments[workspace.Item](ctx, tx, "SELECT document FROM work_items WHERE owner_id=$1 AND kind='task' AND document->'dependsOn' ? $2 FOR UPDATE", owner, live.ID)
				if err != nil {
					return out, err
				}
				if len(depRows) > 0 {
					if err = kernel.SetVersionMetaTx(ctx, tx, "user", v.DependentDemotedSummary, "", "", ""); err != nil {
						return out, err
					}
					stamp := kernel.Stamp()
					for _, dep := range depRows {
						nextDeps := make([]string, 0, len(dep.DependsOn))
						for _, d := range dep.DependsOn {
							if d != live.ID {
								nextDeps = append(nextDeps, d)
							}
						}
						dep.DependsOn = nextDeps
						dep.Version++
						dep.UpdatedAt = stamp
						dep.History = append(dep.History, workspace.Revision{At: stamp, By: "user", Summary: v.DependentDemotedSummary})
						if err = itemstore.SaveItem(ctx, tx, scope, dep); err != nil {
							return out, err
						}
					}
					if err = kernel.SetVersionMetaTx(ctx, tx, "user", reason, "", "", ""); err != nil {
						return out, err
					}
					if _, err = tx.Exec(ctx, "SELECT set_config('pcas.force_object_version',$1,true)", id); err != nil {
						return out, err
					}
				}
			}
		}
		edited.Version = live.Version + 1
		edited.UpdatedAt = kernel.Stamp()
		edited.History = append(edited.History, workspace.Revision{At: edited.UpdatedAt, By: "user", Summary: reason})
		err = itemstore.SaveItem(ctx, tx, scope, *edited)
	case v.SelfState:
		err = selfstore.RestoreStateTx(ctx, tx, scope.OwnerID, entry.Snapshot)
	case v.GlobalHandover:
		err = tx.QueryRow(ctx, `UPDATE handovers SET body=$2::jsonb->>'body',built_at=clock_timestamp()
 WHERE owner_id=$1 RETURNING owner_id::text`, owner, entry.Snapshot).Scan(&id)
	case v.ProjectHandover:
		err = tx.QueryRow(ctx, `UPDATE project_handovers SET body=$3::jsonb->'body',written_at=clock_timestamp()
 WHERE owner_id=$1 AND project_id=$2 RETURNING project_id::text`, owner, id, entry.Snapshot).Scan(&id)
	case v.Entity, v.Claim:
		err = restoreRecord(ctx, tx, scope, entry, reason)
	default:
		return out, memory.ErrInvalid
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return out, memory.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, "UPDATE workspace_owners SET revision=revision+1 WHERE owner_id=$1", owner); err != nil {
		return out, err
	}
	return versionTx(ctx, tx, scope, k, id, 0)
}

func lockedItem(ctx context.Context, tx pgx.Tx, scope memory.Scope, id string) (workspace.Item, error) {
	return kernel.QueryDocument[workspace.Item](ctx, tx, "SELECT document FROM work_items WHERE owner_id=$1 AND id=$2 FOR UPDATE", string(scope.OwnerID), id)
}

// Revision-specific evidence and time metadata come from the selected record.
// Mutable fields (curation and classification) come from the immutable snapshot.
func restoreRecord(ctx context.Context, tx pgx.Tx, scope memory.Scope, e v.VersionEntry, reason string) error {
	owner, id := string(scope.OwnerID), e.ObjectID
	var target struct {
		EntityType    string `json:"entityType"`
		RecordVersion int    `json:"recordVersion"`
	}
	if err := json.Unmarshal(e.Snapshot, &target); err != nil {
		return err
	}
	if e.ObjectKind == v.Entity {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", owner+":entities"); err != nil {
			return err
		}
		var merged bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM entity_merges WHERE owner_id=$1 AND merged_id=$2 AND undone_at IS NULL)", owner, id).Scan(&merged); err != nil {
			return err
		}
		if merged {
			return memory.ErrConflict
		}
	}
	var next int
	err := tx.QueryRow(ctx, `SELECT version+1 FROM owner_memory_records WHERE owner_id=$1 AND id=$2 AND kind=$3 AND state='active' FOR UPDATE`, owner, id, e.ObjectKind).Scan(&next)
	if errors.Is(err, pgx.ErrNoRows) && e.ObjectKind == v.Claim {
		err = tx.QueryRow(ctx, `SELECT version+1 FROM self_memory_records WHERE owner_id=$1 AND id=$2 AND kind=$3 AND state='active' FOR UPDATE`, owner, id, e.ObjectKind).Scan(&next)
	}
	if err != nil {
		return err
	}
	args := []any{owner, id, next, target.RecordVersion}
	if err := tx.QueryRow(ctx, `INSERT INTO record_versions(owner_id,record_id,version,valid_from,valid_to,time_precision,expressed_at,actor)
 SELECT owner_id,record_id,$3,valid_from,valid_to,time_precision,expressed_at,'user'
 FROM record_versions WHERE owner_id=$1 AND record_id=$2 AND version=$4 AND state='active' RETURNING version`, args...).Scan(&next); err != nil {
		return err
	}
	if e.ObjectKind == v.Entity {
		var previousType string
		if err := tx.QueryRow(ctx, "SELECT entity_type FROM entity_versions WHERE owner_id=$1 AND entity_id=$2 AND version=$3", owner, id, next-1).Scan(&previousType); err != nil {
			return err
		}
		if previousType != target.EntityType {
			if err := claimstore.SetMentionRolesTx(ctx, tx, owner, id, target.EntityType); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO entity_versions(owner_id,entity_id,version,entity_type,name,disambiguation)
 VALUES($1,$2,$3,$4::jsonb->>'entityType',$4::jsonb->>'name',$4::jsonb->'disambiguation')`, owner, id, next, e.Snapshot); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO aliases(owner_id,entity_id,entity_version,alias)
 SELECT owner_id,entity_id,$3,alias FROM aliases WHERE owner_id=$1 AND entity_id=$2 AND entity_version=$4`, args...); err != nil {
			return err
		}
	} else {
		// Publish the state and revision as a single snapshot.
		if _, err := tx.Exec(ctx, "SELECT set_config('pcas.skip_object_version','on',true)"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE claims SET retired=$3::jsonb->>'retired',retired_reason=$3::jsonb->>'retiredReason',
 retired_by=($3::jsonb->>'retiredBy')::uuid,retired_at=CASE WHEN $3::jsonb->>'retired'<>'' THEN now() END,compared=0
 WHERE owner_id=$1 AND id=$2`, owner, id, e.Snapshot); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SELECT set_config('pcas.skip_object_version','off',true)"); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO claim_revisions(owner_id,claim_id,version,subject_id,predicate,value,scope,nature,acquisition,
 confirmation,change_type,reason,event_from,event_to,event_precision,category,durable,memory_layer)
 SELECT owner_id,claim_id,$3,subject_id,$5::jsonb->>'predicate',$5::jsonb->'value',scope,nature,acquisition,
 confirmation,'correction',$6,event_from,event_to,event_precision,$5::jsonb->>'category',($5::jsonb->>'durable')::boolean,$5::jsonb->>'memoryLayer'
 FROM claim_revisions WHERE owner_id=$1 AND claim_id=$2 AND version=$4 RETURNING version`, append(args, e.Snapshot, reason)...).Scan(&next); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO claim_mentions(owner_id,claim_id,claim_version,entity_id,role)
 SELECT owner_id,claim_id,$3,entity_id,role FROM claim_mentions WHERE owner_id=$1 AND claim_id=$2 AND claim_version=$4`, args...); err != nil {
			return err
		}
		if err := claimstore.MarkCorrectedTx(ctx, tx, owner, id); err != nil {
			return err
		}
		var restoredRetired string
		_ = tx.QueryRow(ctx, "SELECT coalesce($1::jsonb->>'retired','')", e.Snapshot).Scan(&restoredRetired)
		if restoredRetired == "" {
			markerID := string(memory.NewID())
			for _, stage := range []string{
				fmt.Sprintf("%s:%d:restored:%s", comparison.Stage, comparison.RuleVersion, markerID),
				fmt.Sprintf("%s:%d:restored:%s", organize.Stage, organize.RuleVersion, markerID),
			} {
				if _, err := tx.Exec(ctx, `INSERT INTO background_markers(owner_id,record_id,record_version,stage)
					VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, owner, id, next, stage); err != nil {
					return err
				}
			}
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO evidence(owner_id,id,source_id,source_version,target_id,target_version,locator,acquisition,stance)
 SELECT owner_id,gen_random_uuid(),source_id,source_version,target_id,$3,locator,acquisition,stance
 FROM evidence WHERE owner_id=$1 AND target_id=$2 AND target_version=$4`, args...); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE memory_records SET version=$3,updated_at=now() WHERE owner_id=$1 AND id=$2", owner, id, next); err != nil {
		return err
	}
	if err := sourcestore.InvalidateTx(ctx, tx, scope, id); err != nil {
		return err
	}
	return kernel.Enqueue(ctx, tx, scope.OwnerID, memory.ID(id), next, "memory.index")
}
