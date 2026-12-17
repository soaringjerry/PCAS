package usagelog

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// modelUsage mirrors model_usage. References contain identity only, never text.
type ModelUsage = modelcall.Usage

// A returned model call has already incurred usage. Persist it independently
// before validating or committing its result, even during caller cancellation.
func (s *Usage) RecordUsage(ctx context.Context, usage ModelUsage) error {
	usageCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return pgx.BeginFunc(usageCtx, s.Pool, func(tx pgx.Tx) error {
		return RecordUsageTx(usageCtx, tx, usage)
	})
}

func RecordUsageTx(ctx context.Context, tx pgx.Tx, usage ModelUsage) error {
	refs := usage.MemoryRefs
	if refs == nil {
		refs = []memory.Ref{}
	}
	if usage.ID == "" {
		usage.ID = memory.NewID()
	}
	if usage.At.IsZero() {
		usage.At = time.Now().UTC()
	}
	// Persist only validated group keys; arbitrary plan text never reaches storage.
	tag, err := tx.Exec(ctx, `INSERT INTO model_usage
 (owner_id,id,at,purpose,agent_id,model,input_tokens,output_tokens,cost,turn_id,run_id,job_id,memory_refs,tier,plan,input_estimated,output_estimated,cost_estimated)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
 ON CONFLICT (owner_id,id) DO NOTHING`, string(usage.OwnerID), string(usage.ID), usage.At,
		usage.Purpose, kernel.NullString(usage.AgentID), usage.Model, usage.InputTokens, usage.OutputTokens,
		usage.Cost, kernel.NullString(usage.TurnID), kernel.NullString(usage.RunID), kernel.NullString(usage.JobID), kernel.JSON(refs), usage.Tier, SafeUsePlan(usage.Plan), usage.InputEstimated, usage.OutputEstimated, usage.CostEstimated)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if usage.DurationMS != nil {
		// The measurement column (046) is written in its own savepoint: a schema
		// that predates it (the legacy migration fixtures) keeps the usage row and
		// just has no measurement.
		sp, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := sp.Exec(ctx, "UPDATE model_usage SET duration_ms=$3 WHERE owner_id=$1 AND id=$2", string(usage.OwnerID), string(usage.ID), *usage.DurationMS); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "42703" {
				if rbErr := sp.Rollback(ctx); rbErr != nil {
					return rbErr
				}
			} else {
				_ = sp.Rollback(ctx)
				return err
			}
		} else if err := sp.Commit(ctx); err != nil {
			return err
		}
	}
	if usage.CachedInputTokens > 0 || usage.CacheWriteTokens > 0 || usage.CacheSavings > 0 {
		sp, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		cached := max(0, usage.CachedInputTokens)
		cacheWrite := max(0, usage.CacheWriteTokens)
		savings := usage.CacheSavings
		if savings < 0 {
			savings = 0
		}
		if _, err := sp.Exec(ctx, "UPDATE model_usage SET cached_input_tokens=$3,cache_write_tokens=$4,cache_savings=$5 WHERE owner_id=$1 AND id=$2",
			string(usage.OwnerID), string(usage.ID), cached, cacheWrite, savings); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "42703" {
				return sp.Rollback(ctx)
			}
			_ = sp.Rollback(ctx)
			return err
		}
		return sp.Commit(ctx)
	}
	return nil
}

