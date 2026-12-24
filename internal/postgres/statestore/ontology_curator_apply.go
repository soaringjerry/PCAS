package statestore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/versionstore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/versioning"
)

func (s *State) ApplyOntologyProposal(ctx context.Context, scope memory.Scope, proposalID string) (workspace.OntologyProposal, error) {
	var out workspace.OntologyProposal
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(proposalID).Valid() {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		var err error
		out, err = applyProposalTx(ctx, tx, owner, proposalID)
		return err
	})
	return out, err
}

func (s *State) ApplyOntologyProposalsBatch(ctx context.Context, scope memory.Scope, req workspace.OntologyBatchApplyRequest) (workspace.OntologyBatchApplyResult, error) {
	out := workspace.OntologyBatchApplyResult{Items: []workspace.OntologyProposal{}}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		var ids []string
		if len(req.ProposalIDs) > 0 {
			for _, id := range req.ProposalIDs {
				if memory.ID(id).Valid() {
					ids = append(ids, id)
				}
			}
		} else {
			minConf := req.MinConfidence
			if minConf <= 0 {
				minConf = 0.88
			}
			var actionFilter []string
			for _, a := range req.Actions {
				actionFilter = append(actionFilter, a)
			}
			rows, err := tx.Query(ctx, `
SELECT id::text
FROM entity_curation_proposals
WHERE owner_id = $1 AND state = 'pending' AND confidence >= $2
  AND ($3::text[] IS NULL OR cardinality($3::text[]) = 0 OR action = ANY($3::text[]))
ORDER BY
  CASE action WHEN 'retype' THEN 0 WHEN 'split_by_source' THEN 1 WHEN 'merge' THEN 2 WHEN 'reparent' THEN 3 ELSE 5 END,
  confidence DESC, created_at
LIMIT 512`, owner, minConf, actionFilter)
			if err != nil {
				return err
			}
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					rows.Close()
					return err
				}
				ids = append(ids, id)
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			rows.Close()
		}

		for idx, id := range ids {
			sp := fmt.Sprintf("sp_ont_batch_%d", idx)
			if _, err := tx.Exec(ctx, "SAVEPOINT "+sp); err != nil {
				return err
			}
			item, err := applyProposalTx(ctx, tx, owner, id)
			if err != nil {
				if _, rerr := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT "+sp); rerr != nil {
					return rerr
				}
				_, _ = tx.Exec(ctx, "RELEASE SAVEPOINT "+sp)
				out.Skipped++
				continue
			}
			if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT "+sp); err != nil {
				return err
			}
			out.Applied++
			out.Items = append(out.Items, item)
		}
		return nil
	})
	return out, err
}

