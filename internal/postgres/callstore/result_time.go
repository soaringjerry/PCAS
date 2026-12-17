package callstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/worker"
)

// ResultPreparedAtTx identifies when the saved result's call was prepared,
// even if a different lease now holds the application step.
func ResultPreparedAtTx(ctx context.Context, tx pgx.Tx, job worker.Job) (*time.Time, error) {
	var at *time.Time
	err := tx.QueryRow(ctx, `SELECT max(c.created_at) FROM background_model_results b
 JOIN model_calls c ON (c.owner_id,c.execution_id,c.reservation_id)=(b.owner_id,b.job_id,b.reservation_id)
 WHERE b.owner_id=$1 AND b.job_id=$2`, string(job.OwnerID), string(job.ID)).Scan(&at)
	return at, err
}
