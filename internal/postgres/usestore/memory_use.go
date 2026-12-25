package usestore

import (
	"context"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/postgres/accessstore"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
	"github.com/soaringjerry/PCAS/internal/postgres/workspacestore"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type memoryTierKey struct{}

// WithMemoryTier fixes the tier for offline evaluation. There is no user switch.
func WithMemoryTier(ctx context.Context, tier string) context.Context {
	return context.WithValue(ctx, memoryTierKey{}, tier)
}
func MemoryTier(ctx context.Context, text, fallback string) string {
	if tier, _ := ctx.Value(memoryTierKey{}).(string); kernel.OneOf(tier, "light", "medium", "heavy") {
		return tier
	}
	return fallback
}

type (
	UseCoverage = contextbuilder.Coverage
	UseContext  = contextbuilder.UseContext
)

func libraryInstalledTx(ctx context.Context, tx pgx.Tx) (bool, error) {
	// Legacy fixtures must not resolve a newer view from the public search path.
	var installed bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=current_schema() AND c.relname='claim_revisions' AND a.attname='category' AND NOT a.attisdropped)`).Scan(&installed)
	return installed, err
}

// StartSecretaryUseTx reads the current handover in the turn transaction.
// FinishUse replaces the entire index with agent-visible groups before use.
func (s *Use) StartSecretaryUseTx(ctx context.Context, tx pgx.Tx, scope memory.Scope) (UseContext, error) {
	u := UseContext{Coverage: &UseCoverage{}}
	var err error
	u.Installed, err = libraryInstalledTx(ctx, tx)
	if err != nil || !u.Installed {
		return u, err
	}
	u.Handover, err = s.HandoverTx(ctx, tx, scope)
	u.Ready = strings.TrimSpace(u.Handover.Body) != ""
	return u, err
}

func (s *Use) StartUseContextTx(ctx context.Context, tx pgx.Tx, scope memory.Scope) (UseContext, error) {
	u, err := s.StartSecretaryUseTx(ctx, tx, scope)
	if err != nil || !u.Installed {
		return u, err
	}
	groups, err := s.MemoryGroupsTx(ctx, tx, scope)
	if err != nil {
		return u, err
	}
	for _, g := range groups.Items {
		u.Index = append(u.Index, workspace.StatusCardRef{Key: g.Key, Kind: g.Kind, Name: g.Name, Count: g.Count})
	}
	return u, nil
}

// Access, exclusions and destination scope are checked in one set, not per memory.
func (s *Use) UseMemoriesTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, agent workspace.Agent, thing *string, ids []string) ([]workspace.Memory, error) {
	return s.agentMemoriesTx(ctx, tx, scope, agent, thing, ids, false, nil)
}

// RetiredMemoriesTx reads the retired head revision with the same grant,
// destination and trust policy as a current memory.
func (s *Use) RetiredMemoriesTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, agent workspace.Agent, thing *string, ids []string) ([]workspace.Memory, error) {
	return s.agentMemoriesTx(ctx, tx, scope, agent, thing, ids, true, nil)
}

func (s *Use) agentMemoriesTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, agent workspace.Agent, thing *string, ids []string, retired bool, preloaded map[string]workspace.Memory) ([]workspace.Memory, error) {
	if len(ids) == 0 {
		return []workspace.Memory{}, nil
	}
	claims, err := kernel.QueryDocuments[memory.Ref](ctx, tx, `SELECT jsonb_build_object('id',c.claim_id,'kind','claim','version',c.version) FROM claim_revisions c JOIN owner_memory_records r ON(r.owner_id,r.id,r.version)=(c.owner_id,c.claim_id,c.version)
 WHERE c.owner_id=$1 AND c.claim_id=ANY($2::uuid[]) AND `+accessstore.TeamClaimVisibleSQL("c", "$4", "$3"), string(scope.OwnerID), ids, thing, agent.ID)
	if err != nil {
		return nil, err
	}
	allowed := make([]string, 0, len(claims))
	for _, claim := range claims {
		allowed = append(allowed, string(claim.ID))
	}
	vault, err := memoryread.VaultIDsTx(ctx, tx, s.DB, scope.OwnerID, agent.ID, allowed)
	if err != nil {
		return nil, err
	}
	if len(vault) > 0 {
		visible := allowed[:0]
		for _, claim := range claims {
			if !vault[claim.ID] {
				visible = append(visible, string(claim.ID))
			} else {
				modelcall.CountFilteredRef(ctx, claim)
			}
		}
		allowed = visible
	}
	var ms []workspace.Memory
	if !retired && len(preloaded) > 0 {
		missing := make([]string, 0, len(allowed))
		reused := make([]workspace.Memory, 0, len(allowed))
		for _, id := range allowed {
			if m, ok := preloaded[id]; ok {
				reused = append(reused, m)
			} else {
				missing = append(missing, id)
			}
		}
		if len(missing) > 0 {
			fetched, err := s.ReadMemoriesTx(ctx, tx, memory.Scope{OwnerID: scope.OwnerID, PrincipalID: agent.ID}, true, memoryread.MemoryReadOptions{UseCurrent: true, IDs: missing})
			if err != nil {
				return nil, err
			}
			ms = append(reused, fetched...)
		} else {
			ms = reused
		}
	} else {
		ms, err = s.ReadMemoriesTx(ctx, tx, memory.Scope{OwnerID: scope.OwnerID, PrincipalID: agent.ID}, !retired, memoryread.MemoryReadOptions{UseCurrent: !retired, IDs: allowed, Query: workspace.MemoryQuery{Retired: retired}})
		if err != nil {
			return nil, err
		}
	}
	pol, polConfigured, err := memoryread.ReadMemoryPolicyTx(ctx, tx, scope.OwnerID)
	if err != nil {
		return nil, err
	}
	var blockedByConnector map[string]bool
	var agentTrustTier string
	if polConfigured {
		isLocal := agent.Channel == "local"
		agentTrustTier = pol.ResolveModelTrustTier(agent.ID, agent.Channel, isLocal)
		if !pol.CanReadSensitive(agentTrustTier) && len(pol.Sensitivity.SensitiveConnectors) > 0 && len(ms) > 0 {
			claimIDs := make([]string, 0, len(ms))
			for _, m := range ms {
				claimIDs = append(claimIDs, m.ID)
			}
			cRows, cErr := tx.Query(ctx, `SELECT DISTINCT e.target_id::text
 FROM evidence e
 JOIN sources src ON (src.owner_id, src.id) = (e.owner_id, e.source_id)
 WHERE e.owner_id = $1 AND e.target_id = ANY($2::uuid[]) AND src.connector = ANY($3::text[])`,
				string(scope.OwnerID), claimIDs, pol.Sensitivity.SensitiveConnectors)
			if cErr != nil {
				return nil, cErr
			}
			blockedByConnector = map[string]bool{}
			for cRows.Next() {
				var cid string
				if sErr := cRows.Scan(&cid); sErr != nil {
					cRows.Close()
					return nil, sErr
				}
				blockedByConnector[cid] = true
			}
			if rErr := cRows.Err(); rErr != nil {
				cRows.Close()
				return nil, rErr
			}
			cRows.Close()
		}
	}
	var blocked map[string]bool
	if retired {
		f, err := statestore.LoadGraphSensitivityFilterForAgentTx(ctx, tx, scope.OwnerID, agent)
		if err != nil {
			return nil, err
		}
		blocked, err = statestore.BlockedEvidenceClaimsTx(ctx, tx, string(scope.OwnerID), allowed, f)
		if err != nil {
			return nil, err
		}
	}
	out := []workspace.Memory{}
	for _, m := range ms {
		if blocked[m.ID] || !contextbuilder.MemoryKindAllowed(m, agent) || (m.Retired != "") != retired {
			continue
		}
		if polConfigured {
			if !pol.TrustAllowedForChat(m.Acquisition, m.Confirmation) {
				continue
			}
			if !pol.CanReadSensitive(agentTrustTier) && pol.HasSensitivityRules() {
				if blockedByConnector[m.ID] {
					continue
				}
				if len(pol.Sensitivity.SensitiveGroups) > 0 {
					groupKeys := make([]string, 0, len(m.Groups)+1)
					for _, g := range m.Groups {
						if g.EntityID != "" {
							groupKeys = append(groupKeys, "entity:"+g.EntityID)
						}
					}
					if m.Category != "" && m.Category != "unknown" {
						groupKeys = append(groupKeys, "self:"+m.Category)
					}
					if pol.IsSensitiveMemory(groupKeys, nil) {
						continue
					}
				}
			}
		}
		out = append(out, m)
	}
	return out, nil
}

// FinishUseContextTx completes the memory that a turn or a run is given.
// contextbuilder.FinishUse decides; useUnit reads.
func (s *Use) FinishUseContextTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, agent workspace.Agent, thing *string, _ string, ranked []workspace.Memory, u *UseContext) error {
	if err := contextbuilder.FinishUse(ctx, useUnit{store: s, tx: tx, scope: scope}, agent, thing, ranked, u); err != nil {
		return err
	}
	return s.observeDirectory(ctx, tx, scope.OwnerID, agent.ID, ranked, u)
}

// useUnit is the storage of the memory that one turn or run is given.
type useUnit struct {
	store *Use
	tx    pgx.Tx
	scope memory.Scope
	cache *UseCache
}

func (u useUnit) owner() string { return string(u.scope.OwnerID) }

func (u useUnit) VisibleGroups(ctx context.Context, agent workspace.Agent, thing *string) ([]workspace.StatusCardRef, error) {
	if u.cache != nil && u.cache.hasGroups {
		return append([]workspace.StatusCardRef(nil), u.cache.visibleGroups...), nil
	}
	if _, err := u.tx.Exec(ctx, "SET LOCAL jit = off"); err != nil {
		return nil, err
	}
	// An unrestricted directory entry can still consist entirely of
	// restricted claims. Do not expose their membership or counts.
	claimVisible := "TRUE"
	entityVisible := "TRUE"
	if !memoryread.CanReadVault(agent.ID, u.store.DB) {
		claimVisible = memoryread.OutsideVaultSQL("r.owner_id", "r.id")
		// The secretary gateway checks the entity itself with its version
		// and records any blocked proposal before rendering the directory.
		if memory.GatewayFrom(ctx) == nil {
			entityVisible = memoryread.OutsideVaultSQL("er.owner_id", "er.id")
		}
	}
	groups, err := kernel.QueryDocuments[workspace.StatusCardRef](ctx, u.tx, `WITH target_project AS MATERIALIZED (
  SELECT CASE WHEN $4::uuid IS NULL THEN '' ELSE coalesce((SELECT CASE WHEN w.kind='project' THEN w.id::text ELSE w.project_id::text END FROM work_items w WHERE w.owner_id=$1 AND w.id=$4),'') END AS project_id
 ),
 base_claims AS MATERIALIZED (
  SELECT r.owner_id, r.id AS claim_id, r.version AS claim_version, c.category, c.subject_id
  FROM owner_memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  CROSS JOIN target_project tp
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND `+claimVisible+`
    AND ($2 OR c.acquisition <> 'inferred')
    AND EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id = r.owner_id AND g.record_id = r.id AND g.principal_id = $3)
    AND NOT EXISTS(SELECT 1 FROM context_exclusions ex WHERE ex.owner_id = r.owner_id AND ex.thing_id = $4::uuid AND ex.memory_id = r.id)
    AND ($4::uuid IS NULL OR coalesce(c.scope->>'project_id', '') = '' OR c.scope->>'project_id' = tp.project_id)
    AND (rv.actor <> 'ai'
      OR NOT EXISTS (SELECT 1 FROM claim_source_keys k WHERE k.owner_id = r.owner_id AND k.claim_id = r.id)
      OR EXISTS (
        SELECT 1 FROM evidence e
        JOIN owner_memory_records s ON (s.owner_id, s.id) = (e.owner_id, e.source_id)
        LEFT JOIN record_versions sv ON (sv.owner_id, sv.record_id, sv.version) = (s.owner_id, s.id, s.version)
        WHERE e.owner_id = r.owner_id AND e.target_id = r.id AND e.target_version = r.version
          AND e.stance = 'supports' AND s.state = 'active'
          AND e.source_version = CASE
            WHEN sv.state = 'active' AND sv.recorded_at <= now() THEN s.version
            ELSE (SELECT max(v.version) FROM record_versions v WHERE v.owner_id = e.owner_id AND v.record_id = e.source_id AND v.state = 'active' AND v.recorded_at <= now())
          END
      ))
 ),
 entity_counts AS (
  SELECT em.owner_id, em.entity_id, count(*) AS cnt
  FROM (
    SELECT b.owner_id, b.claim_id, b.claim_version, cm.entity_id
    FROM base_claims b
    JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = (b.owner_id, b.claim_id, b.claim_version)
    UNION
    SELECT b.owner_id, b.claim_id, b.claim_version, b.subject_id
    FROM base_claims b
    WHERE b.subject_id IS NOT NULL
  ) em
  GROUP BY em.owner_id, em.entity_id
 ),
 grouped AS (
  SELECT ec.owner_id, 'entity:'||ec.entity_id::text AS key, ev.entity_type AS kind, ev.name, ec.entity_id,
         coalesce(er.short_id, 0) AS short_id, ev.disambiguation->>'work_item_id' AS work_item_id, ec.cnt
  FROM entity_counts ec
  JOIN owner_memory_records er ON (er.owner_id, er.id) = (ec.owner_id, ec.entity_id) AND er.state = 'active'
  JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
  WHERE ev.entity_type IN ('project', 'topic', 'area', 'person') AND `+entityVisible+`
  UNION ALL
  SELECT b.owner_id, 'self:'||b.category, 'self',
    CASE b.category WHEN 'identity' THEN U&'\8EAB\4EFD' WHEN 'taste' THEN U&'\53E3\5473' WHEN 'rule' THEN U&'\5BF9\52A9\624B\7684\8981\6C42' ELSE U&'\76EE\6807' END,
    NULL::uuid, 0::bigint, NULL::text, count(*)
  FROM base_claims b
  WHERE b.category IN ('identity', 'taste', 'rule', 'goal')
  GROUP BY b.owner_id, b.category
 )
 SELECT jsonb_build_object(
  'key', g.key,
  'kind', g.kind,
  'name', g.name,
  'count', g.cnt,
  'shortId', g.short_id,
  'active', CASE WHEN g.kind = 'project' THEN EXISTS(
    SELECT 1 FROM work_items pw
    WHERE pw.owner_id = g.owner_id AND pw.kind = 'project' AND pw.status <> 'done'
      AND (pw.id::text = coalesce(g.work_item_id, '') OR lower(trim(pw.title)) = lower(trim(g.name)))
  ) ELSE false END
 )
 FROM grouped g
 ORDER BY g.kind, g.name, g.key`, u.owner(), agent.IncludeInferred, agent.ID, thing)
	if err != nil {
		return nil, err
	}
	for i := range groups {
		if groups[i].Kind == "self" {
			groups[i].ShortCode = memory.FormatSelfPointer(groups[i].Key)
		} else if groups[i].ShortID > 0 {
			groups[i].ShortCode = memory.FormatEntityPointer(groups[i].Kind, groups[i].ShortID)
		}
	}
	if err := u.enrichDirectoryRelations(ctx, agent, groups); err != nil {
		return nil, err
	}
	return groups, nil
}

// CountVisibleMemories counts how many distinct claim IDs would pass UseMemoriesTx
// without hydrating source excerpts, statuses, or entity mentions.
func (u useUnit) CountVisibleMemories(ctx context.Context, agent workspace.Agent, thing *string, ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	pol, polConfigured, err := memoryread.ReadMemoryPolicyTx(ctx, u.tx, u.scope.OwnerID)
	if err != nil {
		return 0, err
	}
	// When per-group or per-connector sensitivity rules are active for a restricted
	// agent, delegate to the full filter so rule semantics stay in one place.
	if polConfigured {
		tier := pol.ResolveModelTrustTier(agent.ID, agent.Channel, agent.Channel == "local")
		if !pol.CanReadSensitive(tier) && pol.HasSensitivityRules() {
			ms, err := u.store.UseMemoriesTx(ctx, u.tx, u.scope, agent, thing, ids)
			return len(ms), err
		}
	}
	if _, err := u.tx.Exec(ctx, "SET LOCAL jit = off"); err != nil {
		return 0, err
	}
	type row struct {
		ID, Acquisition, Confirmation string
		Version                       int
	}
	rows, err := u.tx.Query(ctx, `WITH applicable AS (
  SELECT claim_id, version FROM applicable_claim_versions($1, now(), now()) WHERE claim_id = ANY($2::uuid[])
 )
 SELECT r.id::text, c.version, c.acquisition, c.confirmation
 FROM owner_memory_records r
 JOIN applicable av ON av.claim_id = r.id
 JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, av.version)
 JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
 WHERE r.owner_id = $1 AND r.state = 'active' AND cl.retired = ''
   AND c.version = r.version
   AND `+accessstore.TeamClaimVisibleSQL("c", "$4", "$3"), string(u.scope.OwnerID), ids, thing, agent.ID)
	if err != nil {
		return 0, err
	}
	var candidates []row
	candidateIDs := make([]string, 0, len(ids))
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.ID, &r.Version, &r.Acquisition, &r.Confirmation); err != nil {
			rows.Close()
			return 0, err
		}
		candidates = append(candidates, r)
		candidateIDs = append(candidateIDs, r.ID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	if len(candidates) == 0 {
		return 0, nil
	}
	vault, err := memoryread.VaultIDsTx(ctx, u.tx, u.store.DB, u.scope.OwnerID, agent.ID, candidateIDs)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, r := range candidates {
		if vault[memory.ID(r.ID)] {
			modelcall.CountFilteredRef(ctx, memory.Ref{ID: memory.ID(r.ID), Kind: memory.ClaimKind, Version: r.Version})
			continue
		}
		if !agent.IncludeInferred && r.Acquisition == "inferred" {
			continue
		}
		if polConfigured && !pol.TrustAllowedForChat(r.Acquisition, r.Confirmation) {
			continue
		}
		count++
	}
	return count, nil
}

func (u useUnit) Studio(ctx context.Context) (bool, error) {
	return workspacestore.StudioInstalledTx(ctx, u.tx)
}

func (u useUnit) Item(ctx context.Context, id string) (workspace.Item, error) {
	return itemstore.GetItem(ctx, u.tx, u.scope, id)
}

func (u useUnit) ProjectHandover(ctx context.Context, project string) (workspace.ProjectHandover, error) {
	return workspacestore.ProjectHandoverTx(ctx, u.tx, u.scope, project)
}

func (u useUnit) ProjectGroups(ctx context.Context, project string) ([]string, error) {
	return kernel.QueryDocuments[string](ctx, u.tx, `SELECT to_jsonb('entity:'||ev.entity_id::text) FROM entity_versions ev JOIN owner_memory_records r ON(r.owner_id,r.id,r.version)=(ev.owner_id,ev.entity_id,ev.version) WHERE ev.owner_id=$1 AND ev.disambiguation->>'work_item_id'=$2 ORDER BY ev.entity_id`, u.owner(), project)
}

func (u useUnit) Requirements(ctx context.Context) (workspace.AssistantRequirementList, error) {
	if u.cache != nil && u.cache.hasRequirements {
		items := append([]workspace.AssistantRequirement(nil), u.cache.requirements.Items...)
		return workspace.AssistantRequirementList{Items: items}, nil
	}
	return u.store.AssistantRequirementsTx(ctx, u.tx, u.scope)
}

func (u useUnit) Deadlines(ctx context.Context) (workspace.DeadlineList, error) {
	if u.cache != nil && u.cache.hasDeadlines {
		items := append([]workspace.LibraryDeadline(nil), u.cache.deadlines.Items...)
		return workspace.DeadlineList{Items: items}, nil
	}
	return u.store.LibraryDeadlinesTx(ctx, u.tx, u.scope, workspace.DeadlineQuery{})
}

func (u useUnit) Memories(ctx context.Context, agent workspace.Agent, thing *string, ids []string) ([]workspace.Memory, error) {
	var preloaded map[string]workspace.Memory
	if u.cache != nil {
		preloaded = u.cache.Preloaded
	}
	return u.store.agentMemoriesTx(ctx, u.tx, u.scope, agent, thing, ids, false, preloaded)
}

// Repeated is evidence from distinct conversations or sources, not the number
// of mentions.
func (u useUnit) Repeated(ctx context.Context, ids []string) ([]string, error) {
	return kernel.QueryDocuments[string](ctx, u.tx, `SELECT to_jsonb(e.target_id::text) FROM evidence e JOIN owner_memory_records er ON(er.owner_id,er.id,er.version)=(e.owner_id,e.target_id,e.target_version) LEFT JOIN source_contexts sc ON(sc.owner_id,sc.source_id,sc.source_version)=(e.owner_id,e.source_id,e.source_version) WHERE e.owner_id=$1 AND e.target_id=ANY($2::uuid[]) AND e.stance='supports' GROUP BY e.target_id HAVING count(DISTINCT coalesce(nullif(sc.conversation_key,''),e.source_id::text))>=2`, u.owner(), ids)
}

func (u useUnit) Overflow(ctx context.Context, reason string, count int) error {
	return kernel.StageEvent(ctx, u.tx, u.scope.OwnerID, "secretary", "overflow", reason, count)
}

// Compatibility helper; semantic applicability is exclusively model-owned.
func RuleRelevance(applies, text string) int {
	if strings.TrimSpace(applies) == "" {
		return 1
	}
	return 0
}

func (s *Use) PrepareUseOwner(ctx context.Context, scope memory.Scope) (bool, error) {
	ready := false
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := s.EnsureOwner(ctx, tx, scope); err != nil {
			return err
		}
		// Admission only needs the presence of a nonblank handover. The
		// ordered turn reads its content, freshness and permissions afresh.
		installed, err := libraryInstalledTx(ctx, tx)
		if err != nil || !installed {
			return err
		}
		var body string
		if err := tx.QueryRow(ctx, "SELECT coalesce((SELECT body FROM handovers WHERE owner_id=$1),'')", string(scope.OwnerID)).Scan(&body); err != nil {
			return err
		}
		ready = strings.TrimSpace(body) != ""
		if !ready {
			return nil
		}
		settings, err := kernel.QueryDocument[workspace.Settings](ctx, tx, "SELECT settings FROM workspace_owners WHERE owner_id=$1 FOR SHARE", string(scope.OwnerID))
		if err != nil {
			return err
		}
		_, err = time.LoadLocation(settings.Timezone)
		return err
	})
	return ready, err
}
