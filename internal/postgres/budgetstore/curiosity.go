package budgetstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/curiosity"
	sm "github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

// Count unsettled reservations only while there is no corresponding usage.
// Both search and generation recheck this under the owner reservation lock.
func CuriosityBudgetTx(ctx context.Context, tx pgx.Tx, owner memory.ID, now time.Time) (curiosity.Budget, error) {
	defaults := sm.DefaultSettings()
	b := curiosity.Budget{Enabled: defaults.CuriosityEnabled, DailyBudget: defaults.CuriosityDailyBudget, MaxRuns: defaults.CuriosityMaxRuns}
	cfg, err := kernel.QueryDocument[workspace.Settings](ctx, tx, "SELECT settings FROM workspace_owners WHERE owner_id=$1", owner)
	if err != nil {
		return b, err
	}
	start, end := curiosity.Day(now, cfg.Location())
	err = tx.QueryRow(ctx, `SELECT coalesce(s.curiosity_enabled,$6),coalesce(s.curiosity_daily_budget,$7),coalesce(s.curiosity_max_runs,$8),
 (SELECT count(*) FROM curiosity_runs c LEFT JOIN memory_jobs j ON (j.owner_id,j.id)=(c.owner_id,c.id)
  WHERE c.owner_id=$1 AND c.run_date=$2 AND (c.error_code<>'queued' OR j.state IN ('done','failed','blocked'))),
 (SELECT coalesce(sum(cost),0) FROM model_usage WHERE owner_id=$1 AND at >= $3 AND at < $4 AND purpose='curiosity')
 + (SELECT coalesce(sum(reserved_cost),0) FROM background_usage b
 WHERE b.owner_id=$1 AND b.stage=$5 AND b.created_at >= $3 AND b.created_at < $4
 AND NOT EXISTS(SELECT 1 FROM model_usage u WHERE u.owner_id=b.owner_id AND u.id=b.id))
 FROM workspace_owners w LEFT JOIN owner_self_settings s USING(owner_id) WHERE w.owner_id=$1`,
		owner, start.Format(time.DateOnly), start, end, curiosity.Stage, defaults.CuriosityEnabled, defaults.CuriosityDailyBudget, defaults.CuriosityMaxRuns).Scan(&b.Enabled, &b.DailyBudget, &b.MaxRuns, &b.RunsToday, &b.SpentToday)
	if err == pgx.ErrNoRows {
		return b, nil
	}
	return b, err
}

func (s *Budgets) CheckCuriosityTx(ctx context.Context, tx pgx.Tx, owner memory.ID, cost float64) error {
	b, err := CuriosityBudgetTx(ctx, tx, owner, s.BusinessNow())
	if err != nil {
		return err
	}
	return b.Check(cost)
}
