package statestore

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/ontology"
)

var _ workspace.OntologyManager = (*State)(nil)

// AuditOntology runs a deterministic 0-LLM structural health audit over the owner's
// knowledge graph, persists any newly discovered proposals into entity_curation_proposals
// (deduplicated so dismissed/applied items never reappear), and returns health metrics
// plus pending & applied governance proposals.
func (s *State) AuditOntology(ctx context.Context, scope memory.Scope, refresh bool) (workspace.OntologyAuditReport, error) {
	out := workspace.OntologyAuditReport{
		Pending: []workspace.OntologyProposal{},
		Applied: []workspace.OntologyProposal{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	owner := string(scope.OwnerID)

	// Fast read-only path when !refresh and proposals already exist: avoids blocking workspace writes with OwnerLock!
	if !refresh {
		var existingProposalCount int
		if qerr := s.Pool.QueryRow(ctx, `SELECT count(*) FROM entity_curation_proposals WHERE owner_id = $1`, owner).Scan(&existingProposalCount); qerr == nil && existingProposalCount > 0 {
			return s.ReadOntologyReport(ctx, scope)
		}
	}

	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}

		// Always compute fresh live metrics and (when refresh or empty) discover new proposals.
		graph, err := loadOntologySnapshotTx(ctx, tx, owner)
		if err != nil {
			return err
		}

		var existingProposalCount int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM entity_curation_proposals WHERE owner_id = $1`, owner).Scan(&existingProposalCount); err != nil {
			return err
		}

		// Clean up stale pending proposals whose source/target entity no longer has active claims or was merged.
		if _, err := tx.Exec(ctx, `
DELETE FROM entity_curation_proposals p
WHERE p.owner_id = $1 AND p.state = 'pending'
  AND (
    EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = p.owner_id AND m.merged_id = p.source_entity_id AND m.undone_at IS NULL)
    OR (p.target_entity_id IS NOT NULL AND EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = p.owner_id AND m.merged_id = p.target_entity_id AND m.undone_at IS NULL))
  )`, owner); err != nil {
			return err
		}

		// Also re-generate pending auto_audit proposals cleanly on explicit refresh so improved heuristics replace stale pending ones.
		if refresh {
			if _, err := tx.Exec(ctx, `DELETE FROM entity_curation_proposals WHERE owner_id = $1 AND state = 'pending' AND origin = 'auto_audit'`, owner); err != nil {
				return err
			}
		}

		metrics, proposals := graph.Audit(refresh || existingProposalCount == 0)
		for _, p := range proposals {
			if err := storeProposalTx(ctx, tx, owner, p); err != nil {
				return err
			}
		}
		out.Metrics = metrics

		// Load pending & recent applied proposals with hydrated live names/counts.
		pending, applied, dismissed, err := loadProposalsTx(ctx, tx, owner, graph)
		if err != nil {
			return err
		}
		out.Pending = pending
		out.Applied = applied
		out.Dismissed = dismissed
		return nil
	})
	return out, err
}

// ReadOntologyReport never seeds or refreshes proposals, even on a new workspace.
func (s *State) ReadOntologyReport(ctx context.Context, scope memory.Scope) (workspace.OntologyAuditReport, error) {
	var out workspace.OntologyAuditReport
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		graph, err := loadOntologySnapshotTx(ctx, tx, owner)
		if err != nil {
			return err
		}
		out.Metrics, _ = graph.Audit(false)
		pending, applied, dismissed, err := loadProposalsTx(ctx, tx, owner, graph)
		if err != nil {
			return err
		}
		out.Pending = pending
		out.Applied = applied
		out.Dismissed = dismissed
		return nil
	})
	return out, err
}

func storeProposalTx(ctx context.Context, tx pgx.Tx, owner string, p ontology.Candidate) error {
	raw, err := json.Marshal(p.Payload)
	if err != nil {
		return err
	}
	var tgtArg any
	if p.TargetEntityID != "" {
		tgtArg = p.TargetEntityID
	}
	_, err = tx.Exec(ctx, `
INSERT INTO entity_curation_proposals
  (owner_id, id, dedupe_key, action, source_entity_id, target_entity_id, payload, reason, confidence, origin, state)
