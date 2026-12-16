package statestore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func execReparentTx(ctx context.Context, tx pgx.Tx, owner, childID, parentID, relType, origin, note string) (governanceSnapshot, error) {
	snap := governanceSnapshot{Action: "reparent", NewParentID: parentID, NewRelType: relType}
	if childID == parentID {
		return snap, memory.ErrInvalid
	}
	// Reject already-merged entities cleanly.
	var childMerged bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM entity_merges WHERE owner_id = $1 AND merged_id = $2::uuid AND undone_at IS NULL)`, owner, childID).Scan(&childMerged); err != nil {
		return snap, err
	}
	if childMerged {
		return snap, memory.ErrNotFound
	}
	// Cycle guard: unbounded BFS over active hierarchy edges using visited set (no hop cap bypass).
	if parentID != "" {
		var parentMerged bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM entity_merges WHERE owner_id = $1 AND merged_id = $2::uuid AND undone_at IS NULL)`, owner, parentID).Scan(&parentMerged); err != nil {
			return snap, err
		}
		if parentMerged {
			return snap, memory.ErrNotFound
		}
		if relType == "belongs_to" || relType == "part_of" {
			visited := map[string]bool{parentID: true}
			queue := []string{parentID}
			for len(queue) > 0 {
				cur := queue[0]
				queue = queue[1:]
				rRows, err := tx.Query(ctx, `
SELECT to_entity_id::text FROM entity_relations
WHERE owner_id = $1 AND from_entity_id = $2::uuid AND undone_at IS NULL AND relation_type IN ('belongs_to', 'part_of')`, owner, cur)
				if err != nil {
					return snap, err
				}
				var nexts []string
				for rRows.Next() {
					var nxt string
					if err := rRows.Scan(&nxt); err != nil {
						rRows.Close()
						return snap, err
					}
					nexts = append(nexts, nxt)
				}
				rRows.Close()
				for _, nxt := range nexts {
					if nxt == childID {
						return snap, memory.ErrInvalid
					}
					if !visited[nxt] {
						visited[nxt] = true
						queue = append(queue, nxt)
					}
				}
			}
		}
	}

	isHierarchy := parentID == "" || relType == "belongs_to" || relType == "part_of"
	if isHierarchy {
		// Capture any existing active hierarchy parent so Undo restores it cleanly.
		var prevParent, prevType string
		if err := tx.QueryRow(ctx, `
SELECT to_entity_id::text, relation_type FROM entity_relations
WHERE owner_id = $1 AND from_entity_id = $2::uuid AND undone_at IS NULL AND relation_type IN ('belongs_to', 'part_of')
ORDER BY updated_at DESC LIMIT 1`, owner, childID).Scan(&prevParent, &prevType); err == nil {
			snap.PrevParentID = prevParent
			snap.PrevRelType = prevType
		}

		// Clear old parent belongs_to/part_of links only when modifying hierarchy.
		if _, err := tx.Exec(ctx, `
UPDATE entity_relations SET undone_at = now(), updated_at = now()
WHERE owner_id = $1 AND from_entity_id = $2::uuid AND undone_at IS NULL AND relation_type IN ('belongs_to', 'part_of')`,
			owner, childID); err != nil {
			return snap, err
		}
	}

	if parentID != "" {
		if _, err := tx.Exec(ctx, `
INSERT INTO entity_relations (owner_id, from_entity_id, to_entity_id, relation_type, origin, evidence_note, undone_at, updated_at)
VALUES ($1, $2::uuid, $3::uuid, $4, $5, $6, NULL, now())
ON CONFLICT (owner_id, from_entity_id, to_entity_id, relation_type)
DO UPDATE SET origin = excluded.origin, evidence_note = excluded.evidence_note, undone_at = NULL, updated_at = now()`,
			owner, childID, parentID, relType, origin, note); err != nil {
			return snap, err
		}
	}
	return snap, nil
}

