package activitystore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace/activity"
)

func (s *Activity) ModelCallCacheXRay(ctx context.Context, scope memory.Scope, callID, compareTo string) (activity.CacheXRayReport, error) {
	var report activity.CacheXRayReport
	if err := kernel.RequireOwner(scope); err != nil {
		return report, err
	}
	if !memory.ID(callID).Valid() || compareTo != "" && (!memory.ID(compareTo).Valid() || strings.EqualFold(callID, compareTo)) {
		return report, memory.ErrInvalid
	}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		in, _, err := cacheXRayTx(ctx, tx, scope.OwnerID, callID, compareTo, false)
		if err == nil {
			report = activity.BuildCacheXRay(in)
		}
		return err
	})
	return report, err
}

type cacheProjection struct {
	activity.CacheCall
	root, conversation string
	promptJSON         json.RawMessage
}

// Call IDs, usage IDs and conversation IDs are unique only within an owner.
const cacheRefSQL = `c.id::text,coalesce(c.usage_id::text,''),c.function_name,c.stage,
 c.provider_id,c.model,c.created_at,coalesce(c.actual_mode->>'routingRole','')`

func cacheCallTx(ctx context.Context, tx pgx.Tx, owner memory.ID, id string, review bool) (cacheProjection, error) {
	var p cacheProjection
	ref := &p.Ref
	err := tx.QueryRow(ctx, `SELECT `+cacheRefSQL+`,c.root_execution_id::text,coalesce(t.conversation_id::text,''),
 p.call_id IS NOT NULL,coalesce(p.instructions,''),coalesce(p.model_input,''),p.request_meta,coalesce(p.truncated,false),
 CASE WHEN $3 AND p.prompt_json ? 'jev' THEN jsonb_build_object('jev',p.prompt_json->'jev') END,
 coalesce(u.input_tokens,0),coalesce(u.cached_input_tokens,0),coalesce(u.cache_write_tokens,0),coalesce(u.output_tokens,0),
 coalesce(u.cost,0),coalesce(u.cache_savings,0)
 FROM model_calls c
 LEFT JOIN model_call_payloads p ON (p.owner_id,p.call_id)=(c.owner_id,c.id)
 LEFT JOIN model_usage u ON (u.owner_id,u.id)=(c.owner_id,c.usage_id)
 LEFT JOIN desk_turns t ON (t.owner_id,t.id)=(u.owner_id,u.turn_id)
 WHERE c.owner_id=$1 AND c.id=$2::uuid`, string(owner), id, review).Scan(
		&ref.ID, &ref.UsageID, &p.Function, &ref.Stage, &ref.Provider, &ref.Model, &ref.At, &ref.Role, &p.root, &p.conversation,
		&p.HasPayload, &p.Instructions, &p.ModelInput, &p.RequestMeta, &p.Truncated, &p.promptJSON,
		&p.InputTokens, &p.CachedInputTokens, &p.CacheWriteTokens, &p.OutputTokens, &p.Cost, &p.CacheSavings)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, memory.ErrNotFound
	}
	ref.Label = activity.CallLabel(p.Function, ref.Stage)
	return p, err
}

func baselineTx(ctx context.Context, tx pgx.Tx, owner memory.ID, c cacheProjection) (string, string, error) {
	const prior = `WHERE c.owner_id=$1 AND (c.created_at,c.id)<($2,$3::uuid) AND c.outcome='returned' `
	const latest = ` ORDER BY c.created_at DESC,c.id DESC LIMIT 1`
	args := []any{string(owner), c.Ref.At, c.Ref.ID}
	var query, mode string
	switch {
	case c.Ref.Stage == "selfcheck" || strings.HasPrefix(c.Ref.Stage, "selfcheck:"):
		mode = "selfcheck_answer"
		query = `SELECT c.id::text FROM model_calls c ` + prior + `AND c.root_execution_id=$4::uuid AND c.stage='answer'` + latest
		args = append(args, c.root)
	case c.Function == "secretary" && c.Ref.Stage == "answer" && c.conversation != "":
		mode = "prev_turn"
		query = `SELECT c.id::text FROM model_calls c
   JOIN model_usage u ON (u.owner_id,u.id)=(c.owner_id,c.usage_id)
   JOIN desk_turns t ON (t.owner_id,t.id)=(u.owner_id,u.turn_id) ` + prior + `
   AND c.function_name='secretary' AND c.stage='answer' AND t.conversation_id=$4::uuid
   AND c.root_execution_id<>$5::uuid` + latest
		args = append(args, c.conversation, c.root)
	default:
		mode = "same_role"
		query = `SELECT c.id::text FROM model_calls c ` + prior + `AND c.function_name=$4 AND c.stage=$5
   ORDER BY (coalesce(c.actual_mode->>'routingRole','')=$6) DESC,c.created_at DESC,c.id DESC LIMIT 1`
		args = append(args, c.Function, c.Ref.Stage, c.Ref.Role)
	}
	var id string
	err := tx.QueryRow(ctx, query, args...).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", mode, nil
	}
	return id, mode, err
}

func cacheXRayTx(ctx context.Context, tx pgx.Tx, owner memory.ID, id, compareTo string, review bool) (activity.CacheXRayInput, json.RawMessage, error) {
	var in activity.CacheXRayInput
	current, err := cacheCallTx(ctx, tx, owner, id, review)
	if err != nil {
		return in, nil, err
	}
	in.Current = current.CacheCall
	in.BaselineMode = "manual"
	if compareTo == "" {
		compareTo, in.BaselineMode, err = baselineTx(ctx, tx, owner, current)
		if err != nil {
			return in, nil, err
		}
	}
	if compareTo != "" {
		base, err := cacheCallTx(ctx, tx, owner, compareTo, false)
		if err != nil {
			return in, nil, err
		}
		in.Baseline = &base.CacheCall
	}
	rows, err := tx.Query(ctx, `SELECT `+cacheRefSQL+` FROM model_calls c
 WHERE c.owner_id=$1 AND c.function_name=$2 AND c.id<>$3::uuid AND c.outcome='returned'
 ORDER BY c.created_at DESC,c.id DESC LIMIT 12`, string(owner), current.Function, id)
	if err != nil {
		return in, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ref activity.CallRef
		var function string
		if err := rows.Scan(&ref.ID, &ref.UsageID, &function, &ref.Stage, &ref.Provider, &ref.Model, &ref.At, &ref.Role); err != nil {
			return in, nil, err
		}
		ref.Label = activity.CallLabel(function, ref.Stage)
		in.Candidates = append(in.Candidates, ref)
	}
	return in, current.promptJSON, rows.Err()
}
