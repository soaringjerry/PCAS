package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/currentstate/handover"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/interpstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
	"github.com/soaringjerry/PCAS/internal/postgres/workspacestore"
	"github.com/soaringjerry/PCAS/internal/workspace/effort"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
)

func (s *Store) ScheduleStatus(ctx context.Context, now time.Time) (int, error) {
	if now.IsZero() {
		return 0, memory.ErrInvalid
	}
	if _, ok := s.TextModel(); !ok {
		return 0, nil
	}
	count := 0
	rows, err := s.Pool.Query(ctx, "SELECT owner_id::text FROM workspace_owners ORDER BY owner_id")
	if err != nil {
		return 0, err
	}
	owners := []memory.ID{}
	for rows.Next() {
		var owner memory.ID
		if err := rows.Scan(&owner); err != nil {
			rows.Close()
			return count, err
		}
		owners = append(owners, owner)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return count, err
	}
	for _, owner := range owners {
		// Seed area/project anchors in its own tiny transaction (~15ms) so the
		// owner's :background-anchor and :entities advisory locks release
		// immediately instead of blocking compare/extract/alias schedulers
		// across the read-heavy status scans below.
		var anchor memory.Ref
		err := kernel.BackgroundResultTx(ctx, s.Pool, owner, func(ctx context.Context, tx pgx.Tx) error {
			var e error
			anchor, e = interpstore.SeedOrganizeGroupsTx(ctx, tx, owner)
			return e
		})
		if err != nil {
			if s.ScheduleYielded(ctx, owner, handover.Stage, err) {
				continue
			}
			return count, err
		}

		// Run each sub-scheduler in its own short bounded transaction so a
		// heavy owner library never bursts the 2-second write cap and one busy
		// sub-stage cannot roll back or starve the others.
		steps := []struct {
			stage string
			run   func(context.Context, pgx.Tx) (int, error)
		}{
			{
				stage: handover.Stage,
				run: func(ctx context.Context, tx pgx.Tx) (int, error) {
					return workspacestore.EnqueueTopicProjectsTx(ctx, tx, owner, now)
				},
			},
			{
				stage: statestore.DateTidyStage,
				run: func(ctx context.Context, tx pgx.Tx) (int, error) {
					return statestore.EnqueueDateTidyTx(ctx, tx, owner, now)
				},
			},
			{
				stage: handover.Stage,
				run: func(ctx context.Context, tx pgx.Tx) (int, error) {
					return statestore.EnqueueStatusHandoversTx(ctx, tx, map[memory.ID]memory.Ref{owner: anchor}, now)
				},
			},
			{
				stage: workspacestore.ProjectHandoverStage,
				run: func(ctx context.Context, tx pgx.Tx) (int, error) {
					return workspacestore.EnqueueProjectHandoversTx(ctx, tx, owner, anchor, now)
				},
			},
			{
				stage: effort.Stage,
				run: func(ctx context.Context, tx pgx.Tx) (int, error) {
					return workspacestore.EnqueueEffortTx(ctx, tx, owner, anchor, now)
				},
			},
		}
		for _, step := range steps {
			var n int
			err := kernel.BackgroundResultTx(ctx, s.Pool, owner, func(ctx context.Context, tx pgx.Tx) error {
				var e error
				n, e = step.run(ctx, tx)
				return e
			})
			if err != nil {
				if s.ScheduleYielded(ctx, owner, step.stage, err) {
					continue
				}
				return count, err
			}
			count += n
		}
	}
	return count, nil
}

// ScheduleGraphIntel schedules autonomous background AI graph weaving and
// periodic criminological/behavioral detective scans separately from
// ScheduleStatus so legacy handover-only evaluation harnesses never receive
// unexpected graph-intelligence jobs.
func (s *Store) ScheduleGraphIntel(ctx context.Context, now time.Time) (int, error) {
	if now.IsZero() {
		return 0, memory.ErrInvalid
	}
	if _, ok := s.TextModel(); !ok {
		return 0, nil
	}
	count := 0
	rows, err := s.Pool.Query(ctx, "SELECT owner_id::text FROM workspace_owners ORDER BY owner_id")
	if err != nil {
		return 0, err
	}
	owners := []memory.ID{}
	for rows.Next() {
		var owner memory.ID
		if err := rows.Scan(&owner); err != nil {
			rows.Close()
			return count, err
		}
		owners = append(owners, owner)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return count, err
	}
	for _, owner := range owners {
		var anchor memory.Ref
		err := kernel.BackgroundResultTx(ctx, s.Pool, owner, func(ctx context.Context, tx pgx.Tx) error {
			var e error
			anchor, e = interpstore.SeedOrganizeGroupsTx(ctx, tx, owner)
			return e
		})
		if err != nil {
			if s.ScheduleYielded(ctx, owner, graphintel.WeaveStage, err) {
				continue
			}
			return count, err
		}
		for _, step := range []struct {
			stage string
			run   func(context.Context, pgx.Tx) (int, error)
		}{
			{
				stage: graphintel.WeaveStage,
				run: func(ctx context.Context, tx pgx.Tx) (int, error) {
					return statestore.EnqueueGraphWeaveTx(ctx, tx, owner, anchor, now)
				},
			},
			{
				stage: persona.Stage,
				run: func(ctx context.Context, tx pgx.Tx) (int, error) {
					return statestore.EnqueuePersonaTx(ctx, tx, owner, anchor, now)
				},
			},
			{
				stage: graphintel.DetectiveStage,
				run: func(ctx context.Context, tx pgx.Tx) (int, error) {
					return statestore.EnqueueGraphDetectiveTx(ctx, tx, owner, anchor, now)
				},
			},
		} {
			var n int
			err := kernel.BackgroundResultTx(ctx, s.Pool, owner, func(ctx context.Context, tx pgx.Tx) error {
				var e error
				n, e = step.run(ctx, tx)
				return e
			})
			if err != nil {
				if s.ScheduleYielded(ctx, owner, step.stage, err) {
					continue
				}
				return count, err
			}
			count += n
		}
	}
	return count, nil
}
