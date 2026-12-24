package selfstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
	sm "github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

type rowReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func readCard(ctx context.Context, db rowReader, owner memory.ID) (sm.StateCard, error) {
	var c sm.StateCard
	err := db.QueryRow(ctx, `SELECT mood,concerns,active_opinions,recent_spark,bucket_summary,bucket_frozen_at,updated_at
 FROM self_state_cards WHERE owner_id=$1`, string(owner)).Scan(&c.Mood, &c.Concerns, &c.ActiveOpinions, &c.RecentSpark, &c.BucketSummary, &c.BucketFrozenAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return sm.StateCard{Concerns: []sm.Concern{}, ActiveOpinions: []sm.Opinion{}}, nil
	}
	return c, err
}

func (s *Self) GetStateCard(ctx context.Context, scope memory.Scope) (sm.StateCard, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return sm.StateCard{}, err
	}
	return readCard(ctx, s.Pool, scope.OwnerID)
}

func saveCard(ctx context.Context, tx pgx.Tx, owner memory.ID, c *sm.StateCard) error {
	if c.Concerns == nil {
		c.Concerns = []sm.Concern{}
	}
	if c.ActiveOpinions == nil {
		c.ActiveOpinions = []sm.Opinion{}
	}
	return tx.QueryRow(ctx, `INSERT INTO self_state_cards(owner_id,mood,concerns,active_opinions,recent_spark,bucket_summary,bucket_frozen_at)
 VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(owner_id) DO UPDATE SET mood=excluded.mood,concerns=excluded.concerns,
 active_opinions=excluded.active_opinions,recent_spark=excluded.recent_spark,bucket_summary=excluded.bucket_summary,
 bucket_frozen_at=excluded.bucket_frozen_at,updated_at=clock_timestamp() RETURNING bucket_frozen_at,updated_at`,
		string(owner), c.Mood, kernel.JSON(c.Concerns), kernel.JSON(c.ActiveOpinions), c.RecentSpark, c.BucketSummary, c.BucketFrozenAt).Scan(&c.BucketFrozenAt, &c.UpdatedAt)
}

func (s *Self) UpsertStateCard(ctx context.Context, scope memory.Scope, in sm.StateCard) (sm.StateCard, error) {
	err := s.write(ctx, scope, func(tx pgx.Tx) error {
		if !in.Valid() {
			return memory.ErrInvalid
		}
		if err := kernel.SetVersionMetaTx(ctx, tx, "user", "self_state_update", "", "", ""); err != nil {
			return err
		}
		prior, err := readCard(ctx, tx, scope.OwnerID)
		if err != nil {
			return err
		}
		settings, err := kernel.QueryDocument[workspace.Settings](ctx, tx, "SELECT settings FROM workspace_owners WHERE owner_id=$1", string(scope.OwnerID))
		if err != nil {
			return err
		}
		in = in.Freeze(prior, s.BusinessNow(), settings.Location())
		return saveCard(ctx, tx, scope.OwnerID, &in)
	})
	return in, err
}

// RestoreStateTx replays the frozen summary and timestamp verbatim. The caller
// holds the owner lock and supplies the attribution for the new version.
func RestoreStateTx(ctx context.Context, tx pgx.Tx, owner memory.ID, snapshot json.RawMessage) error {
	var c sm.StateCard
	if err := json.Unmarshal(snapshot, &c); err != nil {
		return err
	}
	return saveCard(ctx, tx, owner, &c)
}

func (s *Self) ResetSelfMemory(ctx context.Context, scope memory.Scope, mode string, since *time.Time) (sm.ResetResult, error) {
	var out sm.ResetResult
	err := s.write(ctx, scope, func(tx pgx.Tx) error {
		if !sm.ValidReset(mode, since) {
			return memory.ErrInvalid
		}
		owner := string(scope.OwnerID)
		snap := json.RawMessage(`{}`)
		if mode == "since" {
			var data []byte
			err := tx.QueryRow(ctx, `SELECT version,snapshot FROM object_versions
    WHERE owner_id=$1 AND object_kind='self_state' AND object_id=$1 AND created_at<$2
    ORDER BY created_at DESC,version DESC LIMIT 1`, owner, since).Scan(&out.RestoredVersion, &data)
			if err == nil {
				snap = data
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		} else {
			since = nil
		}
		rows, err := tx.Query(ctx, `UPDATE memory_records SET state='withdrawn',updated_at=clock_timestamp()
   WHERE owner_id=$1 AND memory_origin='system_self' AND state='active'
   AND ($2::timestamptz IS NULL OR created_at >= $2) RETURNING id::text`, owner, since)
		if err != nil {
			return err
		}
		withdrawnIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		out.Withdrawn = int64(len(withdrawnIDs))
		if len(withdrawnIDs) > 0 {
			if _, err = tx.Exec(ctx, `UPDATE record_versions SET state='withdrawn' WHERE owner_id=$1 AND record_id=ANY($2::uuid[])`, owner, withdrawnIDs); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `UPDATE memory_jobs SET state='done',error_code='withdrawn',lease_token=NULL,lease_until=NULL,updated_at=clock_timestamp()
				WHERE owner_id=$1 AND record_id=ANY($2::uuid[]) AND state IN ('queued','leased')`, owner, withdrawnIDs); err != nil {
				return err
			}
		}
		if err = kernel.SetVersionMetaTx(ctx, tx, "user", "self_reset_"+mode, "", "", ""); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "SELECT set_config('pcas.force_object_version',$1,true)", owner); err != nil {
			return err
		}
		return RestoreStateTx(ctx, tx, scope.OwnerID, snap)
	})
	if err != nil {
		return sm.ResetResult{}, err
	}
	return out, nil
}