// UsageSummary groups calls using calendar dates in the owner's stored zone.
// Date boundaries are constructed separately, so DST days can be 23 or 25 hours.
func (s *Usage) UsageSummary(ctx context.Context, scope memory.Scope, from, to string) (json.RawMessage, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return nil, err
	}
	var out json.RawMessage
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		settings, err := kernel.QueryDocument[workspace.Settings](ctx, tx, "SELECT settings FROM workspace_owners WHERE owner_id=$1", string(scope.OwnerID))
		if errors.Is(err, memory.ErrNotFound) {
			settings.Timezone = "UTC"
		} else if err != nil {
			return err
		}
		loc, err := time.LoadLocation(settings.Timezone)
		if err != nil {
			return workspace.ErrTimezone
		}
		start, end, err := UsageDates(from, to, loc, time.Now())
		if err != nil {
			return err
		}
		return tx.QueryRow(ctx, `WITH totals AS (
 SELECT (at AT TIME ZONE $2)::date AS day,purpose,count(*) AS calls,
 sum(input_tokens) AS input,sum(output_tokens) AS output,sum(cost) AS cost,
 sum(coalesce((to_jsonb(model_usage)->>'cached_input_tokens')::bigint,0)) AS cached_input,
 sum(coalesce((to_jsonb(model_usage)->>'cache_write_tokens')::bigint,0)) AS cache_write,
 sum(coalesce((to_jsonb(model_usage)->>'cache_savings')::numeric,0)) AS cache_savings,
 count(*) FILTER(WHERE input_estimated OR output_estimated) AS estimated_tokens,
 count(*) FILTER(WHERE cost_estimated) AS estimated_cost,
 count((to_jsonb(model_usage)->>'duration_ms')::bigint) AS measured_calls,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY (to_jsonb(model_usage)->>'duration_ms')::bigint) AS duration_median,max((to_jsonb(model_usage)->>'duration_ms')::bigint) AS duration_max
 FROM model_usage WHERE owner_id=$1 AND at >= $3 AND at < $4 GROUP BY 1,2
 ), days AS (
 SELECT day,jsonb_agg(jsonb_build_object('purpose',purpose,'calls',calls,
 'inputTokens',input,'cachedInputTokens',cached_input,'cacheWriteTokens',cache_write,'cacheSavings',cache_savings,'outputTokens',output,'cost',cost,'estimatedTokenCalls',estimated_tokens,'estimatedCostCalls',estimated_cost,
 'durationMs',jsonb_build_object('measuredCalls',measured_calls,'median',duration_median,'max',duration_max)) ORDER BY purpose) AS purposes
 FROM totals GROUP BY day
 ), timings AS (
 SELECT (at AT TIME ZONE $2)::date AS day,kind,tier,count(*) AS executions,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY prepare_ms) AS prepare_median, max(prepare_ms) AS prepare_max,
percentile_cont(0.5) WITHIN GROUP(ORDER BY answer_ms) AS answer_median, max(answer_ms) AS answer_max,
percentile_cont(0.5) WITHIN GROUP(ORDER BY selfcheck_ms) AS selfcheck_median, max(selfcheck_ms) AS selfcheck_max,
percentile_cont(0.5) WITHIN GROUP(ORDER BY writeback_ms) AS writeback_median, max(writeback_ms) AS writeback_max,
percentile_cont(0.5) WITHIN GROUP(ORDER BY model_ms) AS model_median, max(model_ms) AS model_max,
percentile_cont(0.5) WITHIN GROUP(ORDER BY total_ms) AS total_median, max(total_ms) AS total_max,
percentile_cont(0.5) WITHIN GROUP(ORDER BY other_ms) AS other_median, max(other_ms) AS other_max
 FROM execution_timings WHERE owner_id=$1 AND at >= $3 AND at < $4 GROUP BY 1,2,3
 ), timing_days AS (
 SELECT day,jsonb_agg(jsonb_build_object('kind',kind,'tier',tier,'executions',executions,
 'prepareMs',jsonb_build_object('median',prepare_median,'max',prepare_max),
'answerMs',jsonb_build_object('median',answer_median,'max',answer_max),
'selfcheckMs',jsonb_build_object('median',selfcheck_median,'max',selfcheck_max),
'writebackMs',jsonb_build_object('median',writeback_median,'max',writeback_max),
'modelMs',jsonb_build_object('median',model_median,'max',model_max),
'totalMs',jsonb_build_object('median',total_median,'max',total_max),
'otherMs',jsonb_build_object('median',other_median,'max',other_max)) ORDER BY kind,tier) AS timings FROM timings GROUP BY day
 ), day_keys AS (SELECT day FROM days UNION SELECT day FROM timing_days),
 range_purposes AS (
 SELECT purpose,count(*) AS calls,
 sum(input_tokens) AS input,sum(output_tokens) AS output,sum(cost) AS cost,
 sum(coalesce((to_jsonb(model_usage)->>'cached_input_tokens')::bigint,0)) AS cached_input,
 sum(coalesce((to_jsonb(model_usage)->>'cache_write_tokens')::bigint,0)) AS cache_write,
 sum(coalesce((to_jsonb(model_usage)->>'cache_savings')::numeric,0)) AS cache_savings,
 count(*) FILTER(WHERE input_estimated OR output_estimated) AS estimated_tokens,
 count(*) FILTER(WHERE cost_estimated) AS estimated_cost,
 count((to_jsonb(model_usage)->>'duration_ms')::bigint) AS measured_calls,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY (to_jsonb(model_usage)->>'duration_ms')::bigint) AS duration_median,
 max((to_jsonb(model_usage)->>'duration_ms')::bigint) AS duration_max
 FROM model_usage WHERE owner_id=$1 AND at >= $3 AND at < $4 GROUP BY purpose
 ), range_timings AS (
 SELECT kind,tier,count(*) AS executions,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY prepare_ms) AS prepare_median, max(prepare_ms) AS prepare_max,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY answer_ms) AS answer_median, max(answer_ms) AS answer_max,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY selfcheck_ms) AS selfcheck_median, max(selfcheck_ms) AS selfcheck_max,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY writeback_ms) AS writeback_median, max(writeback_ms) AS writeback_max,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY model_ms) AS model_median, max(model_ms) AS model_max,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY total_ms) AS total_median, max(total_ms) AS total_max,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY other_ms) AS other_median, max(other_ms) AS other_max
 FROM execution_timings WHERE owner_id=$1 AND at >= $3 AND at < $4 GROUP BY kind,tier
 )
 SELECT jsonb_build_object(
 'days',coalesce((SELECT jsonb_agg(jsonb_build_object('date',k.day::text,
 'purposes',coalesce(d.purposes,'[]'::jsonb),'timings',coalesce(t.timings,'[]'::jsonb)) ORDER BY k.day)
 FROM day_keys k LEFT JOIN days d USING(day) LEFT JOIN timing_days t USING(day)),'[]'::jsonb),
 'purposes',coalesce((SELECT jsonb_agg(jsonb_build_object('purpose',purpose,'calls',calls,
 'inputTokens',input,'cachedInputTokens',cached_input,'cacheWriteTokens',cache_write,'cacheSavings',cache_savings,'outputTokens',output,'cost',cost,'estimatedTokenCalls',estimated_tokens,'estimatedCostCalls',estimated_cost,
 'durationMs',jsonb_build_object('measuredCalls',measured_calls,'median',duration_median,'max',duration_max)) ORDER BY cost DESC,calls DESC,purpose) FROM range_purposes),'[]'::jsonb),
 'timings',coalesce((SELECT jsonb_agg(jsonb_build_object('kind',kind,'tier',tier,'executions',executions,
 'prepareMs',jsonb_build_object('median',prepare_median,'max',prepare_max),
 'answerMs',jsonb_build_object('median',answer_median,'max',answer_max),
 'selfcheckMs',jsonb_build_object('median',selfcheck_median,'max',selfcheck_max),
 'writebackMs',jsonb_build_object('median',writeback_median,'max',writeback_max),
 'modelMs',jsonb_build_object('median',model_median,'max',model_max),
 'totalMs',jsonb_build_object('median',total_median,'max',total_max),
 'otherMs',jsonb_build_object('median',other_median,'max',other_max)) ORDER BY kind,tier) FROM range_timings),'[]'::jsonb))`,
			string(scope.OwnerID), settings.Timezone, start, end).Scan(&out)
	})
	return out, err
}

