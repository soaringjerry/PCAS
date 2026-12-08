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

var _ workspace.KnowledgeRepoReader = (*State)(nil)

func validKnowledgeKey(key string) bool {
	if validLibraryKey(key) {
		return true
	}
	if strings.HasPrefix(key, "place:") {
		return memory.ID(strings.TrimPrefix(key, "place:")).Valid()
	}
	return false
}

func (s *State) ReadKnowledgeTree(ctx context.Context, scope memory.Scope) (workspace.KnowledgeTree, error) {
	out := workspace.KnowledgeTree{
		Me:       []workspace.KnowledgeTreeEntry{},
		Projects: []workspace.KnowledgeTreeEntry{},
		People:   []workspace.KnowledgeTreeEntry{},
		Areas:    []workspace.KnowledgeTreeEntry{},
		Places:   []workspace.KnowledgeTreeEntry{},
		Topics:   []workspace.KnowledgeTreeEntry{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		out, err = s.knowledgeTreeTx(ctx, tx, scope)
		return err
	})
	return out, err
}

func (s *State) knowledgeTreeTx(ctx context.Context, tx pgx.Tx, scope memory.Scope) (workspace.KnowledgeTree, error) {
	return s.knowledgeTreeWithCachesTx(ctx, tx, scope, nil, nil)
}