func execCrossTypeMergeTx(ctx context.Context, tx pgx.Tx, owner, mergedID, keptID string) (governanceSnapshot, error) {
	snap := governanceSnapshot{Action: "merge", MergedID: mergedID, KeptID: keptID}
	if mergedID == keptID {
		return snap, memory.ErrInvalid
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", owner+":entities"); err != nil {
		return snap, err
	}
	var mergedVer, keptVer int
	var keptType string
	if err := tx.QueryRow(ctx, `
SELECT r.version FROM memory_records r
WHERE r.owner_id = $1 AND r.id = $2::uuid AND r.state = 'active'
  AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = r.owner_id AND m.merged_id = r.id AND m.undone_at IS NULL)`, owner, mergedID).Scan(&mergedVer); err != nil {
		return snap, memory.ErrNotFound
	}
	if err := tx.QueryRow(ctx, `
SELECT r.version, ev.entity_type FROM memory_records r
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (r.owner_id, r.id, r.version)
WHERE r.owner_id = $1 AND r.id = $2::uuid AND r.state = 'active'
  AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = r.owner_id AND m.merged_id = r.id AND m.undone_at IS NULL)`, owner, keptID).Scan(&keptVer, &keptType); err != nil {
		return snap, memory.ErrNotFound
	}
	keptRole := workspace.RoleForEntityType(keptType)
	snap.KeptRole = keptRole

	snap.KeptVersion = keptVer
	// Capture exactly the revisions moved, including historical revisions.
	sRows, err := tx.Query(ctx, `UPDATE claim_revisions SET subject_id=$3
 WHERE owner_id=$1 AND subject_id=$2 RETURNING claim_id::text,version`, owner, mergedID, keptID)
	if err != nil {
		return snap, err
	}
	snap.Subjects, err = pgx.CollectRows(sRows, pgx.RowToStructByPos[govClaimRef])
	if err != nil {
		return snap, err
	}

	// The statement snapshot sees the target roles before the insert.
	mRows, err := tx.Query(ctx, `WITH moved AS (
 DELETE FROM claim_mentions WHERE owner_id=$1 AND entity_id=$2
 RETURNING owner_id,claim_id,claim_version,role
), added AS (
 INSERT INTO claim_mentions(owner_id,claim_id,claim_version,entity_id,role)
 SELECT owner_id,claim_id,claim_version,$3::uuid,$4 FROM moved ON CONFLICT DO NOTHING
)
SELECT m.claim_id::text,m.claim_version,m.role,EXISTS(
 SELECT 1 FROM claim_mentions k WHERE (k.owner_id,k.claim_id,k.claim_version)=(m.owner_id,m.claim_id,m.claim_version)
 AND k.entity_id=$3::uuid AND k.role=$4)
FROM moved m`, owner, mergedID, keptID, keptRole)
	if err != nil {
		return snap, err
	}
	snap.Mentions, err = pgx.CollectRows(mRows, pgx.RowToStructByPos[govMentionChange])
	if err != nil {
		return snap, err
	}

	// Only aliases actually inserted on the keeper's current version belong to this undo.
	aRows, err := tx.Query(ctx, `INSERT INTO aliases(owner_id,entity_id,entity_version,alias)
 SELECT $1::uuid,$4::uuid,$5::int,n FROM (
 SELECT alias AS n FROM aliases WHERE owner_id=$1 AND entity_id=$2 AND entity_version=$3
 UNION SELECT name FROM entity_versions WHERE owner_id=$1 AND entity_id=$2 AND version=$3
 ) names ON CONFLICT DO NOTHING RETURNING alias`, owner, mergedID, mergedVer, keptID, keptVer)
	if err != nil {
		return snap, err
	}
	snap.AddedAliases, err = pgx.CollectRows(aRows, pgx.RowTo[string])
	if err != nil {
		return snap, err
	}

	// Soft-retire only active edges. All provenance and the original
	// updated_at stay on the same row, including v2 relationship metadata.
	relRows, err := tx.Query(ctx, `UPDATE entity_relations SET undone_at=now()
 WHERE owner_id=$1 AND undone_at IS NULL AND (from_entity_id=$2 OR to_entity_id=$2)
 RETURNING updated_at,from_entity_id::text,to_entity_id::text,relation_type`, owner, mergedID)
	if err != nil {
		return snap, err
	}
	snap.MergedRelations, err = pgx.CollectRows(relRows, pgx.RowToStructByPos[govRelationRef])
	if err != nil {
		return snap, err
	}

	// 5. Record canonical entity_merges row (rule 99 = ontology governance).
	if _, err := tx.Exec(ctx, `
INSERT INTO entity_merges (owner_id, merged_id, kept_id, rule, undone_at)
VALUES ($1, $2::uuid, $3::uuid, 99, NULL)
ON CONFLICT (owner_id, merged_id)
DO UPDATE SET kept_id = excluded.kept_id, merged_at = now(), rule = 99, undone_at = NULL`, owner, mergedID, keptID); err != nil {
		return snap, err
	}
	return snap, nil
}

