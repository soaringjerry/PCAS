package postgres

import (
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

func (t teamToolsStore) graphSensitivityContext(ctx context.Context, scope memory.Scope, agent workspace.Agent) (statestore.GraphSensitivityFilter, map[string]bool, error) {
	var f statestore.GraphSensitivityFilter
	var blocked map[string]bool
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var e error
		f, e = statestore.LoadGraphSensitivityFilterForAgentTx(ctx, tx, scope.OwnerID, agent)
		if e != nil || !f.Active {
			return e
		}
		blocked, e = statestore.ComputeBlockedEntitySetTx(ctx, tx, string(scope.OwnerID), f)
		return e
	})
	return f, blocked, err
}

func (t teamToolsStore) filterGraphEdgesForAgent(ctx context.Context, access statestore.EvidenceAccess, edges []workspace.KnowledgeGraphEdge, allowedKeys map[string]bool, f statestore.GraphSensitivityFilter) ([]workspace.KnowledgeGraphEdge, error) {
	var all statestore.EvidenceIDs
	var manual []string
	for _, e := range edges {
		if !allowedKeys[e.Source] || !allowedKeys[e.Target] {
			continue
		}
		all.Claims = append(all.Claims, e.EvidenceClaimIDs...)
		all.Sources = append(all.Sources, e.EvidenceSourceIDs...)
		if e.Origin == "manual" && len(e.EvidenceClaimIDs)+len(e.EvidenceSourceIDs) == 0 {
			for _, key := range []string{e.Source, e.Target} {
				_, id, _ := strings.Cut(key, ":")
				if memory.ID(id).Valid() {
					manual = append(manual, id)
				}
			}
		}
	}
	var visible statestore.VisibleEvidence
	granted := map[string]bool{}
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var err error
		visible, err = access.VisibleEvidenceTx(ctx, tx, f, all)
		if err != nil || len(manual) == 0 {
			return err
		}
		ids, err := kernel.QueryDocuments[string](ctx, tx, `SELECT to_jsonb(g.record_id::text) FROM record_grants g
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(g.owner_id,g.record_id)
 WHERE g.owner_id=$1 AND g.principal_id=$2 AND g.record_id=ANY($3::uuid[]) AND r.kind='entity' AND r.state='active'
 AND NOT EXISTS(SELECT 1 FROM context_exclusions ex WHERE ex.owner_id=g.owner_id AND ex.thing_id=$4 AND ex.memory_id=g.record_id)`, string(access.Scope.OwnerID), access.Agent.ID, manual, access.Thing)
		if err != nil {
			return err
		}
		for _, id := range ids {
			granted["entity:"+id] = true
			granted["place:"+id] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]workspace.KnowledgeGraphEdge, 0, len(edges))
	for _, e := range edges {
		if !allowedKeys[e.Source] || !allowedKeys[e.Target] {
			continue
		}
		refs, ok := visible.Refs(statestore.EvidenceIDs{Claims: e.EvidenceClaimIDs, Sources: e.EvidenceSourceIDs})
		if !ok && !(e.Origin == "manual" && len(e.EvidenceClaimIDs)+len(e.EvidenceSourceIDs) == 0 && granted[e.Source] && granted[e.Target]) {
			continue
		}
		e.EvidenceRefs = refs
		out = append(out, e)
	}
	return out, nil
}

func (t teamToolsStore) ResolveGraphEntityKey(ctx context.Context, scope memory.Scope, agent workspace.Agent, nameOrKey string) (string, error) {
	q := strings.TrimSpace(nameOrKey)
	if q == "" {
		return "", memory.ErrInvalid
	}
	f, blocked, err := t.graphSensitivityContext(ctx, scope, agent)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(q, "entity:") || strings.HasPrefix(q, "place:") || strings.HasPrefix(q, "project:") || q == "self" {
		raw := strings.TrimPrefix(strings.TrimPrefix(q, "entity:"), "place:")
		if f.Active && blocked[raw] {
			return "", memory.ErrNotFound
		}
		return q, nil
	}
	var entityID, entityType string
	blockedSlice := make([]string, 0, len(blocked))
	for id := range blocked {
		blockedSlice = append(blockedSlice, id)
	}
	if ptrKind, shortID, ok := memory.ParsePointer(q); ok && ptrKind == memory.EntityKind {
		err = pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `
SELECT er.id::text, ev.entity_type
FROM owner_memory_records er
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE er.owner_id = $1 AND er.kind = 'entity' AND er.short_id = $2 AND er.state = 'active'
  AND (cardinality($3::uuid[]) = 0 OR NOT (er.id = ANY($3::uuid[])))
  AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = er.owner_id AND m.merged_id = er.id AND m.undone_at IS NULL)
LIMIT 1`, string(scope.OwnerID), shortID, blockedSlice).Scan(&entityID, &entityType)
		})
		if err == nil {
			if entityType == "place" {
				return "place:" + entityID, nil
			}
			return "entity:" + entityID, nil
		}
		return "", memory.ErrNotFound
	}
	escQ := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
	err = pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
