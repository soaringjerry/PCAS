package callstore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/usagelog"
)

// DirectCalls journals invocations that need no paid-result recovery.
type DirectCalls struct{ Store *Calls }

func (a DirectCalls) Begin(ctx context.Context, r modelcall.DirectRequest) (modelcall.DirectCall, error) {
	call := modelcall.DirectCall{InvocationID: memory.NewID()}
	refs := r.Refs
	if refs == nil {
		refs = []memory.Ref{}
	}
	manifest := kernel.JSON(map[string]any{"version": "direct-input-v1", "inputs": r.Inputs, "bytes": r.Bytes, "memoryRefs": refs})
	var promptName, promptHash any
	if r.Instructions.Name() != "" {
		promptName, promptHash = r.Instructions.Name(), r.Instructions.Hash()
	}
	var err error
	call.Reservation, err = a.Store.ReserveDirectInvocation(ctx, r.OwnerID, r.Estimate, r.Job, r.Stage, r.IsBackground(), r.Operation == "web_search" || r.Function == "probe", func(ctx context.Context, tx pgx.Tx, reservation string) error {
		if r.Function == "curiosity" {
			if err := a.Store.CheckCuriosityTx(ctx, tx, r.OwnerID, r.Estimate); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `WITH t AS (SELECT clock_timestamp() AS at)
 INSERT INTO model_calls(owner_id,id,execution_id,root_execution_id,causation_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,prompt_name,instruction_hash,input_manifest,required_capabilities,actual_mode,outcome,reservation_id,accounting_state,created_at,started_at,updated_at)
 SELECT $1,$2,$3,$4,$5,1,1,$6,$7,$8,$9,$12,$13,$10,jsonb_build_array($14::text),jsonb_build_object('operation',$14::text),'started',$11,'reserved',t.at,t.at,t.at FROM t`,
			string(r.OwnerID), string(call.InvocationID), string(r.ExecutionID), string(r.RootExecutionID), kernel.NullString(string(r.CausationID)), r.Function, r.Stage, r.Provider.ID, r.Provider.Model, manifest, reservation, promptName, promptHash, r.Operation)
		if err != nil {
			return err
		}
		return upsertDirectPayloadTx(ctx, tx, r, call.InvocationID)
	})
	return call, err
}

