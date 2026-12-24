package callstore

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
)

// RecordCitationFeedbackTx attaches observe-only shadow citation telemetry to
// the active answer call payload without mutating memory ranking or decay.
func (a Journal) RecordCitationFeedbackTx(ctx context.Context, tx pgx.Tx, owner, execution memory.ID, feedback any) error {
	_, err := tx.Exec(ctx, `UPDATE model_call_payloads p
 SET request_meta = coalesce(p.request_meta, '{}'::jsonb) || jsonb_build_object('citationFeedback', $3::jsonb)
 FROM model_calls c
 WHERE (p.owner_id, p.call_id) = (c.owner_id, c.id)
   AND c.owner_id = $1
   AND c.execution_id = $2
   AND c.stage = 'answer'
   AND c.input_manifest->>'version' = 'interactive-input-v1'
   AND c.recovery_state = 'active'`,
		string(owner), string(execution), string(kernel.JSON(feedback)))
	return err
}