const settingsColumns = `mood_tail_enabled,dream_enabled,dream_hour,curiosity_enabled,curiosity_daily_budget,curiosity_max_runs,active_skin_id,worldline_skins`

func scanSettings(row pgx.Row) (sm.SelfSettings, error) {
	var s sm.SelfSettings
	err := row.Scan(&s.MoodTailEnabled, &s.DreamEnabled, &s.DreamHour, &s.CuriosityEnabled, &s.CuriosityDailyBudget, &s.CuriosityMaxRuns, &s.ActiveSkinID, &s.WorldlineSkins)
	if errors.Is(err, pgx.ErrNoRows) {
		return sm.DefaultSettings(), nil
	}
	return s, err
}

func (s *Self) GetSelfSettings(ctx context.Context, scope memory.Scope) (sm.SelfSettings, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return sm.SelfSettings{}, err
	}
	return scanSettings(s.Pool.QueryRow(ctx, "SELECT "+settingsColumns+" FROM owner_self_settings WHERE owner_id=$1", string(scope.OwnerID)))
}

func (s *Self) UpsertSelfSettings(ctx context.Context, scope memory.Scope, in sm.SelfSettings) (sm.SelfSettings, error) {
	var out sm.SelfSettings
	err := s.write(ctx, scope, func(tx pgx.Tx) error {
		if !in.Valid() {
			return memory.ErrInvalid
		}
		if in.WorldlineSkins == nil {
			in.WorldlineSkins = map[string]string{}
		}
		var err error
		out, err = scanSettings(tx.QueryRow(ctx, `INSERT INTO owner_self_settings(owner_id,`+settingsColumns+`)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
   ON CONFLICT(owner_id) DO UPDATE SET mood_tail_enabled=excluded.mood_tail_enabled,dream_enabled=excluded.dream_enabled,
   dream_hour=excluded.dream_hour,curiosity_enabled=excluded.curiosity_enabled,curiosity_daily_budget=excluded.curiosity_daily_budget,
   curiosity_max_runs=excluded.curiosity_max_runs,active_skin_id=excluded.active_skin_id,
   worldline_skins=excluded.worldline_skins,updated_at=clock_timestamp() RETURNING `+settingsColumns,
			string(scope.OwnerID), in.MoodTailEnabled, in.DreamEnabled, in.DreamHour, in.CuriosityEnabled, in.CuriosityDailyBudget, in.CuriosityMaxRuns, in.ActiveSkinID, kernel.JSON(in.WorldlineSkins)))
		return err
	})
	return out, err
}

func (s *Self) ActiveSkinSelection(ctx context.Context, scope memory.Scope) (string, map[string]string, error) {
	cfg, err := s.GetSelfSettings(ctx, scope)
	if err != nil {
		return "", nil, err
	}
	if cfg.WorldlineSkins == nil {
		cfg.WorldlineSkins = map[string]string{}
	}
	return cfg.ActiveSkinID, cfg.WorldlineSkins, nil
}

func (s *Self) SaveSkinSelection(ctx context.Context, scope memory.Scope, skinID string, worldlines map[string]string) error {
	return s.write(ctx, scope, func(tx pgx.Tx) error {
		cfg, err := scanSettings(tx.QueryRow(ctx, "SELECT "+settingsColumns+" FROM owner_self_settings WHERE owner_id=$1", string(scope.OwnerID)))
		if err != nil {
			return err
		}
		cfg.ActiveSkinID = skinID
		if worldlines == nil {
			worldlines = map[string]string{}
		}
		cfg.WorldlineSkins = worldlines
		if !cfg.Valid() {
			return memory.ErrInvalid
		}
		_, err = tx.Exec(ctx, `INSERT INTO owner_self_settings(owner_id,`+settingsColumns+`)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
   ON CONFLICT(owner_id) DO UPDATE SET active_skin_id=excluded.active_skin_id,
   worldline_skins=excluded.worldline_skins,updated_at=clock_timestamp()`,
			string(scope.OwnerID), cfg.MoodTailEnabled, cfg.DreamEnabled, cfg.DreamHour, cfg.CuriosityEnabled, cfg.CuriosityDailyBudget, cfg.CuriosityMaxRuns, cfg.ActiveSkinID, kernel.JSON(cfg.WorldlineSkins))
		return err
	})
}