VALUES ($1, $2, $3, $4, $5::uuid, $6::uuid, $7::jsonb, $8, $9, 'auto_audit', 'pending')
ON CONFLICT (owner_id, dedupe_key) DO NOTHING`,
		owner, string(memory.NewID()), p.Key, p.Action, p.SourceEntityID, tgtArg, raw, p.Reason, p.Confidence)
	return err
}

var _ workspace.OntologyDigestStore = (*State)(nil)

func (s *State) ReadOntologyDigest(ctx context.Context, scope memory.Scope, maxEntities int) (workspace.OntologyDigest, error) {
	out := workspace.OntologyDigest{Entities: []workspace.OntologyDigestEntity{}}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	owner := string(scope.OwnerID)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		graph, err := loadOntologySnapshotTx(ctx, tx, owner)
		if err != nil {
			return err
		}

		out = graph.Digest(maxEntities)
		return nil
	})
	return out, err
}

func (s *State) ReadUnknownOntologyDigest(ctx context.Context, scope memory.Scope, limit int) (workspace.OntologyDigest, error) {
	var out workspace.OntologyDigest
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		graph, err := loadOntologySnapshotTx(ctx, tx, string(scope.OwnerID))
		if err != nil {
			return err
		}
		out = graph.UnknownDigest(limit)
		rows, err := tx.Query(ctx, `SELECT dedupe_key FROM entity_curation_proposals
 WHERE owner_id=$1 AND action IN ('retype','merge') AND state IN ('dismissed','undone')`, string(scope.OwnerID))
		if err != nil {
			return err
		}
		out.ClosedProposalKeys, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return out, err
}

func (s *State) SaveLLMOntologyProposals(ctx context.Context, scope memory.Scope, items []workspace.OntologyLLMProposalInput) (int, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return 0, err
	}
	if len(items) == 0 {
		return 0, nil
	}
	owner := string(scope.OwnerID)
	added := 0
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		for _, it := range items {
			if !memory.ID(it.SourceEntityID).Valid() {
				continue
			}
			if it.TargetEntityID != "" && !memory.ID(it.TargetEntityID).Valid() {
				continue
			}
			var srcExists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM entities WHERE owner_id = $1 AND id = $2::uuid)`, owner, it.SourceEntityID).Scan(&srcExists); err != nil || !srcExists {
				continue
			}
			if it.TargetEntityID != "" {
				var tgtExists bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM entities WHERE owner_id = $1 AND id = $2::uuid)`, owner, it.TargetEntityID).Scan(&tgtExists); err != nil || !tgtExists {
					continue
				}
			}
			proposal, valid := ontology.ModelCandidate(it)
			if !valid {
				continue
			}
			var tgtArg any
			if proposal.TargetEntityID != "" {
				tgtArg = proposal.TargetEntityID
			}
			rawPayload, err := json.Marshal(proposal.Payload)
			if err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `
INSERT INTO entity_curation_proposals
  (owner_id, id, dedupe_key, action, source_entity_id, target_entity_id, payload, reason, confidence, origin, state)
VALUES ($1, $2, $3, $4, $5::uuid, $6::uuid, $7::jsonb, $8, $9, coalesce(nullif($10,''),'llm_curator'), 'pending')
ON CONFLICT (owner_id, dedupe_key) DO NOTHING`,
				owner, string(memory.NewID()), proposal.Key, it.Action, it.SourceEntityID, tgtArg, rawPayload, it.Reason, it.Confidence, it.Origin)
			if err != nil {
				return err
			}
			if tag.RowsAffected() > 0 {
				added++
			}
		}
		return nil
	})
	return added, err
}

func loadOntologySnapshotTx(ctx context.Context, tx pgx.Tx, owner string) (*ontology.Snapshot, error) {
	graph := ontology.NewSnapshot()
	eRows, err := tx.Query(ctx, `
