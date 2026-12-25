package postgres

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/accessstore"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
	"github.com/soaringjerry/PCAS/internal/postgres/workspacestore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

// TeamToolsStore returns the read-only + canonical connector-ingest adapter
// used by Secretary and Deputy multi-turn specialist tools.
func (s *Store) TeamToolsStore() teamtools.Store { return teamToolsStore{s} }

type teamToolsStore struct{ store *Store }

func (t teamToolsStore) ListMemoriesForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, q workspace.MemoryQuery) ([]workspace.Memory, error) {
	if q.Limit <= 0 || q.Limit > 50 {
		q.Limit = 20
	}
	page, err := t.store.ListMemories(ctx, scope, q)
	if err != nil {
		return nil, err
	}
	if len(page.Items) == 0 {
		return []workspace.Memory{}, nil
	}
	ids := make([]string, 0, len(page.Items))
	for _, m := range page.Items {
		ids = append(ids, m.ID)
	}
	var allowed []workspace.Memory
	err = pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var e error
		if q.Retired {
			allowed, e = t.store.RetiredMemoriesTx(ctx, tx, scope, agent, thing, ids)
			return e
		}
		allowed, e = t.store.UseMemoriesTx(ctx, tx, scope, agent, thing, ids)
		return e
	})
	if err != nil {
		return nil, err
	}
	// Preserve original relevance/recency ordering from ListMemories.
	byID := make(map[string]workspace.Memory, len(allowed))
	for _, m := range allowed {
		byID[m.ID] = m
	}
	out := make([]workspace.Memory, 0, len(allowed))
	for _, id := range ids {
		if m, ok := byID[id]; ok {
			out = append(out, m)
		}
	}
	return out, nil
}

