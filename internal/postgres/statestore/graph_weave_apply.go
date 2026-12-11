package statestore

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

func applyWeaveTx(ctx context.Context, tx pgx.Tx, ownerStr string, cluster graphintel.WeaveClusterData, rels []graphintel.WovenRelation, curations []graphintel.WovenCuration, ruleVersion int) (relsSaved int, curSaved int, err error) {
	for _, r := range rels {
		cJSON, _ := json.Marshal(r.EvidenceClaimIDs)
		sJSON, _ := json.Marshal(r.EvidenceSourceIDs)
		if _, err = tx.Exec(ctx, `
INSERT INTO entity_relations (
  owner_id, from_entity_id, to_entity_id, relation_type, epistemic_tier, label,
  confidence, origin, evidence_note, valid_from, valid_to,
  evidence_claim_ids, evidence_source_ids, undone_at, updated_at
)
VALUES ($1, $2::uuid, $3::uuid, $4, 'fact', $5, $6, 'graph_weaver', 'graph_weaver_ai', $7, $8, $9::jsonb, $10::jsonb, NULL, now())
ON CONFLICT (owner_id, from_entity_id, to_entity_id, relation_type)
DO UPDATE SET
  epistemic_tier = CASE WHEN entity_relations.origin = 'manual' THEN entity_relations.epistemic_tier ELSE 'fact' END,
  label = CASE WHEN entity_relations.origin = 'manual' AND entity_relations.label <> '' THEN entity_relations.label ELSE EXCLUDED.label END,
  confidence = GREATEST(entity_relations.confidence, EXCLUDED.confidence),
  valid_from = coalesce(EXCLUDED.valid_from, entity_relations.valid_from),
  valid_to = coalesce(EXCLUDED.valid_to, entity_relations.valid_to),
  evidence_claim_ids = EXCLUDED.evidence_claim_ids,
  evidence_source_ids = EXCLUDED.evidence_source_ids,
  origin = CASE WHEN entity_relations.origin = 'manual' THEN 'manual' ELSE 'graph_weaver' END,
  updated_at = now()
WHERE entity_relations.undone_at IS NULL`,
			ownerStr, r.FromEntityID, r.ToEntityID, r.RelationType, r.Label,
			r.Confidence, r.ValidFrom, r.ValidTo, string(cJSON), string(sJSON)); err != nil {
			return relsSaved, curSaved, err
		}
		relsSaved++
	}

	for _, c := range curations {
		var dk string
		var targetArg any
		payloadMap := map[string]any{}
		switch c.Action {
		case "retype":
			dk = "llm:retype:" + c.SourceEntityID + "->" + c.NewType
			payloadMap["newType"] = c.NewType
		case "merge":
			dk = "llm:merge:" + c.SourceEntityID + "->" + c.TargetEntityID
			targetArg = c.TargetEntityID
		default:
			continue
		}
		pJSON, _ := json.Marshal(payloadMap)
		tag, execErr := tx.Exec(ctx, `
INSERT INTO entity_curation_proposals (
  owner_id, id, dedupe_key, action, source_entity_id, target_entity_id,
  payload, reason, confidence, origin, state
)
VALUES ($1, gen_random_uuid(), $2, $3, $4::uuid, $5::uuid, $6::jsonb, $7, $8, 'llm_curator', 'pending')
ON CONFLICT (owner_id, dedupe_key) DO NOTHING`,
			ownerStr, dk, c.Action, c.SourceEntityID, targetArg, string(pJSON), c.Reason, c.Confidence)
		if execErr != nil {
			return relsSaved, curSaved, execErr
		}
		if tag.RowsAffected() > 0 {
			curSaved++
		}
	}

	for _, eid := range cluster.EntityIDs {
		if _, err = tx.Exec(ctx, `
INSERT INTO graph_weaver_state (owner_id, entity_id, rule_version, input_hash, woven_at)
VALUES ($1, $2::uuid, $3, $4, now())
ON CONFLICT (owner_id, entity_id)
DO UPDATE SET rule_version = EXCLUDED.rule_version, input_hash = EXCLUDED.input_hash, woven_at = now()`,
			ownerStr, eid, ruleVersion, cluster.EntityHash[eid]); err != nil {
			return relsSaved, curSaved, err
		}
	}
	return relsSaved, curSaved, nil
}

