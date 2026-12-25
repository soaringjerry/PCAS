package statestore

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

var _ workspace.KnowledgeRepoReader = (*State)(nil)
var _ workspace.KnowledgeIntelReader = (*State)(nil)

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
		Me:            []workspace.KnowledgeTreeEntry{},
		Projects:      []workspace.KnowledgeTreeEntry{},
		Organizations: []workspace.KnowledgeTreeEntry{},
		People:        []workspace.KnowledgeTreeEntry{},
		Areas:         []workspace.KnowledgeTreeEntry{},
		Places:        []workspace.KnowledgeTreeEntry{},
		Topics:        []workspace.KnowledgeTreeEntry{},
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
		Me:            []workspace.KnowledgeTreeEntry{},
		Projects:      []workspace.KnowledgeTreeEntry{},
		Organizations: []workspace.KnowledgeTreeEntry{},
		People:        []workspace.KnowledgeTreeEntry{},
		Areas:         []workspace.KnowledgeTreeEntry{},
		Places:        []workspace.KnowledgeTreeEntry{},
		Topics:        []workspace.KnowledgeTreeEntry{},
	}
	owner := string(scope.OwnerID)

	// 1. Aggregate layer & global stats in ONE single pass over active claims via FILTER.
	if err := tx.QueryRow(ctx, `
WITH active_claims AS (
  SELECT c.memory_layer
  FROM owner_memory_records r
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
  (SELECT count(*) FROM sources s JOIN owner_memory_records r ON (r.owner_id, r.id) = (s.owner_id, s.id) WHERE s.owner_id = $1 AND r.state = 'active'),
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
JOIN owner_memory_records r ON (r.owner_id, r.id, r.version) = (a.owner_id, a.entity_id, a.entity_version)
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
SELECT m.key, m.kind, m.name, coalesce(m.entity_id::text, ''), coalesce(er.short_id, 0), count(*),
  max(coalesce(rv.expressed_at, r.updated_at)),
  coalesce(ev.disambiguation->>'work_item_id', '')
FROM status_current_members m
JOIN owner_memory_records r ON (r.owner_id, r.id) = (m.owner_id, m.claim_id)
JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (m.owner_id, m.claim_id, m.claim_version)
LEFT JOIN owner_memory_records er ON m.entity_id IS NOT NULL AND (er.owner_id, er.id) = (m.owner_id, m.entity_id)
LEFT JOIN entity_versions ev ON er.id IS NOT NULL AND (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE m.owner_id = $1
GROUP BY m.key, m.kind, m.name, m.entity_id, er.short_id, ev.disambiguation->>'work_item_id'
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
		if err := gRows.Scan(&e.Key, &e.Kind, &e.Name, &e.EntityID, &e.ShortID, &e.Count, &latest, &workItemID); err != nil {
			gRows.Close()
			return out, err
		}
		if e.ShortID > 0 {
			e.ShortCode = memory.FormatEntityPointer(e.Kind, e.ShortID)
		} else if e.Kind == "self" {
			e.ShortCode = memory.FormatSelfPointer(e.Key)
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
  FROM owner_memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
)
SELECT c.claim_id::text, 'entity:' || ev.entity_id::text, ev.entity_type
FROM current_claims c
JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version)
JOIN owner_memory_records er ON (er.owner_id, er.id) = ($1, cm.entity_id) AND er.state = 'active'
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = ($1, er.id, er.version)
WHERE ev.entity_type IN ('topic', 'area')
UNION
SELECT c.claim_id::text, 'entity:' || ev.entity_id::text, ev.entity_type
FROM current_claims c
JOIN owner_memory_records er ON (er.owner_id, er.id) = ($1, c.subject_id) AND er.state = 'active'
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

	if err := loadKnowledgeTreeEntitiesTx(ctx, tx, owner, aliasMap, &out); err != nil {
		return out, err
	}
	return out, nil
}
