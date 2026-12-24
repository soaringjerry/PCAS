package activitystore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
)

type modelCallPayloadResponse struct {
	RecoveryState  string `json:"recoveryState,omitempty"`
	RecoveryReason string `json:"recoveryReason,omitempty"`

	CallID            string          `json:"callId"`
	ExecutionID       string          `json:"executionId"`
	RootExecutionID   string          `json:"rootExecutionId"`
	UsageID           *string         `json:"usageId"`
	Function          string          `json:"function"`
	Stage             string          `json:"stage"`
	Provider          string          `json:"provider"`
	Model             string          `json:"model"`
	PromptName        string          `json:"promptName"`
	InstructionHash   string          `json:"instructionHash"`
	SchemaName        string          `json:"schemaName"`
	Outcome           string          `json:"outcome"`
	ErrorCode         string          `json:"errorCode"`
	AccountingState   string          `json:"accountingState"`
	Attempt           int             `json:"attempt"`
	AttemptLimit      int             `json:"attemptLimit"`
	CreatedAt         time.Time       `json:"createdAt"`
	StartedAt         *time.Time      `json:"startedAt"`
	FinishedAt        *time.Time      `json:"finishedAt"`
	DurationMS        *int64          `json:"durationMs"`
	InputTokens       *int            `json:"inputTokens"`
	CachedInputTokens *int            `json:"cachedInputTokens,omitempty"`
	CacheWriteTokens  *int            `json:"cacheWriteTokens,omitempty"`
	OutputTokens      *int            `json:"outputTokens"`
	Cost              *float64        `json:"cost"`
	CacheSavings      *float64        `json:"cacheSavings,omitempty"`
	HasPayload        bool            `json:"hasPayload"`
	Truncated         bool            `json:"truncated"`
	Instructions      string          `json:"instructions"`
	ModelInput        string          `json:"modelInput"`
	PromptJSON        json.RawMessage `json:"promptJson,omitempty"`
	SchemaJSON        json.RawMessage `json:"schemaJson,omitempty"`
	RequestMeta       json.RawMessage `json:"requestMeta,omitempty"`
	RawOutput         string          `json:"rawOutput"`
	ErrorDetail       string          `json:"errorDetail"`
}

// ModelCallPayload returns the full system instructions, user/context input,
// schema, raw model output, and error detail for one model_calls row owned by
// the caller. Historical rows written before payload capture enabled return
// hasPayload=false with their recorded call metadata.
func (s *Activity) ModelCallPayload(ctx context.Context, scope memory.Scope, callID string) (json.RawMessage, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return nil, err
	}
	if !memory.ID(callID).Valid() {
		return nil, memory.ErrInvalid
	}

	var out modelCallPayloadResponse
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var promptName, instructionHash, schemaName *string
		var instructions, modelInput, rawOutput, errorDetail *string
		var promptJSON, schemaJSON, requestMeta json.RawMessage
		var truncated *bool
		var hasPayload bool

		err := tx.QueryRow(ctx, `SELECT c.id::text,c.execution_id::text,c.root_execution_id::text,c.usage_id::text,
 c.function_name,c.stage,c.provider_id,c.model,c.prompt_name,c.instruction_hash,c.schema_name,
 c.outcome,c.error_code,c.recovery_state,c.recovery_reason,c.accounting_state,c.attempt_number,c.attempt_limit,
 c.created_at,c.started_at,c.finished_at,
 (to_jsonb(u)->>'duration_ms')::bigint,u.input_tokens,
 (to_jsonb(u)->>'cached_input_tokens')::int,(to_jsonb(u)->>'cache_write_tokens')::int,
 u.output_tokens,u.cost,(to_jsonb(u)->>'cache_savings')::double precision,
 (p.call_id IS NOT NULL) AS has_payload,
 p.truncated,p.instructions,p.model_input,p.prompt_json,p.schema_json,p.request_meta - 'contextEvents',p.raw_output,p.error_detail
 FROM model_calls c
 LEFT JOIN model_usage u ON (u.owner_id,u.id)=(c.owner_id,c.usage_id)
 LEFT JOIN model_call_payloads p ON (p.owner_id,p.call_id)=(c.owner_id,c.id)
 WHERE c.owner_id=$1 AND c.id=$2::uuid`, string(scope.OwnerID), callID).Scan(
			&out.CallID, &out.ExecutionID, &out.RootExecutionID, &out.UsageID,
			&out.Function, &out.Stage, &out.Provider, &out.Model, &promptName, &instructionHash, &schemaName,
			&out.Outcome, &out.ErrorCode, &out.RecoveryState, &out.RecoveryReason, &out.AccountingState, &out.Attempt, &out.AttemptLimit,
			&out.CreatedAt, &out.StartedAt, &out.FinishedAt,
			&out.DurationMS, &out.InputTokens, &out.CachedInputTokens, &out.CacheWriteTokens,
			&out.OutputTokens, &out.Cost, &out.CacheSavings,
			&hasPayload, &truncated, &instructions, &modelInput, &promptJSON, &schemaJSON, &requestMeta, &rawOutput, &errorDetail,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return memory.ErrNotFound
		}
		if err != nil {
			return err
		}
		if promptName != nil {
			out.PromptName = *promptName
		}
		if instructionHash != nil {
			out.InstructionHash = *instructionHash
		}
		if schemaName != nil {
			out.SchemaName = *schemaName
		}
		out.HasPayload = hasPayload
		if truncated != nil {
			out.Truncated = *truncated
		}
		if instructions != nil {
			out.Instructions = *instructions
		}
		if modelInput != nil {
			out.ModelInput = *modelInput
		}
		if len(promptJSON) > 0 {
			out.PromptJSON = promptJSON
		}
		if len(schemaJSON) > 0 {
			out.SchemaJSON = schemaJSON
		}
		if len(requestMeta) > 0 {
			out.RequestMeta = requestMeta
		}
		if rawOutput != nil {
			out.RawOutput = *rawOutput
		}
		if errorDetail != nil {
			out.ErrorDetail = modelcall.SanitizeErrorDetail(*errorDetail)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return kernel.JSON(out), nil
}
