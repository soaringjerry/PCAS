package deskstore

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/accessstore"
	"github.com/soaringjerry/PCAS/internal/postgres/evidencestore"
	"github.com/soaringjerry/PCAS/internal/postgres/intakestore"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
	"github.com/soaringjerry/PCAS/internal/postgres/usestore"
	"github.com/soaringjerry/PCAS/internal/postgres/workspacestore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
	"github.com/soaringjerry/PCAS/internal/workspace/secretary"
)

// inputUnit is the storage of the context and the model input of one turn.
// secretary.Gather and secretary.Compose decide; inputUnit reads and writes.
type inputUnit struct {
	store *Desk
	tx    pgx.Tx
	scope memory.Scope
	agent string
	// These snapshots live only through Gather and Compose. Verification and
	// writeback always read the transaction again.
	raw      map[string]workspace.Item
	visible  map[string]accessstore.SanitizedItem
	versions map[string][]int

	ranked        []workspace.Memory
	hydrated      map[string]workspace.Memory
	hydratedAgent string
	useCache      *usestore.UseCache
	question      string
	readable      map[memory.Ref]bool
	readableThing string
}

var _ secretary.InputUnit = (*inputUnit)(nil)

func (u *inputUnit) compose(ctx context.Context, req workspace.DeskTurnRequest, c *secretary.Context, search secretary.Recall) (string, map[string]workspace.Memory, error) {
	u.question = req.Text
	var ids []string
	for _, turn := range c.History {
		if turn.Text == "" {
			continue
		}
		for _, receipt := range turn.Receipts {
			if receipt.ThingID != nil {
				ids = append(ids, *receipt.ThingID)
			}
		}
	}
	if err := u.prefetch(ctx, ids); err != nil {
		return "", nil, err
	}
	return secretary.Compose(ctx, u, req, c, search, u.store.BusinessNow())
}

func (u *inputUnit) owner() string    { return string(u.scope.OwnerID) }
func (u *inputUnit) Owner() memory.ID { return u.scope.OwnerID }

func (u *inputUnit) DefaultAgent() (string, bool) {
	if u.store.Models == nil {
		return "", false
	}
	agents, err := kernel.QueryDocuments[workspace.Agent](context.Background(), u.tx, "SELECT document FROM workspace_agents WHERE owner_id=$1 ORDER BY id", u.owner())
	enabled := map[string]bool{}
	var fallbackEnabled string
	if err == nil {
		for _, a := range agents {
			if a.Enabled && a.Channel != "manual" && u.store.ModelAvailable(a.ID) {
				enabled[a.ID] = true
				if fallbackEnabled == "" {
					fallbackEnabled = a.ID
				}
			}
		}
	}
	// Prefer the Tier-1 "日常对话前台" route when it is enabled and available.
	if sec, ok := u.store.Models.(interface{ SecretaryID() string }); ok {
		if id := sec.SecretaryID(); id != "" && enabled[id] {
			return id, true
		}
	}
	ext := u.store.Models.ExtractionID()
	if ext != "" && enabled[ext] {
		return ext, true
	}
	if fallbackEnabled != "" {
		return fallbackEnabled, true
	}
	return ext, true
}

func (u *inputUnit) Agent(ctx context.Context, id string) (workspace.Agent, error) {
	a, err := kernel.QueryDocument[workspace.Agent](ctx, u.tx, "SELECT document FROM workspace_agents WHERE owner_id=$1 AND id=$2", u.owner(), id)
	if err == nil {
		memory.GatewayFrom(ctx).SetVaultAllowed(memoryread.CanReadVault(a.ID, u.store.DB))
	}
	return a, err
}

func (u *inputUnit) Available(agent string) bool { return u.store.ModelAvailable(agent) }

func (u *inputUnit) Settings(ctx context.Context) (workspace.Settings, error) {
	return kernel.QueryDocument[workspace.Settings](ctx, u.tx, "SELECT settings FROM workspace_owners WHERE owner_id=$1", u.owner())
}

