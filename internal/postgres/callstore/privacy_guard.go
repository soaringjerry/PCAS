package callstore

import (
	"context"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
)

func (s *Calls) HasVaultRefs(ctx context.Context, owner memory.ID, refs []memory.Ref) (bool, error) {
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		if ref.ID.Valid() {
			ids = append(ids, string(ref.ID))
		}
	}
	if len(ids) == 0 {
		return false, nil
	}
	var found bool
	err := s.Pool.QueryRow(ctx, `SELECT owner_has_vault_records($1::uuid) AND EXISTS(SELECT 1 FROM owner_vault_refs WHERE owner_id=$1 AND id=ANY($2::uuid[]))`, string(owner), ids).Scan(&found)
	return found, err
}

// A rejected request never starts a paid invocation or saves prompt content.
func (s *Calls) RecordPrivacyBlock(ctx context.Context, r modelcall.DirectRequest, events []modelcall.PrivacyBlockEvent) error {
	meta := map[string]any{"privacyBlocks": events}
	if gw := memory.GatewayFrom(ctx); gw != nil {
		if ctxEvents := gw.Events(); len(ctxEvents) > 0 {
			meta["contextEvents"] = ctxEvents
			meta["contextVersion"] = 1
		}
	}
	_, err := s.Pool.Exec(ctx, `WITH denied AS (
 INSERT INTO model_calls(owner_id,id,execution_id,root_execution_id,causation_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,input_manifest,outcome,error_code,accounting_state,finished_at)
 VALUES($1,$2,$3,$4,$5,1,1,$6,$7,$8,$9,'{}','failed','vault_cloud_blocked','not_reserved',clock_timestamp())
 RETURNING owner_id,id)
 INSERT INTO model_call_payloads(owner_id,call_id,request_meta) SELECT owner_id,id,$10::jsonb FROM denied`,
		string(r.OwnerID), string(memory.NewID()), string(r.ExecutionID), string(r.RootExecutionID), kernel.NullString(string(r.CausationID)), r.Function, r.Stage, r.Provider.ID, r.Provider.Model, kernel.JSON(meta))
	return err
}