SELECT er.id::text, er.version, ev.entity_type, ev.name,
  (coalesce(ev.disambiguation->>'work_item_id', '') <> '') AS has_work_item,
  (coalesce(ev.disambiguation->>'hidden_in_graph', 'false') = 'true') AS hidden,
  ARRAY(SELECT a.alias FROM aliases a
        WHERE (a.owner_id,a.entity_id,a.entity_version)=(er.owner_id,er.id,er.version)),
  ARRAY(SELECT s.selector_value FROM entity_selectors s
        WHERE (s.owner_id,s.entity_id)=(er.owner_id,er.id) AND ev.entity_type='unknown'
          AND s.selector_kind IN ('email_address','email_domain','url_host'))
FROM owner_memory_records er
JOIN record_versions erver ON (erver.owner_id,erver.record_id,erver.version)=(er.owner_id,er.id,er.version) AND erver.state='active'
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE er.owner_id = $1 AND er.kind = 'entity' AND er.state = 'active'
  AND ev.entity_type IN ('area', 'project', 'person', 'place', 'topic', 'organization', 'unknown')
  AND NOT EXISTS (
    SELECT 1 FROM owner_vault_refs v
    WHERE v.owner_id = er.owner_id AND v.id = er.id
  )
  AND NOT EXISTS (
    SELECT 1 FROM entity_merges m
    WHERE m.owner_id = er.owner_id AND m.merged_id = er.id AND m.undone_at IS NULL
  )`, owner)
	if err != nil {
		return nil, err
	}
	for eRows.Next() {
		var e ontology.Entity
		var version int
		if err := eRows.Scan(&e.ID, &version, &e.Kind, &e.Name, &e.HasWorkItem, &e.Hidden, &e.Aliases, &e.Selectors); err != nil {
			eRows.Close()
			return nil, err
		}
		graph.AddEntity(e)
	}
	if err := eRows.Err(); err != nil {
		eRows.Close()
		return nil, err
	}
	eRows.Close()

	// Load existing active belongs_to / part_of parent links.
	rRows, err := tx.Query(ctx, `
SELECT from_entity_id::text, to_entity_id::text
FROM entity_relations
WHERE owner_id = $1 AND undone_at IS NULL AND relation_type IN ('belongs_to', 'part_of')`, owner)
	if err != nil {
		return nil, err
	}
	for rRows.Next() {
		var fromID, toID string
		if err := rRows.Scan(&fromID, &toID); err != nil {
			rRows.Close()
			return nil, err
		}
		graph.AddParent(fromID, toID)
	}
	if err := rRows.Err(); err != nil {
		rRows.Close()
		return nil, err
	}
	rRows.Close()

	// Load active claims + entity memberships + conversation_key + source title in one materialized pass.
	cRows, err := tx.Query(ctx, `
WITH current_claims AS MATERIALIZED (
  SELECT r.id AS claim_id, r.version AS claim_version, c.subject_id, coalesce(c.value #>> '{}', '') AS text
  FROM owner_memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
    AND NOT EXISTS (
      SELECT 1 FROM owner_vault_refs v
      WHERE v.owner_id = r.owner_id AND v.id = r.id
    )
),
claim_src AS MATERIALIZED (
  SELECT DISTINCT ON (c.claim_id) c.claim_id,
    coalesce(sc.conversation_key, '') AS conv_key,
    coalesce(sv.title, '') AS src_title
  FROM current_claims c
  JOIN evidence e ON (e.owner_id, e.target_id, e.target_version) = ($1, c.claim_id, c.claim_version)
  LEFT JOIN source_contexts sc ON (sc.owner_id, sc.source_id, sc.source_version) = ($1, e.source_id, e.source_version)
  LEFT JOIN source_versions sv ON (sv.owner_id, sv.source_id, sv.version) = ($1, e.source_id, e.source_version)
  ORDER BY c.claim_id, (coalesce(sc.conversation_key, '') = ''), e.id
),
links AS (
  SELECT c.claim_id, c.claim_version, c.text, cm.entity_id, cm.role
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version)
  UNION
  SELECT c.claim_id, c.claim_version, c.text, c.subject_id AS entity_id, '' AS role
  FROM current_claims c
  WHERE c.subject_id IS NOT NULL
)
SELECT l.claim_id::text, l.claim_version, l.text, l.entity_id::text,
  coalesce(cs.conv_key, ''), coalesce(cs.src_title, ''), l.role