// Finish settles the reservation to the usage that the provider adapter gives.
// For a failed or interrupted call that usage is the adapter's estimate, and
// its record says so. This is the rule that these calls had before the gateway.
func (a DirectCalls) Finish(ctx context.Context, r modelcall.DirectRequest, call modelcall.DirectCall, usage ai.Result, callErr error) error {
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), modelcall.PersistenceTimeout)
	defer cancel()
	outcome, code, accounting := "returned", "", "settled"
	replacement, reason, errDetail := modelcall.Replacement(ctx, callErr)
	if replacement != "" {
		outcome, code = "failed", replacement
		usage = modelcall.ReplacementUsage(usage)
	} else if callErr != nil {
		errDetail = modelcall.SanitizeErrorDetail(callErr.Error())
		outcome, code = "failed", "model_call_failed"
		if errors.Is(callErr, modelcall.ErrBatchFailed) {
			code = modelcall.ErrBatchFailed.Error()
		} else if errors.Is(callErr, memory.ErrUnavailable) {
			code = "provider_unavailable"
		}
		if ai.IsRateLimited(callErr) {
			code = modelcall.ErrRateLimited.Error()
		} else if modelcall.OutcomeUnknown(callErr) {
			outcome, code = "unknown", modelcall.ErrOutcomeUnknown.Error()
			if usage.Cost == 0 && r.Estimate > 0 {
				accounting = "held"
			}
		}
	}
	return pgx.BeginFunc(persist, a.Store.Pool, func(tx pgx.Tx) error {
		var usageID any
		var reservation any = call.Reservation
		// Probes and search record attempts and latency even without token billing.
		recordAttempt := r.Function == "probe" || r.Operation == "web_search"
		switch {
		case !recordAttempt && (code == "provider_unavailable" || code == modelcall.ErrRateLimited.Error()) && usage.InputTokens+usage.OutputTokens == 0:
			// The provider received nothing. Remove the reservation so that a
			// later attempt of the same job is not refused as a second paid call.
			accounting, reservation = "not_reserved", nil
			if _, err := tx.Exec(persist, "DELETE FROM background_usage WHERE owner_id=$1 AND id=$2", string(r.OwnerID), call.Reservation); err != nil {
				return err
			}
		default:
			if recordAttempt || usage.InputTokens+usage.OutputTokens > 0 {
				usageID = call.Reservation
				record := usagelog.ModelUsage{OwnerID: r.OwnerID, ID: memory.ID(call.Reservation), Purpose: r.Function, AgentID: r.Provider.ID, Model: r.Provider.Model, DurationMS: usage.DurationMS, InputTokens: usage.InputTokens, CachedInputTokens: usage.CachedInputTokens, CacheWriteTokens: usage.CacheWriteTokens, CacheSavings: usage.CacheSavings, OutputTokens: usage.OutputTokens, InputEstimated: usage.InputEstimated, OutputEstimated: usage.OutputEstimated, Cost: usage.Cost, CostEstimated: usage.CostEstimated, MemoryRefs: r.Refs}
				if r.Operation == "web_search" && r.Function != "probe" && r.Function != "curiosity" {
					record.Purpose = "web_search"
				}
				record.JobID = string(r.UsageJob)
				if r.Job != nil {
					record.JobID = string(r.Job.ID)
				}
				if err := usagelog.RecordUsageTx(persist, tx, record); err != nil {
					return err
				}
			}
			settledCost := usage.Cost
			if outcome == "unknown" && settledCost == 0 && r.Estimate > 0 {
				settledCost = r.Estimate
			}
			if _, err := tx.Exec(persist, "UPDATE background_usage SET reserved_cost=$3 WHERE owner_id=$1 AND id=$2", string(r.OwnerID), call.Reservation, settledCost); err != nil {
				return err
			}
			if errors.Is(callErr, modelcall.ErrBatchFailed) && r.RootExecutionID.Valid() && r.RootExecutionID != r.ExecutionID {
				// Reverse the failed batch submission's estimated billing so a failed
				// remote Gemini batch does not permanently consume daily budget.
				if _, err := tx.Exec(persist, `UPDATE background_usage SET reserved_cost=0 WHERE owner_id=$1 AND id IN (SELECT reservation_id FROM model_calls WHERE owner_id=$1 AND execution_id=$2 AND root_execution_id=$2 AND reservation_id IS NOT NULL)`, string(r.OwnerID), string(r.RootExecutionID)); err != nil {
					return err
				}
				if _, err := tx.Exec(persist, `UPDATE model_usage SET cost=0 WHERE owner_id=$1 AND id IN (SELECT usage_id FROM model_calls WHERE owner_id=$1 AND execution_id=$2 AND root_execution_id=$2 AND usage_id IS NOT NULL)`, string(r.OwnerID), string(r.RootExecutionID)); err != nil {
					return err
				}
			}
		}
		tag, err := tx.Exec(persist, `UPDATE model_calls SET outcome=$3,error_code=$4,accounting_state=$5,usage_id=$6,reservation_id=$7,
 recovery_state=CASE WHEN $8<>'' THEN 'replaced' ELSE recovery_state END,recovery_reason=$8,finished_at=clock_timestamp(),updated_at=clock_timestamp() WHERE owner_id=$1 AND id=$2 AND outcome='started'`,
			string(r.OwnerID), string(call.InvocationID), outcome, code, accounting, usageID, reservation, reason)
		if err == nil && tag.RowsAffected() != 1 {
			return memory.ErrConflict
		}
		if err != nil {
			return err
		}
		return savePayloadOutcomeTx(persist, tx, r.OwnerID, call.InvocationID, usage.Text, errDetail, nil, usage.RoundUsages, usage.RoundTranscripts, usage.ToolTraces, nil)
	})
}

// A started call that outlives every provider timeout was interrupted with its
// process. The longest provider request lasts three minutes. Its outcome stays
// unknown and its reservation stays held.
func (a DirectCalls) recordInterrupted(ctx context.Context) error {
	_, err := a.Store.Pool.Exec(ctx, `UPDATE model_calls SET outcome='unknown',error_code=$1,accounting_state='held',finished_at=clock_timestamp(),updated_at=clock_timestamp(),actual_mode=actual_mode||'{"interruptedReason":"process_interrupted"}'::jsonb
 WHERE input_manifest->>'version' IN ('direct-input-v1','embedding-input-v1') AND outcome='started' AND started_at<clock_timestamp()-interval '10 minutes'`, modelcall.ErrOutcomeUnknown.Error())
	return err
}
