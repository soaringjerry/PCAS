package claimstore

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// SetMentionRolesTx keeps mention filters consistent after a change of entity type.
func SetMentionRolesTx(ctx context.Context, tx pgx.Tx, owner, entityID, newType string) error {
	newRole := workspace.RoleForEntityType(newType)
	if _, err := tx.Exec(ctx, `
INSERT INTO claim_mentions (owner_id, claim_id, claim_version, entity_id, role)
SELECT owner_id, claim_id, claim_version, entity_id, $3
FROM claim_mentions WHERE owner_id = $1 AND entity_id = $2::uuid
 AND claim_id IN (SELECT id FROM owner_claims WHERE owner_id=$1)
ON CONFLICT DO NOTHING`, owner, entityID, newRole); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
DELETE FROM claim_mentions WHERE owner_id = $1 AND entity_id = $2::uuid
 AND claim_id IN (SELECT id FROM owner_claims WHERE owner_id=$1) AND role <> $3`, owner, entityID, newRole); err != nil {
		return err
	}
	return nil
}

// MarkCorrectedTx redirects reimports to the owner's revision.
func MarkCorrectedTx(ctx context.Context, tx pgx.Tx, owner, id string) error {
	if _, err := tx.Exec(ctx, "UPDATE claim_source_keys SET corrected=true WHERE owner_id=$1 AND claim_id=$2", owner, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO claim_key_redirects(owner_id,key_hash,claim_id) SELECT owner_id,decode(claim_key,'hex'),claim_id FROM claim_source_keys WHERE owner_id=$1 AND claim_id=$2 ON CONFLICT(owner_id,key_hash) DO NOTHING", owner, id); err != nil {
		return err
	}
	return nil
}
