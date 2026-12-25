package activitystore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/usagelog"
	"github.com/soaringjerry/PCAS/internal/workspace/secretary"
)

type traceCallRef = usagelog.CallRef

type traceUsageCall struct {
	DurationMS        *int64          `json:"durationMs"`
	ExecutionTiming   json.RawMessage `json:"executionTiming,omitempty"`
	InputEstimated    bool            `json:"inputEstimated"`
	OutputEstimated   bool            `json:"outputEstimated"`
	CostEstimated     bool            `json:"costEstimated"`
	Tier              string          `json:"tier"`
	Plan              json.RawMessage `json:"plan,omitempty"`
	ID                memory.ID       `json:"id"`
	At                time.Time       `json:"at"`
	Purpose           string          `json:"purpose"`
	AgentID           *string         `json:"agentId"`
	Model             string          `json:"model"`
	InputTokens       int             `json:"inputTokens"`
	CachedInputTokens int             `json:"cachedInputTokens"`
	CacheWriteTokens  int             `json:"cacheWriteTokens"`
	OutputTokens      int             `json:"outputTokens"`
	Cost              float64         `json:"cost"`
	CacheSavings      float64         `json:"cacheSavings"`
	TurnID            *string         `json:"turnId"`
	RunID             *string         `json:"runId"`
	JobID             *string         `json:"jobId"`
	Refs              []traceCallRef  `json:"refs"`
}

type traceInvocation struct {
	ReviewPaths    json.RawMessage `json:"-"`
	InputMarks     json.RawMessage `json:"-"`
	ToolRefs       json.RawMessage `json:"-"`
	ToolLinks      json.RawMessage `json:"-"`
	FilteredRefs   json.RawMessage `json:"-"`
	RecallLinks    json.RawMessage `json:"-"` // Internal versioned references for replay only.
	RecoveryReason string          `json:"recoveryReason,omitempty"`
	ErrorDetail    string          `json:"errorDetail,omitempty"`

	ID                  string          `json:"id"`
	ExecutionID         string          `json:"executionId"`
	RootExecutionID     string          `json:"rootExecutionId"`
	Function            string          `json:"function"`
	Stage               string          `json:"stage"`
	Provider            string          `json:"provider"`
	Model               string          `json:"model"`
	RoutingRole         string          `json:"routingRole,omitempty"`
	PromptName          string          `json:"promptName"`
	SchemaName          string          `json:"schemaName"`
	Outcome             string          `json:"outcome"`
	ErrorCode           string          `json:"errorCode"`
	AccountingState     string          `json:"accountingState"`
	Attempt             int             `json:"attempt"`
	AttemptLimit        int             `json:"attemptLimit"`
	RecoveryState       string          `json:"recoveryState"`
	UnsupportedFallback json.RawMessage `json:"unsupportedFallback,omitempty"`
	InputBytes          *int64          `json:"inputBytes,omitempty"`
	Coverage            string          `json:"coverage,omitempty"`
	Gaps                []string        `json:"gaps"`
	HasPayload          bool            `json:"hasPayload"`
	Smoke               bool            `json:"smoke,omitempty"`
	ToolTraces          json.RawMessage `json:"toolTraces,omitempty"`
	Searches            []string        `json:"searches,omitempty"`
}

type traceChainCall struct {
	RecoveryState  string `json:"recoveryState,omitempty"`
	RecoveryReason string `json:"recoveryReason,omitempty"`
	ErrorDetail    string `json:"errorDetail,omitempty"`

	ID                string          `json:"id"`
	UsageID           *string         `json:"usageId"`
	Function          string          `json:"function"`
	Stage             string          `json:"stage"`
	Provider          string          `json:"provider"`
	Model             string          `json:"model"`
	RoutingRole       string          `json:"routingRole,omitempty"`
	PromptName        string          `json:"promptName"`
	Outcome           string          `json:"outcome"`
	ErrorCode         string          `json:"errorCode"`
	AccountingState   string          `json:"accountingState"`
	DurationMS        *int64          `json:"durationMs"`
	InputTokens       *int            `json:"inputTokens"`
	CachedInputTokens *int            `json:"cachedInputTokens"`
	OutputTokens      *int            `json:"outputTokens"`
	Cost              *float64        `json:"cost"`
	CacheSavings      *float64        `json:"cacheSavings"`
	RefCount          int             `json:"refCount"`
	At                time.Time       `json:"at"`
	IsCurrent         bool            `json:"isCurrent"`
	HasPayload        bool            `json:"hasPayload"`
	ToolTraces        json.RawMessage `json:"toolTraces,omitempty"`
	Searches          []string        `json:"searches,omitempty"`
}