func (s *State) knowledgeTreeWithCachesTx(
	ctx context.Context,
	tx pgx.Tx,
	scope memory.Scope,
	cachedDeadlines *workspace.DeadlineList,
	cachedReqs *workspace.AssistantRequirementList,
) (workspace.KnowledgeTree, error) {
	out := workspace.KnowledgeTree{
		Me:       []workspace.KnowledgeTreeEntry{},
		Projects: []workspace.KnowledgeTreeEntry{},
		People:   []workspace.KnowledgeTreeEntry{},
		Areas:    []workspace.KnowledgeTreeEntry{},
		Places:   []workspace.KnowledgeTreeEntry{},
		Topics:   []workspace.KnowledgeTreeEntry{},
	}
	owner := string(scope.OwnerID)

	// 1. Aggregate layer & global stats in ONE single pass over active claims via FILTER.
	if err := tx.QueryRow(ctx, `
WITH active_claims AS (
  SELECT c.memory_layer
  FROM memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
)
SELECT
  count(*),
  count(*) FILTER (WHERE memory_layer = 'semantic'),
  count(*) FILTER (WHERE memory_layer = 'episodic'),
  count(*) FILTER (WHERE memory_layer = 'reference'),
  (SELECT count(*) FROM sources s JOIN memory_records r ON (r.owner_id, r.id) = (s.owner_id, s.id) WHERE s.owner_id = $1 AND r.state = 'active'),
  (SELECT count(*) FROM memory_signals WHERE owner_id = $1),
  (SELECT count(*) FROM memory_patterns WHERE owner_id = $1 AND state <> 'dismissed')
FROM active_claims`, owner).Scan(
		&out.Stats.TotalMemories,
		&out.Stats.SemanticCount,
		&out.Stats.EpisodicCount,
		&out.Stats.ReferenceCount,
		&out.Stats.SourceCount,
		&out.Stats.SignalCount,
		&out.Stats.PatternCount,
	); err != nil {
		return out, err
	}

	// Deadlines & requirements counts (reusing caller cache when available).
	if cachedDeadlines != nil {
		out.Stats.DeadlineCount = len(cachedDeadlines.Items)
	} else {
		dl, err := s.LibraryDeadlinesTx(ctx, tx, scope, workspace.DeadlineQuery{})
		if err != nil {
			return out, err
		}
		out.Stats.DeadlineCount = len(dl.Items)
	}

	if cachedReqs != nil {
		out.Stats.RequirementCount = len(cachedReqs.Items)
	} else {
		reqs, err := s.AssistantRequirementsTx(ctx, tx, scope)
		if err != nil {
			return out, err
		}
		out.Stats.RequirementCount = len(reqs.Items)
	}

	// 2. Work item stats per project for direct studio linkage.
	type projMeta struct {
		openTasks int
		docCount  int
	}
	projStats := map[string]projMeta{}
	projByName := map[string]string{}
	pRows, err := tx.Query(ctx, `
SELECT w.id::text, lower(trim(w.title)),
  (SELECT count(*) FROM work_items t WHERE t.owner_id = w.owner_id AND t.kind = 'task' AND t.project_id = w.id AND t.status IN ('todo','doing','waiting')),
  (SELECT count(*) FROM work_documents d WHERE d.owner_id = w.owner_id AND d.thing_id = w.id)
FROM work_items w
WHERE w.owner_id = $1 AND w.kind = 'project'`, owner)
	if err != nil {
		return out, err
	}
	for pRows.Next() {
		var id, lowName string
		var openTasks, docCount int
		if err := pRows.Scan(&id, &lowName, &openTasks, &docCount); err != nil {
			pRows.Close()
			return out, err
		}
		projStats[id] = projMeta{openTasks: openTasks, docCount: docCount}
		if lowName != "" {
			projByName[lowName] = id
		}
	}
	if err := pRows.Err(); err != nil {
		pRows.Close()
		return out, err
	}
	pRows.Close()

	// 3. Aliases per entity.
	aliasMap := map[string][]string{}
	aRows, err := tx.Query(ctx, `
SELECT a.entity_id::text, a.alias
FROM aliases a
JOIN memory_records r ON (r.owner_id, r.id, r.version) = (a.owner_id, a.entity_id, a.entity_version)
WHERE a.owner_id = $1 AND r.state = 'active'
ORDER BY a.alias`, owner)
	if err != nil {
		return out, err
	}
	for aRows.Next() {
		var eid, alias string
		if err := aRows.Scan(&eid, &alias); err != nil {
			aRows.Close()
			return out, err
		}
		if len(aliasMap[eid]) < 6 {
			aliasMap[eid] = append(aliasMap[eid], alias)
		}
	}
	if err := aRows.Err(); err != nil {
		aRows.Close()
		return out, err
	}
	aRows.Close()

	// 4. Groups from status_current_members (self, project, person, area, topic) + latest timestamp & linked work_item_id.
	gRows, err := tx.Query(ctx, `
SELECT m.key, m.kind, m.name, coalesce(m.entity_id::text, ''), count(*),
  max(coalesce(rv.expressed_at, r.updated_at)),
  coalesce(ev.disambiguation->>'work_item_id', '')
FROM status_current_members m
JOIN memory_records r ON (r.owner_id, r.id) = (m.owner_id, m.claim_id)
JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (m.owner_id, m.claim_id, m.claim_version)
LEFT JOIN memory_records er ON m.entity_id IS NOT NULL AND (er.owner_id, er.id) = (m.owner_id, m.entity_id)
LEFT JOIN entity_versions ev ON er.id IS NOT NULL AND (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE m.owner_id = $1
GROUP BY m.key, m.kind, m.name, m.entity_id, ev.disambiguation->>'work_item_id'
ORDER BY count(*) DESC, m.name`, owner)
	if err != nil {
		return out, err
	}
	topicsByKey := map[string]workspace.KnowledgeTreeEntry{}
	areasByKey := map[string]int{}
	for gRows.Next() {
		var e workspace.KnowledgeTreeEntry
		var latest *time.Time
		var workItemID string
		if err := gRows.Scan(&e.Key, &e.Kind, &e.Name, &e.EntityID, &e.Count, &latest, &workItemID); err != nil {
			gRows.Close()
			return out, err
		}
		if latest != nil {
			e.LatestAt = latest.UTC().Format(time.RFC3339)
		}
		if e.EntityID != "" {
			if al := aliasMap[e.EntityID]; len(al) > 0 {
				e.Aliases = al
			}
		}
		switch e.Kind {
		case "self":
			slug := strings.TrimPrefix(e.Key, "self:")
			e.Path = "me/" + slug + ".md"
			out.Me = append(out.Me, e)
		case "project":
			e.Path = "projects/" + e.Name + ".md"
			if workItemID == "" {
				workItemID = projByName[strings.ToLower(strings.TrimSpace(e.Name))]
			}
			if workItemID != "" {
				e.ProjectID = workItemID
				if pm, ok := projStats[workItemID]; ok {
					e.OpenTasks = pm.openTasks
					e.DocCount = pm.docCount
				}
			}
			out.Projects = append(out.Projects, e)
		case "person":
			e.Path = "people/" + e.Name + ".md"
			out.People = append(out.People, e)
		case "area":
			e.Path = "areas/" + e.Name + "/README.md"
			e.Children = []workspace.KnowledgeTreeEntry{}
			areasByKey[e.Key] = len(out.Areas)
			out.Areas = append(out.Areas, e)
		case "topic":
			e.Path = "topics/" + e.Name + ".md"
			topicsByKey[e.Key] = e
			out.Topics = append(out.Topics, e)
		}
	}
	if err := gRows.Err(); err != nil {
		gRows.Close()
		return out, err
	}
	gRows.Close()

	// Sort me/ consistently: rule -> identity -> taste -> goal.
	meOrder := map[string]int{"self:rule": 0, "self:identity": 1, "self:taste": 2, "self:goal": 3}
	sort.Slice(out.Me, func(i, j int) bool {
		return meOrder[out.Me[i].Key] < meOrder[out.Me[j].Key]
	})

	// 5. Nest topics under their primary co-occurring area in Go (avoids quadratic SQL self-join on views).
	if len(out.Areas) > 0 && len(out.Topics) > 0 {
		tRows, err := tx.Query(ctx, `
WITH current_claims AS MATERIALIZED (
  SELECT r.id AS claim_id, r.version AS claim_version, c.subject_id
  FROM memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
)
SELECT c.claim_id::text, 'entity:' || ev.entity_id::text, ev.entity_type
FROM current_claims c
JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version)
JOIN memory_records er ON (er.owner_id, er.id) = ($1, cm.entity_id) AND er.state = 'active'
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
WHERE ev.entity_type IN ('topic', 'area')
UNION
SELECT c.claim_id::text, 'entity:' || ev.entity_id::text, ev.entity_type
FROM current_claims c
JOIN memory_records er ON (er.owner_id, er.id) = ($1, c.subject_id) AND er.state = 'active'
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
WHERE c.subject_id IS NOT NULL AND ev.entity_type IN ('topic', 'area')`, owner)
		if err != nil {
			return out, err
		}
		claimTopics := map[string][]string{}
		claimAreas := map[string][]string{}
		for tRows.Next() {
			var cid, eKey, eType string
			if err := tRows.Scan(&cid, &eKey, &eType); err != nil {
				tRows.Close()
				return out, err
			}
			if eType == "topic" {
				claimTopics[cid] = append(claimTopics[cid], eKey)
			} else {
				claimAreas[cid] = append(claimAreas[cid], eKey)
			}
		}
		if err := tRows.Err(); err != nil {
			tRows.Close()
			return out, err
		}
		tRows.Close()

		// Count (topic -> area) co-occurrences in memory.
		pairCounts := map[string]map[string]int{}
		for cid, tList := range claimTopics {
			aList := claimAreas[cid]
			if len(aList) == 0 {
				continue
			}
			for _, tk := range tList {
				if pairCounts[tk] == nil {
					pairCounts[tk] = map[string]int{}
				}
				for _, ak := range aList {
					pairCounts[tk][ak]++
				}
			}
		}
		for tKey, aCounts := range pairCounts {
			te, tok := topicsByKey[tKey]
			if !tok {
				continue
			}
			bestArea := ""
			bestCnt := 0
			for ak, cnt := range aCounts {
				if _, ok := areasByKey[ak]; !ok {
					continue
				}
				if cnt > bestCnt || (cnt == bestCnt && ak < bestArea) {
					bestCnt = cnt
					bestArea = ak
				}
			}
			if bestArea != "" {
				idx := areasByKey[bestArea]
				te.Path = "areas/" + out.Areas[idx].Name + "/" + te.Name + ".md"
				out.Areas[idx].Children = append(out.Areas[idx].Children, te)
			}
		}
		for idx := range out.Areas {
			sort.Slice(out.Areas[idx].Children, func(i, j int) bool {
				if out.Areas[idx].Children[i].Count != out.Areas[idx].Children[j].Count {
					return out.Areas[idx].Children[i].Count > out.Areas[idx].Children[j].Count
				}
				return out.Areas[idx].Children[i].Name < out.Areas[idx].Children[j].Name
			})
		}
	}

	// 6. Places from claim_mentions (role='place') joined with entity_places geo metadata.
	plRows, err := tx.Query(ctx, `
SELECT er.id::text, ev.name, count(DISTINCT r.id), max(coalesce(rv.expressed_at, r.updated_at)),
  ep.geo_lat, ep.geo_lng, ep.geo_radius_m, coalesce(ep.address, '')
FROM claim_mentions cm
JOIN memory_records r ON (r.owner_id, r.id, r.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
JOIN memory_records er ON (er.owner_id, er.id) = (cm.owner_id, cm.entity_id)
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
LEFT JOIN entity_places ep ON (ep.owner_id, ep.entity_id) = (er.owner_id, er.id)
WHERE cm.owner_id = $1 AND cm.role = 'place' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = '' AND er.state = 'active'
  AND claim_source_is_current(r.owner_id, r.id, r.version, now())
GROUP BY er.id, ev.name, ep.geo_lat, ep.geo_lng, ep.geo_radius_m, ep.address
ORDER BY count(DISTINCT r.id) DESC, ev.name`, owner)
	if err != nil {
		return out, err
	}
	for plRows.Next() {
		var eid, name, addr string
		var cnt int
		var latest *time.Time
		var lat, lng *float64
		var rad *int
		if err := plRows.Scan(&eid, &name, &cnt, &latest, &lat, &lng, &rad, &addr); err != nil {
			plRows.Close()
			return out, err
		}
		entry := workspace.KnowledgeTreeEntry{
			Key:      "place:" + eid,
			Kind:     "place",
			Name:     name,
			Path:     "places/" + name + ".md",
			EntityID: eid,
			Count:    cnt,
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
		return out, err
	}
	plRows.Close()

	// 6b. Explicit parent-child hierarchy from entity_relations nests child projects/topics under their parent.
	relRowsTree, err := tx.Query(ctx, `
SELECT from_entity_id::text, to_entity_id::text
FROM entity_relations
WHERE owner_id = $1 AND undone_at IS NULL AND relation_type IN ('belongs_to', 'part_of')`, owner)
	if err != nil {
		return out, err
	}
	parentByChildID := map[string]string{}
	for relRowsTree.Next() {
		var fromID, toID string
		if err := relRowsTree.Scan(&fromID, &toID); err != nil {
			relRowsTree.Close()
			return out, err
		}
		if _, exists := parentByChildID[fromID]; !exists {
			parentByChildID[fromID] = toID
		}
	}
	if err := relRowsTree.Err(); err != nil {
		relRowsTree.Close()
		return out, err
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
	out.Stats.PeopleCount = len(out.People)
	out.Stats.AreaCount = len(out.Areas)
	out.Stats.TopicCount = len(out.Topics)
	out.Stats.PlaceCount = len(out.Places)
	out.Stats.EntityCount = out.Stats.ProjectCount + out.Stats.PeopleCount + out.Stats.AreaCount + out.Stats.TopicCount + out.Stats.PlaceCount
	return out, nil
}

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
JOIN memory_records r ON (r.owner_id, r.id, r.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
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
FROM memory_records r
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
JOIN memory_records r ON (r.owner_id, r.id, r.version) = ($1, h.claim_id, h.claim_version)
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
	} else {
		eid := strings.TrimPrefix(strings.TrimPrefix(key, "entity:"), "place:")
		out.Node.EntityID = eid
		var etype, ename, workItemID string
		var lat, lng *float64
		var rad *int
		var addr string
		err := tx.QueryRow(ctx, `
SELECT ev.entity_type, ev.name, coalesce(ev.disambiguation->>'work_item_id', ''),
  ep.geo_lat, ep.geo_lng, ep.geo_radius_m, coalesce(ep.address, '')
FROM memory_records er
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
LEFT JOIN entity_places ep ON (ep.owner_id, ep.entity_id) = (er.owner_id, er.id)
WHERE er.owner_id = $1 AND er.id = $2::uuid`, owner, eid).Scan(&etype, &ename, &workItemID, &lat, &lng, &rad, &addr)
		if err == pgx.ErrNoRows {
			return out, memory.ErrNotFound
		}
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
			case "person":
				out.Node.Path = "people/" + ename + ".md"
			case "area":
				out.Node.Path = "areas/" + ename + "/README.md"
			default:
				out.Node.Path = "topics/" + ename + ".md"
			}
		}
		out.Node.Name = ename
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
JOIN memory_records er ON (er.owner_id, er.id, er.version) = (a.owner_id, a.entity_id, a.entity_version)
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
  FROM memory_records r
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
  JOIN memory_records er ON (er.owner_id, er.id) = ($1, el.entity_id) AND er.state = 'active'
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
  WHERE ev.entity_type IN ('project', 'topic', 'area', 'person')
    AND ('entity:' || er.id::text) <> $3
  GROUP BY er.id, ev.entity_type, ev.name
  UNION ALL
  SELECT 'place:' || er.id::text AS key, 'place' AS kind, ev.name, count(DISTINCT el.claim_id) AS shared
  FROM entity_links el
  JOIN memory_records er ON (er.owner_id, er.id) = ($1, el.entity_id) AND er.state = 'active'
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
  WHERE el.role = 'place'
    AND ('place:' || er.id::text) <> $3
  GROUP BY er.id, ev.name
) edges
ORDER BY shared DESC, name
LIMIT 14`, owner, claimIDs, key)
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

	// 3b. Explicit parent, children, and hidden flag from entity_relations + disambiguation.
	if out.Node.EntityID != "" {
		var hiddenStr string
		_ = tx.QueryRow(ctx, `