func UsageDates(from, to string, loc *time.Location, now time.Time) (time.Time, time.Time, error) {
	today := now.In(loc)
	end := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, loc)
	start := end.AddDate(0, 0, -29)
	var err error
	if from != "" {
		start, err = time.ParseInLocation(time.DateOnly, from, loc)
		if err != nil {
			return start, end, memory.ErrInvalid
		}
	}
	if to != "" {
		end, err = time.ParseInLocation(time.DateOnly, to, loc)
		if err != nil {
			return start, end, memory.ErrInvalid
		}
	}
	if start.After(end) {
		return start, end, memory.ErrInvalid
	}
	return start, end.AddDate(0, 0, 1), nil
}

type UsageCursor struct {
	At time.Time `json:"at"`
	ID memory.ID `json:"id"`
}

// CallRef pairs a logged reference with its current preview and optional source link.
type CallRef struct {
	memory.Ref
	Text          string  `json:"text"`
	Deleted       bool    `json:"deleted"`
	SourceID      *string `json:"sourceId,omitempty"`
	SourceVersion *int    `json:"sourceVersion,omitempty"`
}

type usageCall struct {
	DurationMS        *int64          `json:"durationMs"`
	ExecutionTiming   json.RawMessage `json:"executionTiming,omitempty"`
	InputEstimated    bool            `json:"inputEstimated"`
	OutputEstimated   bool            `json:"outputEstimated"`
	CostEstimated     bool            `json:"costEstimated"`
	Tier              string          `json:"tier"`
	Plan              json.RawMessage `json:"plan,omitempty"`
	ID                memory.ID       `json:"id"`
	CallID            *string         `json:"callId,omitempty"`
	HasPayload        bool            `json:"hasPayload,omitempty"`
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
	Refs              []CallRef       `json:"refs"`
}

