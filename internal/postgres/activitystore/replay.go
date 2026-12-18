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

// Resolve current drawers in the trace snapshot. A record may have moved
// into the vault since the call, including through a linked source.
func replayReferencesTx(ctx context.Context, tx pgx.Tx, owner memory.ID, trace usageCallTrace, in *activity.ReplayInput) error {
	ids := []string{}
	for _, group := range trace.PlanGroups {
		if id := strings.TrimPrefix(group.Key, "entity:"); group.Kind == "entity" && memory.ID(id).Valid() {
			ids = append(ids, id)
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
 CASE WHEN EXISTS (SELECT 1 FROM owner_vault_refs v WHERE (v.owner_id,v.id)=(r.owner_id,r.id))
 THEN 'vault' ELSE r.privacy_drawer END
 FROM owner_memory_records r JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 WHERE r.owner_id=$1 AND r.id=ANY($2::uuid[]) AND r.state='active' AND rv.state='active'`, string(owner), ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	refs := make(map[string]activity.ReplayReference, len(ids))
	for rows.Next() {
		var id string
		var ref activity.ReplayReference
		if err := rows.Scan(&id, &ref.Kind, &ref.Origin, &ref.Privacy); err != nil {
			return err
		}
		refs[id] = ref
	}
	if err := rows.Err(); err != nil {
		return err
	}
	seen := map[string]bool{}
	add := func(id, kind, preview string) {
		if seen[id] {
			return
		}
		ref, ok := refs[id]
		if !ok || ref.Kind != kind {
			in.Incomplete = true
			return
		}
		seen[id] = true
		in.References = append(in.References, ref.WithPreview(preview))
	}
	for _, group := range trace.PlanGroups {
		if group.Kind == "entity" {
			add(strings.TrimPrefix(group.Key, "entity:"), group.Kind, group.Name)
		}
	}
	for _, ref := range trace.Call.Refs {
		if !ref.Deleted {
			add(string(ref.ID), string(ref.Kind), ref.Text)
		}
	}
	return nil
}