func execSplitBySourceTx(ctx context.Context, tx pgx.Tx, owner, srcID string, targets []workspace.SplitTargetPreview) (governanceSnapshot, error) {
	snap := governanceSnapshot{Action: "split_by_source"}
	if len(targets) == 0 {
		return snap, memory.ErrInvalid
	}

	for _, t := range targets {
		if !memory.ID(t.TargetEntityID).Valid() || t.TargetEntityID == srcID || len(t.ClaimIDs) == 0 {
			continue
		}
		var targetType string
		if err := tx.QueryRow(ctx, `
SELECT ev.entity_type FROM memory_records r
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (r.owner_id, r.id, r.version)
WHERE r.owner_id = $1 AND r.id = $2::uuid AND r.state = 'active'`, owner, t.TargetEntityID).Scan(&targetType); err != nil {
			continue
		}
		targetRole := workspace.RoleForEntityType(targetType)

		rows, err := tx.Query(ctx, `
SELECT m.claim_id::text, m.claim_version, m.role,
  EXISTS (
    SELECT 1 FROM claim_mentions k
    WHERE (k.owner_id, k.claim_id, k.claim_version) = (m.owner_id, m.claim_id, m.claim_version)
      AND k.entity_id = $4::uuid AND k.role = $5
  )
FROM claim_mentions m
WHERE m.owner_id = $1 AND m.entity_id = $2::uuid AND m.claim_id = ANY($3::uuid[])`,
			owner, srcID, t.ClaimIDs, t.TargetEntityID, targetRole)
		if err != nil {
			return snap, err
		}
		var moves []govSplitMove
		for rows.Next() {
			var mv govSplitMove
			mv.TargetEntityID = t.TargetEntityID
			mv.TargetRole = targetRole
			if err := rows.Scan(&mv.ClaimID, &mv.Version, &mv.SourceRole, &mv.TargetExisted); err != nil {
				rows.Close()
				return snap, err
			}
			moves = append(moves, mv)
		}
		rows.Close()

		for _, mv := range moves {
			if _, err := tx.Exec(ctx, `
INSERT INTO claim_mentions (owner_id, claim_id, claim_version, entity_id, role)
VALUES ($1, $2::uuid, $3, $4::uuid, $5) ON CONFLICT DO NOTHING`,
				owner, mv.ClaimID, mv.Version, mv.TargetEntityID, mv.TargetRole); err != nil {
				return snap, err
			}
			if _, err := tx.Exec(ctx, `
DELETE FROM claim_mentions
WHERE owner_id = $1 AND claim_id = $2::uuid AND claim_version = $3 AND entity_id = $4::uuid AND role = $5`,
				owner, mv.ClaimID, mv.Version, srcID, mv.SourceRole); err != nil {
				return snap, err
			}
			snap.SplitMoves = append(snap.SplitMoves, mv)
		}

		// Also migrate subject_id on claim_revisions when this claim's subject is srcID.
		subRows, err := tx.Query(ctx, `
SELECT claim_id::text, version FROM claim_revisions
WHERE owner_id = $1 AND subject_id = $2::uuid AND claim_id = ANY($3::uuid[])`,
			owner, srcID, t.ClaimIDs)
		if err != nil {
			return snap, err
		}
		var subMoves []govSplitSubjectMove
		for subRows.Next() {
			var sm govSplitSubjectMove
			sm.TargetEntityID = t.TargetEntityID
			if err := subRows.Scan(&sm.ClaimID, &sm.Version); err != nil {
				subRows.Close()
				return snap, err
			}
			subMoves = append(subMoves, sm)
		}
		subRows.Close()
		for _, sm := range subMoves {
			if _, err := tx.Exec(ctx, `
UPDATE claim_revisions SET subject_id = $3::uuid
WHERE owner_id = $1 AND claim_id = $2::uuid AND version = $4 AND subject_id = $5::uuid`,
				owner, sm.ClaimID, sm.TargetEntityID, sm.Version, srcID); err != nil {
				return snap, err
			}
			snap.SplitSubjects = append(snap.SplitSubjects, sm)
		}
	}

	if len(snap.SplitMoves) == 0 && len(snap.SplitSubjects) == 0 {
		return snap, memory.ErrInvalid
	}

	// If the generic shell now has very few remaining mentions, fold it out of the graph cleanly (undoable).
	var remaining int
	_ = tx.QueryRow(ctx, `
SELECT count(DISTINCT cm.claim_id)
FROM claim_mentions cm
JOIN memory_records r ON (r.owner_id, r.id, r.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
WHERE cm.owner_id = $1 AND cm.entity_id = $2::uuid AND r.state = 'active'`, owner, srcID).Scan(&remaining)
	if remaining <= 3 || float64(len(snap.SplitMoves)) >= float64(remaining)*2.0 {
		prev := getEntityHiddenTx(ctx, tx, owner, srcID)
		snap.PrevHidden = &prev
		if err := setEntityHiddenTx(ctx, tx, owner, srcID, true); err != nil {
			return snap, err
		}
	}
	return snap, nil
}

