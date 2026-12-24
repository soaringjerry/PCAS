package selfstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/claimstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace"
	sm "github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

func schedule[T any](ctx context.Context, s *Self, query string, scan pgx.RowToFunc[T], enqueue func(T) (int, error)) (int, error) {
	rows, err := s.Pool.Query(ctx, query)
	if err != nil {
		return 0, err
	}
	owners, err := pgx.CollectRows(rows, scan)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, owner := range owners {
		n, err := enqueue(owner)
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

func workerScope(id memory.ID) memory.Scope {
	return memory.Scope{OwnerID: id, PrincipalID: "worker", IsOwner: true}
}

func configTx(ctx context.Context, tx pgx.Tx, owner memory.ID) (sm.SelfSettings, *time.Location, error) {
	settings, err := kernel.QueryDocument[workspace.Settings](ctx, tx, "SELECT settings FROM workspace_owners WHERE owner_id=$1", owner)
	if err != nil {
		return sm.SelfSettings{}, nil, err
	}
	cfg, err := scanSettings(tx.QueryRow(ctx, "SELECT "+settingsColumns+" FROM owner_self_settings WHERE owner_id=$1", owner))
	return cfg, settings.Location(), err
}

// The self entity supplies a permanent record-version anchor even on quiet days.
// Callers hold the owner row lock. Only one job per owner and stage can be pending.
func queueTx(ctx context.Context, tx pgx.Tx, owner, id memory.ID, stage, key string) (int, error) {
	anchor, err := claimstore.SelfEntityTx(ctx, tx, owner)
	if err != nil {
		return 0, err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO memory_jobs(id,owner_id,record_id,record_version,stage,priority)
 SELECT $1,owner_id,id,version,$4,$5 FROM owner_memory_records
 WHERE owner_id=$2 AND id=$3 AND state='active' AND NOT EXISTS(
 SELECT 1 FROM memory_jobs WHERE owner_id=$2 AND split_part(stage,':',1)=$6 AND state IN ('queued','leased'))
 ON CONFLICT(owner_id,record_id,record_version,stage) DO UPDATE SET
  state='queued',attempts=0,error_code='',available_at=now(),lease_token=NULL,lease_until=NULL,updated_at=now()
 WHERE memory_jobs.state IN ('done','blocked','failed')`, id, owner, anchor, stage+":"+key, kernel.HandoverPriority+1, stage)
	return int(tag.RowsAffected()), err
}

func (s *Self) finish(ctx context.Context, j worker.Job, apply func(context.Context, pgx.Tx) error) error {
	return kernel.BackgroundResultTx(ctx, s.Pool, j.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, j); err != nil {
			return err
		}
		if err := apply(ctx, tx); err != nil {
			return err
		}
		return kernel.Acknowledge(ctx, tx, j)
	})
}