func (s *State) DismissOntologyProposal(ctx context.Context, scope memory.Scope, proposalID string) (workspace.OntologyProposal, error) {
	var out workspace.OntologyProposal
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(proposalID).Valid() {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
UPDATE entity_curation_proposals
SET state = 'dismissed', updated_at = now()
WHERE owner_id = $1 AND id = $2::uuid AND state = 'pending'`, owner, proposalID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return memory.ErrNotFound
		}
		out, err = readSingleProposalTx(ctx, tx, owner, proposalID)
		return err
	})
	return out, err
}

func applyProposalTx(ctx context.Context, tx pgx.Tx, owner, proposalID string) (workspace.OntologyProposal, error) {
	var action, srcID, tgtID, state, reason, origin string
	var rawPayload []byte
	err := tx.QueryRow(ctx, `
SELECT action, source_entity_id::text, coalesce(target_entity_id::text, ''), payload, state, reason, origin
FROM entity_curation_proposals
WHERE owner_id = $1 AND id = $2::uuid
FOR UPDATE`, owner, proposalID).Scan(&action, &srcID, &tgtID, &rawPayload, &state, &reason, &origin)
	if errors.Is(err, pgx.ErrNoRows) {
		return workspace.OntologyProposal{}, memory.ErrNotFound
	}
	if err != nil {
		return workspace.OntologyProposal{}, err
	}
	if state != "pending" {
		return workspace.OntologyProposal{}, memory.ErrInvalid
	}
	var payload workspace.OntologyProposalPayload
	if err := json.Unmarshal(rawPayload, &payload); err != nil {
		return workspace.OntologyProposal{}, err
	}

	// Validate the saved preconditions inside the same transaction as the
	// snapshot. Another request can change a type while the model is running.
	if payload.ExpectedSourceKind != "" {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", owner+":entities"); err != nil {
			return workspace.OntologyProposal{}, err
		}
		for _, ref := range []struct{ id, kind string }{{srcID, payload.ExpectedSourceKind}, {tgtID, payload.ExpectedTargetKind}} {
			if ref.kind == "" {
				continue
			}
			var current bool
			err := tx.QueryRow(ctx, `SELECT true FROM owner_memory_records r
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(r.owner_id,r.id,r.version)
 WHERE r.owner_id=$1 AND r.id=$2 AND r.state='active' AND rv.state='active'
 AND ev.entity_type=$3 AND coalesce(ev.disambiguation->>'hidden_in_graph','false')<>'true'
 FOR UPDATE OF r,ev`, owner, ref.id, ref.kind).Scan(&current)
			if errors.Is(err, pgx.ErrNoRows) {
				return workspace.OntologyProposal{}, memory.ErrConflict
			}
			if err != nil {
				return workspace.OntologyProposal{}, err
			}
		}
	}

	actor := "user"
	if origin == "llm_curator" {
		actor = "ai"
	}
	if err := kernel.SetVersionMetaTx(ctx, tx, actor, reason, "", "", ""); err != nil {
		return workspace.OntologyProposal{}, err
	}
	var snap governanceSnapshot
	switch action {
	case "reparent":
		relType := payload.RelationType
		if !workspace.ValidRelationType(relType) {
			relType = "belongs_to"
		}
		snap, err = execReparentTx(ctx, tx, owner, srcID, tgtID, relType, "auto_context", "ontology_curator")
	case "merge":
		snap, err = execCrossTypeMergeTx(ctx, tx, owner, srcID, tgtID)
	case "split_by_source":
		snap, err = execSplitBySourceTx(ctx, tx, owner, srcID, payload.SplitTargets)
	case "retype":
		snap, err = execRetypeTx(ctx, tx, owner, srcID, payload.NewType)
	case "hide":
		hidden := true
		if payload.Hidden != nil {
			hidden = *payload.Hidden
		}
		snap, err = execSetHiddenTx(ctx, tx, owner, srcID, hidden)
	default:
		return workspace.OntologyProposal{}, memory.ErrInvalid
	}
	if err != nil {
		return workspace.OntologyProposal{}, err
	}

	rawSnap, err := json.Marshal(snap)
	if err != nil {
		return workspace.OntologyProposal{}, err
	}
	if _, err := tx.Exec(ctx, `
UPDATE entity_curation_proposals
SET state = 'applied', snapshot = $3::jsonb, applied_at = clock_timestamp(), updated_at = now()
WHERE owner_id = $1 AND id = $2::uuid`, owner, proposalID, rawSnap); err != nil {
		return workspace.OntologyProposal{}, err
	}
	// Record in canonical action_log for complete observability.
	if err := ensureOwnerTx(ctx, tx, owner); err != nil {
		return workspace.OntologyProposal{}, err
	}
	changes := kernel.JSON([]map[string]any{{"table": "entity_curation_proposals", "id": proposalID, "action": action, "source": srcID, "target": tgtID}})
	if _, err := tx.Exec(ctx, `INSERT INTO action_log (owner_id, id, source, summary, changes) VALUES ($1, $2, 'command', $3, $4)`,
		owner, string(memory.NewID()), workspace.OntologyActionSummary(action), changes); err != nil {
		return workspace.OntologyProposal{}, err
	}

	return readSingleProposalTx(ctx, tx, owner, proposalID)
}

func readSingleProposalTx(ctx context.Context, tx pgx.Tx, owner, proposalID string) (workspace.OntologyProposal, error) {
	var p workspace.OntologyProposal
	var rawPayload []byte
	var createdAt time.Time
	var appliedAt, undoneAt *time.Time
	err := tx.QueryRow(ctx, `
SELECT p.id::text, p.action, p.source_entity_id::text, coalesce(p.target_entity_id::text, ''),
  p.payload, p.reason, p.confidence, p.origin, p.state, p.created_at, p.applied_at, p.undone_at,
  coalesce(sev.name, ''), coalesce(sev.entity_type, ''),
  coalesce(tev.name, ''), coalesce(tev.entity_type, '')
FROM entity_curation_proposals p
LEFT JOIN owner_memory_records sr ON (sr.owner_id, sr.id) = (p.owner_id, p.source_entity_id)
LEFT JOIN entity_versions sev ON (sev.owner_id, sev.entity_id, sev.version) = (sr.owner_id, sr.id, sr.version)
LEFT JOIN owner_memory_records tr ON (tr.owner_id, tr.id) = (p.owner_id, p.target_entity_id)
LEFT JOIN entity_versions tev ON (tev.owner_id, tev.entity_id, tev.version) = (tr.owner_id, tr.id, tr.version)
WHERE p.owner_id = $1 AND p.id = $2::uuid`, owner, proposalID).Scan(
		&p.ID, &p.Action, &p.SourceEntityID, &p.TargetEntityID,
		&rawPayload, &p.Reason, &p.Confidence, &p.Origin, &p.State, &createdAt, &appliedAt, &undoneAt,
		&p.SourceName, &p.SourceKind, &p.TargetName, &p.TargetKind,
	)
	if err != nil {
		return p, err
	}
	_ = json.Unmarshal(rawPayload, &p.Payload)
	p.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	if appliedAt != nil {
		p.AppliedAt = appliedAt.UTC().Format(time.RFC3339)
	}
	if undoneAt != nil {
		p.UndoneAt = undoneAt.UTC().Format(time.RFC3339)
	}
	return p, nil
}

func (s *State) ReparentEntity(ctx context.Context, scope memory.Scope, entityID string, req workspace.EntityReparentRequest) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	if !memory.ID(entityID).Valid() {
		return memory.ErrInvalid
	}
	if req.ParentEntityID != "" && !memory.ID(req.ParentEntityID).Valid() {
		return memory.ErrInvalid
	}
	relType := req.RelationType
	if relType == "" {
		relType = "belongs_to"
	}
	if !workspace.ValidRelationType(relType) {
		return memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		_, err := execReparentTx(ctx, tx, owner, entityID, req.ParentEntityID, relType, "manual", req.Note)
		return err
	})
}

func (s *State) MergeEntityGovernance(ctx context.Context, scope memory.Scope, sourceEntityID string, req workspace.EntityMergeRequest) (workspace.OntologyProposal, error) {
	var out workspace.OntologyProposal
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(sourceEntityID).Valid() || !memory.ID(req.TargetEntityID).Valid() || sourceEntityID == req.TargetEntityID {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		snap, err := execCrossTypeMergeTx(ctx, tx, owner, sourceEntityID, req.TargetEntityID)
		if err != nil {
			return err
		}
		rawSnap, _ := json.Marshal(snap)
		pid := string(memory.NewID())
		reason := req.Reason
		if reason == "" {
			reason = workspace.OntologyManualMergeReason()
		}
		dedupe := fmt.Sprintf("manual_merge:%s->%s:%s", sourceEntityID, req.TargetEntityID, pid[:8])
		if _, err := tx.Exec(ctx, `
INSERT INTO entity_curation_proposals
  (owner_id, id, dedupe_key, action, source_entity_id, target_entity_id, payload, reason, confidence, origin, state, snapshot, applied_at)
VALUES ($1, $2::uuid, $3, 'merge', $4::uuid, $5::uuid, '{}'::jsonb, $6, 1.0, 'manual', 'applied', $7::jsonb, now())`,
			owner, pid, dedupe, sourceEntityID, req.TargetEntityID, reason, rawSnap); err != nil {
			return err
		}
		out, err = readSingleProposalTx(ctx, tx, owner, pid)
		return err
	})
	return out, err
}

func (s *State) RetypeEntity(ctx context.Context, scope memory.Scope, entityID string, req workspace.EntityRetypeRequest) (workspace.OntologyProposal, error) {
	var out workspace.OntologyProposal
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	var unchanged bool
	if !memory.ID(entityID).Valid() || !workspace.ValidEntityKind(req.EntityType) {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		if err := kernel.SetVersionMetaTx(ctx, tx, "user", workspace.OntologyManualRetypeReason(req.EntityType), "", "", ""); err != nil {
			return err
		}
		if req.BaseVersion != 0 || req.ExpectedEntityType != "" {
			meta := versioning.VersionMeta{Actor: "user", Reason: workspace.OntologyManualRetypeReason(req.EntityType)}
			resolvedText, write, err := versionstore.MergeRecordTx(ctx, tx, scope, versioning.Entity, entityID, req.BaseVersion, 0, req.ExpectedEntityType, req.EntityType, meta)
			if err != nil {
				return err
			}
			if !write {
				if resolvedText == req.EntityType {
					// Convergent concurrent edit: live entity already has the requested type.
					return nil
				}
				unchanged = true
				_, err = tx.Exec(ctx, "UPDATE workspace_owners SET revision=revision+1 WHERE owner_id=$1", owner)
				return err
			}
		}
		snap, err := execRetypeTx(ctx, tx, owner, entityID, req.EntityType)
		if err != nil {
			return err
		}
		rawSnap, _ := json.Marshal(snap)
		rawPayload, _ := json.Marshal(workspace.OntologyProposalPayload{NewType: req.EntityType})
		pid := string(memory.NewID())
		dedupe := fmt.Sprintf("manual_retype:%s->%s:%s", entityID, req.EntityType, pid[:8])
		if _, err := tx.Exec(ctx, `
INSERT INTO entity_curation_proposals
  (owner_id, id, dedupe_key, action, source_entity_id, payload, reason, confidence, origin, state, snapshot, applied_at)
VALUES ($1, $2::uuid, $3, 'retype', $4::uuid, $5::jsonb, $6, 1.0, 'manual', 'applied', $7::jsonb, now())`,
			owner, pid, dedupe, entityID, rawPayload, workspace.OntologyManualRetypeReason(req.EntityType), rawSnap); err != nil {
			return err
		}
		out, err = readSingleProposalTx(ctx, tx, owner, pid)
		return err
	})
	// Commit the candidate before reporting the concurrent edit to the caller.
	if unchanged && err == nil {
		return out, memory.ErrConflict
	}
	return out, err
}

func (s *State) SetEntityVisibility(ctx context.Context, scope memory.Scope, entityID string, hidden bool) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	if !memory.ID(entityID).Valid() {
		return memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		if err := kernel.SetVersionMetaTx(ctx, tx, "user", "entity_visibility", "", "", ""); err != nil {
			return err
		}
		_, err := execSetHiddenTx(ctx, tx, owner, entityID, hidden)
		return err
	})
}

func (s *State) SplitEntityBySource(ctx context.Context, scope memory.Scope, entityID string) (workspace.OntologyProposal, error) {
	var out workspace.OntologyProposal
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(entityID).Valid() {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		graph, err := loadOntologySnapshotTx(ctx, tx, owner)
		if err != nil {
			return err
		}
		plan, err := graph.PlanSplit(entityID)
		if err != nil {
			return err
		}
		if err := kernel.SetVersionMetaTx(ctx, tx, "user", workspace.OntologyManualSplitReason(), "", "", ""); err != nil {
			return err
		}
		snap, err := execSplitBySourceTx(ctx, tx, owner, entityID, plan.SplitTargets)
		if err != nil {
			return err
		}
		rawSnap, _ := json.Marshal(snap)
		rawPayload, _ := json.Marshal(plan)
		pid := string(memory.NewID())
		dedupe := fmt.Sprintf("manual_split:%s:%s", entityID, pid[:8])
		if _, err := tx.Exec(ctx, `
INSERT INTO entity_curation_proposals
  (owner_id, id, dedupe_key, action, source_entity_id, payload, reason, confidence, origin, state, snapshot, applied_at)
VALUES ($1, $2::uuid, $3, 'split_by_source', $4::uuid, $5::jsonb, $6, 1.0, 'manual', 'applied', $7::jsonb, now())`,
			owner, pid, dedupe, entityID, rawPayload, workspace.OntologyManualSplitReason(), rawSnap); err != nil {
			return err
		}
		out, err = readSingleProposalTx(ctx, tx, owner, pid)
		return err
	})
	return out, err
}
