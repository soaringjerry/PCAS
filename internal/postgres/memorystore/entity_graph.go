package memorystore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
)

const (
	minEntityRelationConfidence = 0.5
	maxClaimsPerNeighborEntity  = 3
)

type entityAnchor struct {
	entityID      memory.ID
	originRef     memory.Ref
	originVisible bool
}

type discoveredEntity struct {
	ref           memory.Ref
	originRef     memory.Ref
	originVisible bool
	relID         memory.ID
	relType       string
	relVisible    bool
	relRecordedAt time.Time
}

// expandEntityRelationsTx bridges the Relational Knowledge Graph v2
// (entity_relations) into recall traversal:
//
//	seed claim/entity -> anchor entity -> entity_relations (1..Hops) ->
//	neighbor entity -> top active neighbor claims.
//
// Security and epistemic invariants:
//   - Owner-safe views only (owner_memory_records); system_self is never a bridge.
//   - Excludes undone_at IS NOT NULL, epistemic_tier='hypothesis',
//     relation_type='hypothesized_link', confidence < 0.5, and broad 'area' hubs.
//   - Respects bitemporal valid_from/valid_to and created_at <= KnownAt.
//   - Skips any intermediate entity present in blocked (vault in cloud mode).
//   - Visibility (public/work outside vault) affects only parents projection,
//     never which rows are visited, keeping TraceLinks=true/false identical.
func expandEntityRelationsTx(
	ctx context.Context,
	tx pgx.Tx,
	scope memory.Scope,
	seeds []memory.Ref,
	b memory.Budget,
	history bool,
	temporal memory.WorkingContext,
	parents map[memory.Ref]memory.Ref,
	blocked map[memory.ID]bool,
	seen map[memory.ID]bool,
	edges map[memory.ID]bool,
	relations []memory.Relation,
	added []memory.Ref,
) ([]memory.Relation, []memory.Ref, error) {
	if b.Hops <= 0 || len(relations) >= b.Edges || len(seeds) == 0 {
		return relations, added, nil
	}
	gw := memory.GatewayFrom(ctx)
	anchors, err := resolveSeedEntitiesTx(ctx, tx, scope, seeds, parents != nil, blocked, gw)
	if err != nil || len(anchors) == 0 {
		return relations, added, err
	}

	visitedEntities := make(map[memory.ID]entityAnchor, len(anchors))
	frontier := make([]string, 0, len(anchors))
	for _, a := range anchors {
		if _, dup := visitedEntities[a.entityID]; dup {
			continue
		}
		visitedEntities[a.entityID] = a
		frontier = append(frontier, string(a.entityID))
	}

	discovered := make([]discoveredEntity, 0, min(b.Edges, 16))
	discoveredByEntity := make(map[memory.ID]discoveredEntity)
	edgeBudget := b.Edges - len(relations)

	visibleExpr := "false"
	if parents != nil {
		visibleExpr = `a.privacy_drawer IN ('public','work') AND z.privacy_drawer IN ('public','work')
			AND (NOT owner_has_vault_records(er.owner_id) OR NOT EXISTS (
				SELECT 1 FROM owner_vault_refs v WHERE v.owner_id=er.owner_id AND v.id IN (er.from_entity_id,er.to_entity_id)))`
	}

	allowEntities := scope.IsOwner || scope.Team
	for hop := 0; hop < b.Hops && len(frontier) > 0 && len(discovered) < edgeBudget; hop++ {
		rows, err := tx.Query(ctx, `SELECT er.id::text,er.from_entity_id::text,a.version,er.to_entity_id::text,z.version,er.relation_type,er.updated_at,`+visibleExpr+`
		FROM entity_relations er
		JOIN owner_memory_records a ON (a.owner_id,a.id)=(er.owner_id,er.from_entity_id)
		JOIN entity_versions av ON (av.owner_id,av.entity_id,av.version)=(a.owner_id,a.id,a.version)
		JOIN owner_memory_records z ON (z.owner_id,z.id)=(er.owner_id,er.to_entity_id)
		JOIN entity_versions zv ON (zv.owner_id,zv.entity_id,zv.version)=(z.owner_id,z.id,z.version)
		WHERE er.owner_id=$1
		  AND er.undone_at IS NULL
		  AND er.epistemic_tier IN ('fact','selector','inferred')
		  AND er.relation_type <> 'hypothesized_link'
		  AND er.confidence >= $6
		  AND a.state='active' AND z.state='active'
		  AND av.entity_type <> 'area' AND zv.entity_type <> 'area'
		  AND er.created_at <= coalesce($8,now())
		  AND (er.valid_from IS NULL OR er.valid_from <= coalesce($7,now()))
		  AND (er.valid_to IS NULL OR er.valid_to > coalesce($7,now()))
		  AND (er.from_entity_id = ANY($2::uuid[]) OR er.to_entity_id = ANY($2::uuid[]))
		  AND ($3 OR (SELECT count(*) FROM record_grants g WHERE g.owner_id=er.owner_id AND g.principal_id=$4 AND g.record_id IN (er.from_entity_id,er.to_entity_id)) = 2)
		ORDER BY CASE er.epistemic_tier WHEN 'fact' THEN 0 WHEN 'selector' THEN 1 ELSE 2 END,
		         er.confidence DESC, er.updated_at DESC, er.id ASC
		LIMIT $5`,
			string(scope.OwnerID), frontier, allowEntities, scope.PrincipalID,
			edgeBudget-len(discovered), minEntityRelationConfidence, temporal.ValidAt, temporal.KnownAt)
		if err != nil {
			return relations, added, err
		}
		nextFrontier := make([]string, 0)
		for rows.Next() {
			var relID, fromID, toID memory.ID
			var fromVer, toVer int
			var relType string
			var updatedAt time.Time
			var edgeVis bool
			if err := rows.Scan(&relID, &fromID, &fromVer, &toID, &toVer, &relType, &updatedAt, &edgeVis); err != nil {
				rows.Close()
				return relations, added, err
			}
			if blocked[fromID] || blocked[toID] {
				continue
			}
			fromAnchor, hasFrom := visitedEntities[fromID]
			toAnchor, hasTo := visitedEntities[toID]
			if hasFrom == hasTo {
				continue
			}
			var srcAnchor entityAnchor
			var dstRef memory.Ref
			if hasFrom {
				srcAnchor = fromAnchor
				dstRef = memory.Ref{Kind: memory.EntityKind, ID: toID, Version: toVer}
			} else {
				srcAnchor = toAnchor
				dstRef = memory.Ref{Kind: memory.EntityKind, ID: fromID, Version: fromVer}
			}
			if !gw.CanExpand(dstRef) {
				continue
			}
			if _, exists := discoveredByEntity[dstRef.ID]; exists {
				continue
			}
			item := discoveredEntity{
				ref:           dstRef,
				originRef:     srcAnchor.originRef,
				originVisible: srcAnchor.originVisible && edgeVis,
				relID:         relID,
				relType:       relType,
				relVisible:    edgeVis,
				relRecordedAt: updatedAt,
			}
			discovered = append(discovered, item)
			discoveredByEntity[dstRef.ID] = item
			visitedEntities[dstRef.ID] = entityAnchor{
				entityID:      dstRef.ID,
				originRef:     srcAnchor.originRef,
				originVisible: item.originVisible,
			}
			nextFrontier = append(nextFrontier, string(dstRef.ID))
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return relations, added, err
		}
		rows.Close()
		frontier = nextFrontier
	}

	if len(discovered) == 0 {
		return relations, added, nil
	}

	return resolveNeighborClaimsTx(ctx, tx, scope, discovered, discoveredByEntity, b, history, temporal, parents, seen, edges, gw, relations, added)
}