type tracePlanGroup struct {
	Key  string `json:"key"`
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type traceTurn struct {
	ConversationID *string   `json:"conversationId,omitempty"`
	ID             string    `json:"id"`
	ThingID        *string   `json:"thingId"`
	Question       string    `json:"question"`
	Answer         string    `json:"answer"`
	CreatedAt      time.Time `json:"createdAt"`
	DependencyKeys []string  `json:"dependencyKeys"`
}

type traceRun struct {
	ID            string  `json:"id"`
	ThingID       *string `json:"thingId"`
	Kind          string  `json:"kind"`
	Status        string  `json:"status"`
	Prompt        string  `json:"prompt"`
	OutputPreview string  `json:"outputPreview"`
	Error         string  `json:"error"`
}

type traceAction struct {
	ID        string     `json:"id"`
	Source    string     `json:"source"`
	Summary   string     `json:"summary"`
	Changes   int        `json:"changes"`
	CreatedAt time.Time  `json:"createdAt"`
	UndoneAt  *time.Time `json:"undoneAt"`
	ExpiredAt *time.Time `json:"expiredAt"`
	ItemIDs   []string   `json:"itemIds"`
}

type usageCallTrace struct {
	Call       traceUsageCall   `json:"call"`
	Invocation *traceInvocation `json:"invocation"`
	Chain      []traceChainCall `json:"chain"`
	PlanGroups []tracePlanGroup `json:"planGroups"`
	Turn       *traceTurn       `json:"turn"`
	Run        *traceRun        `json:"run"`
	Actions    []traceAction    `json:"actions"`
}

// UsageCallTrace returns the full causal execution flow for one model_usage row:
// triggering turn/run, retrieval plan groups, sibling model_calls in the same
// root execution, resolved cited/context memory refs, and resulting actions.
func (s *Activity) UsageCallTrace(ctx context.Context, scope memory.Scope, id string) (json.RawMessage, error) {
	var raw json.RawMessage
	err := s.withUsageCallTrace(ctx, scope, id, func(_ pgx.Tx, out usageCallTrace) error {
		var err error
		raw, err = json.Marshal(out)
		return err
	})
	return raw, err
}

// Keep all dependent reads in one snapshot, including a replay's comparison.
func (s *Activity) withUsageCallTrace(ctx context.Context, scope memory.Scope, id string, consume func(pgx.Tx, usageCallTrace) error) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	if !memory.ID(id).Valid() {
		return memory.ErrInvalid
	}

	out := usageCallTrace{
		Chain:      []traceChainCall{},
		PlanGroups: []tracePlanGroup{},
		Actions:    []traceAction{},
	}

	return pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT u.id::text,u.at,u.purpose,u.agent_id,u.model,u.input_tokens,
 coalesce((to_jsonb(u)->>'cached_input_tokens')::int,0),coalesce((to_jsonb(u)->>'cache_write_tokens')::int,0),
 u.output_tokens,u.cost,coalesce((to_jsonb(u)->>'cache_savings')::double precision,0),
 u.turn_id::text,u.run_id::text,u.job_id::text,u.memory_refs,u.tier,u.plan,u.input_estimated,u.output_estimated,u.cost_estimated,(to_jsonb(u)->>'duration_ms')::bigint,
 CASE WHEN e.id IS NOT NULL THEN jsonb_build_object('kind',e.kind,'tier',e.tier,'prepareMs',e.prepare_ms,'answerMs',e.answer_ms,'selfcheckMs',e.selfcheck_ms,'writebackMs',e.writeback_ms,'modelMs',e.model_ms,'totalMs',e.total_ms,'otherMs',e.other_ms) END
 FROM model_usage u LEFT JOIN execution_timings e ON e.owner_id=u.owner_id AND e.id=coalesce(u.turn_id,u.run_id)
 AND e.kind=CASE WHEN u.turn_id IS NOT NULL THEN 'secretary' ELSE 'deputy' END
 WHERE u.owner_id=$1 AND u.id=$2`, string(scope.OwnerID), id).Scan(
			&out.Call.ID, &out.Call.At, &out.Call.Purpose, &out.Call.AgentID, &out.Call.Model, &out.Call.InputTokens,
			&out.Call.CachedInputTokens, &out.Call.CacheWriteTokens,
			&out.Call.OutputTokens, &out.Call.Cost, &out.Call.CacheSavings, &out.Call.TurnID, &out.Call.RunID, &out.Call.JobID, &out.Call.Refs, &out.Call.Tier,
			&out.Call.Plan, &out.Call.InputEstimated, &out.Call.OutputEstimated, &out.Call.CostEstimated, &out.Call.DurationMS, &out.Call.ExecutionTiming,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return memory.ErrNotFound
		}
		if err != nil {
			return err
		}

		if err := usagelog.ResolveCallRefsTx(ctx, tx, scope.OwnerID, 120, out.Call.Refs); err != nil {
			return err
		}

		// 1. Resolve plan groups (self:* and entity:<uuid> -> latest entity name).
		if len(out.Call.Plan) > 0 {
			groups, err := resolveTracePlanGroupsTx(ctx, tx, scope.OwnerID, out.Call.Plan)
			if err != nil {
				return err
			}
			out.PlanGroups = groups
		}

		// 2. Load linked model_calls row (if recorded through the gateway) and its causal chain.
		var inv traceInvocation
		var promptName, schemaName, coverage *string
		var gaps, searches []string
		err = tx.QueryRow(ctx, `SELECT c.id::text,c.execution_id::text,c.root_execution_id::text,c.function_name,c.stage,
 c.provider_id,c.model,coalesce(c.actual_mode->>'routingRole',''),c.prompt_name,c.schema_name,c.outcome,c.error_code,c.accounting_state,
 c.attempt_number,c.attempt_limit,c.recovery_state,coalesce(c.recovery_reason,''),coalesce(left(p.error_detail,240),''),c.actual_mode->'unsupportedFallback',
 CASE WHEN jsonb_typeof(c.input_manifest->'inputBytes')='number' THEN (c.input_manifest->>'inputBytes')::bigint END,
 c.input_manifest->>'coverage',
 coalesce(ARRAY(SELECT jsonb_array_elements_text(c.input_manifest->'gaps')), '{}'::text[]),
 c.input_manifest->'recallLinks',
 CASE WHEN c.stage='answer' AND c.input_manifest->'memoryRefs'=u.memory_refs
      THEN c.input_manifest->'inputMarks' END,
 CASE WHEN c.stage='answer' AND c.input_manifest->'memoryRefs'=u.memory_refs
      THEN c.input_manifest->'reviewPaths' END,
 CASE WHEN c.result_receipt ? 'toolRefs' THEN
   CASE WHEN c.result_receipt->'billing'->'toolTraces'=p.request_meta->'toolTraces'
        THEN c.result_receipt->'toolRefs' ELSE '[]'::jsonb END
 END,
 CASE WHEN c.result_receipt ? 'toolLinks' AND c.result_receipt->'billing'->'toolTraces'=p.request_meta->'toolTraces'
      THEN c.result_receipt->'toolLinks' END,
 CASE WHEN c.result_receipt->'privacy'->'events'=p.request_meta->'privacyBlocks'
      THEN c.result_receipt->'privacy'->'refs' END,
 (p.call_id IS NOT NULL),
 EXISTS(SELECT 1 FROM desk_smoke_requests sr WHERE sr.owner_id=c.owner_id AND (sr.request_id=c.execution_id OR sr.request_id=c.root_execution_id)),
 CASE WHEN jsonb_typeof(p.request_meta->'toolTraces')='array' THEN p.request_meta->'toolTraces' END,
 coalesce(ARRAY(SELECT jsonb_array_elements_text(CASE WHEN jsonb_typeof(p.request_meta->'searches')='array' THEN p.request_meta->'searches' ELSE '[]'::jsonb END)), '{}'::text[])
 FROM model_calls c
 JOIN model_usage u ON (u.owner_id,u.id)=(c.owner_id,c.usage_id)
 LEFT JOIN model_call_payloads p ON (p.owner_id,p.call_id)=(c.owner_id,c.id)
 WHERE c.owner_id=$1 AND c.usage_id=$2 LIMIT 1`, string(scope.OwnerID), id).Scan(
			&inv.ID, &inv.ExecutionID, &inv.RootExecutionID, &inv.Function, &inv.Stage,
			&inv.Provider, &inv.Model, &inv.RoutingRole, &promptName, &schemaName, &inv.Outcome, &inv.ErrorCode, &inv.AccountingState,
			&inv.Attempt, &inv.AttemptLimit, &inv.RecoveryState, &inv.RecoveryReason, &inv.ErrorDetail, &inv.UnsupportedFallback,
			&inv.InputBytes, &coverage, &gaps, &inv.RecallLinks, &inv.InputMarks, &inv.ReviewPaths, &inv.ToolRefs, &inv.ToolLinks, &inv.FilteredRefs, &inv.HasPayload, &inv.Smoke, &inv.ToolTraces, &searches,
		)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil {
			if promptName != nil {
				inv.PromptName = *promptName
			}
			if schemaName != nil {
				inv.SchemaName = *schemaName
			}
			if coverage != nil {
				inv.Coverage = *coverage
			}
			if gaps == nil {
				gaps = []string{}
			}
			inv.Gaps = gaps
			if len(searches) > 0 {
				inv.Searches = searches
			}
			inv.ErrorDetail = modelcall.SanitizeErrorDetail(inv.ErrorDetail)
			out.Invocation = &inv

			rows, err := tx.Query(ctx, `SELECT c.id::text,c.usage_id::text,c.function_name,c.stage,c.provider_id,c.model,
 coalesce(c.actual_mode->>'routingRole',''),coalesce(c.prompt_name,''),c.recovery_state,coalesce(c.recovery_reason,''),coalesce(left(p.error_detail,240),''),c.outcome,c.error_code,c.accounting_state,
 (to_jsonb(u)->>'duration_ms')::bigint,u.input_tokens,(to_jsonb(u)->>'cached_input_tokens')::int,u.output_tokens,u.cost,(to_jsonb(u)->>'cache_savings')::double precision,
 CASE WHEN jsonb_typeof(u.memory_refs)='array' THEN jsonb_array_length(u.memory_refs)
      WHEN jsonb_typeof(c.input_manifest->'memoryRefs')='array' THEN jsonb_array_length(c.input_manifest->'memoryRefs')
      ELSE 0 END,
 c.created_at,
 (p.call_id IS NOT NULL),
 CASE WHEN jsonb_typeof(p.request_meta->'toolTraces')='array' THEN p.request_meta->'toolTraces' END,
 coalesce(ARRAY(SELECT jsonb_array_elements_text(CASE WHEN jsonb_typeof(p.request_meta->'searches')='array' THEN p.request_meta->'searches' ELSE '[]'::jsonb END)), '{}'::text[])
 FROM model_calls c
 LEFT JOIN model_usage u ON (u.owner_id,u.id)=(c.owner_id,c.usage_id)
 LEFT JOIN model_call_payloads p ON (p.owner_id,p.call_id)=(c.owner_id,c.id)
 WHERE c.owner_id=$1 AND c.root_execution_id=$2::uuid
 ORDER BY c.created_at,c.id LIMIT 30`, string(scope.OwnerID), inv.RootExecutionID)
			if err != nil {
				return err
			}
			for rows.Next() {
				var step traceChainCall
				var stepSearches []string
				if err := rows.Scan(
					&step.ID, &step.UsageID, &step.Function, &step.Stage, &step.Provider, &step.Model,
					&step.RoutingRole, &step.PromptName, &step.RecoveryState, &step.RecoveryReason, &step.ErrorDetail, &step.Outcome, &step.ErrorCode, &step.AccountingState,
					&step.DurationMS, &step.InputTokens, &step.CachedInputTokens, &step.OutputTokens, &step.Cost, &step.CacheSavings,
					&step.RefCount, &step.At, &step.HasPayload, &step.ToolTraces, &stepSearches,
				); err != nil {
					rows.Close()
					return err
				}
				if len(stepSearches) > 0 {
					step.Searches = stepSearches
				}
				step.ErrorDetail = modelcall.SanitizeErrorDetail(step.ErrorDetail)
				step.IsCurrent = step.UsageID != nil && *step.UsageID == id
				out.Chain = append(out.Chain, step)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
		}

		// 3. Load triggering desk turn (question, answer, and direct answer dependencies) + resulting actions.
		if out.Call.TurnID != nil && memory.ID(*out.Call.TurnID).Valid() {
			var turn traceTurn
			var deps []memory.Ref
			err := tx.QueryRow(ctx, `SELECT id::text,conversation_id::text,thing_id::text,coalesce(question,''),coalesce(answer,''),created_at,coalesce(dependencies,'[]'::jsonb)
 FROM desk_turns WHERE owner_id=$1 AND id=$2::uuid`, string(scope.OwnerID), *out.Call.TurnID).Scan(
				&turn.ID, &turn.ConversationID, &turn.ThingID, &turn.Question, &turn.Answer, &turn.CreatedAt, &deps,
			)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil {
				turn.DependencyKeys = make([]string, 0, len(deps))
				seen := map[string]struct{}{}
				for _, d := range deps {
					key := fmt.Sprintf("%s:%s:%d", d.Kind, d.ID, d.Version)
					if _, dup := seen[key]; !dup {
						seen[key] = struct{}{}
						turn.DependencyKeys = append(turn.DependencyKeys, key)
					}
				}
				out.Turn = &turn
			}

			rows, err := tx.Query(ctx, `SELECT a.id::text,a.source,coalesce(a.summary,''),
 CASE WHEN jsonb_typeof(a.changes)='array' THEN jsonb_array_length(a.changes) ELSE 0 END,
 a.created_at,a.undone_at,a.expired_at,
 coalesce((SELECT ARRAY_AGG(DISTINCT ch->>'id') FROM jsonb_array_elements(a.changes) ch WHERE ch->>'table'='work_items' AND ch->>'id' IS NOT NULL), '{}'::text[])
 FROM action_log a WHERE a.owner_id=$1 AND a.turn_id=$2::uuid
 ORDER BY a.created_at,a.id LIMIT 20`, string(scope.OwnerID), *out.Call.TurnID)
			if err != nil {
				return err
			}
			for rows.Next() {
				var act traceAction
				if err := rows.Scan(&act.ID, &act.Source, &act.Summary, &act.Changes, &act.CreatedAt, &act.UndoneAt, &act.ExpiredAt, &act.ItemIDs); err != nil {
					rows.Close()
					return err
				}
				if act.ItemIDs == nil {
					act.ItemIDs = []string{}
				}
				out.Actions = append(out.Actions, act)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
		}

		// 4. Load triggering deputy run (if run_id is set).
		if out.Call.RunID != nil && memory.ID(*out.Call.RunID).Valid() {
			var run traceRun
			var output string
			err := tx.QueryRow(ctx, `SELECT id::text,thing_id::text,coalesce(document->>'kind',''),status,
 coalesce(document->>'prompt',''),coalesce(document->>'output',''),coalesce(document->>'error','')
 FROM agent_runs WHERE owner_id=$1 AND id=$2::uuid`, string(scope.OwnerID), *out.Call.RunID).Scan(
				&run.ID, &run.ThingID, &run.Kind, &run.Status, &run.Prompt, &output, &run.Error,
			)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil {
				run.OutputPreview = trimTraceRunes(output, 1200)
				out.Run = &run
			}
		}

		return consume(tx, out)
	})
}

func resolveTracePlanGroupsTx(ctx context.Context, tx pgx.Tx, owner memory.ID, raw json.RawMessage) ([]tracePlanGroup, error) {
	var p secretary.UsePlan
	if json.Unmarshal(raw, &p) != nil || len(p.Groups) == 0 {
		return []tracePlanGroup{}, nil
	}
	entityIDs := []string{}
	for _, key := range p.Groups {
		if strings.HasPrefix(key, "entity:") {
			eid := strings.TrimPrefix(key, "entity:")
			if memory.ID(eid).Valid() {
				entityIDs = append(entityIDs, eid)
			}
		}
	}
	names := map[string]string{}
	if len(entityIDs) > 0 {
		rows, err := tx.Query(ctx, `SELECT DISTINCT ON (ev.entity_id) ev.entity_id::text, coalesce(ev.name,'')
 FROM entity_versions ev
 WHERE ev.owner_id=$1 AND ev.entity_id=ANY($2::uuid[])
 ORDER BY ev.entity_id, ev.version DESC`, string(owner), entityIDs)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var eid, name string
			if err := rows.Scan(&eid, &name); err != nil {
				rows.Close()
				return nil, err
			}
			if name != "" {
				names[eid] = name
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	out := make([]tracePlanGroup, 0, len(p.Groups))
	for _, key := range p.Groups {
		if strings.HasPrefix(key, "entity:") {
			eid := strings.TrimPrefix(key, "entity:")
			out = append(out, tracePlanGroup{Key: key, Kind: "entity", Name: names[eid]})
		} else {
			out = append(out, tracePlanGroup{Key: key, Kind: "self"})
		}
	}
	return out, nil
}

func trimTraceRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "..."
}
