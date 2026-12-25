package statestore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func loadKnowledgeTreeEntitiesTx(
	ctx context.Context,
	tx pgx.Tx,
	owner string,
	aliasMap map[string][]string,
	out *workspace.KnowledgeTree,
) error {
	// 6. Places from claim_mentions (role='place') joined with entity_places geo metadata.
	plRows, err := tx.Query(ctx, `
SELECT er.id::text, coalesce(er.short_id, 0), ev.name, count(DISTINCT r.id), max(coalesce(rv.expressed_at, r.updated_at)),
  ep.geo_lat, ep.geo_lng, ep.geo_radius_m, coalesce(ep.address, '')
FROM claim_mentions cm
JOIN owner_memory_records r ON (r.owner_id, r.id, r.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
JOIN owner_memory_records er ON (er.owner_id, er.id) = (cm.owner_id, cm.entity_id)
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
LEFT JOIN entity_places ep ON (ep.owner_id, ep.entity_id) = (er.owner_id, er.id)
WHERE cm.owner_id = $1 AND cm.role = 'place' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = '' AND er.state = 'active'
  AND claim_source_is_current(r.owner_id, r.id, r.version, now())
GROUP BY er.id, er.short_id, ev.name, ep.geo_lat, ep.geo_lng, ep.geo_radius_m, ep.address
ORDER BY count(DISTINCT r.id) DESC, ev.name`, owner)
	if err != nil {
		return err
	}
	for plRows.Next() {
		var eid, name, addr string
		var shortID int64
		var cnt int
		var latest *time.Time
		var lat, lng *float64
		var rad *int
		if err := plRows.Scan(&eid, &shortID, &name, &cnt, &latest, &lat, &lng, &rad, &addr); err != nil {
			plRows.Close()
			return err
		}
		entry := workspace.KnowledgeTreeEntry{
			ShortID:   shortID,
			ShortCode: memory.FormatPointer(memory.EntityKind, shortID),
			Key:       "place:" + eid,
			Kind:      "place",
			Name:      name,
			Path:      "places/" + name + ".md",
			EntityID:  eid,
			Count:     cnt,
		}
		if latest != nil {
			entry.LatestAt = latest.UTC().Format(time.RFC3339)
		}
		if al := aliasMap[eid]; len(al) > 0 {
			entry.Aliases = al
		}
		if lat != nil || addr != "" {
			entry.Geo = &workspace.PlaceGeo{Lat: lat, Lng: lng, RadiusM: rad, Address: addr}
		}
		out.Places = append(out.Places, entry)
	}
	if err := plRows.Err(); err != nil {
		plRows.Close()
		return err
	}
	plRows.Close()

	// 6a. Organizations from claim_mentions / subject_id (first-class graph & repo entities).
	orgRows, err := tx.Query(ctx, `
WITH current_claims AS MATERIALIZED (
  SELECT r.id AS claim_id, r.version AS claim_version, c.subject_id, coalesce(rv.expressed_at, r.updated_at) AS ts
  FROM owner_memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
),
org_hits AS (
  SELECT c.claim_id, cm.entity_id, c.ts
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version)
  UNION
  SELECT c.claim_id, c.subject_id AS entity_id, c.ts
  FROM current_claims c
  WHERE c.subject_id IS NOT NULL
)
SELECT er.id::text, coalesce(er.short_id, 0), ev.name, count(DISTINCT h.claim_id), max(h.ts)
FROM org_hits h
JOIN owner_memory_records er ON (er.owner_id, er.id) = ($1, h.entity_id) AND er.state = 'active'
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
WHERE ev.entity_type = 'organization'
GROUP BY er.id, er.short_id, ev.name
ORDER BY count(DISTINCT h.claim_id) DESC, ev.name`, owner)
	if err != nil {
		return err
	}
	for orgRows.Next() {
		var eid, name string
		var shortID int64
		var cnt int
		var latest *time.Time
		if err := orgRows.Scan(&eid, &shortID, &name, &cnt, &latest); err != nil {
			orgRows.Close()
			return err
		}
		entry := workspace.KnowledgeTreeEntry{
			ShortID:   shortID,
			ShortCode: memory.FormatPointer(memory.EntityKind, shortID),
			Key:       "entity:" + eid,
			Kind:      "organization",
			Name:      name,
			Path:      "organizations/" + name + ".md",
			EntityID:  eid,
			Count:     cnt,
		}
		if latest != nil {
			entry.LatestAt = latest.UTC().Format(time.RFC3339)
		}
		if al := aliasMap[eid]; len(al) > 0 {
			entry.Aliases = al
		}
		out.Organizations = append(out.Organizations, entry)
	}
	if err := orgRows.Err(); err != nil {
		orgRows.Close()
		return err
	}
	orgRows.Close()

	// 6b. Explicit parent-child hierarchy from entity_relations nests child projects/topics under their parent.
	relRowsTree, err := tx.Query(ctx, `
SELECT from_entity_id::text, to_entity_id::text
FROM entity_relations
WHERE owner_id = $1 AND undone_at IS NULL AND relation_type IN ('belongs_to', 'part_of')`, owner)
	if err != nil {
		return err
	}
	parentByChildID := map[string]string{}
	for relRowsTree.Next() {
		var fromID, toID string
		if err := relRowsTree.Scan(&fromID, &toID); err != nil {
			relRowsTree.Close()
			return err
		}
		if _, exists := parentByChildID[fromID]; !exists {
			parentByChildID[fromID] = toID
		}
	}
	if err := relRowsTree.Err(); err != nil {
		relRowsTree.Close()
		return err
	}
	relRowsTree.Close()
	if len(parentByChildID) > 0 {
		totalProjectCount := len(out.Projects)
		byID := make(map[string]*workspace.KnowledgeTreeEntry, len(out.Projects))
		order := make([]string, 0, len(out.Projects))
		var noEntity []workspace.KnowledgeTreeEntry
		for i := range out.Projects {
			p := out.Projects[i]
			if p.EntityID == "" {
				noEntity = append(noEntity, p)
				continue
			}
			cp := p
			byID[p.EntityID] = &cp
			order = append(order, p.EntityID)
		}
		childrenByParent := map[string][]string{}
		nestedChildIDs := map[string]bool{}
		for _, id := range order {
			if pid, ok := parentByChildID[id]; ok && pid != id && byID[pid] != nil {
				childrenByParent[pid] = append(childrenByParent[pid], id)
				nestedChildIDs[id] = true
			}
		}
		var buildNode func(id string, prefix string, seen map[string]bool) workspace.KnowledgeTreeEntry
		buildNode = func(id string, prefix string, seen map[string]bool) workspace.KnowledgeTreeEntry {
			node := *byID[id]
			if prefix != "" {
				node.Path = prefix + "/" + node.Name + ".md"
			}
			nextSeen := make(map[string]bool, len(seen)+1)
			for k, v := range seen {
				nextSeen[k] = v
			}
			nextSeen[id] = true
			for _, cid := range childrenByParent[id] {
				if nextSeen[cid] {
					continue
				}
				childPrefix := "projects/" + node.Name
				if prefix != "" {
					childPrefix = prefix + "/" + node.Name
				}
				node.Children = append(node.Children, buildNode(cid, childPrefix, nextSeen))
			}
			return node
		}
		if len(nestedChildIDs) > 0 {
			topProjects := make([]workspace.KnowledgeTreeEntry, 0, len(order)-len(nestedChildIDs)+len(noEntity))
			for _, id := range order {
				if !nestedChildIDs[id] {
					topProjects = append(topProjects, buildNode(id, "", nil))
				}
			}
			topProjects = append(topProjects, noEntity...)
			out.Projects = topProjects
		}
		out.Stats.ProjectCount = totalProjectCount
	} else {
		out.Stats.ProjectCount = len(out.Projects)
	}
	out.Stats.OrganizationCount = len(out.Organizations)
	out.Stats.PeopleCount = len(out.People)
	out.Stats.AreaCount = len(out.Areas)
	out.Stats.TopicCount = len(out.Topics)
	out.Stats.PlaceCount = len(out.Places)
	out.Stats.EntityCount = out.Stats.ProjectCount + out.Stats.OrganizationCount + out.Stats.PeopleCount + out.Stats.AreaCount + out.Stats.TopicCount + out.Stats.PlaceCount

	return nil
}