FROM links l
LEFT JOIN claim_src cs ON cs.claim_id = l.claim_id`, owner)
	if err != nil {
		return nil, err
	}

	for cRows.Next() {
		var cid, text, eid, convKey, srcTitle, role string
		var cver int
		if err := cRows.Scan(&cid, &cver, &text, &eid, &convKey, &srcTitle, &role); err != nil {
			cRows.Close()
			return nil, err
		}
		graph.LinkClaim(cid, text, eid, convKey, srcTitle, role)
	}
	if err := cRows.Err(); err != nil {
		cRows.Close()
		return nil, err
	}
	cRows.Close()

	return graph, nil
}

func loadProposalsTx(ctx context.Context, tx pgx.Tx, owner string, graph *ontology.Snapshot) ([]workspace.OntologyProposal, []workspace.OntologyProposal, int, error) {
	rows, err := tx.Query(ctx, `
SELECT p.id::text, p.action, p.source_entity_id::text, coalesce(p.target_entity_id::text, ''),
  p.payload, p.reason, p.confidence, p.origin, p.state, p.created_at, p.applied_at, p.undone_at,
  coalesce(sev.name, ''), coalesce(sev.entity_type, ''),
  coalesce(tev.name, ''), coalesce(tev.entity_type, '')
FROM (
 SELECT * FROM entity_curation_proposals WHERE owner_id=$1 AND state='pending'
 UNION ALL
 (SELECT * FROM entity_curation_proposals WHERE owner_id=$1 AND state='applied'
  ORDER BY applied_at DESC LIMIT 1024)
) p
LEFT JOIN owner_memory_records sr ON (sr.owner_id, sr.id) = (p.owner_id, p.source_entity_id)
LEFT JOIN entity_versions sev ON (sev.owner_id, sev.entity_id, sev.version) = (sr.owner_id, sr.id, sr.version)
LEFT JOIN owner_memory_records tr ON (tr.owner_id, tr.id) = (p.owner_id, p.target_entity_id)
LEFT JOIN entity_versions tev ON (tev.owner_id, tev.entity_id, tev.version) = (tr.owner_id, tr.id, tr.version)
ORDER BY
  CASE p.state WHEN 'pending' THEN 0 ELSE 1 END,
  CASE WHEN p.state='applied' THEN p.applied_at END DESC,
  CASE p.action WHEN 'retype' THEN 0 WHEN 'split_by_source' THEN 1 WHEN 'merge' THEN 2 WHEN 'reparent' THEN 3 ELSE 5 END,
  p.confidence DESC,
  p.created_at DESC`, owner)
	if err != nil {
		return nil, nil, 0, err
	}
	defer rows.Close()

	pending := []workspace.OntologyProposal{}
	applied := []workspace.OntologyProposal{}
	for rows.Next() {
		var p workspace.OntologyProposal
		var rawPayload []byte
		var createdAt time.Time
		var appliedAt, undoneAt *time.Time
		if err := rows.Scan(
			&p.ID, &p.Action, &p.SourceEntityID, &p.TargetEntityID,
			&rawPayload, &p.Reason, &p.Confidence, &p.Origin, &p.State, &createdAt, &appliedAt, &undoneAt,
			&p.SourceName, &p.SourceKind, &p.TargetName, &p.TargetKind,
		); err != nil {
			return nil, nil, 0, err
		}
		_ = json.Unmarshal(rawPayload, &p.Payload)
		p.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		if appliedAt != nil {
			p.AppliedAt = appliedAt.UTC().Format(time.RFC3339)
		}
		if undoneAt != nil {
			p.UndoneAt = undoneAt.UTC().Format(time.RFC3339)
		}

		p.SourceCount = graph.ClaimCount(p.SourceEntityID)
		p.TargetCount = graph.ClaimCount(p.TargetEntityID)
		switch p.State {
		case "pending":
			pending = append(pending, p)
		case "applied":
			applied = append(applied, p)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, 0, err
	}
	var dismissed int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM entity_curation_proposals WHERE owner_id = $1 AND state = 'dismissed'`, owner).Scan(&dismissed); err != nil {
		return nil, nil, 0, err
	}
	return pending, applied, dismissed, nil
}