func (t teamToolsStore) GroupMemoriesForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, groupKey, query string, limit int) ([]workspace.Memory, error) {
	if limit <= 0 || limit > 50 {
		limit = 25
	}
	if strings.HasPrefix(groupKey, "__ids__:") {
		rawIDs := strings.Split(strings.TrimPrefix(groupKey, "__ids__:"), ",")
		ids := make([]string, 0, len(rawIDs))
		for _, id := range rawIDs {
			id = strings.TrimSpace(id)
			if memory.ID(id).Valid() {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			return []workspace.Memory{}, nil
		}
		var ms []workspace.Memory
		err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			var e error
			ms, e = t.store.UseMemoriesTx(ctx, tx, scope, agent, thing, ids)
			return e
		})
		return ms, err
	}

	var ids []string
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var e error
		ids, e = kernel.QueryDocuments[string](ctx, tx, `SELECT to_jsonb(m.claim_id::text)
 FROM status_current_members m
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(m.owner_id,m.claim_id,m.claim_version)
 WHERE m.owner_id=$1 AND m.key=$2
 ORDER BY coalesce(rv.expressed_at, rv.recorded_at) DESC, m.claim_id DESC
 LIMIT 200`, string(scope.OwnerID), groupKey)
		if e != nil || len(ids) > 0 {
			return e
		}
		// Organizations, places, and unknown/thing entities are not indexed in
		// status_current_members; fall back to active current claims linked via
		// subject_id or claim_mentions so every typed entity pointer works.
		rawEntityID := strings.TrimPrefix(strings.TrimPrefix(groupKey, "entity:"), "place:")
		if memory.ID(rawEntityID).Valid() {
			ids, e = kernel.QueryDocuments[string](ctx, tx, `SELECT to_jsonb(r.id::text)
 FROM owner_memory_records r
 JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
 JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
 JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
 WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
   AND claim_source_is_current(r.owner_id, r.id, r.version, now())
   AND EXISTS (SELECT 1 FROM record_grants g WHERE g.owner_id = r.owner_id AND g.record_id = r.id AND g.principal_id = $3)
   AND (
     c.subject_id = $2::uuid
     OR EXISTS (
       SELECT 1 FROM claim_mentions cm
       WHERE (cm.owner_id, cm.claim_id, cm.claim_version) = (r.owner_id, r.id, r.version)
         AND cm.entity_id = $2::uuid
     )
   )
 ORDER BY coalesce(rv.expressed_at, rv.recorded_at) DESC, r.id DESC
 LIMIT 200`, string(scope.OwnerID), rawEntityID, agent.ID)
		}
		return e
	})
	if err != nil || len(ids) == 0 {
		return []workspace.Memory{}, err
	}
	var allowed []workspace.Memory
	err = pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var e error
		allowed, e = t.store.UseMemoriesTx(ctx, tx, scope, agent, thing, ids)
		return e
	})
	if err != nil {
		return nil, err
	}
	byID := make(map[string]workspace.Memory, len(allowed))
	for _, m := range allowed {
		byID[m.ID] = m
	}
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	out := make([]workspace.Memory, 0, min(limit, len(allowed)))
	for _, id := range ids {
		m, ok := byID[id]
		if !ok {
			continue
		}
		if len(terms) > 0 {
			srcLabel := ""
			if len(m.Sources) > 0 {
				srcLabel = m.Sources[0].Label
			}
			hay := strings.ToLower(m.Text + " " + srcLabel)
			matched := false
			for _, term := range terms {
				if strings.Contains(hay, term) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		out = append(out, m)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func blockedSensitiveConnectorsTx(ctx context.Context, tx pgx.Tx, ownerID memory.ID, agent workspace.Agent) ([]string, error) {
	filter, err := statestore.LoadGraphSensitivityFilterForAgentTx(ctx, tx, ownerID, agent)
	if err != nil {
		return nil, err
	}
	return filter.BlockedConnectorsSlice(), nil
}

func (t teamToolsStore) ListScheduleWindow(ctx context.Context, scope memory.Scope, q workspace.ScheduleQuery) (workspace.Schedule, error) {
	return t.store.ListSchedule(ctx, scope, q)
}

func (t teamToolsStore) ModelUsageOverview(ctx context.Context, scope memory.Scope, weekStart, today, asOf time.Time, currentTurn string) (teamtools.ModelUsageOverview, error) {
	var out teamtools.ModelUsageOverview
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	// Bound the scan to the owner's seven calendar days. Group related calls
	// before averaging so a turn with more tools does not get extra weight.
	err := t.store.Pool.QueryRow(ctx, `WITH usage_window AS MATERIALIZED (
 SELECT at, turn_id, purpose, cost, input_tokens, output_tokens, cost_estimated, input_estimated OR output_estimated AS token_estimated
 FROM model_usage WHERE owner_id=$1 AND at >= $2 AND at <= $4
), turns AS (
 SELECT turn_id, sum(cost) AS cost, sum(input_tokens) AS inputs, sum(output_tokens) AS outputs
 FROM usage_window WHERE turn_id IS NOT NULL AND turn_id IS DISTINCT FROM $5::uuid
 GROUP BY turn_id HAVING bool_or(purpose='secretary')
 ORDER BY max(at) DESC, turn_id LIMIT 5
)
SELECT count(*) FILTER (WHERE at >= $3), coalesce(sum(cost) FILTER (WHERE at >= $3),0),
 coalesce(sum(input_tokens) FILTER (WHERE at >= $3),0), coalesce(sum(output_tokens) FILTER (WHERE at >= $3),0),
 count(*) FILTER (WHERE at >= $3 AND cost_estimated), count(*) FILTER (WHERE at >= $3 AND token_estimated),
 count(*), coalesce(sum(cost),0), coalesce(sum(input_tokens),0), coalesce(sum(output_tokens),0),
 count(*) FILTER (WHERE cost_estimated), count(*) FILTER (WHERE token_estimated),
 (SELECT count(*) FROM turns), (SELECT avg(cost) FROM turns),
 (SELECT avg(inputs) FROM turns), (SELECT avg(outputs) FROM turns)
FROM usage_window`, string(scope.OwnerID), weekStart, today, asOf, kernel.NullString(currentTurn)).Scan(
		&out.Today.Calls, &out.Today.CostUSD, &out.Today.InputTokens, &out.Today.OutputTokens,
		&out.Today.EstimatedCostCalls, &out.Today.EstimatedTokenCalls,
		&out.SevenDays.Calls, &out.SevenDays.CostUSD, &out.SevenDays.InputTokens, &out.SevenDays.OutputTokens,
		&out.SevenDays.EstimatedCostCalls, &out.SevenDays.EstimatedTokenCalls,
		&out.RecentTurns, &out.MeanCostUSD, &out.MeanInputTokens, &out.MeanOutputTokens)
	return out, err
}

func (t teamToolsStore) ListSignalsAndSuggestions(ctx context.Context, scope memory.Scope) (workspace.SignalTimeline, []workspace.ProactiveSuggestion, error) {
	sig, err := t.store.ListSignals(ctx, scope, "", 15)
	if err != nil {
		return workspace.SignalTimeline{}, nil, err
	}
	sugs, err := t.store.ListSuggestions(ctx, scope, "active")
	if err != nil {
		return sig, nil, err
	}
	return sig, sugs, nil
}

func (t teamToolsStore) InspectProjectForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, projectID string) (teamtools.ProjectInspection, error) {
	var out teamtools.ProjectInspection
	if !memory.ID(projectID).Valid() {
		return out, memory.ErrInvalid
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if strings.TrimSpace(agent.ID) == "" {
		return out, memory.ErrForbidden
	}
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		proj, err := itemstore.GetItem(ctx, tx, scope, projectID)
		if err != nil {
			return err
		}
		if proj.Kind != "project" {
			return memory.ErrInvalid
		}
		filter, err := statestore.LoadGraphSensitivityFilterForAgentTx(ctx, tx, scope.OwnerID, agent)
		if err != nil {
			return err
		}
		items, err := kernel.QueryDocuments[workspace.Item](ctx, tx, `SELECT document FROM work_items
 WHERE owner_id=$1 AND project_id=$2::uuid
 ORDER BY coalesce(due_at, '9999-12-31'::timestamptz), updated_at DESC, id`, string(scope.OwnerID), projectID)
		if err != nil {
			return err
		}
		items = append(items, proj)
		inputs := slices.Clone(items)
		for i, item := range inputs {
			// Read-only inspection cannot repair legacy promoted notes.
			if item.Kind == "task" && item.IdeaID != "" {
				inputs[i].IdeaID, inputs[i].Notes = "", ""
			}
		}
		sanitized, err := accessstore.SanitizeItemsBatchTx(ctx, tx, scope, agent.ID, inputs, t.store.DB)
		if err != nil {
			return err
		}
		visible := make([]string, 0, len(items))
		for i, item := range items {
			if sanitized[i].Withheld {
				if item.ID == projectID {
					return memory.ErrForbidden
				}
				continue
			}
			clean := sanitized[i].Item
			clean.IdeaID = item.IdeaID
			clean.ProjectHandover = nil
			err := checkItemEvidenceTx(ctx, tx, scope, agent, clean, sanitized[i].Dependencies, filter)
			if errors.Is(err, memory.ErrForbidden) && item.ID != projectID {
				continue
			}
			if err != nil {
				return err
			}
			if item.Title == clean.Title && item.Notes == clean.Notes && item.Body == clean.Body && item.Progress == clean.Progress && slices.Equal(item.Checklist, clean.Checklist) {
				visible = append(visible, item.ID)
			}
			if item.ID == projectID {
				out.Project = clean
			}
			if clean.Kind == "task" && clean.Status != "done" && clean.Status != "cancelled" && len(out.Tasks) < 25 {
				out.Tasks = append(out.Tasks, clean)
			}
		}
		// A summary can quote any project input, including closed tasks.
		if len(visible) == len(items) && !filter.Active {
			h, err := workspacestore.ProjectHandoverTx(ctx, tx, scope, projectID)
			if err != nil {
				return err
			}
			if h.WrittenAt != nil {
				allowed, err := t.handoverVisibleTx(ctx, tx, scope, agent, visible, h)
				if err != nil {
					return err
				}
				if allowed {
					out.Handover = &h
				}
			}
		}
		rows, err := tx.Query(ctx, `SELECT id::text, coalesce(document->>'title',''), coalesce((document->>'version')::int, 1), left(coalesce(document->>'body',''), 1200)
 FROM work_documents d
 WHERE owner_id=$1 AND thing_id=ANY($2::uuid[]) AND `+accessstore.DocumentVisibleSQL(agent.ID, t.store.DB)+`
 ORDER BY coalesce(document->>'updatedAt','') DESC, id DESC LIMIT 10`, string(scope.OwnerID), visible)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var doc teamtools.ProjectDocSummary
			if scanErr := rows.Scan(&doc.ID, &doc.Title, &doc.Version, &doc.Excerpt); scanErr != nil {
				return scanErr
			}
			out.Docs = append(out.Docs, doc)
		}
		if err := rows.Err(); err != nil {
			return err
		}

		vis := t.sourceVisibleSQL(agent.ID, "$3", "$2")
		ids, err := kernel.QueryDocuments[string](ctx, tx, `SELECT to_jsonb(f.source_id::text)
 FROM project_files f JOIN owner_memory_records r ON (r.owner_id,r.id)=(f.owner_id,f.source_id)
 JOIN sources s ON (s.owner_id,s.id)=(r.owner_id,r.id)
 WHERE f.owner_id=$1 AND f.project_id=$2 AND r.state='active'
 AND NOT (s.connector = ANY($4::text[])) AND `+vis+`
 ORDER BY f.created_at DESC,f.source_id`, string(scope.OwnerID), projectID, agent.ID, filter.BlockedConnectorsSlice())
		if err != nil {
			return err
		}
		for _, id := range ids {
			file, err := projectFileTx(ctx, tx, scope, id)
			if err != nil {
				return err
			}
			out.Files = append(out.Files, file)
		}
		return nil
	})
	if err != nil {
		return teamtools.ProjectInspection{}, err
	}
	return out, nil
}

