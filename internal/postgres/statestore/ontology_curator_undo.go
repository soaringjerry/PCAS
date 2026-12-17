package statestore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type governanceSnapshot struct {
	Action string `json:"action"`
	// Reparent snapshot
	PrevParentID string `json:"prevParentId,omitempty"`
	PrevRelType  string `json:"prevRelType,omitempty"`
	NewParentID  string `json:"newParentId,omitempty"`
	NewRelType   string `json:"newRelType,omitempty"`
	// Merge snapshot
	MergedID        string             `json:"mergedId,omitempty"`
	KeptID          string             `json:"keptId,omitempty"`
	KeptVersion     int                `json:"keptVersion,omitempty"`
	KeptRole        string             `json:"keptRole,omitempty"`
	Subjects        []govClaimRef      `json:"subjects,omitempty"`
	Mentions        []govMentionChange `json:"mentions,omitempty"`
	AddedAliases    []string           `json:"addedAliases,omitempty"`
	MergedRelations []govRelationRef   `json:"mergedRelations,omitempty"`
	// Split-by-source snapshot
	SplitMoves    []govSplitMove        `json:"splitMoves,omitempty"`
	SplitSubjects []govSplitSubjectMove `json:"splitSubjects,omitempty"`
	PrevHidden    *bool                 `json:"prevHidden,omitempty"`
	// Retype snapshot
	EntityVersion int                `json:"entityVersion,omitempty"`
	OldType       string             `json:"oldType,omitempty"`
	NewType       string             `json:"newType,omitempty"`
	OldRoles      []govMentionChange `json:"oldRoles,omitempty"`
}

type govRelationRef struct {
	UpdatedAt    *time.Time `json:"updatedAt,omitempty"`
	FromEntityID string     `json:"fromEntityId"`
	ToEntityID   string     `json:"toEntityId"`
	RelationType string     `json:"relationType"`
}

type govSplitSubjectMove struct {
	ClaimID        string `json:"claimId"`
	Version        int    `json:"version"`
	TargetEntityID string `json:"targetEntityId"`
}

type govClaimRef struct {
	ClaimID string `json:"claimId"`
	Version int    `json:"version"`
}

type govMentionChange struct {
	ClaimID    string `json:"claimId"`
	Version    int    `json:"version"`
	Role       string `json:"role"`
	KeptBefore bool   `json:"keptBefore,omitempty"`
}

type govSplitMove struct {
	ClaimID        string `json:"claimId"`
	Version        int    `json:"version"`
	SourceRole     string `json:"sourceRole"`
	TargetEntityID string `json:"targetEntityId"`
	TargetRole     string `json:"targetRole"`
	TargetExisted  bool   `json:"targetExisted"`
}