SELECT coalesce(ev.disambiguation->>'hidden_in_graph', 'false')
FROM memory_records er
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE er.owner_id = $1 AND er.id = $2::uuid AND er.state = 'active'`, owner, out.Node.EntityID).Scan(&hiddenStr)
		out.Hidden = hiddenStr == "true"

		var pID, pKind, pName string
		if err := tx.QueryRow(ctx, `
SELECT er.id::text, ev.entity_type, ev.name
FROM entity_relations rel
JOIN memory_records er ON (er.owner_id, er.id) = (rel.owner_id, rel.to_entity_id) AND er.state = 'active'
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
JOIN memory_records er ON (er.owner_id, er.id) = (rel.owner_id, rel.from_entity_id) AND er.state = 'active'
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE rel.owner_id = $1 AND rel.to_entity_id = $2::uuid AND rel.undone_at IS NULL
  AND rel.relation_type IN ('belongs_to', 'part_of')
ORDER BY ev.name
LIMIT 24`, owner, out.Node.EntityID)
		if err != nil {
			return out, err
		}
		for cRows.Next() {
			var cID, cKind, cName string
			if err := cRows.Scan(&cID, &cKind, &cName); err != nil {
				cRows.Close()
				return out, err
			}
			cKey := "entity:" + cID
			if cKind == "place" {
				cKey = "place:" + cID
			}
			out.Children = append(out.Children, workspace.KnowledgeRelationEdge{Key: cKey, Kind: cKind, Name: cName, SharedCount: 1})
		}
		if err := cRows.Err(); err != nil {
			cRows.Close()
			return out, err
		}
		cRows.Close()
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

// ReadKnowledgeGraph projects the full multi-entity co-occurrence network in one
// fast read-only scan for the full-canvas interactive Library Knowledge Graph.
func (s *State) ReadKnowledgeGraph(ctx context.Context, scope memory.Scope, maxNodes int) (workspace.KnowledgeGraph, error) {
	out := workspace.KnowledgeGraph{
		Nodes: []workspace.KnowledgeGraphNode{},
		Edges: []workspace.KnowledgeGraphEdge{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if maxNodes <= 0 {
		maxNodes = 95
	}
	if maxNodes < 20 {
		maxNodes = 20
	}
	if maxNodes > 180 {
		maxNodes = 180
	}
	owner := string(scope.OwnerID)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
WITH active_claims AS (
  SELECT r.id, c.memory_layer
  FROM memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
)
SELECT
  (SELECT count(*) FROM active_claims),
  (SELECT count(*) FROM active_claims WHERE memory_layer = 'semantic'),
  (SELECT count(*) FROM active_claims WHERE memory_layer = 'episodic'),
  (SELECT count(*) FROM active_claims WHERE memory_layer = 'reference'),
  (SELECT count(*) FROM sources s JOIN memory_records r ON (r.owner_id, r.id) = (s.owner_id, s.id) WHERE s.owner_id = $1 AND r.state = 'active')`, owner).Scan(
			&out.Stats.TotalMemories,
			&out.Stats.SemanticCount,
			&out.Stats.EpisodicCount,
			&out.Stats.ReferenceCount,
			&out.Stats.SourceCount,
		); err != nil {
			return err
		}

		type projInfo struct {
			id        string
			openTasks int
		}
		projByID := map[string]int{}
		projByName := map[string]projInfo{}
		pRows, err := tx.Query(ctx, `
SELECT w.id::text, lower(trim(w.title)),
  (SELECT count(*) FROM work_items t WHERE t.owner_id = w.owner_id AND t.kind = 'task' AND t.project_id = w.id AND t.status IN ('todo','doing','waiting'))
FROM work_items w
WHERE w.owner_id = $1 AND w.kind = 'project'`, owner)
		if err != nil {
			return err
		}
		for pRows.Next() {
			var id, lowName string
			var openTasks int
			if err := pRows.Scan(&id, &lowName, &openTasks); err != nil {
				pRows.Close()
				return err
			}
			projByID[id] = openTasks
			if lowName != "" {
				projByName[lowName] = projInfo{id: id, openTasks: openTasks}
			}
		}
		if err := pRows.Err(); err != nil {
			pRows.Close()
			return err
		}
		pRows.Close()

		// Pending governance proposal count for the toolbar badge.
		_ = tx.QueryRow(ctx, `SELECT count(*) FROM entity_curation_proposals WHERE owner_id = $1 AND state = 'pending'`, owner).Scan(&out.PendingProposalCount)

		// Active explicit ontology relations (belongs_to / part_of / related_to / works_on / located_in / teaches).
		type rawRel struct {
			fromID  string
			toID    string
			relType string
		}
		var explicitRels []rawRel
		rRows, err := tx.Query(ctx, `
SELECT from_entity_id::text, to_entity_id::text, relation_type
FROM entity_relations
WHERE owner_id = $1 AND undone_at IS NULL`, owner)
		if err != nil {
			return err
		}
		for rRows.Next() {
			var rr rawRel
			if err := rRows.Scan(&rr.fromID, &rr.toID, &rr.relType); err != nil {
				rRows.Close()
				return err
			}
			explicitRels = append(explicitRels, rr)
		}
		if err := rRows.Err(); err != nil {
			rRows.Close()
			return err
		}
		rRows.Close()

		rows, err := tx.Query(ctx, `
WITH current_claims AS MATERIALIZED (
  SELECT r.id AS claim_id, r.version AS claim_version, c.subject_id, coalesce(rv.expressed_at, r.updated_at) AS ts
  FROM memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
),
claim_conv AS MATERIALIZED (
  SELECT DISTINCT ON (c.claim_id) c.claim_id, coalesce(sc.conversation_key, '') AS conv_key
  FROM current_claims c
  JOIN evidence e ON (e.owner_id, e.target_id, e.target_version) = ($1, c.claim_id, c.claim_version)
  JOIN source_contexts sc ON (sc.owner_id, sc.source_id, sc.source_version) = ($1, e.source_id, e.source_version)
  WHERE sc.conversation_key <> ''
  ORDER BY c.claim_id, e.id
),
links AS (
  SELECT c.claim_id, 'entity:' || er.id::text AS key, ev.entity_type AS kind, er.id::text AS entity_id,
    ev.name, coalesce(ev.disambiguation->>'work_item_id', '') AS work_item_id,
    coalesce(ev.disambiguation->>'hidden_in_graph', 'false') = 'true' AS hidden, c.ts
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version)
  JOIN memory_records er ON (er.owner_id, er.id) = ($1, cm.entity_id) AND er.state = 'active'
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
  WHERE ev.entity_type IN ('project', 'area', 'person', 'topic')
  UNION
  SELECT c.claim_id, 'entity:' || er.id::text AS key, ev.entity_type AS kind, er.id::text AS entity_id,
    ev.name, coalesce(ev.disambiguation->>'work_item_id', '') AS work_item_id,
    coalesce(ev.disambiguation->>'hidden_in_graph', 'false') = 'true' AS hidden, c.ts
  FROM current_claims c
  JOIN memory_records er ON (er.owner_id, er.id) = ($1, c.subject_id) AND er.state = 'active'
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
  WHERE c.subject_id IS NOT NULL AND ev.entity_type IN ('project', 'area', 'person', 'topic')
  UNION
  SELECT c.claim_id, 'place:' || er.id::text AS key, 'place' AS kind, er.id::text AS entity_id,
    ev.name, '' AS work_item_id,
    coalesce(ev.disambiguation->>'hidden_in_graph', 'false') = 'true' AS hidden, c.ts
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version) AND cm.role = 'place'
  JOIN memory_records er ON (er.owner_id, er.id) = ($1, cm.entity_id) AND er.state = 'active'
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
)
SELECT l.claim_id::text, l.key, l.kind, l.entity_id, l.name, l.work_item_id, l.hidden, l.ts, coalesce(cc.conv_key, '')
FROM links l
LEFT JOIN claim_conv cc ON cc.claim_id = l.claim_id`, owner)
		if err != nil {
			return err
		}

		type nodeAcc struct {
			node     workspace.KnowledgeGraphNode
			latest   time.Time
			claimSet map[string]bool
			convSet  map[string]bool
		}
		nodesByKey := map[string]*nodeAcc{}
		keyByEntityID := map[string]string{}
		claimNodes := map[string][]string{}
		claimSeen := map[string]map[string]bool{}
		convNodes := map[string]map[string]bool{}
		hiddenKeys := map[string]bool{}

		for rows.Next() {
			var cid, key, kind, eid, name, workItemID, convKey string
			var hidden bool
			var ts time.Time
			if err := rows.Scan(&cid, &key, &kind, &eid, &name, &workItemID, &hidden, &ts, &convKey); err != nil {
				rows.Close()
				return err
			}
			if hidden {
				hiddenKeys[key] = true
				continue
			}
			acc := nodesByKey[key]
			if acc == nil {
				n := workspace.KnowledgeGraphNode{
					Key:      key,
					Kind:     kind,
					Name:     name,
					EntityID: eid,
				}
				if kind == "project" {
					if workItemID != "" {
						n.ProjectID = workItemID
						n.OpenTasks = projByID[workItemID]
					} else if pi, ok := projByName[strings.ToLower(strings.TrimSpace(name))]; ok {
						n.ProjectID = pi.id
						n.OpenTasks = pi.openTasks
					}
				}
				acc = &nodeAcc{node: n, latest: ts, claimSet: map[string]bool{}, convSet: map[string]bool{}}
				nodesByKey[key] = acc
				if _, exists := keyByEntityID[eid]; !exists || kind != "place" {
					keyByEntityID[eid] = key
				}
			}
			if ts.After(acc.latest) {
				acc.latest = ts
			}
			if !acc.claimSet[cid] {
				acc.claimSet[cid] = true
				acc.node.Count++
			}
			if claimSeen[cid] == nil {
				claimSeen[cid] = map[string]bool{}
			}
			if !claimSeen[cid][key] {
				claimSeen[cid][key] = true
				claimNodes[cid] = append(claimNodes[cid], key)
			}
			if convKey != "" {
				acc.convSet[convKey] = true
				if convNodes[convKey] == nil {
					convNodes[convKey] = map[string]bool{}
				}
				convNodes[convKey][key] = true
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		out.HiddenCount = len(hiddenKeys)

		// Apply explicit ontology hierarchy metadata (ParentKey / ParentName / ChildrenCount) across all active nodes.
		type edgeKey struct{ a, b string }
		hierarchyPairs := map[edgeKey]string{}
		for _, rr := range explicitRels {
			fk, fok := keyByEntityID[rr.fromID]
			tk, tok := keyByEntityID[rr.toID]
			if !fok || !tok || fk == tk {
				continue
			}
			a, b := fk, tk
			if a > b {
				a, b = b, a
			}
			if _, exists := hierarchyPairs[edgeKey{a, b}]; !exists {
				hierarchyPairs[edgeKey{a, b}] = rr.relType
			}
			if rr.relType == "belongs_to" || rr.relType == "part_of" {
				child := nodesByKey[fk]
				parent := nodesByKey[tk]
				if child.node.ParentKey == "" {
					child.node.ParentKey = parent.node.Key
					child.node.ParentName = parent.node.Name
					parent.node.ChildrenCount++
				}
			}
		}

		byKind := map[string][]*nodeAcc{}
		for _, acc := range nodesByKey {
			acc.node.LatestAt = acc.latest.UTC().Format(time.RFC3339)
			byKind[acc.node.Kind] = append(byKind[acc.node.Kind], acc)
		}
		for k := range byKind {
			sort.Slice(byKind[k], func(i, j int) bool {
				if byKind[k][i].node.Count != byKind[k][j].node.Count {
					return byKind[k][i].node.Count > byKind[k][j].node.Count
				}
				return byKind[k][i].node.Name < byKind[k][j].node.Name
			})
		}

		out.Stats.ProjectCount = len(byKind["project"])
		out.Stats.AreaCount = len(byKind["area"])
		out.Stats.PeopleCount = len(byKind["person"])
		out.Stats.PlaceCount = len(byKind["place"])
		out.Stats.TopicCount = len(byKind["topic"])
		out.Stats.EntityCount = len(nodesByKey)
		out.TotalNodes = len(nodesByKey)

		selected := map[string]*nodeAcc{}
		takeFrom := func(kind string, quota int) {
			list := byKind[kind]
			for i := 0; i < len(list) && i < quota && len(selected) < maxNodes; i++ {
				selected[list[i].node.Key] = list[i]
			}
		}
		takeFrom("area", max(8, maxNodes/6))
		takeFrom("project", max(18, maxNodes/3))
		takeFrom("person", max(14, maxNodes/5))
		takeFrom("place", max(10, maxNodes/7))
		takeFrom("topic", maxNodes-len(selected))

		if len(selected) < maxNodes && len(selected) < len(nodesByKey) {
			var rest []*nodeAcc
			for k, acc := range nodesByKey {
				if selected[k] == nil {
					rest = append(rest, acc)
				}
			}
			sort.Slice(rest, func(i, j int) bool {
				if rest[i].node.Count != rest[j].node.Count {
					return rest[i].node.Count > rest[j].node.Count
				}
				return rest[i].node.Name < rest[j].node.Name
			})
			for _, acc := range rest {
				if len(selected) >= maxNodes {
					break
				}
				selected[acc.node.Key] = acc
			}
		}
		// Ensure full ancestor chains of selected children are included deterministically (no map mutation during range).
		queue := make([]string, 0, len(selected))
		for k := range selected {
			queue = append(queue, k)
		}
		for len(queue) > 0 {
			k := queue[0]
			queue = queue[1:]
			acc := selected[k]
			if acc != nil && acc.node.ParentKey != "" && selected[acc.node.ParentKey] == nil {
				if p := nodesByKey[acc.node.ParentKey]; p != nil {
					selected[p.node.Key] = p
					queue = append(queue, p.node.Key)
				}
			}
		}
		out.Truncated = len(nodesByKey) > len(selected)

		// Tier 2: Direct claim-level co-occurrence.
		claimEdgeCounts := map[edgeKey]int{}
		for _, keys := range claimNodes {
			var filtered []string
			for _, k := range keys {
				if selected[k] != nil {
					filtered = append(filtered, k)
				}
			}
			if len(filtered) < 2 {
				continue
			}
			for i := 0; i < len(filtered); i++ {
				for j := i + 1; j < len(filtered); j++ {
					a, b := filtered[i], filtered[j]
					if a > b {
						a, b = b, a
					}
					claimEdgeCounts[edgeKey{a, b}]++
				}
			}
		}

		// Tier 3: Conversation-level (source_contexts.conversation_key) co-occurrence.
		// Connects entities discussed in the same conversation thread, eliminating false orphans.
		convEdgeCounts := map[edgeKey]int{}
		totalConvs := max(1, len(convNodes))
		for _, keySet := range convNodes {
			var filtered []string
			for k := range keySet {
				if selected[k] != nil {
					filtered = append(filtered, k)
				}
			}
			if len(filtered) < 2 || len(filtered) > 40 {
				continue
			}
			for i := 0; i < len(filtered); i++ {
				for j := i + 1; j < len(filtered); j++ {
					a, b := filtered[i], filtered[j]
					if a > b {
						a, b = b, a
					}
					ka, kb := selected[a].node.Kind, selected[b].node.Kind
					if ka == "area" && kb == "area" {
						continue
					}
					convEdgeCounts[edgeKey{a, b}]++
				}
			}
		}

		// Assemble final 3-tier edges:
		//  1) Explicit hierarchy edges (always kept)
		//  2) Direct claim co-occurrence edges
		//  3) High-specificity conversation edges + single-best orphan rescue edges
		var hierarchyEdges []workspace.KnowledgeGraphEdge
		var coEdges []workspace.KnowledgeGraphEdge
		covered := map[edgeKey]bool{}
		claimDegree := map[string]int{}

		for ek, relType := range hierarchyPairs {
			if selected[ek.a] == nil || selected[ek.b] == nil {
				continue
			}
			covered[ek] = true
			w := max(3, claimEdgeCounts[ek]+convEdgeCounts[ek])
			// Keep parent -> child direction consistent for rendering when belongs_to/part_of.
			src, dst := ek.a, ek.b
			if selected[ek.a].node.ParentKey == ek.b {
				src, dst = ek.b, ek.a
			} else if selected[ek.b].node.ParentKey == ek.a {
				src, dst = ek.a, ek.b
			}
			hierarchyEdges = append(hierarchyEdges, workspace.KnowledgeGraphEdge{
				Source:       src,
				Target:       dst,
				Weight:       w,
				Kind:         "hierarchy",
				RelationType: relType,
			})
			claimDegree[src]++
			claimDegree[dst]++
		}

		for ek, w := range claimEdgeCounts {
			if covered[ek] {
				continue
			}
			covered[ek] = true
			coEdges = append(coEdges, workspace.KnowledgeGraphEdge{
				Source: ek.a,
				Target: ek.b,
				Weight: w,
				Kind:   "claim",
			})
			claimDegree[ek.a]++
			claimDegree[ek.b]++
		}

		// Add strong conversation-level edges (>= 2 shared conversations, non-ubiquitous)
		// plus rescue otherwise 0-degree nodes with their strongest conversation anchor!
		type rescueCand struct {
			partner string
			score   float64
			convs   int
		}
		bestRescue := map[string]rescueCand{}
		for ek, sharedConvs := range convEdgeCounts {
			if covered[ek] {
				continue
			}
			accA, accB := selected[ek.a], selected[ek.b]
			aConvs := max(1, len(accA.convSet))
			bConvs := max(1, len(accB.convSet))
			// Specificity score prefers specific courses/projects over broad global areas.
			aRatio := float64(aConvs) / float64(totalConvs)
			bRatio := float64(bConvs) / float64(totalConvs)
			if sharedConvs >= 2 && aRatio < 0.35 && bRatio < 0.35 {
				covered[ek] = true
				coEdges = append(coEdges, workspace.KnowledgeGraphEdge{
					Source: ek.a,
					Target: ek.b,
					Weight: sharedConvs,
					Kind:   "conversation",
				})
				claimDegree[ek.a]++
				claimDegree[ek.b]++
				continue
			}
			// Track best anchor for orphan rescue (prefer specific courses/projects over generic labels or broad areas).
			anchorBoost := func(kind, name string) float64 {
				base := 1.0
				switch kind {
				case "project":
					base = 2.6
				case "area":
					base = 1.3
				case "person":
					base = 1.2
				}
				if kind == "project" && isGenericDeliverableName(name) {
					base *= 0.35
				}
				return base
			}
			scoreForA := float64(sharedConvs) * anchorBoost(accB.node.Kind, accB.node.Name) / (1.0 + float64(bConvs)*0.35)
			if prev, ok := bestRescue[ek.a]; !ok || scoreForA > prev.score || (scoreForA == prev.score && ek.b < prev.partner) {
				bestRescue[ek.a] = rescueCand{partner: ek.b, score: scoreForA, convs: sharedConvs}
			}
			scoreForB := float64(sharedConvs) * anchorBoost(accA.node.Kind, accA.node.Name) / (1.0 + float64(aConvs)*0.35)
			if prev, ok := bestRescue[ek.b]; !ok || scoreForB > prev.score || (scoreForB == prev.score && ek.a < prev.partner) {
				bestRescue[ek.b] = rescueCand{partner: ek.a, score: scoreForB, convs: sharedConvs}
			}
		}

		for k := range selected {
			if claimDegree[k] > 0 {
				continue
			}
			if rc, ok := bestRescue[k]; ok && rc.convs >= 1 {
				a, b := k, rc.partner
				if a > b {
					a, b = b, a
				}
				ek := edgeKey{a, b}
				if !covered[ek] {
					covered[ek] = true
					coEdges = append(coEdges, workspace.KnowledgeGraphEdge{
						Source: a,
						Target: b,
						Weight: rc.convs,
						Kind:   "conversation",
					})
					claimDegree[a]++
					claimDegree[b]++
				}
			}
		}

		sort.Slice(coEdges, func(i, j int) bool {
			if coEdges[i].Weight != coEdges[j].Weight {
				return coEdges[i].Weight > coEdges[j].Weight
			}
			if coEdges[i].Kind != coEdges[j].Kind {
				return coEdges[i].Kind < coEdges[j].Kind
			}
			if coEdges[i].Source != coEdges[j].Source {
				return coEdges[i].Source < coEdges[j].Source
			}
			return coEdges[i].Target < coEdges[j].Target
		})
		out.HierarchyEdgeCount = len(hierarchyEdges)
		out.TotalEdges = len(hierarchyEdges) + len(coEdges)
		edgeCap := maxNodes * 3
		if len(coEdges) > edgeCap {
			coEdges = coEdges[:edgeCap]
		}
		allEdges := append(hierarchyEdges, coEdges...)
		for _, e := range allEdges {
			if e.Weight > out.MaxWeight {
				out.MaxWeight = e.Weight
			}
			selected[e.Source].node.Degree++
			selected[e.Target].node.Degree++
		}
		out.Edges = allEdges

		nodes := make([]workspace.KnowledgeGraphNode, 0, len(selected))
		for _, acc := range selected {
			if acc.node.Degree == 0 {
				out.OrphanCount++
			}
			nodes = append(nodes, acc.node)
		}
		sort.Slice(nodes, func(i, j int) bool {
			if nodes[i].Count != nodes[j].Count {
				return nodes[i].Count > nodes[j].Count
			}
			return nodes[i].Name < nodes[j].Name
		})
		out.Nodes = nodes
		return nil
	})
	return out, err
}

