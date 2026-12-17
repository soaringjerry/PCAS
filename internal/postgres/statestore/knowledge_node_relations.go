package statestore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

func loadKnowledgeNodeRelationsTx(ctx context.Context, tx pgx.Tx, owner string, out *workspace.KnowledgeNodeDossier) error {
	// 3b. Explicit parent, children, and hidden flag from entity_relations + disambiguation.
	if out.Node.EntityID != "" {
		var hiddenStr string
		_ = tx.QueryRow(ctx, `
SELECT coalesce(ev.disambiguation->>'hidden_in_graph', 'false')
FROM owner_memory_records er
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE er.owner_id = $1 AND er.id = $2::uuid AND er.state = 'active'`, owner, out.Node.EntityID).Scan(&hiddenStr)
		out.Hidden = hiddenStr == "true"

		var pID, pKind, pName string
		if err := tx.QueryRow(ctx, `
SELECT er.id::text, ev.entity_type, ev.name
FROM entity_relations rel
JOIN owner_memory_records er ON (er.owner_id, er.id) = (rel.owner_id, rel.to_entity_id) AND er.state = 'active'
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE rel.owner_id = $1 AND rel.from_entity_id = $2::uuid AND rel.undone_at IS NULL
  AND rel.relation_type IN ('belongs_to', 'part_of')
ORDER BY rel.updated_at DESC
LIMIT 1`, owner, out.Node.EntityID).Scan(&pID, &pKind, &pName); err == nil {
			pKey := "entity:" + pID
			if pKind == "place" {
				pKey = "place:" + pID
			}
			out.Parent = &workspace.KnowledgeRelationEdge{Key: pKey, Kind: pKind, Name: pName, SharedCount: 1}
		}

		cRows, err := tx.Query(ctx, `
SELECT er.id::text, ev.entity_type, ev.name
FROM entity_relations rel
JOIN owner_memory_records er ON (er.owner_id, er.id) = (rel.owner_id, rel.from_entity_id) AND er.state = 'active'
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE rel.owner_id = $1 AND rel.to_entity_id = $2::uuid AND rel.undone_at IS NULL
  AND rel.relation_type IN ('belongs_to', 'part_of')
ORDER BY ev.name
LIMIT 24`, owner, out.Node.EntityID)
		if err != nil {
			return err
		}
		for cRows.Next() {
			var cID, cKind, cName string
			if err := cRows.Scan(&cID, &cKind, &cName); err != nil {
				cRows.Close()
				return err
			}
			cKey := "entity:" + cID
			if cKind == "place" {
				cKey = "place:" + cID
			}
			out.Children = append(out.Children, workspace.KnowledgeRelationEdge{Key: cKey, Kind: cKind, Name: cName, SharedCount: 1})
		}
		if err := cRows.Err(); err != nil {
			cRows.Close()
			return err
		}
		cRows.Close()

		// 3c. Explicit directional property-graph relations & hard selectors attached to this entity.
		trRows, trErr := tx.Query(ctx, `
SELECT
  CASE WHEN rel.from_entity_id = $2::uuid THEN 'out' ELSE 'in' END AS dir,
  er.id::text, ev.entity_type, ev.name,
  rel.relation_type, rel.epistemic_tier, rel.label,
  rel.valid_from, rel.valid_to,
  jsonb_array_length(rel.evidence_claim_ids) + jsonb_array_length(rel.evidence_source_ids)
FROM entity_relations rel
JOIN owner_memory_records er ON (er.owner_id, er.id) = (
  rel.owner_id,
  CASE WHEN rel.from_entity_id = $2::uuid THEN rel.to_entity_id ELSE rel.from_entity_id END
) AND er.state = 'active'
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE rel.owner_id = $1
  AND (rel.from_entity_id = $2::uuid OR rel.to_entity_id = $2::uuid)
  AND rel.undone_at IS NULL
ORDER BY (rel.epistemic_tier = 'hypothesis') ASC, rel.confidence DESC, rel.updated_at DESC
LIMIT 32`, owner, out.Node.EntityID)
		if trErr != nil {
			return trErr
		}
		for trRows.Next() {
			var dir, eid, kind, name, relType, tier, label string
			var vf, vt *time.Time
			var evCnt int
			if err := trRows.Scan(&dir, &eid, &kind, &name, &relType, &tier, &label, &vf, &vt, &evCnt); err != nil {
				trRows.Close()
				return err
			}
			k := "entity:" + eid
			if kind == "place" {
				k = "place:" + eid
			}
			if label == "" {
				label = graphintel.DefaultPredicateLabel(relType)
			}
			re := workspace.KnowledgeRelationEdge{
				Key:           k,
				Kind:          kind,
				Name:          name,
				SharedCount:   max(1, evCnt),
				RelationType:  relType,
				EpistemicTier: tier,
				Label:         label,
				Direction:     dir,
				EvidenceCount: evCnt,
			}
			if vf != nil {
				re.ValidFrom = vf.UTC().Format("2006-01-02")
			}
			if vt != nil {
				re.ValidTo = vt.UTC().Format("2006-01-02")
			}
			out.TypedRelations = append(out.TypedRelations, re)
		}
		if err := trRows.Err(); err != nil {
			trRows.Close()
			return err
		}
		trRows.Close()

		selRows, selErr := tx.Query(ctx, `
SELECT selector_kind, selector_value
FROM entity_selectors
WHERE owner_id = $1 AND entity_id = $2::uuid
ORDER BY confidence DESC, selector_kind, selector_value
LIMIT 12`, owner, out.Node.EntityID)
		if selErr != nil {
			return selErr
		}
		for selRows.Next() {
			var sk, sv string
			if err := selRows.Scan(&sk, &sv); err != nil {
				selRows.Close()
				return err
			}
			out.Selectors = append(out.Selectors, workspace.KnowledgeSelectorBadge{Kind: sk, Value: sv})
		}
		if err := selRows.Err(); err != nil {
			selRows.Close()
			return err
		}
		selRows.Close()
	}

	return nil
}
