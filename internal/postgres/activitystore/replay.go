package activitystore

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/activity"
)

func (s *Activity) UsageCallReplay(ctx context.Context, scope memory.Scope, usageID string) (activity.ObserveReplayBundle, error) {
	var in activity.ReplayInput
	err := s.withUsageCallTrace(ctx, scope, usageID, func(tx pgx.Tx, trace usageCallTrace) error {
		u := trace.Call
		in.ID, in.At, in.ExecutionTiming = string(u.ID), u.At, u.ExecutionTiming
		in.Summary = activity.ReplaySummary{Kind: u.Purpose, Status: "unknown", InputTokens: u.InputTokens, CachedInputTokens: u.CachedInputTokens, OutputTokens: u.OutputTokens, CostUSD: u.Cost}
		if u.DurationMS != nil {
			in.Summary.DurationMS = *u.DurationMS
		}
		if trace.Turn != nil {
			in.Query = trace.Turn.Question
		} else if trace.Run != nil {
			in.Query = trace.Run.Prompt
		}
		in.Actions = len(trace.Actions)
		for _, group := range trace.PlanGroups {
			if group.Kind == "entity" {
				in.References = append(in.References, activity.ReplayReference{Kind: group.Kind})
			}
		}
		for _, ref := range u.Refs {
			if ref.Deleted {
				in.Incomplete = true
				continue
			}
			in.References = append(in.References, activity.ReplayReference{Kind: string(ref.Kind)})
		}
		if inv := trace.Invocation; inv != nil {
			in.Summary.Status = inv.Outcome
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
