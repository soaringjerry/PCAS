package usestore

import (
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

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
		u.Groups = slices.DeleteFunc(u.Groups, func(key string) bool { return denied[key] })
		before := u.ResidentIndexCount
		dst := u.Index[:0]
		for i, item := range u.Index {
			if !denied[item.Key] {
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