func ParseUsageCursor(before string) (UsageCursor, error) {
	var cursor UsageCursor
	if before == "" {
		return cursor, nil
	}
	data, err := base64.RawURLEncoding.DecodeString(before)
	if err != nil || json.Unmarshal(data, &cursor) != nil || cursor.At.IsZero() || !cursor.ID.Valid() {
		return cursor, memory.ErrInvalid
	}
	return cursor, nil
}

// UsageCallByID returns one usage call owned by scope with resolved reference
// previews, so links from older days can locate a call outside the latest page.
func (s *Usage) UsageCallByID(ctx context.Context, scope memory.Scope, id string) (json.RawMessage, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return nil, err
	}
	if !memory.ID(id).Valid() {
		return nil, memory.ErrInvalid
	}
	var call usageCall
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT u.id::text,u.at,u.purpose,u.agent_id,u.model,u.input_tokens,
 coalesce((to_jsonb(u)->>'cached_input_tokens')::int,0),coalesce((to_jsonb(u)->>'cache_write_tokens')::int,0),
 u.output_tokens,u.cost,coalesce((to_jsonb(u)->>'cache_savings')::double precision,0),
 u.turn_id::text,u.run_id::text,u.job_id::text,u.memory_refs,u.tier,u.plan,u.input_estimated,u.output_estimated,u.cost_estimated,(to_jsonb(u)->>'duration_ms')::bigint,
 CASE WHEN e.id IS NOT NULL THEN jsonb_build_object('kind',e.kind,'tier',e.tier,'prepareMs',e.prepare_ms,'answerMs',e.answer_ms,'selfcheckMs',e.selfcheck_ms,'writebackMs',e.writeback_ms,'modelMs',e.model_ms,'totalMs',e.total_ms,'otherMs',e.other_ms) END
 FROM model_usage u LEFT JOIN execution_timings e ON e.owner_id=u.owner_id AND e.id=coalesce(u.turn_id,u.run_id)
 AND e.kind=CASE WHEN u.turn_id IS NOT NULL THEN 'secretary' ELSE 'deputy' END
 WHERE u.owner_id=$1 AND u.id=$2`, string(scope.OwnerID), id).Scan(
			&call.ID, &call.At, &call.Purpose, &call.AgentID, &call.Model, &call.InputTokens,
			&call.CachedInputTokens, &call.CacheWriteTokens,
			&call.OutputTokens, &call.Cost, &call.CacheSavings, &call.TurnID, &call.RunID, &call.JobID, &call.Refs, &call.Tier, &call.Plan, &call.InputEstimated, &call.OutputEstimated, &call.CostEstimated, &call.DurationMS, &call.ExecutionTiming,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return memory.ErrNotFound
		}
		if err != nil {
			return err
		}
		items := []usageCall{call}
		if err := resolveUsageCallRefsTx(ctx, tx, scope.OwnerID, items); err != nil {
			return err
		}
		if err := s.attachCallLinksTx(ctx, tx, scope.OwnerID, items); err != nil {
			return err
		}
		call = items[0]
		return nil
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(call)
}

// UsageCallsByRun returns all usage calls recorded for one deputy run owned by
// scope, with resolved reference previews, so item results trace directly to
// their model calls and sources.
func (s *Usage) UsageCallsByRun(ctx context.Context, scope memory.Scope, runID string) (json.RawMessage, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return nil, err
	}
	if !memory.ID(runID).Valid() {
		return nil, memory.ErrInvalid
	}
	items := []usageCall{}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT u.id::text,u.at,u.purpose,u.agent_id,u.model,u.input_tokens,
 coalesce((to_jsonb(u)->>'cached_input_tokens')::int,0),coalesce((to_jsonb(u)->>'cache_write_tokens')::int,0),
 u.output_tokens,u.cost,coalesce((to_jsonb(u)->>'cache_savings')::double precision,0),
 u.turn_id::text,u.run_id::text,u.job_id::text,u.memory_refs,u.tier,u.plan,u.input_estimated,u.output_estimated,u.cost_estimated,(to_jsonb(u)->>'duration_ms')::bigint,
 CASE WHEN e.id IS NOT NULL THEN jsonb_build_object('kind',e.kind,'tier',e.tier,'prepareMs',e.prepare_ms,'answerMs',e.answer_ms,'selfcheckMs',e.selfcheck_ms,'writebackMs',e.writeback_ms,'modelMs',e.model_ms,'totalMs',e.total_ms,'otherMs',e.other_ms) END
 FROM model_usage u LEFT JOIN execution_timings e ON e.owner_id=u.owner_id AND e.id=coalesce(u.turn_id,u.run_id)
 AND e.kind=CASE WHEN u.turn_id IS NOT NULL THEN 'secretary' ELSE 'deputy' END
 WHERE u.owner_id=$1 AND u.run_id=$2
 ORDER BY u.at DESC,u.id DESC LIMIT 50`, string(scope.OwnerID), runID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var call usageCall
			if err := rows.Scan(&call.ID, &call.At, &call.Purpose, &call.AgentID, &call.Model, &call.InputTokens,
				&call.CachedInputTokens, &call.CacheWriteTokens,
				&call.OutputTokens, &call.Cost, &call.CacheSavings, &call.TurnID, &call.RunID, &call.JobID, &call.Refs, &call.Tier, &call.Plan, &call.InputEstimated, &call.OutputEstimated, &call.CostEstimated, &call.DurationMS, &call.ExecutionTiming); err != nil {
				rows.Close()
				return err
			}
			items = append(items, call)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if err := resolveUsageCallRefsTx(ctx, tx, scope.OwnerID, items); err != nil {
			return err
		}
		return s.attachCallLinksTx(ctx, tx, scope.OwnerID, items)
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Items []usageCall `json:"items"`
		Next  string      `json:"next"`
	}{Items: items, Next: ""})
}