func (u *inputUnit) OpenTasks(ctx context.Context, agent string, limit int) ([]workspace.Item, []memory.Ref, error) {
	tasks, err := kernel.QueryDocuments[workspace.Item](ctx, u.tx, "SELECT document FROM work_items WHERE owner_id=$1 AND kind='task' AND status IN ('todo','doing','waiting') ORDER BY created_at,id LIMIT $2", u.owner(), limit)
	if err != nil {
		return nil, nil, err
	}
	if u.agent != agent {
		u.agent = agent
		u.raw, u.visible, u.readable = nil, nil, nil
	}
	if err := u.cacheItems(ctx, tasks); err != nil {
		return nil, nil, err
	}
	dependencies := []memory.Ref{}
	for i, task := range tasks {
		v := u.visible[task.ID]
		tasks[i] = v.Item
		dependencies = append(dependencies, v.Dependencies...)
	}
	return tasks, dependencies, nil
}

func (u *inputUnit) ActiveProjects(ctx context.Context, limit int) ([]workspace.Item, error) {
	projects, err := kernel.QueryDocuments[workspace.Item](ctx, u.tx, "SELECT document FROM work_items WHERE owner_id=$1 AND kind='project' AND status='active' ORDER BY created_at,id LIMIT $2", u.owner(), limit)
	if err != nil {
		return nil, err
	}
	// ProjectMeaning is a display value. Preserve the stored goal for CAS.
	if err := u.cacheItems(ctx, projects); err != nil {
		return nil, err
	}
	goals, err := workspacestore.ProjectGoalEvidenceTx(ctx, u.tx, u.scope.OwnerID, memoryread.CanReadVault(u.agent, u.store.DB))
	if err != nil {
		return nil, err
	}
	for i := range projects {
		p := &projects[i]
		excerpt := ""
		if u.visible[p.ID].Withheld {
			p.Goal = ""
			continue
		}
		if p.Creation != nil && p.Creation.Source != nil {
			excerpt = p.Creation.Source.Excerpt
		}
		p.Goal = workspacestore.ProjectMeaning(p.Goal, excerpt, goals[p.ID])
	}
	return projects, nil
}

func (u *inputUnit) RecentIdeas(ctx context.Context, limit int) ([]workspace.Item, error) {
	items, err := kernel.QueryDocuments[workspace.Item](ctx, u.tx, "SELECT document FROM (SELECT document,created_at,id FROM work_items WHERE owner_id=$1 AND kind='idea' ORDER BY created_at DESC,id DESC LIMIT $2) recent ORDER BY created_at,id", u.owner(), limit)
	if err != nil {
		return nil, err
	}
	return items, u.cacheItems(ctx, items)
}

func (u *inputUnit) RecentItems(ctx context.Context, conversation string, limit int) ([]workspace.Item, error) {
	items, err := kernel.QueryDocuments[workspace.Item](ctx, u.tx, `SELECT w.document FROM work_items w JOIN (
 SELECT c->>'id' AS id,max(l.created_at) AS at FROM action_log l JOIN desk_turns t ON (t.owner_id,t.id)=(l.owner_id,l.turn_id)
 CROSS JOIN LATERAL jsonb_array_elements(l.changes) c
 WHERE l.owner_id=$1 AND t.conversation_id=$2 AND l.undone_at IS NULL AND c->>'table'='work_items' GROUP BY c->>'id'
 ) r ON r.id=w.id::text WHERE w.owner_id=$1 ORDER BY r.at DESC,w.created_at,w.id LIMIT $3`, u.owner(), conversation, limit)
	if err != nil {
		return nil, err
	}
	return items, u.cacheItems(ctx, items)
}

// The list queries already returned complete documents. Keep the first
// snapshot when a task or project also appears in the recent list.
func (u *inputUnit) cacheItems(ctx context.Context, items []workspace.Item) error {
	if u.raw == nil {
		u.raw = make(map[string]workspace.Item)
		u.visible = make(map[string]accessstore.SanitizedItem)
	}
	var fresh []workspace.Item
	for i, item := range items {
		id := strings.ToLower(item.ID)
		if raw, ok := u.raw[id]; ok && raw.ID != "" {
			items[i] = raw
			continue
		}
		fresh = append(fresh, item)
	}
	results, err := accessstore.SanitizeItemsBatchTx(ctx, u.tx, u.scope, u.agent, fresh, u.store.DB)
	if err != nil {
		return err
	}
	for i, result := range results {
		u.raw[strings.ToLower(fresh[i].ID)] = fresh[i]
		u.visible[result.Item.ID] = result
	}
	return nil
}

