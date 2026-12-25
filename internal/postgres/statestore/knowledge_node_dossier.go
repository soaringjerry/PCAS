package statestore

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func (s *State) ReadKnowledgeNode(ctx context.Context, scope memory.Scope, key string, limit int) (workspace.KnowledgeNodeDossier, error) {
	out := workspace.KnowledgeNodeDossier{
		CategoryBreakdown: []workspace.KnowledgeCategoryCount{},
		MonthlyActivity:   []workspace.KnowledgeMonthCount{},
		RelatedNodes:      []workspace.KnowledgeRelationEdge{},
		Deadlines:         []workspace.LibraryDeadline{},
		Memories:          []workspace.KnowledgeMemoryItem{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !validKnowledgeKey(key) {
		return out, memory.ErrInvalid
	}
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		out, err = s.knowledgeNodeTx(ctx, tx, scope, key, limit)
		return err
	})
	return out, err
}

func (s *State) knowledgeNodeTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, key string, limit int) (workspace.KnowledgeNodeDossier, error) {
	out := workspace.KnowledgeNodeDossier{
		CategoryBreakdown: []workspace.KnowledgeCategoryCount{},
		MonthlyActivity:   []workspace.KnowledgeMonthCount{},
		RelatedNodes:      []workspace.KnowledgeRelationEdge{},
		Deadlines:         []workspace.LibraryDeadline{},
		Memories:          []workspace.KnowledgeMemoryItem{},
	}
	owner := string(scope.OwnerID)
	isPlace := strings.HasPrefix(key, "place:")
	placeEntityID := strings.TrimPrefix(key, "place:")

	// 1. Collect all claim IDs belonging to this node plus metadata (layer, category, month, earliest/latest).
	var claimIDs []string
	layerByID := map[string]string{}
	catCounts := map[string]int{}
	monthCounts := map[string]int{}
	var earliest, latest *time.Time

	var query string
	var arg string
	switch {
	case isPlace:
		query = `
SELECT DISTINCT r.id::text, c.memory_layer, c.category, coalesce(rv.expressed_at, r.updated_at), r.updated_at
FROM claim_mentions cm
JOIN owner_memory_records r ON (r.owner_id, r.id, r.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
WHERE cm.owner_id = $1 AND cm.role = 'place' AND cm.entity_id = $2::uuid
  AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
  AND claim_source_is_current(r.owner_id, r.id, r.version, now())
ORDER BY r.updated_at DESC, r.id::text`
		arg = placeEntityID
	case strings.HasPrefix(key, "self:"):
		query = `
SELECT r.id::text, c.memory_layer, c.category, coalesce(rv.expressed_at, r.updated_at), r.updated_at
FROM owner_memory_records r
JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
  AND c.category = $2
  AND claim_source_is_current(r.owner_id, r.id, r.version, now())
ORDER BY r.updated_at DESC, r.id::text`
		arg = strings.TrimPrefix(key, "self:")
	default:
		query = `
WITH hits AS (
  SELECT cm.claim_id, cm.claim_version
  FROM claim_mentions cm
  WHERE cm.owner_id = $1 AND cm.entity_id = $2::uuid
  UNION
  SELECT c.claim_id, c.version AS claim_version
  FROM claim_revisions c
  WHERE c.owner_id = $1 AND c.subject_id = $2::uuid
)
SELECT r.id::text, c.memory_layer, c.category, coalesce(rv.expressed_at, r.updated_at), r.updated_at
FROM hits h
JOIN owner_memory_records r ON (r.owner_id, r.id, r.version) = ($1, h.claim_id, h.claim_version)
JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
WHERE r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
  AND claim_source_is_current(r.owner_id, r.id, r.version, now())
ORDER BY r.updated_at DESC, r.id::text`
		arg = strings.TrimPrefix(key, "entity:")
	}

	rows, err := tx.Query(ctx, query, owner, arg)
	if err != nil {
		return out, err
	}
	seen := map[string]bool{}
	for rows.Next() {
		var id, layer, cat string
		var ts, upd time.Time
		if err := rows.Scan(&id, &layer, &cat, &ts, &upd); err != nil {
			rows.Close()
			return out, err
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		claimIDs = append(claimIDs, id)
		layerByID[id] = layer
		switch layer {
		case "episodic":
			out.LayerBreakdown.Episodic++
		case "reference":
			out.LayerBreakdown.Reference++
		default:
			out.LayerBreakdown.Semantic++
		}
		if cat == "" {
			cat = "unknown"
		}
		catCounts[cat]++
		monthKey := ts.UTC().Format("2006-01")
		monthCounts[monthKey]++
		tCopy := ts.UTC()
		if earliest == nil || tCopy.Before(*earliest) {
			earliest = &tCopy
		}
		if latest == nil || tCopy.After(*latest) {
			latest = &tCopy
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()

	// 2. Resolve node header metadata.
	out.Node = workspace.KnowledgeTreeEntry{Key: key, Count: len(claimIDs)}
	if strings.HasPrefix(key, "self:") {
		out.Node.Kind = "self"
		slug := strings.TrimPrefix(key, "self:")
		out.Node.Path = "me/" + slug + ".md"
		var selfName string
		_ = tx.QueryRow(ctx, `SELECT name FROM status_current_members WHERE owner_id = $1 AND key = $2 LIMIT 1`, owner, key).Scan(&selfName)
		if selfName == "" {
			selfName = slug
		}
		out.Node.Name = selfName
		out.Node.ShortCode = memory.FormatSelfPointer(key)
	} else {
		eid := strings.TrimPrefix(strings.TrimPrefix(key, "entity:"), "place:")
		out.Node.EntityID = eid
		var etype, ename, workItemID string
		var shortID int64
		var lat, lng *float64
		var rad *int
		var addr string
		err := tx.QueryRow(ctx, `
SELECT coalesce(er.short_id, 0), ev.entity_type, ev.name, coalesce(ev.disambiguation->>'work_item_id', ''),
  ep.geo_lat, ep.geo_lng, ep.geo_radius_m, coalesce(ep.address, '')
FROM owner_memory_records er
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
LEFT JOIN entity_places ep ON (ep.owner_id, ep.entity_id) = (er.owner_id, er.id)
WHERE er.owner_id = $1 AND er.id = $2::uuid`, owner, eid).Scan(&shortID, &etype, &ename, &workItemID, &lat, &lng, &rad, &addr)
		if err == pgx.ErrNoRows {
			return out, memory.ErrNotFound
		}
		if err != nil {
			return out, err
		}
		out.Node.ShortID = shortID
		// Terminal notes never enter claimIDs, node counts, or related-node queries.
		out.SelfNotes, err = kernel.QueryDocuments[workspace.SelfNoteRef](ctx, tx, `
SELECT jsonb_build_object('id',r.id,'kind',c.scope->>'self_kind','text',c.value,'createdAt',r.created_at)
FROM self_memory_records r
JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
JOIN claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id)
JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
WHERE r.owner_id=$1 AND r.state='active' AND rv.state='active' AND cl.retired=''
AND EXISTS (SELECT 1 FROM claim_mentions m WHERE (m.owner_id,m.claim_id,m.claim_version)=(r.owner_id,r.id,r.version) AND m.entity_id=$2)
ORDER BY r.created_at DESC,r.id LIMIT $3`, owner, eid, limit)
		if err != nil {
			return out, err
		}
		if isPlace {
			out.Node.Kind = "place"
			out.Node.Path = "places/" + ename + ".md"
		} else {
			out.Node.Kind = etype
			switch etype {
			case "project":
				out.Node.Path = "projects/" + ename + ".md"
			case "organization":
				out.Node.Path = "organizations/" + ename + ".md"
			case "person":
				out.Node.Path = "people/" + ename + ".md"
			case "area":
				out.Node.Path = "areas/" + ename + "/README.md"
			default:
				out.Node.Path = "topics/" + ename + ".md"
			}
		}
		out.Node.Name = ename
		out.Node.ShortCode = memory.FormatEntityPointer(out.Node.Kind, shortID)
		if workItemID == "" && etype == "project" {
			_ = tx.QueryRow(ctx, `SELECT id::text FROM work_items WHERE owner_id = $1 AND kind = 'project' AND lower(trim(title)) = lower(trim($2)) LIMIT 1`, owner, ename).Scan(&workItemID)
		}
		out.Node.ProjectID = workItemID
		if lat != nil || addr != "" {
			out.Node.Geo = &workspace.PlaceGeo{Lat: lat, Lng: lng, RadiusM: rad, Address: addr}
		}
		// Aliases.
		alRows, err := tx.Query(ctx, `
SELECT a.alias FROM aliases a
JOIN owner_memory_records er ON (er.owner_id, er.id, er.version) = (a.owner_id, a.entity_id, a.entity_version)
WHERE a.owner_id = $1 AND a.entity_id = $2::uuid ORDER BY a.alias LIMIT 8`, owner, eid)
		if err == nil {
			for alRows.Next() {
				var a string
				if alRows.Scan(&a) == nil {
					out.Node.Aliases = append(out.Node.Aliases, a)
				}
			}
			alRows.Close()
		}
	}

	if earliest != nil {
		out.EarliestAt = earliest.Format(time.RFC3339)
	}
	if latest != nil {
		out.LatestAt = latest.Format(time.RFC3339)
		out.Node.LatestAt = out.LatestAt
	}

	for cat, c := range catCounts {
		out.CategoryBreakdown = append(out.CategoryBreakdown, workspace.KnowledgeCategoryCount{Category: cat, Count: c})
	}
	sort.Slice(out.CategoryBreakdown, func(i, j int) bool {
		if out.CategoryBreakdown[i].Count != out.CategoryBreakdown[j].Count {
			return out.CategoryBreakdown[i].Count > out.CategoryBreakdown[j].Count
		}
		return out.CategoryBreakdown[i].Category < out.CategoryBreakdown[j].Category
	})

	for m, c := range monthCounts {
		out.MonthlyActivity = append(out.MonthlyActivity, workspace.KnowledgeMonthCount{Month: m, Count: c})
	}
	sort.Slice(out.MonthlyActivity, func(i, j int) bool {
		return out.MonthlyActivity[i].Month < out.MonthlyActivity[j].Month
	})
	if len(out.MonthlyActivity) > 12 {
		out.MonthlyActivity = out.MonthlyActivity[len(out.MonthlyActivity)-12:]
	}

	out.TotalMemories = len(claimIDs)
	if len(claimIDs) == 0 {
		return out, nil
	}

	// 3. Graph neighbors: co-occurring entities/places on the exact active claim IDs (direct indexed joins).
	relRows, err := tx.Query(ctx, `
WITH base AS (
  SELECT r.id AS claim_id, r.version AS claim_version
  FROM owner_memory_records r
  WHERE r.owner_id = $1 AND r.id = ANY($2::uuid[]) AND r.state = 'active'
),
entity_links AS (
  SELECT b.claim_id, cm.entity_id, cm.role
  FROM base b
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, b.claim_id, b.claim_version)
  UNION
  SELECT b.claim_id, c.subject_id AS entity_id, '' AS role
  FROM base b
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = ($1, b.claim_id, b.claim_version)
  WHERE c.subject_id IS NOT NULL
)
SELECT key, kind, name, shared FROM (
  SELECT 'entity:' || er.id::text AS key, ev.entity_type AS kind, ev.name, count(DISTINCT el.claim_id) AS shared
  FROM entity_links el
  JOIN owner_memory_records er ON (er.owner_id, er.id) = ($1, el.entity_id) AND er.state = 'active'
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
  WHERE ev.entity_type IN ('project', 'organization', 'topic', 'area', 'person')
    AND ('entity:' || er.id::text) <> $3
  GROUP BY er.id, ev.entity_type, ev.name
  UNION ALL
  SELECT 'place:' || er.id::text AS key, 'place' AS kind, ev.name, count(DISTINCT el.claim_id) AS shared
  FROM entity_links el
  JOIN owner_memory_records er ON (er.owner_id, er.id) = ($1, el.entity_id) AND er.state = 'active'
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
  WHERE el.role = 'place'
    AND ('place:' || er.id::text) <> $3
  GROUP BY er.id, ev.name
) edges
ORDER BY shared DESC, name
LIMIT 20`, owner, claimIDs, key)
	if err != nil {
		return out, err
	}
	for relRows.Next() {
		var edge workspace.KnowledgeRelationEdge
		if err := relRows.Scan(&edge.Key, &edge.Kind, &edge.Name, &edge.SharedCount); err != nil {
			relRows.Close()
			return out, err
		}
		out.RelatedNodes = append(out.RelatedNodes, edge)
	}
	if err := relRows.Err(); err != nil {
		relRows.Close()
		return out, err
	}
	relRows.Close()

	if err := loadKnowledgeNodeRelationsTx(ctx, tx, owner, &out); err != nil {
		return out, err
	}
	// 4. Related deadlines attached to these claims.
	allDeadlines, err := s.LibraryDeadlinesTx(ctx, tx, scope, workspace.DeadlineQuery{})
	if err != nil {
		return out, err
	}
	for _, d := range allDeadlines.Items {
		if seen[d.MemoryID] {
			out.Deadlines = append(out.Deadlines, d)
		}
	}

	// 5. Hydrate top memories via canonical ReadMemoriesTx for 100% consistent trust/exposure/mentions.
	take := limit
	if len(claimIDs) > take {
		out.HasMore = true
	} else {
		take = len(claimIDs)
	}
	var snap time.Time
	if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&snap); err != nil {
		return out, err
	}
	hydrated, err := s.ReadMemoriesTx(ctx, tx, scope, false, memoryread.MemoryReadOptions{
		IDs:      claimIDs[:take],
		Snapshot: snap,
		Limit:    take,
	})
	if err != nil {
		return out, err
	}
	for _, m := range hydrated {
		mentions := make([]string, 0, len(m.Mentions))
		for _, mn := range m.Mentions {
			mentions = append(mentions, mn.Name)
		}
		layer := layerByID[m.ID]
		if layer == "" {
			layer = "semantic"
		}
		out.Memories = append(out.Memories, workspace.KnowledgeMemoryItem{
			ShortID:     m.ShortID,
			ShortCode:   m.ShortCode,
			ID:          m.ID,
			Text:        m.Text,
			Kind:        m.Kind,
			Category:    m.Category,
			MemoryLayer: layer,
			Trust:       m.Trust,
			Exposure:    m.Exposure,
			ExpressedAt: m.ExpressedAt,
			EventFrom:   m.EventFrom,
			SourceCount: len(m.Sources),
			Pinned:      m.Pinned,
			Mentions:    mentions,
		})
	}
	return out, nil
}