func resolveSeedEntitiesTx(
	ctx context.Context,
	tx pgx.Tx,
	scope memory.Scope,
	seeds []memory.Ref,
	trackVisible bool,
	blocked map[memory.ID]bool,
	gw *memory.ContextGateway,
) ([]entityAnchor, error) {
	claimIDs := make([]string, 0, len(seeds))
	claimRefByID := make(map[memory.ID]memory.Ref)
	claimOrder := make(map[memory.ID]int)
	entitySeeds := make([]string, 0)
	entityRefByID := make(map[memory.ID]memory.Ref)
	for i, ref := range seeds {
		if !gw.CanExpand(ref) || blocked[ref.ID] {
			continue
		}
		switch ref.Kind {
		case memory.ClaimKind:
			if _, ok := claimRefByID[ref.ID]; !ok {
				claimIDs = append(claimIDs, string(ref.ID))
				claimRefByID[ref.ID] = ref
				claimOrder[ref.ID] = i
			}
		case memory.EntityKind:
			if _, ok := entityRefByID[ref.ID]; !ok {
				entitySeeds = append(entitySeeds, string(ref.ID))
				entityRefByID[ref.ID] = ref
			}
		}
	}

	allowEntities := scope.IsOwner || scope.Team
	anchors := make([]entityAnchor, 0, len(entitySeeds)+len(claimIDs))
	if len(entitySeeds) > 0 {
		visExpr := "false"
		if trackVisible {
			visExpr = `r.privacy_drawer IN ('public','work') AND (NOT owner_has_vault_records(r.owner_id) OR NOT EXISTS (SELECT 1 FROM owner_vault_refs v WHERE v.owner_id=r.owner_id AND v.id=r.id))`
		}
		rows, err := tx.Query(ctx, `SELECT r.id::text,`+visExpr+`
		FROM owner_memory_records r
		JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(r.owner_id,r.id,r.version)
		WHERE r.owner_id=$1 AND r.id=ANY($2::uuid[]) AND r.kind='entity' AND r.state='active' AND ev.entity_type <> 'area'
		  AND ($3 OR EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=r.owner_id AND g.principal_id=$4 AND g.record_id=r.id))
		ORDER BY r.id`, string(scope.OwnerID), entitySeeds, allowEntities, scope.PrincipalID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var eid memory.ID
			var vis bool
			if err := rows.Scan(&eid, &vis); err != nil {
				rows.Close()
				return nil, err
			}
			if blocked[eid] {
				continue
			}
			anchors = append(anchors, entityAnchor{entityID: eid, originRef: entityRefByID[eid], originVisible: vis})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	if len(claimIDs) == 0 {
		return anchors, nil
	}

	visExpr := "false"
	if trackVisible {
		visExpr = `cm.privacy_drawer IN ('public','work') AND em.privacy_drawer IN ('public','work')
			AND (NOT owner_has_vault_records(cm.owner_id) OR NOT EXISTS (
				SELECT 1 FROM owner_vault_refs v WHERE v.owner_id=cm.owner_id AND v.id IN (cm.id,em.id)))`
	}
	rows, err := tx.Query(ctx, `WITH seed_links AS (
		SELECT cr.claim_id, cr.version AS claim_version, cr.subject_id AS entity_id, 0 AS prio
		FROM claim_revisions cr
		WHERE cr.owner_id=$1 AND cr.claim_id=ANY($2::uuid[]) AND cr.subject_id IS NOT NULL
		UNION ALL
		SELECT m.claim_id, m.claim_version, m.entity_id, 1 AS prio
		FROM claim_mentions m
		WHERE m.owner_id=$1 AND m.claim_id=ANY($2::uuid[])
	)
	SELECT DISTINCT ON (sl.claim_id, sl.claim_version, sl.entity_id) sl.claim_id::text, sl.claim_version, sl.entity_id::text, sl.prio, `+visExpr+`
	FROM seed_links sl
	JOIN owner_memory_records cm ON (cm.owner_id,cm.id)=($1, sl.claim_id) AND cm.state='active'
	JOIN owner_memory_records em ON (em.owner_id,em.id)=($1, sl.entity_id) AND em.kind='entity' AND em.state='active'
	JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(em.owner_id,em.id,em.version)
	WHERE ev.entity_type <> 'area'
	  AND ($3 OR EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=em.owner_id AND g.principal_id=$4 AND g.record_id=em.id))
	ORDER BY sl.claim_id, sl.claim_version, sl.entity_id, sl.prio ASC`, string(scope.OwnerID), claimIDs, allowEntities, scope.PrincipalID)
	if err != nil {
		return nil, err
	}
	type claimAnchorRow struct {
		anchor entityAnchor
		order  int
		prio   int
	}
	collected := make([]claimAnchorRow, 0)
	for rows.Next() {
		var cid, eid memory.ID
		var cver, prio int
		var vis bool
		if err := rows.Scan(&cid, &cver, &eid, &prio, &vis); err != nil {
			rows.Close()
			return nil, err
		}
		seedRef, ok := claimRefByID[cid]
		if !ok || seedRef.Version != cver || blocked[eid] {
			continue
		}
		if !gw.CanExpand(memory.Ref{Kind: memory.EntityKind, ID: eid, Version: 1}) {
			continue
		}
		collected = append(collected, claimAnchorRow{
			anchor: entityAnchor{entityID: eid, originRef: seedRef, originVisible: vis},
			order:  claimOrder[cid],
			prio:   prio,
		})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	// Preserve seed ranking order (subject links before mention links).
	for i := 1; i < len(collected); i++ {
		for j := i; j > 0 && (collected[j].order < collected[j-1].order || collected[j].order == collected[j-1].order && collected[j].prio < collected[j-1].prio); j-- {
			collected[j], collected[j-1] = collected[j-1], collected[j]
		}
	}
	for _, row := range collected {
		anchors = append(anchors, row.anchor)
	}
	return anchors, nil
}

func resolveNeighborClaimsTx(
	ctx context.Context,
	tx pgx.Tx,
	scope memory.Scope,
	discovered []discoveredEntity,
	discoveredByEntity map[memory.ID]discoveredEntity,
	b memory.Budget,
	history bool,
	temporal memory.WorkingContext,
	parents map[memory.Ref]memory.Ref,
	seen map[memory.ID]bool,
	edges map[memory.ID]bool,
	gw *memory.ContextGateway,
	relations []memory.Relation,
	added []memory.Ref,
) ([]memory.Relation, []memory.Ref, error) {
	neighborIDs := make([]string, 0, len(discovered))
	neighborRank := make(map[memory.ID]int, len(discovered))
	for i, d := range discovered {
		neighborIDs = append(neighborIDs, string(d.ref.ID))
		neighborRank[d.ref.ID] = i
	}

	visExpr := "false"
	if parents != nil {
		visExpr = `r.privacy_drawer IN ('public','work') AND (NOT owner_has_vault_records(r.owner_id) OR NOT EXISTS (SELECT 1 FROM owner_vault_refs v WHERE v.owner_id=r.owner_id AND v.id=r.id))`
	}

	remaining := b.Edges - len(relations)
	if remaining <= 0 {
		return relations, added, nil
	}

	rows, err := tx.Query(ctx, `WITH neighbor_links AS (
		SELECT cr.claim_id, cr.version AS claim_version, cr.subject_id AS entity_id, 1 AS is_subject
		FROM claim_revisions cr
		WHERE cr.owner_id=$1 AND cr.subject_id=ANY($2::uuid[])
		UNION ALL
		SELECT m.claim_id, m.claim_version, m.entity_id, 0 AS is_subject
		FROM claim_mentions m
		WHERE m.owner_id=$1 AND m.entity_id=ANY($2::uuid[])
	),
	dedup AS (
		SELECT nl.claim_id, nl.claim_version, nl.entity_id, max(nl.is_subject) AS is_subject
		FROM neighbor_links nl
		GROUP BY nl.claim_id, nl.claim_version, nl.entity_id
	),
	ranked AS (
		SELECT d.entity_id, r.id AS claim_id, d.claim_version, `+visExpr+` AS visible,
		       row_number() OVER (
		           PARTITION BY d.entity_id
		           ORDER BY d.is_subject DESC, cr.durable DESC, rv.recorded_at DESC, r.id ASC
		       ) AS rn
		FROM dedup d
		JOIN owner_memory_records r ON (r.owner_id,r.id)=($1, d.claim_id) AND r.kind='claim' AND r.state='active'
		JOIN claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id)
		JOIN claim_revisions cr ON (cr.owner_id,cr.claim_id,cr.version)=(r.owner_id,r.id,d.claim_version)
		JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,d.claim_version)
		WHERE rv.state='active'
		  AND ($5 OR cl.retired='')
		  AND rv.recorded_at <= coalesce($8,now())
		  AND (rv.valid_from IS NULL OR rv.valid_from <= coalesce($7,now()))
		  AND (rv.valid_to IS NULL OR rv.valid_to > coalesce($7,now()))
		  AND ($5 OR EXISTS(SELECT 1 FROM applicable_claim_versions($1,coalesce($7,now()),coalesce($8,now())) ac WHERE ac.claim_id=r.id AND ac.version=d.claim_version))
		  AND ($3 OR EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=r.owner_id AND g.principal_id=$4 AND g.record_id=r.id))
	)
	SELECT entity_id::text, claim_id::text, claim_version, visible
	FROM ranked
	WHERE rn <= $6
	ORDER BY entity_id, rn ASC`,
		string(scope.OwnerID), neighborIDs, scope.IsOwner, scope.PrincipalID,
		history, maxClaimsPerNeighborEntity, temporal.ValidAt, temporal.KnownAt)
	if err != nil {
		return relations, added, err
	}

	type neighborClaimRow struct {
		entityID memory.ID
		ref      memory.Ref
		visible  bool
		rank     int
	}
	candidates := make([]neighborClaimRow, 0)
	for rows.Next() {
		var eid, cid memory.ID
		var cver int
		var vis bool
		if err := rows.Scan(&eid, &cid, &cver, &vis); err != nil {
			rows.Close()
			return relations, added, err
		}
		ref := memory.Ref{Kind: memory.ClaimKind, ID: cid, Version: cver}
		if seen[ref.ID] || !gw.CanExpand(ref) {
			continue
		}
		candidates = append(candidates, neighborClaimRow{
			entityID: eid,
			ref:      ref,
			visible:  vis,
			rank:     neighborRank[eid],
		})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return relations, added, err
	}
	rows.Close()

	// Sort by the entity_relations discovery priority (tier, confidence, recency).
	for i := 1; i < len(candidates); i++ {
		for j := i; j > 0 && candidates[j].rank < candidates[j-1].rank; j-- {
			candidates[j], candidates[j-1] = candidates[j-1], candidates[j]
		}
	}

	for _, c := range candidates {
		if len(relations) >= b.Edges {
			break
		}
		if seen[c.ref.ID] {
			continue
		}
		hop := discoveredByEntity[c.entityID]
		seen[c.ref.ID] = true
		added = append(added, c.ref)
		if !edges[hop.relID] {
			edges[hop.relID] = true
		}
		rel := memory.Relation{
			From:     hop.originRef,
			To:       c.ref,
			Type:     hop.relType,
			Evidence: []memory.ID{},
		}
		rel.ID = hop.relID
		rel.Version = 1
		rel.Kind = memory.RelationKind
		rel.State = "active"
		rel.RecordedAt = hop.relRecordedAt
		relations = append(relations, rel)
		if parents != nil && hop.originVisible && c.visible && c.ref != hop.originRef {
			parents[c.ref] = hop.originRef
		}
	}
	return relations, added, nil
}