func (t teamToolsStore) handoverVisibleTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, agent workspace.Agent, visible []string, h workspace.ProjectHandover) (bool, error) {
	var refs []memory.Ref
	for _, line := range slices.Concat(h.Conclusion, h.Blockers, h.NextSteps) {
		for _, e := range line.Evidence {
			if !memory.ID(e.ID).Valid() {
				return false, nil
			}
			switch e.Kind {
			case "item":
				if !slices.Contains(visible, e.ID) {
					return false, nil
				}
			case "memory":
				refs = append(refs, memory.Ref{ID: memory.ID(e.ID), Version: e.Version, Kind: memory.ClaimKind})
			case "documentVersion":
				var ok bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_documents d WHERE owner_id=$1 AND id=$2 AND thing_id=ANY($3::uuid[]) AND `+accessstore.DocumentVisibleSQL(agent.ID, t.store.DB)+` AND greatest(coalesce((document->>'version')::int,1),1)=$4)`, scope.OwnerID, e.ID, visible, e.Version).Scan(&ok); err != nil || !ok {
					return false, err
				}
			case "run":
				run, err := kernel.QueryDocument[workspace.Run](ctx, tx, `SELECT document FROM agent_runs WHERE owner_id=$1 AND id=$2 AND thing_id=ANY($3::uuid[]) AND status='done'`, scope.OwnerID, e.ID, visible)
				if errors.Is(err, memory.ErrNotFound) {
					return false, nil
				}
				if err != nil {
					return false, err
				}
				vault, err := memoryread.VaultRefsTx(ctx, tx, t.store.DB, scope.OwnerID, agent.ID, run.ContextVersions)
				if err != nil || len(vault) > 0 {
					return false, err
				}
				run.AgentID = agent.ID
				if err = accessstore.VerifyRunTx(ctx, tx, scope, run); err != nil {
					if errors.Is(err, memory.ErrConflict) || errors.Is(err, memory.ErrForbidden) || errors.Is(err, memory.ErrNotFound) {
						return false, nil
					}
					return false, err
				}
			default:
				return false, nil
			}
		}
	}
	if len(refs) == 0 {
		return true, nil
	}
	vault, err := memoryread.VaultRefsTx(ctx, tx, t.store.DB, scope.OwnerID, agent.ID, refs)
	if err != nil || len(vault) > 0 {
		return false, err
	}
	allowed, err := accessstore.VerifyReferenceSetsTx(ctx, tx, scope, agent.ID, h.ProjectID, [][]memory.Ref{refs})
	if errors.Is(err, memory.ErrNotFound) {
		return false, nil
	}
	return err == nil && allowed[0], err
}

func checkItemEvidenceTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, agent workspace.Agent, clean workspace.Item, refs []memory.Ref, filter statestore.GraphSensitivityFilter) error {
	// The batch sanitizer already verified adopted artifact dependencies.
	// Direct item provenance needs a separate grant and exclusion check.
	provenance := accessstore.ItemProvenance(clean)
	if len(provenance) > 0 {
		for _, ref := range provenance {
			if !ref.ID.Valid() {
				return memory.ErrForbidden
			}
		}
		err := accessstore.VerifyRunAccessTx(ctx, tx, scope, workspace.Run{AgentID: agent.ID, ThingID: clean.ID, ContextVersions: provenance})
		if errors.Is(err, memory.ErrConflict) || errors.Is(err, memory.ErrNotFound) {
			return memory.ErrForbidden
		}
		if err != nil {
			return err
		}
	}
	if !filter.Active {
		return nil
	}
	var claims, sources []string
	for _, ref := range append(provenance, refs...) {
		if ref.Kind == memory.SourceKind {
			sources = append(sources, string(ref.ID))
		} else {
			claims = append(claims, string(ref.ID))
		}
	}
	blockedClaims, err := statestore.BlockedEvidenceClaimsTx(ctx, tx, string(scope.OwnerID), claims, filter)
	if err != nil {
		return err
	}
	blockedSources, err := statestore.BlockedEvidenceSourcesTx(ctx, tx, string(scope.OwnerID), sources, filter)
	if err != nil {
		return err
	}
	if len(blockedClaims) > 0 || len(blockedSources) > 0 {
		return memory.ErrForbidden
	}
	return nil
}

func (t teamToolsStore) ReadRoleConsultContext(ctx context.Context, scope memory.Scope, roleKey string) (teamtools.RoleConsultContext, error) {
	out := teamtools.RoleConsultContext{RoleKey: roleKey}
	name, rules, err := t.store.ReadRoleStandingRules(ctx, scope.OwnerID, roleKey)
	if err != nil {
		// Fail open on pre-069 schemas or missing overrides.
		return out, nil
	}
	out.Name = name
	out.StandingRules = rules
	return out, nil
}

func (t teamToolsStore) SearchSelfMemories(ctx context.Context, scope memory.Scope, q selfmemory.Query) ([]selfmemory.SelfMemory, error) {
	return t.store.SearchSelfMemories(ctx, scope, q)
}

func (t teamToolsStore) GetStateCard(ctx context.Context, scope memory.Scope) (selfmemory.StateCard, error) {
	return t.store.GetStateCard(ctx, scope)
}