func (s *State) ReadKnowledgeExport(ctx context.Context, scope memory.Scope) (workspace.KnowledgeExportBundle, error) {
	out := workspace.KnowledgeExportBundle{
		ExportedAt:   time.Now().UTC().Format(time.RFC3339),
		NodeMemories: map[string][]workspace.KnowledgeMemoryItem{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		if out.Handover, err = s.HandoverTx(ctx, tx, scope); err != nil {
			return err
		}
		reqs, err := s.AssistantRequirementsTx(ctx, tx, scope)
		if err != nil {
			return err
		}
		out.Requirements = reqs.Items

		dl, err := s.LibraryDeadlinesTx(ctx, tx, scope, workspace.DeadlineQuery{})
		if err != nil {
			return err
		}
		out.Deadlines = dl.Items

		tree, err := s.knowledgeTreeWithCachesTx(ctx, tx, scope, &dl, &reqs)
		if err != nil {
			return err
		}
		out.Tree = tree

		// Collect target node keys to export (bounded per category).
		wantKeys := map[string]bool{}
		addKeys := func(entries []workspace.KnowledgeTreeEntry, capNodes int) {
			for i, e := range entries {
				if capNodes > 0 && i >= capNodes {
					break
				}
				wantKeys[e.Key] = true
			}
		}
		addKeys(tree.Me, 0)
		addKeys(tree.Projects, 60)
		addKeys(tree.People, 60)
		addKeys(tree.Areas, 40)
		addKeys(tree.Places, 40)
		addKeys(tree.Topics, 60)

		if len(wantKeys) == 0 {
			return nil
		}

		// Single pass over active claims + memberships to build key -> top claim IDs without N+1 queries.
		owner := string(scope.OwnerID)
		mRows, err := tx.Query(ctx, `
WITH current_claims AS MATERIALIZED (
  SELECT r.id AS claim_id, r.version AS claim_version, c.category, c.memory_layer, c.subject_id, r.updated_at
  FROM memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
),
pairs AS (
  SELECT 'self:' || c.category AS key, c.claim_id, c.memory_layer, c.updated_at
  FROM current_claims c
  WHERE c.category IN ('identity', 'taste', 'rule', 'goal')
  UNION
  SELECT 'entity:' || cm.entity_id::text AS key, c.claim_id, c.memory_layer, c.updated_at
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version)
  UNION
  SELECT 'entity:' || c.subject_id::text AS key, c.claim_id, c.memory_layer, c.updated_at
  FROM current_claims c
  WHERE c.subject_id IS NOT NULL
  UNION
  SELECT 'place:' || cm.entity_id::text AS key, c.claim_id, c.memory_layer, c.updated_at
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version)
  WHERE cm.role = 'place'
)
SELECT key, claim_id::text, memory_layer
FROM pairs
ORDER BY updated_at DESC, claim_id::text`, owner)
		if err != nil {
			return err
		}
		keyClaimIDs := map[string][]string{}
		keyClaimSeen := map[string]map[string]bool{}
		layerByID := map[string]string{}
		uniqueIDs := []string{}
		uniqueSeen := map[string]bool{}
		for mRows.Next() {
			var k, cid, layer string
			if err := mRows.Scan(&k, &cid, &layer); err != nil {
				mRows.Close()
				return err
			}
			if !wantKeys[k] || len(keyClaimIDs[k]) >= 80 {
				continue
			}
			if keyClaimSeen[k] == nil {
				keyClaimSeen[k] = map[string]bool{}
			}
			if keyClaimSeen[k][cid] {
				continue
			}
			keyClaimSeen[k][cid] = true
			keyClaimIDs[k] = append(keyClaimIDs[k], cid)
			layerByID[cid] = layer
			if !uniqueSeen[cid] {
				uniqueSeen[cid] = true
				uniqueIDs = append(uniqueIDs, cid)
			}
		}
		if err := mRows.Err(); err != nil {
			mRows.Close()
			return err
		}
		mRows.Close()

		if len(uniqueIDs) == 0 {
			return nil
		}

		// Hydrate all unique exported claims in a single canonical ReadMemoriesTx call.
		var snap time.Time
		if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&snap); err != nil {
			return err
		}
		hydrated, err := s.ReadMemoriesTx(ctx, tx, scope, false, memoryread.MemoryReadOptions{
			IDs:      uniqueIDs,
			Snapshot: snap,
			Limit:    len(uniqueIDs),
		})
		if err != nil {
			return err
		}
		byID := make(map[string]workspace.KnowledgeMemoryItem, len(hydrated))
		for _, m := range hydrated {
			mentions := make([]string, 0, len(m.Mentions))
			for _, mn := range m.Mentions {
				mentions = append(mentions, mn.Name)
			}
			layer := layerByID[m.ID]
			if layer == "" {
				layer = "semantic"
			}
			byID[m.ID] = workspace.KnowledgeMemoryItem{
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
			}
		}
		for k, cids := range keyClaimIDs {
			items := make([]workspace.KnowledgeMemoryItem, 0, len(cids))
			for _, cid := range cids {
				if item, ok := byID[cid]; ok {
					items = append(items, item)
				}
			}
			out.NodeMemories[k] = items
		}
		return nil
	})
	return out, err
}