// ApplyWeaveResult commits an interactive AI graph-weaving batch.
func (s *State) ApplyWeaveResult(ctx context.Context, owner memory.ID, cluster graphintel.WeaveClusterData, rels []graphintel.WovenRelation, curations []graphintel.WovenCuration, ruleVersion int) (graphintel.WeaveApplySummary, error) {
	var out graphintel.WeaveApplySummary
	out.EntitiesWoven = len(cluster.EntityIDs)
	err := kernel.BackgroundResultTx(ctx, s.Pool, owner, func(ctx context.Context, tx pgx.Tx) error {
		rs, cs, e := applyWeaveTx(ctx, tx, string(owner), cluster, rels, curations, ruleVersion)
		if e != nil {
			return e
		}
		out.RelationsSaved = rs
		out.CurationsSaved = cs
		return nil
	})
	if err != nil {
		return out, err
	}
	out.CoverageWoven, out.CoverageTotal, _ = s.WeaveCoverage(ctx, owner, ruleVersion)
	return out, nil
}

// ApplyWeaveJobResult commits a leased background memory.graph_weave job atomically.
func (s *State) ApplyWeaveJobResult(ctx context.Context, job worker.Job, cluster graphintel.WeaveClusterData, rels []graphintel.WovenRelation, curations []graphintel.WovenCuration, ruleVersion int) error {
	return kernel.BackgroundResultTx(ctx, s.Pool, job.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, job); err != nil {
			return err
		}
		if _, _, err := applyWeaveTx(ctx, tx, string(job.OwnerID), cluster, rels, curations, ruleVersion); err != nil {
			return err
		}
		return kernel.Acknowledge(ctx, tx, job)
	})
}

func (s *State) FinishEmptyWeaveJob(ctx context.Context, job worker.Job) error {
	return kernel.BackgroundResultTx(ctx, s.Pool, job.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, job); err != nil {
			return err
		}
		return kernel.Acknowledge(ctx, tx, job)
	})
}

func (s *State) DiscardWeaveJobResult(ctx context.Context, job worker.Job) error {
	return kernel.BackgroundResultTx(ctx, s.Pool, job.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, job); err != nil {
			return err
		}
		return kernel.DiscardPaidResult(ctx, tx, job)
	})
}

// WeaveCoverage returns how many active graph entities have been woven at >= ruleVersion.
func (s *State) WeaveCoverage(ctx context.Context, owner memory.ID, ruleVersion int) (woven int, total int, err error) {
	err = s.Pool.QueryRow(ctx, `
WITH active_ents AS (
  SELECT er.id
  FROM memory_records er
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
  WHERE er.owner_id = $1 AND er.kind = 'entity' AND er.state = 'active'
    AND ev.entity_type IN ('project','area','organization','person','place','topic')
    AND coalesce(ev.disambiguation->>'hidden_in_graph', 'false') <> 'true'
    AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = er.owner_id AND m.merged_id = er.id AND m.undone_at IS NULL)
    AND EXISTS (
      SELECT 1 FROM claim_mentions cm
      JOIN memory_records cr ON (cr.owner_id, cr.id, cr.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
      JOIN claims cl ON (cl.owner_id, cl.id) = (cr.owner_id, cr.id)
      WHERE cm.owner_id = er.owner_id AND cm.entity_id = er.id AND cr.state = 'active' AND cl.retired = ''
    )
)
SELECT
  (SELECT count(*) FROM active_ents ae JOIN graph_weaver_state ws ON ws.owner_id = $1 AND ws.entity_id = ae.id AND ws.rule_version >= $2),
  (SELECT count(*) FROM active_ents)`, string(owner), ruleVersion).Scan(&woven, &total)
	return woven, total, err
}