// Receipts and handover evidence can refer to deleted items. Cache misses
// too, leaving the caller to decide whether a missing item is an error.
func (u *inputUnit) prefetch(ctx context.Context, ids []string) error {
	var missing []string
	seen := make(map[string]bool)
	for _, id := range ids {
		id = strings.ToLower(id)
		if _, found := u.raw[id]; !found && !seen[id] && memory.ID(id).Valid() {
			seen[id] = true
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	items, err := itemstore.GetItemsByIDsTx(ctx, u.tx, u.scope, missing)
	if err != nil {
		return err
	}
	if err := u.cacheItems(ctx, items); err != nil {
		return err
	}
	for _, id := range missing {
		if _, ok := u.raw[id]; !ok {
			u.raw[id] = workspace.Item{}
		}
	}
	return nil
}

func (u *inputUnit) Item(ctx context.Context, id string) (workspace.Item, error) {
	id = strings.ToLower(id)
	if _, ok := u.raw[id]; !ok {
		if !memory.ID(id).Valid() {
			return workspace.Item{}, memory.ErrInvalid
		}
		if err := u.prefetch(ctx, []string{id}); err != nil {
			return workspace.Item{}, err
		}
	}
	item := u.raw[id]
	if item.ID == "" {
		return workspace.Item{}, memory.ErrNotFound
	}
	return item, nil
}

func (u *inputUnit) Sanitize(ctx context.Context, agent string, item workspace.Item) (workspace.Item, []memory.Ref, error) {
	if v, ok := u.visible[item.ID]; ok && agent == u.agent {
		clean := v.Item
		if !v.Withheld {
			clean.Goal = item.Goal
		}
		return clean, v.References(item), nil
	}
	return accessstore.SanitizeItemTx(ctx, u.tx, u.scope, agent, item, u.store.DB)
}

func (u *inputUnit) OpenTasksByProject(ctx context.Context) (map[string]int, error) {
	return u.counts(ctx, "SELECT project_id::text,count(*) FROM work_items WHERE owner_id=$1 AND kind='task' AND status IN ('todo','doing','waiting') AND project_id IS NOT NULL GROUP BY project_id")
}

func (u *inputUnit) Open(ctx context.Context) (map[string]int, error) {
	return u.counts(ctx, `SELECT kind,count(*) FROM work_items WHERE owner_id=$1 AND ((kind='task' AND status IN ('todo','doing','waiting')) OR (kind='project' AND status='active') OR kind='idea') GROUP BY kind`)
}

// counts reads rows of a key and a count of the owner.
func (u *inputUnit) counts(ctx context.Context, sql string) (map[string]int, error) {
	rows, err := u.tx.Query(ctx, sql, u.owner())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var key string
		var count int
		if err := rows.Scan(&key, &count); err != nil {
			return nil, err
		}
		counts[key] = count
	}
	return counts, rows.Err()
}

func (u *inputUnit) Turns(ctx context.Context, conversation string, limit int, agent string, thing *string, dependencies *[]memory.Ref) ([]workspace.SecretaryTurn, error) {
	stored, err := u.store.DeskTurnsTx(ctx, u.tx, u.scope, conversation, limit, agent, thing, dependencies)
	return stored.Turns, err
}

func (u *inputUnit) RecentItemCount(ctx context.Context, conversation string) (int, error) {
	var recent int
	err := u.tx.QueryRow(ctx, `SELECT count(DISTINCT w.id) FROM action_log l JOIN desk_turns t ON(t.owner_id,t.id)=(l.owner_id,l.turn_id) CROSS JOIN LATERAL jsonb_array_elements(l.changes) c JOIN work_items w ON w.owner_id=l.owner_id AND w.id::text=c->>'id' WHERE l.owner_id=$1 AND t.conversation_id=$2 AND l.undone_at IS NULL AND c->>'table'='work_items'`, u.owner(), conversation).Scan(&recent)
	return recent, err
}

func (u *inputUnit) TurnCount(ctx context.Context, conversation string) (int, error) {
	var turns int
	err := u.tx.QueryRow(ctx, "SELECT count(*) FROM desk_turns WHERE owner_id=$1 AND conversation_id=$2 AND response IS NOT NULL", u.owner(), conversation).Scan(&turns)
	return turns, err
}

func (u *inputUnit) Overflow(ctx context.Context, reason string, count int) error {
	if count <= 0 {
		return nil
	}
	return kernel.StageEvent(ctx, u.tx, u.scope.OwnerID, "secretary", "overflow", reason, count)
}

func (u *inputUnit) Studio(ctx context.Context) (bool, error) {
	return workspacestore.StudioInstalledTx(ctx, u.tx)
}

func (u *inputUnit) Documents(ctx context.Context, thing *string) ([]workspace.Doc, error) {
	rows, err := u.tx.Query(ctx, `SELECT d.document, ARRAY(
 SELECT version FROM document_versions v WHERE v.owner_id=d.owner_id AND v.document_id=d.id ORDER BY version DESC)
 FROM work_documents d JOIN work_items w ON(w.owner_id,w.id)=(d.owner_id,d.thing_id)
 WHERE d.owner_id=$1 AND `+accessstore.DocumentVisibleSQL(u.agent, u.store.DB)+` AND ($2::uuid IS NULL OR w.id=$2 OR w.project_id=$2 OR w.project_id=(SELECT CASE WHEN kind='project' THEN id ELSE project_id END FROM work_items WHERE owner_id=$1 AND id=$2)) ORDER BY d.document->>'updatedAt' DESC,d.id`, u.owner(), thing)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	docs := []workspace.Doc{}
	u.versions = map[string][]int{}
	var ids []string
	for rows.Next() {
		var doc workspace.Doc
		var versions []int
		if err := rows.Scan(&doc, &versions); err != nil {
			return nil, err
		}
		docs = append(docs, doc)
		u.versions[doc.ID] = versions
		ids = append(ids, doc.ThingID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return docs, u.prefetch(ctx, ids)
}

func (u *inputUnit) DocumentVersions(ctx context.Context, id string) ([]int, error) {
	if versions, ok := u.versions[id]; ok {
		return versions, nil
	}
	return kernel.QueryDocuments[int](ctx, u.tx, `SELECT to_jsonb(version) FROM document_versions WHERE owner_id=$1 AND document_id=$2 ORDER BY version DESC`, u.owner(), id)
}

func (u *inputUnit) Tier(ctx context.Context) string { return usestore.MemoryTier(ctx, "", "") }

func (u *inputUnit) StartUse(ctx context.Context) (contextbuilder.UseContext, error) {
	return u.store.StartSecretaryUseTx(ctx, u.tx, u.scope)
}

func (u *inputUnit) Memories(ctx context.Context, agent string, ids []string) ([]workspace.Memory, error) {
	ms, err := u.store.ReadMemoriesTx(ctx, u.tx, memory.Scope{OwnerID: u.scope.OwnerID, PrincipalID: agent}, true, memoryread.MemoryReadOptions{IDs: ids, UseCurrent: true})
	if err != nil {
		return nil, err
	}
	if u.hydratedAgent != agent {
		u.hydratedAgent = agent
		u.hydrated = make(map[string]workspace.Memory, len(ms))
	} else if u.hydrated == nil {
		u.hydrated = make(map[string]workspace.Memory, len(ms))
	}
	for _, m := range ms {
		u.hydrated[m.ID] = m
	}
	return ms, nil
}

func (u *inputUnit) PrefetchStaticUse(ctx context.Context, agent workspace.Agent, thing *string, installed bool) error {
	if !installed {
		return nil
	}
	cache, err := u.store.PrefetchStaticUseTx(ctx, u.tx, u.scope, agent, thing)
	if err != nil {
		return err
	}
	u.useCache = cache
	return nil
}

func (u *inputUnit) FinishUse(ctx context.Context, agent workspace.Agent, thing *string, text string, ranked []workspace.Memory, use *contextbuilder.UseContext) error {
	cache := u.useCache
	if u.hydratedAgent == agent.ID && len(u.hydrated) > 0 {
		if cache == nil {
			cache = &usestore.UseCache{}
		}
		cache.Preloaded = u.hydrated
	}
	if err := u.store.FinishUseContextCachedTx(ctx, u.tx, u.scope, agent, thing, text, ranked, use, cache); err != nil {
		return err
	}
	// Only the fallback memory view calls Readable. Wait for its first
	// request before loading the grants for all recalled claims.
	u.ranked = ranked
	h := use.ProjectHandover
	if h == nil || h.WrittenAt == nil {
		return nil
	}
	var ids []string
	for _, section := range [][]workspace.ProjectSentence{h.Conclusion, h.Blockers, h.NextSteps} {
		for _, sentence := range section {
			for _, ref := range sentence.Evidence {
				if ref.Kind == "item" {
					ids = append(ids, ref.ID)
				}
			}
		}
	}
	return u.prefetch(ctx, ids)
}

func (u *inputUnit) Readable(ctx context.Context, thing, agent string, ref memory.Ref) bool {
	if agent == u.agent && u.readable == nil && len(u.ranked) > 0 {
		sets := make([][]memory.Ref, len(u.ranked))
		for i, m := range u.ranked {
			sets[i] = []memory.Ref{{ID: memory.ID(m.ID), Version: m.Version, Kind: memory.ClaimKind}}
		}
		u.readableThing = thing
		u.readable = make(map[memory.Ref]bool, len(sets))
		allowed, err := accessstore.VerifyReferenceSetsTx(ctx, u.tx, u.scope, agent, thing, sets)
		if err == nil {
			for i, set := range sets {
				u.readable[set[0]] = allowed[i]
			}
		}
	}
	if allowed, ok := u.readable[ref]; ok && agent == u.agent && thing == u.readableThing {
		return allowed
	}
	return accessstore.VerifyRunTx(ctx, u.tx, u.scope, workspace.Run{ThingID: thing, AgentID: agent, ContextVersions: []memory.Ref{ref}}) == nil
}

func (u *inputUnit) HistoryRequests(ctx context.Context, conversation string) ([]string, error) {
	return kernel.QueryDocuments[string](ctx, u.tx, "SELECT to_jsonb(request_id::text) FROM desk_turns WHERE owner_id=$1 AND conversation_id=$2 AND question!='' AND request_id IS NOT NULL", u.owner(), conversation)
}

func (u *inputUnit) Sources(ctx context.Context, agent string, thing *string, excerpts []memory.RecallExcerpt, historyRequests []string, segments, characters int) ([]memory.RecallExcerpt, error) {
	return intakestore.TeamSourceExcerptsTx(ctx, u.tx, u.scope, agent, thing, excerpts, historyRequests, segments, characters, u.store.DB)
}

func (u *inputUnit) Evidence(ctx context.Context, agent string, thing *string, claims []contextbuilder.Claim, batch bool) ([]contextbuilder.EvidenceGroup, []string, error) {
	if batch {
		ctx = context.WithValue(ctx, evidencestore.UseEvidenceBatchKey{}, true)
	}
	return evidencestore.EvidenceContextsTx(ctx, u.tx, u.scope, agent, thing, claims, u.store.DB)
}

func (u *inputUnit) UseMemories(ctx context.Context, agent workspace.Agent, thing *string, ids []string) ([]workspace.Memory, error) {
	return u.store.UseMemoriesTx(ctx, u.tx, u.scope, agent, thing, ids)
}

func (u *inputUnit) ContextAnchor(ctx context.Context, projectID string, agent workspace.Agent, thing *string) (roles.ContextAnchor, error) {
	var claimIDs []string
	for _, m := range u.ranked[:min(8, len(u.ranked))] {
		if memory.ID(m.ID).Valid() {
			claimIDs = append(claimIDs, m.ID)
		}
	}
	access := statestore.EvidenceAccess{
		DB:             u.store.DB,
		Scope:          u.scope,
		Agent:          agent,
		Thing:          thing,
		FocusQuery:     u.question,
		RecalledClaims: claimIDs,
		Skins:          u.store.Skins,
		Reader:         u.store,
	}
	return access.ReadContextAnchorTx(ctx, u.tx, "secretary", projectID)
}
