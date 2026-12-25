package usestore

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

const maxDirectoryLinksPerGroup = 3

// enrichDirectoryRelations attaches deterministic hierarchical parents
// (belongs_to / part_of) and up to 3 concise cross-chapter graph neighbor
// pointers (e.g. "TP78(AI)") from active entity_relations where both endpoints
// are visible non-vault directory entries.
func (u useUnit) enrichDirectoryRelations(ctx context.Context, agent workspace.Agent, groups []workspace.StatusCardRef) error {
	if len(groups) < 2 {
		return nil
	}
	var hasTable bool
	if err := u.tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=current_schema() AND c.relname='entity_relations')`).Scan(&hasTable); err != nil || !hasTable {
		return err
	}
	idxByEntityID := make(map[string]int, len(groups))
	entityIDs := make([]string, 0, len(groups))
	for i, g := range groups {
		if id, ok := strings.CutPrefix(g.Key, "entity:"); ok && memory.ID(id).Valid() {
			idxByEntityID[id] = i
			entityIDs = append(entityIDs, id)
		}
	}
	if len(entityIDs) < 2 {
		return nil
	}
	vaultGuard := "TRUE"
	if !memoryread.CanReadVault(agent.ID, u.store.DB) {
		vaultGuard = memoryread.OutsideVaultSQL("rel.owner_id", "rel.from_entity_id") + " AND " + memoryread.OutsideVaultSQL("rel.owner_id", "rel.to_entity_id")
	}
	rows, err := u.tx.Query(ctx, `SELECT rel.from_entity_id::text, rel.to_entity_id::text, rel.relation_type
 FROM entity_relations rel
 WHERE rel.owner_id = $1 AND rel.undone_at IS NULL
   AND rel.relation_type <> 'hypothesized_link'
   AND rel.from_entity_id = ANY($2::uuid[])
   AND rel.to_entity_id = ANY($2::uuid[])
   AND `+vaultGuard+`
 ORDER BY rel.confidence DESC, rel.relation_type, rel.from_entity_id, rel.to_entity_id`, u.owner(), entityIDs)
	if err != nil {
		return err
	}
	defer rows.Close()

	type edge struct{ from, to, relType string }
	var edges []edge
	for rows.Next() {
		var e edge
		if err := rows.Scan(&e.from, &e.to, &e.relType); err != nil {
			return err
		}
		if e.from != e.to {
			edges = append(edges, e)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(edges) == 0 {
		return nil
	}

	// Pass 1: assign hierarchical ParentKey from belongs_to / part_of.
	// Prefer area parents over project parents so projects & topics nest cleanly under chapters.
	parentRank := func(childKind, parentKind string, parentActive bool) int {
		switch childKind {
		case "project":
			if parentKind == "area" {
				return 3
			}
			if parentKind == "project" && parentActive {
				return 2
			}
			if parentKind == "project" {
				return 1
			}
		case "topic":
			if parentKind == "area" {
				return 3
			}
			if parentKind == "project" && parentActive {
				return 2
			}
		}
		return 0
	}
	bestParentRank := make(map[string]int)
	parentIDByChild := make(map[string]string)
	wouldCycle := func(childID, parentID string) bool {
		cur := parentID
		for hops := 0; hops < 8 && cur != ""; hops++ {
			if cur == childID {
				return true
			}
			cur = parentIDByChild[cur]
		}
		return false
	}
	for _, e := range edges {
		if e.relType != "belongs_to" && e.relType != "part_of" {
			continue
		}
		ci, cok := idxByEntityID[e.from]
		pi, pok := idxByEntityID[e.to]
		if !cok || !pok {
			continue
		}
		rank := parentRank(groups[ci].Kind, groups[pi].Kind, groups[pi].Active)
		if rank == 0 || rank <= bestParentRank[e.from] || wouldCycle(e.from, e.to) {
			continue
		}
		bestParentRank[e.from] = rank
		parentIDByChild[e.from] = e.to
		groups[ci].ParentKey = groups[pi].Key
	}

	// Pass 2: collect up to 3 cross-chapter neighbor pointers per entity,
	// excluding direct parent-child links already shown by indentation.
	neighbors := map[int][]int{}
	seenPair := map[[2]int]bool{}
	addNeighbor := func(srcIdx, dstIdx int) {
		if srcIdx == dstIdx {
			return
		}
		if groups[srcIdx].ParentKey == groups[dstIdx].Key || groups[dstIdx].ParentKey == groups[srcIdx].Key {
			return
		}
		if groups[dstIdx].ShortCode == "" {
			return
		}
		pair := [2]int{srcIdx, dstIdx}
		if seenPair[pair] {
			return
		}
		seenPair[pair] = true
		neighbors[srcIdx] = append(neighbors[srcIdx], dstIdx)
	}
	for _, e := range edges {
		fi, fok := idxByEntityID[e.from]
		ti, tok := idxByEntityID[e.to]
		if !fok || !tok {
			continue
		}
		addNeighbor(fi, ti)
		if e.relType == "related_to" || e.relType == "uses" || e.relType == "depends_on" || e.relType == "works_on" {
			addNeighbor(ti, fi)
		}
	}
	for srcIdx, dstList := range neighbors {
		if len(dstList) > maxDirectoryLinksPerGroup {
			slices.SortFunc(dstList, func(a, b int) int {
				return cmp.Or(
					cmp.Compare(groups[b].Count, groups[a].Count),
					cmp.Compare(groups[a].ShortID, groups[b].ShortID),
					cmp.Compare(groups[a].Key, groups[b].Key),
				)
			})
			dstList = dstList[:maxDirectoryLinksPerGroup]
		}
		// Keep rendered cross-chapter neighbor order independent of live memory
		// counts so extraction increments do not shuffle BP2 directory text.
		slices.SortFunc(dstList, func(a, b int) int {
			return cmp.Or(
				cmp.Compare(groups[a].ShortID, groups[b].ShortID),
				cmp.Compare(groups[a].Name, groups[b].Name),
				cmp.Compare(groups[a].Key, groups[b].Key),
			)
		})
		links := make([]string, 0, len(dstList))
		for _, di := range dstList {
			links = append(links, groups[di].ShortCode+"("+groups[di].Name+")")
		}
		groups[srcIdx].Links = links
	}
	return nil
}

// A directory proposal is not a receipt for the underlying entity. Resolve
// versions in the same transaction as the names and preserve directory order.
func (s *Use) observeDirectory(ctx context.Context, tx pgx.Tx, owner memory.ID, agent string, ranked []workspace.Memory, u *UseContext) error {
	g := memory.GatewayFrom(ctx)
	if g == nil {
		return nil
	}
	var ids []string
	proposed := map[string]bool{}
	indexed := map[string]bool{}
	add := func(key string) {
		if id, ok := strings.CutPrefix(key, "entity:"); ok && memory.ID(id).Valid() {
			ids = append(ids, id)
		}
	}
	for _, key := range u.Groups {
		add(key)
		proposed[key] = true
	}
	for _, item := range u.Index {
		if !proposed[item.Key] {
			add(item.Key)
		}
		indexed[item.Key] = true
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT r.id::text, r.version, CASE WHEN `+memoryread.OutsideVaultSQL("r.owner_id", "r.id")+` THEN r.privacy_drawer ELSE 'vault' END
 FROM owner_memory_records r WHERE r.owner_id=$1 AND r.kind='entity' AND r.state='active' AND r.id=ANY($2::uuid[])`, string(owner), ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	entities := map[string]memory.ContextEvent{}
	for rows.Next() {
		e := memory.ContextEvent{Source: "plan_entity", Ref: memory.Ref{Kind: memory.EntityKind}}
		if err = rows.Scan(&e.Ref.ID, &e.Ref.Version, &e.Drawer); err != nil {
			return err
		}
		entities["entity:"+string(e.Ref.ID)] = e
	}
	if err = rows.Err(); err != nil {
		return err
	}

	// ChooseGroups scores both explicit membership and mentions. Keep every
	// contributing path, without manufacturing a parent for a pinned project.
	parents := map[string][]memory.Ref{}
	for _, m := range ranked {
		ref := memory.Ref{ID: memory.ID(m.ID), Kind: memory.ClaimKind, Version: m.Version}
		if !g.Active(ref) || !g.CanExpand(ref) {
			continue
		}
		for _, group := range m.Groups {
			parents["entity:"+group.EntityID] = append(parents["entity:"+group.EntityID], ref)
		}
		for _, mention := range m.Mentions {
			parents["entity:"+mention.EntityID] = append(parents["entity:"+mention.EntityID], ref)
		}
	}
	denied := map[string]bool{}
	seen := map[string]bool{}
	check := func(key string) {
		if seen[key] || !strings.HasPrefix(key, "entity:") {
			return
		}
		seen[key] = true
		e, ok := entities[key]
		if !ok {
			denied[key] = true
			return
		}
		if e.Drawer == "vault" && !memoryread.CanReadVault(agent, s.DB) {
			g.Block(memory.ContextEvent{Source: e.Source, Ref: e.Ref, Drawer: "vault", Actor: "privacy_guard", Reason: "vault_blocked"})
			modelcall.CountFilteredRef(ctx, e.Ref)
			denied[key] = true
			return
		}
		if !proposed[key] && e.Drawer != "vault" {
			return
		}
		accepted := false
		if len(parents[key]) == 0 {
			accepted = g.Admit(e)
		} else {
			for _, parent := range parents[key] {
				e.ParentRef = parent
				accepted = g.Admit(e) || accepted
			}
		}
		if !accepted {
			denied[key] = true
		} else if !indexed[key] {
			g.Evict(memory.ContextEvent{Ref: e.Ref, Source: e.Source, Actor: "budget_trim", Reason: "over_budget"})
		}
	}
	for _, key := range u.Groups {
		check(key)
	}
	for _, item := range u.Index {
		check(item.Key)
	}
	if len(denied) > 0 {
		deniedPrefixes := map[string]bool{}
		for _, item := range u.Index {
			if denied[item.Key] && item.ShortCode != "" {
				deniedPrefixes[item.ShortCode+"("] = true
			}
		}
		u.Groups = slices.DeleteFunc(u.Groups, func(key string) bool { return denied[key] })
		before := u.ResidentIndexCount
		dst := u.Index[:0]
		for i, item := range u.Index {
			if !denied[item.Key] {
				if denied[item.ParentKey] {
					item.ParentKey = ""
				}
				if len(item.Links) > 0 && len(deniedPrefixes) > 0 {
					item.Links = slices.DeleteFunc(slices.Clone(item.Links), func(l string) bool {
						for pfx := range deniedPrefixes {
							if strings.HasPrefix(l, pfx) {
								return true
							}
						}
						return false
					})
				}
				dst = append(dst, item)
			} else if i < before {
				u.ResidentIndexCount--
			}
		}
		u.Index = dst
		if denied[u.ProjectGroup] {
			u.ProjectGroup = ""
		}
	}
	return nil
}
