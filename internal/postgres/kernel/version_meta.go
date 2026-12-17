package kernel

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// SetVersionMetaTx scopes attribution to this transaction, including its
// nested writes. A pooled connection never carries it to another request.
func SetVersionMetaTx(ctx context.Context, tx pgx.Tx, actor, reason, quote, sourceID, turnID string) error {
	_, err := tx.Exec(ctx, `SELECT set_config('pcas.version_actor',$1,true),set_config('pcas.version_reason',$2,true),
 set_config('pcas.version_quote',$3,true),set_config('pcas.version_source_id',$4,true),set_config('pcas.version_turn_id',$5,true)`, actor, reason, quote, sourceID, turnID)
	return err
}