// UsageCalls resolves all reference previews with one set query. The logged
// version stays unchanged, while text comes from the record's current version.
func (s *Usage) UsageCalls(ctx context.Context, scope memory.Scope, limit int, before string) (json.RawMessage, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return nil, err
	}
	if limit == 0 {
		limit = 50
	}
	if limit < 1 {
		return nil, memory.ErrInvalid
	}
	if limit > 100 {
		limit = 100
	}
	cursor, err := ParseUsageCursor(before)
	if err != nil {
		return nil, err
	}
	items := []usageCall{}
	next := ""
	err = pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT u.id::text,u.at,u.purpose,u.agent_id,u.model,u.input_tokens,
 coalesce((to_jsonb(u)->>'cached_input_tokens')::int,0),coalesce((to_jsonb(u)->>'cache_write_tokens')::int,0),
 u.output_tokens,u.cost,coalesce((to_jsonb(u)->>'cache_savings')::double precision,0),
 u.turn_id::text,u.run_id::text,u.job_id::text,u.memory_refs,u.tier,u.plan,u.input_estimated,u.output_estimated,u.cost_estimated,(to_jsonb(u)->>'duration_ms')::bigint,
 CASE WHEN e.id IS NOT NULL THEN jsonb_build_object('kind',e.kind,'tier',e.tier,'prepareMs',e.prepare_ms,'answerMs',e.answer_ms,'selfcheckMs',e.selfcheck_ms,'writebackMs',e.writeback_ms,'modelMs',e.model_ms,'totalMs',e.total_ms,'otherMs',e.other_ms) END
 FROM model_usage u LEFT JOIN execution_timings e ON e.owner_id=u.owner_id AND e.id=coalesce(u.turn_id,u.run_id)
 AND e.kind=CASE WHEN u.turn_id IS NOT NULL THEN 'secretary' ELSE 'deputy' END
 WHERE u.owner_id=$1 AND ($2::timestamptz IS NULL OR (u.at,u.id)<($2,$3::uuid))
 ORDER BY u.at DESC,u.id DESC LIMIT $4`, string(scope.OwnerID), usageBefore(cursor), kernel.NullString(string(cursor.ID)), limit+1)
		if err != nil {
			return err
		}
		for rows.Next() {
			var call usageCall
			if err := rows.Scan(&call.ID, &call.At, &call.Purpose, &call.AgentID, &call.Model, &call.InputTokens,
				&call.CachedInputTokens, &call.CacheWriteTokens,
				&call.OutputTokens, &call.Cost, &call.CacheSavings, &call.TurnID, &call.RunID, &call.JobID, &call.Refs, &call.Tier, &call.Plan, &call.InputEstimated, &call.OutputEstimated, &call.CostEstimated, &call.DurationMS, &call.ExecutionTiming); err != nil {
				rows.Close()
				return err
			}
			items = append(items, call)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(items) > limit {
			items = items[:limit]
			last := items[len(items)-1]
			next = base64.RawURLEncoding.EncodeToString(kernel.JSON(UsageCursor{At: last.At, ID: last.ID}))
		}
		if err := resolveUsageCallRefsTx(ctx, tx, scope.OwnerID, items); err != nil {
			return err
		}
		return s.attachCallLinksTx(ctx, tx, scope.OwnerID, items)
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Items []usageCall `json:"items"`
		Next  string      `json:"next"`
	}{Items: items, Next: next})
}

func resolveUsageCallRefsTx(ctx context.Context, tx pgx.Tx, owner memory.ID, items []usageCall) error {
	groups := make([][]CallRef, len(items))
	for i := range items {
		groups[i] = items[i].Refs
	}
	return ResolveCallRefsTx(ctx, tx, owner, 80, groups...)
}

// ResolveCallRefsTx fills usage and trace previews in one query. Keep the logged
// version on each reference even when the current record has a newer version.
func ResolveCallRefsTx(ctx context.Context, tx pgx.Tx, owner memory.ID, previewLength int, groups ...[]CallRef) error {
	var ids []string
	for _, refs := range groups {
		for _, ref := range refs {
			ids = append(ids, string(ref.ID))
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT r.id::text,r.kind,
   left(coalesce(CASE r.kind
     WHEN 'claim' THEN c.value #>> '{}'
     WHEN 'source' THEN coalesce(nullif(btrim(sv.body),''),sv.title)
     WHEN 'chunk' THEN ch.body
     WHEN 'episode' THEN coalesce(nullif(btrim(ep.title),''),ep_member.title)
     WHEN 'summary' THEN dv.body
     WHEN 'entity' THEN ev.name
   END,''),$3),
   coalesce(ch.source_id,ep_member.source_id)::text,
   coalesce(ch.source_version,ep_member.source_version)
   FROM owner_memory_records r
   JOIN record_versions v ON (v.owner_id,v.record_id,v.version)=(r.owner_id,r.id,r.version) AND v.state='active'
   LEFT JOIN claim_revisions c ON r.kind='claim' AND (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
   LEFT JOIN source_versions sv ON r.kind='source' AND (sv.owner_id,sv.source_id,sv.version)=(r.owner_id,r.id,r.version)
   LEFT JOIN chunks ch ON r.kind='chunk' AND (ch.owner_id,ch.id,ch.version)=(r.owner_id,r.id,r.version)
   LEFT JOIN episodes ep ON r.kind='episode' AND (ep.owner_id,ep.id,ep.version)=(r.owner_id,r.id,r.version)
   LEFT JOIN LATERAL (
     SELECT sv2.title,sv2.source_id,sv2.version AS source_version
     FROM episode_members em
     JOIN source_versions sv2 ON (sv2.owner_id,sv2.source_id,sv2.version)=(em.owner_id,em.member_id,em.member_version)
     WHERE (em.owner_id,em.episode_id,em.episode_version)=(ep.owner_id,ep.id,ep.version)
     ORDER BY (btrim(sv2.title) <> '') DESC,sv2.version DESC,em.member_id
     LIMIT 1
   ) ep_member ON true
   LEFT JOIN derived_views dv ON r.kind='summary' AND (dv.owner_id,dv.id,dv.version)=(r.owner_id,r.id,r.version)
   LEFT JOIN entity_versions ev ON r.kind='entity' AND (ev.owner_id,ev.entity_id,ev.version)=(r.owner_id,r.id,r.version)
   WHERE r.owner_id=$1 AND r.id=ANY($2::uuid[]) AND r.state='active'
     AND r.kind IN ('claim','source','chunk','episode','summary','entity')`, string(owner), ids, previewLength)
	if err != nil {
		return err
	}
	defer rows.Close()
	resolved := make(map[memory.ID]CallRef, len(ids))
	for rows.Next() {
		var ref CallRef
		if err := rows.Scan(&ref.ID, &ref.Kind, &ref.Text, &ref.SourceID, &ref.SourceVersion); err != nil {
			return err
		}
		resolved[ref.ID] = ref
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, refs := range groups {
		for i, logged := range refs {
			ref, ok := resolved[logged.ID]
			if !ok || ref.Kind != logged.Kind {
				refs[i] = CallRef{Ref: logged.Ref, Deleted: true}
				continue
			}
			ref.Version = logged.Version
			refs[i] = ref
		}
	}
	return nil
}

func (s *Usage) attachCallLinksTx(ctx context.Context, tx pgx.Tx, owner memory.ID, items []usageCall) error {
	if s.CallLinks == nil || len(items) == 0 {
		return nil
	}
	usageIDs := make([]string, 0, len(items))
	for _, it := range items {
		usageIDs = append(usageIDs, string(it.ID))
	}
	links, err := s.CallLinks(ctx, tx, owner, usageIDs)
	if err != nil {
		return err
	}
	for i := range items {
		if link, ok := links[string(items[i].ID)]; ok && link.CallID != "" {
			cid := link.CallID
			items[i].CallID = &cid
			items[i].HasPayload = link.HasPayload
		}
	}
	return nil
}

func usageBefore(cursor UsageCursor) any {
	if cursor.At.IsZero() {
		return nil
	}
	return cursor.At
}