func execRetypeTx(ctx context.Context, tx pgx.Tx, owner, entityID, newType string) (governanceSnapshot, error) {
	snap := governanceSnapshot{Action: "retype", NewType: newType}
	if !workspace.ValidEntityKind(newType) {
		return snap, memory.ErrInvalid
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", owner+":entities"); err != nil {
		return snap, err
	}
	// Keep the original source disambiguation on the entity in both directions.
	err := tx.QueryRow(ctx, `
SELECT ev.entity_type,ev.version FROM memory_records r
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (r.owner_id, r.id, r.version)
WHERE r.owner_id = $1 AND r.id = $2::uuid AND r.state = 'active'
 AND NOT EXISTS(SELECT 1 FROM entity_merges m WHERE m.owner_id=r.owner_id AND m.merged_id=r.id AND m.undone_at IS NULL)
 FOR UPDATE OF r,ev`, owner, entityID).Scan(&snap.OldType, &snap.EntityVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return snap, memory.ErrNotFound
	}
	if err != nil {
		return snap, err
	}
	if snap.OldType == newType {
		return snap, memory.ErrInvalid
	}

	mRows, err := tx.Query(ctx, `SELECT claim_id::text, claim_version, role FROM claim_mentions WHERE owner_id = $1 AND entity_id = $2::uuid`, owner, entityID)
	if err != nil {
		return snap, err
	}
	for mRows.Next() {
		var mc govMentionChange
		if err := mRows.Scan(&mc.ClaimID, &mc.Version, &mc.Role); err != nil {
			mRows.Close()
			return snap, err
		}
		snap.OldRoles = append(snap.OldRoles, mc)
	}
	if err := mRows.Err(); err != nil {
		return snap, err
	}
	mRows.Close()

	if _, err := tx.Exec(ctx, `
UPDATE entity_versions ev SET entity_type = $3
FROM memory_records r
WHERE (ev.owner_id, ev.entity_id, ev.version) = (r.owner_id, r.id, r.version)
  AND ev.owner_id = $1 AND ev.entity_id = $2::uuid`, owner, entityID, newType); err != nil {
		return snap, err
	}

	newRole := workspace.RoleForEntityType(newType)
	if _, err := tx.Exec(ctx, `
INSERT INTO claim_mentions (owner_id, claim_id, claim_version, entity_id, role)
SELECT owner_id, claim_id, claim_version, entity_id, $3
FROM claim_mentions WHERE owner_id = $1 AND entity_id = $2::uuid
ON CONFLICT DO NOTHING`, owner, entityID, newRole); err != nil {
		return snap, err
	}
	if _, err := tx.Exec(ctx, `
DELETE FROM claim_mentions WHERE owner_id = $1 AND entity_id = $2::uuid AND role <> $3`, owner, entityID, newRole); err != nil {
		return snap, err
	}
	return snap, nil
}

func getEntityHiddenTx(ctx context.Context, tx pgx.Tx, owner, entityID string) bool {
	var raw string
	_ = tx.QueryRow(ctx, `
SELECT coalesce(ev.disambiguation->>'hidden_in_graph', 'false')
FROM memory_records r
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (r.owner_id, r.id, r.version)
WHERE r.owner_id = $1 AND r.id = $2::uuid AND r.state = 'active'`, owner, entityID).Scan(&raw)
	return raw == "true"
}

func setEntityHiddenTx(ctx context.Context, tx pgx.Tx, owner, entityID string, hidden bool) error {
	_, err := tx.Exec(ctx, `
UPDATE entity_versions ev
SET disambiguation = ev.disambiguation || jsonb_build_object('hidden_in_graph', $3::boolean)
FROM memory_records r
WHERE (ev.owner_id, ev.entity_id, ev.version) = (r.owner_id, r.id, r.version)
  AND ev.owner_id = $1 AND ev.entity_id = $2::uuid`, owner, entityID, hidden)
	return err
}

func execSetHiddenTx(ctx context.Context, tx pgx.Tx, owner, entityID string, hidden bool) (governanceSnapshot, error) {
	prev := getEntityHiddenTx(ctx, tx, owner, entityID)
	snap := governanceSnapshot{Action: "hide", PrevHidden: &prev}
	if err := setEntityHiddenTx(ctx, tx, owner, entityID, hidden); err != nil {
		return snap, err
	}
	return snap, nil
}
