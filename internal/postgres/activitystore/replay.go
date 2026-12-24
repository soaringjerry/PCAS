package activitystore

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/activity"
)

func (s *Activity) UsageCallReplay(ctx context.Context, scope memory.Scope, usageID string) (activity.ObserveReplayBundle, error) {
	var in activity.ReplayInput
	err := s.withUsageCallTrace(ctx, scope, usageID, func(tx pgx.Tx, trace usageCallTrace) error {
		u := trace.Call
		in.ID, in.At, in.ExecutionTiming = string(u.ID), u.At, u.ExecutionTiming
		in.Summary = activity.ReplaySummary{Kind: u.Purpose, Model: u.Model, Status: "unknown", InputTokens: u.InputTokens, CachedInputTokens: u.CachedInputTokens, OutputTokens: u.OutputTokens, CostUSD: u.Cost}
		if u.DurationMS != nil {
			in.Summary.DurationMS = *u.DurationMS
		}
		if trace.Turn != nil {
			in.Query = trace.Turn.Question
		} else if trace.Run != nil {
			in.Query = trace.Run.Prompt
		}
		in.Actions = len(trace.Actions)
		if err := replayReferencesTx(ctx, tx, scope.OwnerID, trace, &in); err != nil {
			return err
		}
		if inv := trace.Invocation; inv != nil {
			in.Summary.Status, in.Summary.Role = inv.Outcome, inv.RoutingRole
			if in.Summary.Model == "" {
				in.Summary.Model = inv.Model
			}
			in.Incomplete = in.Incomplete || len(inv.Gaps) > 0
			comparison, review, err := cacheXRayTx(ctx, tx, scope.OwnerID, inv.ID, "", true)
			if err != nil {
				return err
			}
			report := activity.BuildCacheXRay(comparison)
			in.CacheXRay = &report
			in.PromptJSON, in.RequestMeta = review, comparison.Current.RequestMeta
		}
		return nil
	})
	if err != nil {
		return activity.ObserveReplayBundle{}, err
	}
	return activity.BuildReplayBundle(in), nil
}

type resolvedReplayRef struct {
	ref      activity.ReplayReference
	dbKind   string
	selfKind string
}

// Resolve current drawers in the trace snapshot across both owner_memory_records
// and self_memory_records, and pull 1-hop self_memory_records leaf attachments
// for activated entities so the consciousness lane lights up without leaking diary text.
func replayReferencesTx(ctx context.Context, tx pgx.Tx, owner memory.ID, trace usageCallTrace, in *activity.ReplayInput) error {
	ids := []string{}
	entityIDs := []string{}
	for _, group := range trace.PlanGroups {
		if id := strings.TrimPrefix(group.Key, "entity:"); group.Kind == "entity" && memory.ID(id).Valid() {
			ids = append(ids, id)
			entityIDs = append(entityIDs, id)
		}
	}
	for _, ref := range trace.Call.Refs {
		if ref.Deleted {
			in.Incomplete = true
			continue
		}
		ids = append(ids, string(ref.ID))
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT r.id::text,r.kind,r.memory_origin,
 CASE WHEN owner_has_vault_records(r.owner_id) AND EXISTS (SELECT 1 FROM owner_vault_refs v WHERE (v.owner_id,v.id)=(r.owner_id,r.id))
 THEN 'vault' ELSE r.privacy_drawer END,
 '' AS self_kind
 FROM owner_memory_records r
 WHERE r.owner_id=$1 AND r.id=ANY($2::uuid[])
 UNION ALL
 SELECT r.id::text,r.kind,r.memory_origin,r.privacy_drawer,coalesce(c.scope->>'self_kind','') AS self_kind
 FROM self_memory_records r
 LEFT JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
 WHERE r.owner_id=$1 AND r.id=ANY($2::uuid[])
 UNION ALL
 SELECT DISTINCT ON (ch.id) ch.id::text,'chunk',s.memory_origin,
 CASE WHEN owner_has_vault_records(s.owner_id) AND EXISTS (SELECT 1 FROM owner_vault_refs v WHERE (v.owner_id,v.id)=(s.owner_id,s.id))
 THEN 'vault' ELSE s.privacy_drawer END,
 '' AS self_kind
 FROM chunks ch JOIN owner_sources s ON (s.owner_id,s.id)=(ch.owner_id,ch.source_id)
 WHERE ch.owner_id=$1 AND ch.id=ANY($2::uuid[])
   AND NOT EXISTS (SELECT 1 FROM owner_memory_records r WHERE (r.owner_id,r.id)=(ch.owner_id,ch.id))`, string(owner), ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	refs := make(map[string]resolvedReplayRef, len(ids))
	for rows.Next() {
		var id string
		var item resolvedReplayRef
		if err := rows.Scan(&id, &item.dbKind, &item.ref.Origin, &item.ref.Privacy, &item.selfKind); err != nil {
			return err
		}
		item.ref.Kind = item.dbKind
		if item.selfKind != "" {
			item.ref.Kind = item.selfKind
		}
		refs[id] = item
	}
	if err := rows.Err(); err != nil {
		return err
	}
	seen := map[string]bool{}
	add := func(id, kind, preview, entityKey string) {
		if seen[id] {
			return
		}
		item, ok := refs[id]
		if !ok || item.dbKind != kind {
			in.Incomplete = true
			return
		}
		seen[id] = true
		ref := item.ref.WithPreview(preview)
		ref.EntityKey = entityKey
		in.References = append(in.References, ref)
	}
	for _, group := range trace.PlanGroups {
		if group.Kind == "entity" {
			add(strings.TrimPrefix(group.Key, "entity:"), group.Kind, group.Name, group.Key)
		}
	}
	for _, ref := range trace.Call.Refs {
		if !ref.Deleted {
			add(string(ref.ID), string(ref.Kind), ref.Text, "")
		}
	}
	if len(entityIDs) > 0 {
		leafRows, err := tx.Query(ctx, `SELECT r.id::text, coalesce(c.scope->>'self_kind',''),
 coalesce((SELECT 'entity:' || m.entity_id::text FROM claim_mentions m
   WHERE (m.owner_id,m.claim_id,m.claim_version)=(r.owner_id,r.id,r.version) AND m.entity_id=ANY($2::uuid[])
   ORDER BY m.entity_id LIMIT 1), '')
 FROM self_memory_records r
 JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
 JOIN claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 WHERE r.owner_id=$1 AND r.state='active' AND rv.state='active' AND cl.retired=''
   AND EXISTS(SELECT 1 FROM claim_mentions m WHERE (m.owner_id,m.claim_id,m.claim_version)=(r.owner_id,r.id,r.version) AND m.entity_id=ANY($2::uuid[]))
 ORDER BY r.created_at DESC, r.id DESC LIMIT 3`, string(owner), entityIDs)
		if err != nil {
			return err
		}
		defer leafRows.Close()
		for leafRows.Next() {
			var leafID, selfKind, entityKey string
			if err := leafRows.Scan(&leafID, &selfKind, &entityKey); err != nil {
				return err
			}
			if seen[leafID] {
				continue
			}
			seen[leafID] = true
			in.References = append(in.References, activity.ReplayReference{
				Kind:      selfKind,
				Origin:    "system_self",
				EntityKey: entityKey,
			})
		}
		if err := leafRows.Err(); err != nil {
			return err
		}
	}
	return nil
}