SELECT er.id::text, ev.entity_type
FROM owner_memory_records er
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE er.owner_id = $1 AND er.kind = 'entity' AND er.state = 'active'
  AND (cardinality($4::uuid[]) = 0 OR NOT (er.id = ANY($4::uuid[])))
  AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = er.owner_id AND m.merged_id = er.id AND m.undone_at IS NULL)
  AND (
    lower(ev.name) = lower($2)
    OR EXISTS (
      SELECT 1 FROM aliases a
      WHERE a.owner_id = er.owner_id AND a.entity_id = er.id AND lower(a.alias) = lower($2)
    )
    OR ev.name ILIKE '%' || $3 || '%' ESCAPE '\'
  )
ORDER BY
  CASE WHEN lower(ev.name) = lower($2) THEN 0
       WHEN EXISTS (SELECT 1 FROM aliases a WHERE a.owner_id = er.owner_id AND a.entity_id = er.id AND lower(a.alias) = lower($2)) THEN 1
       ELSE 2 END,
  length(ev.name) ASC
LIMIT 1`, string(scope.OwnerID), q, escQ, blockedSlice).Scan(&entityID, &entityType)
	})
	if err != nil {
		return "", memory.ErrNotFound
	}
	if entityType == "place" {
		return "place:" + entityID, nil
	}
	return "entity:" + entityID, nil
}

func (t teamToolsStore) ReadGraphSubgraph(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, key string, hops, limit int) (workspace.KnowledgeSubgraph, error) {
	f, blocked, err := t.graphSensitivityContext(ctx, scope, agent)
	if err != nil {
		return workspace.KnowledgeSubgraph{}, err
	}
	rawCenter := strings.TrimPrefix(strings.TrimPrefix(key, "entity:"), "place:")
	if f.Active && blocked[rawCenter] {
		return workspace.KnowledgeSubgraph{}, memory.ErrNotFound
	}
	sub, err := t.store.ReadKnowledgeSubgraph(ctx, scope, key, hops, limit)
	if err != nil {
		return workspace.KnowledgeSubgraph{}, err
	}
	allowedKeys := make(map[string]bool, len(sub.Nodes))
	keptNodes := make([]workspace.KnowledgeGraphNode, 0, len(sub.Nodes))
	for _, n := range sub.Nodes {
		if blocked[n.EntityID] {
			continue
		}
		// Community labels and alerts come from the unfiltered owner graph.
		n.CommunityName, n.HasAlert = "", false
		keptNodes = append(keptNodes, n)
		allowedKeys[n.Key] = true
	}
	keptEdges, err := t.filterGraphEdgesForAgent(ctx, statestore.EvidenceAccess{DB: t.store.DB, Scope: scope, Agent: agent, Thing: thing, Reader: t.store}, sub.Edges, allowedKeys, f)
	if err != nil {
		return workspace.KnowledgeSubgraph{}, err
	}
	// Do not return neighbors reachable only through a withheld edge.
	reachable := map[string]bool{sub.CenterKey: true}
	for range sub.Hops {
		next := map[string]bool{}
		for _, edge := range keptEdges {
			if reachable[edge.Source] || reachable[edge.Target] {
				next[edge.Source] = true
				next[edge.Target] = true
			}
		}
		for key := range next {
			reachable[key] = true
		}
	}
	sub.Nodes = slices.DeleteFunc(keptNodes, func(n workspace.KnowledgeGraphNode) bool { return !reachable[n.Key] })
	sub.Edges = slices.DeleteFunc(keptEdges, func(e workspace.KnowledgeGraphEdge) bool { return !reachable[e.Source] || !reachable[e.Target] })
	sub.Communities = nil
	return sub, nil
}

func (t teamToolsStore) ReadGraphPath(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, fromKey, toKey string) (workspace.KnowledgePathResult, error) {
	f, blocked, err := t.graphSensitivityContext(ctx, scope, agent)
	if err != nil {
		return workspace.KnowledgePathResult{}, err
	}
	rawFrom := strings.TrimPrefix(strings.TrimPrefix(fromKey, "entity:"), "place:")
	rawTo := strings.TrimPrefix(strings.TrimPrefix(toKey, "entity:"), "place:")
	if f.Active && (blocked[rawFrom] || blocked[rawTo]) {
		return workspace.KnowledgePathResult{}, memory.ErrNotFound
	}
	res, err := t.store.ReadKnowledgePath(ctx, scope, fromKey, toKey)
	if err != nil {
		return workspace.KnowledgePathResult{}, err
	}
	allowedKeys := make(map[string]bool, len(res.Nodes))
	for _, n := range res.Nodes {
		if blocked[n.EntityID] {
			// Path passes through a sensitive intermediate node; redact path completely.
			res.Found = false
			res.Hops = 0
			res.Nodes = []workspace.KnowledgeGraphNode{}
			res.Edges = []workspace.KnowledgeGraphEdge{}
			res.SemanticSimilarity = 0
			res.SemanticBridge = false
			return res, nil
		}
		allowedKeys[n.Key] = true
	}
	keptEdges, err := t.filterGraphEdgesForAgent(ctx, statestore.EvidenceAccess{DB: t.store.DB, Scope: scope, Agent: agent, Thing: thing, Reader: t.store}, res.Edges, allowedKeys, f)
	if err != nil {
		return workspace.KnowledgePathResult{}, err
	}
	if len(keptEdges) != len(res.Edges) || len(keptEdges) == 0 {
		return workspace.KnowledgePathResult{FromKey: fromKey, ToKey: toKey}, nil
	}
	res.Edges = keptEdges
	// Owner-wide embedding centroids can include denied claims.
	res.SemanticSimilarity, res.SemanticBridge = 0, false
	return res, nil
}

func (t teamToolsStore) ListGraphInsights(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, state string) ([]graphintel.Insight, error) {
	f, blocked, err := t.graphSensitivityContext(ctx, scope, agent)
	if err != nil {
		return nil, err
	}
	list, err := t.store.ListInsights(ctx, scope, state)
	if err != nil {
		return nil, err
	}
	access := statestore.EvidenceAccess{DB: t.store.DB, Scope: scope, Agent: agent, Thing: thing, Reader: t.store}
	var out []graphintel.Insight
	err = pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var err error
		out, err = access.FilterInsightsTx(ctx, tx, f, blocked, list)
		return err
	})
	return out, err
}

func (t teamToolsStore) LoadChannelOverviewForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, channel string, kinds []string) (persona.Dataset, error) {
	ds := persona.Dataset{Now: t.store.BusinessNow()}
	if !scope.IsOwner || !scope.Valid() || agent.ID == "" || channel != "x" {
		return ds, memory.ErrForbidden
	}
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		f, err := statestore.LoadGraphSensitivityFilterForAgentTx(ctx, tx, scope.OwnerID, agent)
		if err != nil {
			return err
		}
		return statestore.PersonaRecordsTx(ctx, tx, scope.OwnerID, f, statestore.PersonaQuery{DB: t.store.DB, AgentID: agent.ID, Agent: &agent, Thing: thing, Channel: channel, SubKinds: kinds, Limit: 1000}, &ds)
	})
	return ds, err
}

func (t teamToolsStore) ReadPersonaForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string) (teamtools.PersonaData, error) {
	var out teamtools.PersonaData
	if !scope.IsOwner || !scope.Valid() || agent.ID == "" {
		return out, memory.ErrForbidden
	}
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		f, err := statestore.LoadGraphSensitivityFilterForAgentTx(ctx, tx, scope.OwnerID, agent)
		if err != nil {
			return err
		}
		q := statestore.PersonaQuery{DB: t.store.DB, AgentID: agent.ID, Agent: &agent, Thing: thing, Limit: statestore.PersonaSampleLimit}
		row, err := statestore.ReadPersonaTx(ctx, tx, scope.OwnerID, f, q)
		if err != nil {
			return err
		}
		allowed := func(refs []memory.Ref) error {
			ids := []string{}
			for _, r := range refs {
				if r.Kind == memory.ClaimKind {
					ids = append(ids, string(r.ID))
				}
			}
			out.Memories = map[memory.Ref]workspace.Memory{}
			if len(ids) == 0 {
				return nil
			}
			ms, err := t.store.UseMemoriesTx(ctx, tx, scope, agent, thing, ids)
			if err != nil {
				return err
			}
			for _, m := range ms {
				out.Memories[memory.Ref{ID: memory.ID(m.ID), Version: m.Version, Kind: memory.ClaimKind}] = m
			}
			return nil
		}
		if row.Ready && !row.Stale {
			if err = allowed(row.Refs); err != nil {
				return err
			}
			if !slices.ContainsFunc(row.Refs, func(r memory.Ref) bool { _, ok := out.Memories[r]; return r.Kind == memory.ClaimKind && !ok }) {
				out.Mirror, out.Evidence = row.Mirror, row.Evidence
				return nil
			}
		}
		// A denied citation invalidates the whole synthesis. Rebuild statistics
		// using visible observations only, without owner-wide task or location data.
		out.Dataset.Now = t.store.BusinessNow()
		if err = statestore.PersonaRecordsTx(ctx, tx, scope.OwnerID, f, q, &out.Dataset); err != nil {
			return err
		}
		refs := make([]memory.Ref, 0, len(out.Dataset.Records))
		for _, r := range out.Dataset.Records {
			refs = append(refs, r.Ref)
		}
		if err = allowed(refs); err != nil {
			return err
		}
		out.Dataset.Records = slices.DeleteFunc(out.Dataset.Records, func(r persona.ObservationRecord) bool {
			_, ok := out.Memories[r.Ref]
			return r.Ref.Kind == memory.ClaimKind && !ok
		})
		return nil
	})
	return out, err
}