func (s *State) UndoOntologyProposal(ctx context.Context, scope memory.Scope, proposalID string) (workspace.OntologyProposal, error) {
	var out workspace.OntologyProposal
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(proposalID).Valid() {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.SetVersionMetaTx(ctx, tx, "user", "undo_curation", "", "", ""); err != nil {
			return err
		}
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		var action, srcID, state string
		var rawSnap []byte
		err := tx.QueryRow(ctx, `
SELECT action, source_entity_id::text, state, snapshot
FROM entity_curation_proposals
WHERE owner_id = $1 AND id = $2::uuid
FOR UPDATE`, owner, proposalID).Scan(&action, &srcID, &state, &rawSnap)
		if errors.Is(err, pgx.ErrNoRows) {
			return memory.ErrNotFound
		}
		if err != nil {
			return err
		}
		if state != "applied" {
			return memory.ErrInvalid
		}
		var snap governanceSnapshot
		if err := json.Unmarshal(rawSnap, &snap); err != nil {
			return err
		}

		if action == "merge" || action == "retype" {
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", owner+":entities"); err != nil {
				return err
			}
			// A later merge can reuse an alias or mention created by this
			// proposal. Undo dependent changes in reverse application order.
			var dependent bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM entity_curation_proposals p
 JOIN entity_curation_proposals later ON later.owner_id=p.owner_id
 WHERE p.owner_id=$1 AND p.id=$2 AND later.state='applied'
 AND later.applied_at>p.applied_at AND later.action IN ('merge','retype')
 AND (later.source_entity_id IN (p.source_entity_id,p.target_entity_id)
 OR later.target_entity_id IN (p.source_entity_id,p.target_entity_id)))`, owner, proposalID).Scan(&dependent); err != nil {
				return err
			}
			if dependent {
				return memory.ErrConflict
			}
		}

		switch action {
		case "reparent":
			if snap.NewParentID != "" {
				if _, err := tx.Exec(ctx, `
UPDATE entity_relations SET undone_at = now(), updated_at = now()
WHERE owner_id = $1 AND from_entity_id = $2::uuid AND to_entity_id = $3::uuid AND relation_type = $4`,
					owner, srcID, snap.NewParentID, snap.NewRelType); err != nil {
					return err
				}
			}
			if snap.PrevParentID != "" {
				prevType := snap.PrevRelType
				if prevType == "" {
					prevType = "belongs_to"
				}
				// Ensure restoring previous parent does not leave two simultaneous active hierarchy parents.
				if prevType == "belongs_to" || prevType == "part_of" {
					if _, err := tx.Exec(ctx, `
UPDATE entity_relations SET undone_at = now(), updated_at = now()
WHERE owner_id = $1 AND from_entity_id = $2::uuid AND undone_at IS NULL AND relation_type IN ('belongs_to', 'part_of')`,
						owner, srcID); err != nil {
						return err
					}
				}
				if _, err := tx.Exec(ctx, `
INSERT INTO entity_relations (owner_id, from_entity_id, to_entity_id, relation_type, origin, undone_at, updated_at)
VALUES ($1, $2::uuid, $3::uuid, $4, 'manual', NULL, now())
ON CONFLICT (owner_id, from_entity_id, to_entity_id, relation_type)
DO UPDATE SET undone_at = NULL, updated_at = now()`,
					owner, srcID, snap.PrevParentID, prevType); err != nil {
					return err
				}
			}

		case "merge":
			// Restore subjects, mentions (role-scoped), aliases, relations, and mark entity_merges undone.
			for _, sub := range snap.Subjects {
				tag, err := tx.Exec(ctx, `
UPDATE claim_revisions SET subject_id = $3::uuid
WHERE owner_id = $1 AND claim_id = $2::uuid AND version = $4 AND subject_id=$5::uuid`,
					owner, sub.ClaimID, snap.MergedID, sub.Version, snap.KeptID)
				if err != nil {
					return err
				}
				if tag.RowsAffected() != 1 {
					return memory.ErrConflict
				}
			}
			for _, mc := range snap.Mentions {
				if !mc.KeptBefore {
					if snap.KeptRole != "" {
						if _, err := tx.Exec(ctx, `
DELETE FROM claim_mentions
WHERE owner_id = $1 AND claim_id = $2::uuid AND claim_version = $3 AND entity_id = $4::uuid AND role = $5`,
							owner, mc.ClaimID, mc.Version, snap.KeptID, snap.KeptRole); err != nil {
							return err
						}
					} else {
						if _, err := tx.Exec(ctx, `
DELETE FROM claim_mentions
WHERE owner_id = $1 AND claim_id = $2::uuid AND claim_version = $3 AND entity_id = $4::uuid`,
							owner, mc.ClaimID, mc.Version, snap.KeptID); err != nil {
							return err
						}
					}
				}
				if _, err := tx.Exec(ctx, `
INSERT INTO claim_mentions (owner_id, claim_id, claim_version, entity_id, role)
VALUES ($1, $2::uuid, $3, $4::uuid, $5)
ON CONFLICT DO NOTHING`,
					owner, mc.ClaimID, mc.Version, snap.MergedID, mc.Role); err != nil {
					return err
				}
			}
			for _, al := range snap.AddedAliases {
				if _, err := tx.Exec(ctx, `
DELETE FROM aliases WHERE owner_id = $1 AND entity_id = $2::uuid AND alias = $3
 AND entity_version=coalesce(nullif($4::int,0),(SELECT version FROM owner_memory_records WHERE owner_id=$1 AND id=$2::uuid))`,
					owner, snap.KeptID, al, snap.KeptVersion); err != nil {
					return err
				}
			}
			for _, rel := range snap.MergedRelations {
				if _, err := tx.Exec(ctx, `
UPDATE entity_relations SET undone_at = NULL, updated_at = coalesce($5::timestamptz,now())
WHERE owner_id = $1 AND from_entity_id = $2::uuid AND to_entity_id = $3::uuid AND relation_type = $4 AND undone_at IS NOT NULL`,
					owner, rel.FromEntityID, rel.ToEntityID, rel.RelationType, rel.UpdatedAt); err != nil {
					return err
				}
			}
			tag, err := tx.Exec(ctx, `UPDATE entity_merges SET undone_at=now()
 WHERE owner_id=$1 AND merged_id=$2 AND kept_id=$3 AND rule=99 AND undone_at IS NULL`, owner, snap.MergedID, snap.KeptID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return memory.ErrConflict
			}

		case "split_by_source":
			for _, mv := range snap.SplitMoves {
				if !mv.TargetExisted {
					if _, err := tx.Exec(ctx, `
DELETE FROM claim_mentions
WHERE owner_id = $1 AND claim_id = $2::uuid AND claim_version = $3 AND entity_id = $4::uuid AND role = $5`,
						owner, mv.ClaimID, mv.Version, mv.TargetEntityID, mv.TargetRole); err != nil {
						return err
					}
				}
				if _, err := tx.Exec(ctx, `
INSERT INTO claim_mentions (owner_id, claim_id, claim_version, entity_id, role)
VALUES ($1, $2::uuid, $3, $4::uuid, $5)
ON CONFLICT DO NOTHING`,
					owner, mv.ClaimID, mv.Version, srcID, mv.SourceRole); err != nil {
					return err
				}
			}
			for _, sm := range snap.SplitSubjects {
				if _, err := tx.Exec(ctx, `
UPDATE claim_revisions SET subject_id = $3::uuid
WHERE owner_id = $1 AND claim_id = $2::uuid AND version = $4 AND subject_id = $5::uuid`,
					owner, sm.ClaimID, srcID, sm.Version, sm.TargetEntityID); err != nil {
					return err
				}
			}
			if snap.PrevHidden != nil {
				if err := setEntityHiddenTx(ctx, tx, owner, srcID, *snap.PrevHidden); err != nil {
					return err
				}
			}

		case "retype":
			if snap.OldType != "" {
				// Neither direction rewrites disambiguation, including source_id.
				tag, err := tx.Exec(ctx, `UPDATE entity_versions ev SET entity_type=$3
 FROM owner_memory_records r WHERE (ev.owner_id,ev.entity_id,ev.version)=(r.owner_id,r.id,r.version)
 AND ev.owner_id=$1 AND ev.entity_id=$2 AND ev.entity_type=$4 AND ($5::int=0 OR ev.version=$5)`, owner, srcID, snap.OldType, snap.NewType, snap.EntityVersion)
				if err != nil {
					return err
				}
				if tag.RowsAffected() != 1 {
					return memory.ErrConflict
				}
				// Restore ONLY the snapshotted claim mentions so newly extracted mentions after retype are preserved!
				newRole := workspace.RoleForEntityType(snap.NewType)
				for _, mc := range snap.OldRoles {
					if newRole != "" && newRole != mc.Role {
						if _, err := tx.Exec(ctx, `
DELETE FROM claim_mentions
WHERE owner_id = $1 AND claim_id = $2::uuid AND claim_version = $3 AND entity_id = $4::uuid AND role = $5`,
							owner, mc.ClaimID, mc.Version, srcID, newRole); err != nil {
							return err
						}
					}
				}
				// Insert after all deletes: the original set can contain the new role too.
				for _, mc := range snap.OldRoles {
					if _, err := tx.Exec(ctx, `
INSERT INTO claim_mentions (owner_id, claim_id, claim_version, entity_id, role)
VALUES ($1, $2::uuid, $3, $4::uuid, $5) ON CONFLICT DO NOTHING`,
						owner, mc.ClaimID, mc.Version, srcID, mc.Role); err != nil {
						return err
					}
				}
			}

		case "hide":
			prev := false
			if snap.PrevHidden != nil {
				prev = *snap.PrevHidden
			}
			if err := setEntityHiddenTx(ctx, tx, owner, srcID, prev); err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx, `
UPDATE entity_curation_proposals
SET state = 'undone', undone_at = now(), updated_at = now()
WHERE owner_id = $1 AND id = $2::uuid`, owner, proposalID); err != nil {
			return err
		}
		out, err = readSingleProposalTx(ctx, tx, owner, proposalID)
		return err
	})
	return out, err
}
