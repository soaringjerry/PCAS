package postgres

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/accessstore"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
	"github.com/soaringjerry/PCAS/internal/postgres/workspacestore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

// TeamToolsStore returns the read-only + canonical connector-ingest adapter
// used by Secretary and Deputy multi-turn specialist tools.
func (s *Store) TeamToolsStore() teamtools.Store { return teamToolsStore{s} }

type teamToolsStore struct{ store *Store }

func (t teamToolsStore) ListMemoriesForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, q workspace.MemoryQuery) ([]workspace.Memory, error) {
	if q.Limit <= 0 || q.Limit > 50 {
		q.Limit = 20
	}
	page, err := t.store.ListMemories(ctx, scope, q)
	if err != nil {
		return nil, err
	}
	if len(page.Items) == 0 {
		return []workspace.Memory{}, nil
	}
	ids := make([]string, 0, len(page.Items))
	for _, m := range page.Items {
		ids = append(ids, m.ID)
	}
	var allowed []workspace.Memory
	err = pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var e error
		if q.Retired {
			allowed, e = t.store.RetiredMemoriesTx(ctx, tx, scope, agent, thing, ids)
			return e
		}
		allowed, e = t.store.UseMemoriesTx(ctx, tx, scope, agent, thing, ids)
		return e
	})
	if err != nil {
		return nil, err
	}
	// Preserve original relevance/recency ordering from ListMemories.
	byID := make(map[string]workspace.Memory, len(allowed))
	for _, m := range allowed {
		byID[m.ID] = m
	}
	out := make([]workspace.Memory, 0, len(allowed))
	for _, id := range ids {
		if m, ok := byID[id]; ok {
			out = append(out, m)
		}
	}
	return out, nil
}

func (t teamToolsStore) GroupMemoriesForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, groupKey, query string, limit int) ([]workspace.Memory, error) {
	if limit <= 0 || limit > 50 {
		limit = 25
	}
	if strings.HasPrefix(groupKey, "__ids__:") {
		rawIDs := strings.Split(strings.TrimPrefix(groupKey, "__ids__:"), ",")
		ids := make([]string, 0, len(rawIDs))
		for _, id := range rawIDs {
			id = strings.TrimSpace(id)
			if memory.ID(id).Valid() {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			return []workspace.Memory{}, nil
		}
		var ms []workspace.Memory
		err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			var e error
			ms, e = t.store.UseMemoriesTx(ctx, tx, scope, agent, thing, ids)
			return e
		})
		return ms, err
	}

	var ids []string
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var e error
		ids, e = kernel.QueryDocuments[string](ctx, tx, `SELECT to_jsonb(m.claim_id::text)
 FROM status_current_members m
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(m.owner_id,m.claim_id,m.claim_version)
 WHERE m.owner_id=$1 AND m.key=$2
 ORDER BY coalesce(rv.expressed_at, rv.recorded_at) DESC, m.claim_id DESC
 LIMIT 200`, string(scope.OwnerID), groupKey)
		return e
	})
	if err != nil || len(ids) == 0 {
		return []workspace.Memory{}, err
	}
	var allowed []workspace.Memory
	err = pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var e error
		allowed, e = t.store.UseMemoriesTx(ctx, tx, scope, agent, thing, ids)
		return e
	})
	if err != nil {
		return nil, err
	}
	byID := make(map[string]workspace.Memory, len(allowed))
	for _, m := range allowed {
		byID[m.ID] = m
	}
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	out := make([]workspace.Memory, 0, min(limit, len(allowed)))
	for _, id := range ids {
		m, ok := byID[id]
		if !ok {
			continue
		}
		if len(terms) > 0 {
			srcLabel := ""
			if len(m.Sources) > 0 {
				srcLabel = m.Sources[0].Label
			}
			hay := strings.ToLower(m.Text + " " + srcLabel)
			matched := false
			for _, term := range terms {
				if strings.Contains(hay, term) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		out = append(out, m)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func blockedSensitiveConnectorsTx(ctx context.Context, tx pgx.Tx, ownerID memory.ID, agent workspace.Agent) ([]string, error) {
	filter, err := statestore.LoadGraphSensitivityFilterForAgentTx(ctx, tx, ownerID, agent)
	if err != nil {
		return nil, err
	}
	return filter.BlockedConnectorsSlice(), nil
}

func (t teamToolsStore) ClaimEvidenceSources(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, claimID string, claimVersion int) ([]teamtools.SourceDetail, error) {
	if !memory.ID(claimID).Valid() {
		return []teamtools.SourceDetail{}, nil
	}
	var out []teamtools.SourceDetail
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		vis := accessstore.TeamSourceVisibleSQL("$1", "r.id", "$4", "$5")
		blocked, err := blockedSensitiveConnectorsTx(ctx, tx, scope.OwnerID, agent)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT DISTINCT ON (s.id)
 s.id::text, v.version, s.connector, v.title, v.body,
 coalesce(c.role,''), coalesce(c.branch,''), coalesce(c.conversation_key,''),
 rv.expressed_at, rv.recorded_at
 FROM evidence e
 JOIN memory_records r ON (r.owner_id,r.id)=(e.owner_id,e.source_id)
 JOIN sources s ON (s.owner_id,s.id)=(r.owner_id,r.id)
 JOIN source_versions v ON (v.owner_id,v.source_id,v.version)=(e.owner_id,e.source_id,e.source_version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(v.owner_id,v.source_id,v.version)
 LEFT JOIN source_contexts c ON (c.owner_id,c.source_id,c.source_version)=(v.owner_id,v.source_id,v.version)
 WHERE e.owner_id=$1 AND e.target_id=$2::uuid AND ($3=0 OR e.target_version=$3)
   AND r.state='active' AND rv.state='active'
   AND (cardinality($6::text[]) = 0 OR NOT (s.connector = ANY($6::text[])))
   AND `+vis+`
 ORDER BY s.id, e.id DESC
 LIMIT 4`, string(scope.OwnerID), claimID, claimVersion, agent.ID, thing, blocked)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d teamtools.SourceDetail
			if err := rows.Scan(&d.ID, &d.Version, &d.Connector, &d.Title, &d.Body, &d.Role, &d.Branch, &d.ConversationKey, &d.ExpressedAt, &d.RecordedAt); err != nil {
				return err
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}

func (t teamToolsStore) ReadSourceForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, sourceID string, version int) (teamtools.SourceDetail, []teamtools.SourceDetail, error) {
	if !memory.ID(sourceID).Valid() {
		return teamtools.SourceDetail{}, nil, memory.ErrInvalid
	}
	var primary teamtools.SourceDetail
	var siblings []teamtools.SourceDetail
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		vis := accessstore.TeamSourceVisibleSQL("$1", "r.id", "$4", "$5")
		blocked, err := blockedSensitiveConnectorsTx(ctx, tx, scope.OwnerID, agent)
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `SELECT s.id::text, v.version, s.connector, v.title, v.body,
 coalesce(c.role,''), coalesce(c.branch,''), coalesce(c.conversation_key,''),
 rv.expressed_at, rv.recorded_at
 FROM memory_records r
 JOIN sources s ON (s.owner_id,s.id)=(r.owner_id,r.id)
 JOIN source_versions v ON (v.owner_id,v.source_id)=(r.owner_id,r.id)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(v.owner_id,v.source_id,v.version)
 LEFT JOIN source_contexts c ON (c.owner_id,c.source_id,c.source_version)=(v.owner_id,v.source_id,v.version)
 WHERE r.owner_id=$1 AND r.id=$2::uuid AND r.state='active' AND rv.state='active'
   AND v.version=CASE WHEN $3=0 THEN r.version ELSE $3 END
   AND (cardinality($6::text[]) = 0 OR NOT (s.connector = ANY($6::text[])))
   AND `+vis, string(scope.OwnerID), sourceID, version, agent.ID, thing, blocked).Scan(
			&primary.ID, &primary.Version, &primary.Connector, &primary.Title, &primary.Body,
			&primary.Role, &primary.Branch, &primary.ConversationKey, &primary.ExpressedAt, &primary.RecordedAt)
		if err == pgx.ErrNoRows {
			return memory.ErrNotFound
		}
		if err != nil {
			return err
		}
		if primary.ConversationKey != "" && primary.Branch != "historical" {
			rows, sErr := tx.Query(ctx, `SELECT s.id::text, v.version, s.connector, v.title, v.body,
 coalesce(c.role,''), coalesce(c.branch,''), coalesce(c.conversation_key,''),
 rv.expressed_at, rv.recorded_at
 FROM source_contexts c
 JOIN memory_records r ON (r.owner_id,r.id,r.version)=(c.owner_id,c.source_id,c.source_version)
 JOIN sources s ON (s.owner_id,s.id)=(r.owner_id,r.id)
 JOIN source_versions v ON (v.owner_id,v.source_id,v.version)=(r.owner_id,r.id,r.version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 WHERE c.owner_id=$1 AND c.conversation_key=$2 AND c.branch=$3
   AND s.id<>$6::uuid AND r.state='active' AND rv.state='active'
   AND NOT (s.connector = ANY($7::text[]))
   AND `+vis+`
 ORDER BY coalesce(rv.expressed_at, rv.recorded_at) DESC, s.id DESC
 LIMIT 6`, string(scope.OwnerID), primary.ConversationKey, primary.Branch, agent.ID, thing, primary.ID, blocked)
			if sErr != nil {
				return sErr
			}
			defer rows.Close()
			for rows.Next() {
				var sib teamtools.SourceDetail
				if err := rows.Scan(&sib.ID, &sib.Version, &sib.Connector, &sib.Title, &sib.Body, &sib.Role, &sib.Branch, &sib.ConversationKey, &sib.ExpressedAt, &sib.RecordedAt); err != nil {
					return err
				}
				siblings = append(siblings, sib)
			}
			return rows.Err()
		}
		return nil
	})
	if err != nil {
		return teamtools.SourceDetail{}, nil, err
	}
	return primary, siblings, nil
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

func (t teamToolsStore) SearchSourcesForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, query, connector string, limit int) ([]teamtools.SourceDetail, error) {
	if limit <= 0 || limit > 20 {
		limit = 8
	}
	connector = strings.TrimSpace(connector)
	patterns := buildSourceSearchPatterns(query)
	if len(patterns) == 0 && strings.TrimSpace(query) != "" {
		return []teamtools.SourceDetail{}, nil
	}
	patterns = patterns[:min(len(patterns), 6)]

	var out []teamtools.SourceDetail
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		vis := accessstore.TeamSourceVisibleSQL("$1", "r.id", "$3", "$4")
		blocked, err := blockedSensitiveConnectorsTx(ctx, tx, scope.OwnerID, agent)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT s.id::text, v.version, s.connector, v.title, v.body,
 coalesce(c.role,''), coalesce(c.branch,''), coalesce(c.conversation_key,''),
 rv.expressed_at, rv.recorded_at,
 CASE WHEN cardinality($5::text[]) = 0 THEN 0
      ELSE (SELECT count(*) FROM unnest($5::text[]) p WHERE v.title ILIKE p ESCAPE '\' OR v.body ILIKE p ESCAPE '\')
 END AS match_score
 FROM memory_records r
 JOIN sources s ON (s.owner_id,s.id)=(r.owner_id,r.id)
 JOIN source_versions v ON (v.owner_id,v.source_id,v.version)=(r.owner_id,r.id,r.version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN source_contexts c ON (c.owner_id,c.source_id,c.source_version)=(r.owner_id,r.id,r.version)
 WHERE r.owner_id=$1 AND r.kind='source' AND r.state='active' AND rv.state='active'
   AND s.connector NOT IN ('actions','corrections')
   AND (cardinality($7::text[]) = 0 OR NOT (s.connector = ANY($7::text[])))
   AND ($2='' OR s.connector=$2)
   AND `+vis+`
   AND `+sourceSearchMatchSQL+`
 ORDER BY match_score DESC, coalesce(rv.expressed_at, rv.recorded_at) DESC, r.id DESC
 LIMIT $6`, string(scope.OwnerID), connector, agent.ID, thing, patterns, limit, blocked)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d teamtools.SourceDetail
			var score int
			if err := rows.Scan(&d.ID, &d.Version, &d.Connector, &d.Title, &d.Body, &d.Role, &d.Branch, &d.ConversationKey, &d.ExpressedAt, &d.RecordedAt, &score); err != nil {
				return err
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}

// Preserve alternate search terms, but a short token (under four bytes
// without the two wildcards) cannot qualify a multi-term match by itself.
const sourceSearchMatchSQL = `(cardinality($5::text[]) = 0 OR EXISTS (
 SELECT 1 FROM unnest($5::text[]) p WHERE v.title ILIKE p ESCAPE '\' OR v.body ILIKE p ESCAPE '\'
 HAVING count(*) >= 2 OR bool_or(cardinality($5::text[]) = 1 OR octet_length(p) >= 6)
))`

func buildSourceSearchPatterns(query string) []string {
	patterns := make([]string, 0, 8)
	for _, tok := range strings.Fields(query) {
		if strings.EqualFold(tok, "OR") || strings.EqualFold(tok, "AND") {
			continue
		}
		if op, value, ok := strings.Cut(tok, ":"); ok {
			if !strings.EqualFold(op, "from") && !strings.EqualFold(op, "subject") {
				continue
			}
			tok = value
		}
		tok = strings.Trim(tok, `"'()`)
		if tok == "" || len(tok) == 1 && tok[0] < 128 {
			continue
		}
		pattern := "%" + escapeLike(tok) + "%"
		if !slices.ContainsFunc(patterns, func(p string) bool { return strings.EqualFold(p, pattern) }) {
			patterns = append(patterns, pattern)
		}
		if len(patterns) >= 8 {
			break
		}
	}
	return patterns
}

func parseDateBound(raw string, endOfDay bool) *time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		if endOfDay {
			t = t.Add(24*time.Hour - time.Nanosecond)
		}
		return &t
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return &t
	}
	return nil
}

func (t teamToolsStore) ScanSourcesForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, query, connector, from, to string, limit int) (teamtools.SourceScanResult, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > 60 {
		limit = 60
	}
	connector = strings.TrimSpace(connector)
	patterns := buildSourceSearchPatterns(query)
	fromTime := parseDateBound(from, false)
	toTime := parseDateBound(to, true)

	out := teamtools.SourceScanResult{
		ByConnector: map[string]int{},
		Items:       []teamtools.SourceScanHit{},
	}
	if len(patterns) == 0 && strings.TrimSpace(query) != "" {
		return out, nil
	}
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		vis := accessstore.TeamSourceVisibleSQL("$1", "r.id", "$3", "$4")
		blocked, err := blockedSensitiveConnectorsTx(ctx, tx, scope.OwnerID, agent)
		if err != nil {
			return err
		}
		whereClause := `WHERE r.owner_id=$1 AND r.kind='source' AND r.state='active' AND rv.state='active'
   AND s.connector NOT IN ('actions','corrections')
   AND (cardinality($8::text[]) = 0 OR NOT (s.connector = ANY($8::text[])))
   AND (
     $2=''
     OR ($2='files' AND s.connector IN ('attachment-text','gmail-attachment','file-import','archive-attachment','telegram'))
     OR s.connector=$2
   )
   AND ($6::timestamptz IS NULL OR coalesce(rv.expressed_at, rv.recorded_at) >= $6::timestamptz)
   AND ($7::timestamptz IS NULL OR coalesce(rv.expressed_at, rv.recorded_at) <= $7::timestamptz)
   AND ` + vis + `
   AND ` + sourceSearchMatchSQL

		// 1. Exact per-connector match counts across all visible sources.
		countRows, err := tx.Query(ctx, `SELECT s.connector, count(*)::int
 FROM memory_records r
 JOIN sources s ON (s.owner_id,s.id)=(r.owner_id,r.id)
 JOIN source_versions v ON (v.owner_id,v.source_id,v.version)=(r.owner_id,r.id,r.version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 `+whereClause+`
 GROUP BY s.connector`, string(scope.OwnerID), connector, agent.ID, thing, patterns, fromTime, toTime, blocked)
		if err != nil {
			return err
		}
		for countRows.Next() {
			var conn string
			var cnt int
			if err := countRows.Scan(&conn, &cnt); err != nil {
				countRows.Close()
				return err
			}
			out.ByConnector[conn] = cnt
			out.TotalMatched += cnt
		}
		if err := countRows.Err(); err != nil {
			countRows.Close()
			return err
		}
		countRows.Close()
		if out.TotalMatched == 0 {
			return nil
		}

		// 2. Bounded compact rows ranked by match coverage and recency.
		rows, err := tx.Query(ctx, `SELECT s.id::text, v.version, s.connector, v.title, v.body,
 coalesce(c.role,''), coalesce(c.branch,''), coalesce(c.conversation_key,''),
 rv.expressed_at, rv.recorded_at,
 CASE WHEN cardinality($5::text[]) = 0 THEN 0
      ELSE (SELECT count(*)::int FROM unnest($5::text[]) p WHERE v.title ILIKE p ESCAPE '\' OR v.body ILIKE p ESCAPE '\')
 END AS match_score
 FROM memory_records r
 JOIN sources s ON (s.owner_id,s.id)=(r.owner_id,r.id)
 JOIN source_versions v ON (v.owner_id,v.source_id,v.version)=(r.owner_id,r.id,r.version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN source_contexts c ON (c.owner_id,c.source_id,c.source_version)=(r.owner_id,r.id,r.version)
 `+whereClause+`
 ORDER BY match_score DESC, coalesce(rv.expressed_at, rv.recorded_at) DESC, r.id DESC
 LIMIT $9`, string(scope.OwnerID), connector, agent.ID, thing, patterns, fromTime, toTime, blocked, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var hit teamtools.SourceScanHit
			if err := rows.Scan(&hit.ID, &hit.Version, &hit.Connector, &hit.Title, &hit.Body, &hit.Role, &hit.Branch, &hit.ConversationKey, &hit.ExpressedAt, &hit.RecordedAt, &hit.MatchScore); err != nil {
				return err
			}
			out.Items = append(out.Items, hit)
		}
		return rows.Err()
	})
	return out, err
}

func (t teamToolsStore) ListScheduleWindow(ctx context.Context, scope memory.Scope, q workspace.ScheduleQuery) (workspace.Schedule, error) {
	return t.store.ListSchedule(ctx, scope, q)
}

func (t teamToolsStore) ModelUsageOverview(ctx context.Context, scope memory.Scope, weekStart, today, asOf time.Time, currentTurn string) (teamtools.ModelUsageOverview, error) {
	var out teamtools.ModelUsageOverview
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	// Bound the scan to the owner's seven calendar days. Group related calls
	// before averaging so a turn with more tools does not get extra weight.
	err := t.store.Pool.QueryRow(ctx, `WITH usage_window AS MATERIALIZED (
 SELECT at, turn_id, purpose, cost, input_tokens, output_tokens, cost_estimated, input_estimated OR output_estimated AS token_estimated
 FROM model_usage WHERE owner_id=$1 AND at >= $2 AND at <= $4
), turns AS (
 SELECT turn_id, sum(cost) AS cost, sum(input_tokens) AS inputs, sum(output_tokens) AS outputs
 FROM usage_window WHERE turn_id IS NOT NULL AND turn_id IS DISTINCT FROM $5::uuid
 GROUP BY turn_id HAVING bool_or(purpose='secretary')
 ORDER BY max(at) DESC, turn_id LIMIT 5
)
SELECT count(*) FILTER (WHERE at >= $3), coalesce(sum(cost) FILTER (WHERE at >= $3),0),
 coalesce(sum(input_tokens) FILTER (WHERE at >= $3),0), coalesce(sum(output_tokens) FILTER (WHERE at >= $3),0),
 count(*) FILTER (WHERE at >= $3 AND cost_estimated), count(*) FILTER (WHERE at >= $3 AND token_estimated),
 count(*), coalesce(sum(cost),0), coalesce(sum(input_tokens),0), coalesce(sum(output_tokens),0),
 count(*) FILTER (WHERE cost_estimated), count(*) FILTER (WHERE token_estimated),
 (SELECT count(*) FROM turns), (SELECT avg(cost) FROM turns),
 (SELECT avg(inputs) FROM turns), (SELECT avg(outputs) FROM turns)
FROM usage_window`, string(scope.OwnerID), weekStart, today, asOf, kernel.NullString(currentTurn)).Scan(
		&out.Today.Calls, &out.Today.CostUSD, &out.Today.InputTokens, &out.Today.OutputTokens,
		&out.Today.EstimatedCostCalls, &out.Today.EstimatedTokenCalls,
		&out.SevenDays.Calls, &out.SevenDays.CostUSD, &out.SevenDays.InputTokens, &out.SevenDays.OutputTokens,
		&out.SevenDays.EstimatedCostCalls, &out.SevenDays.EstimatedTokenCalls,
		&out.RecentTurns, &out.MeanCostUSD, &out.MeanInputTokens, &out.MeanOutputTokens)
	return out, err
}

func (t teamToolsStore) ListSignalsAndSuggestions(ctx context.Context, scope memory.Scope) (workspace.SignalTimeline, []workspace.ProactiveSuggestion, error) {
	sig, err := t.store.ListSignals(ctx, scope, "", 15)
	if err != nil {
		return workspace.SignalTimeline{}, nil, err
	}
	sugs, err := t.store.ListSuggestions(ctx, scope, "active")
	if err != nil {
		return sig, nil, err
	}
	return sig, sugs, nil
}

func (t teamToolsStore) InspectProjectForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, projectID string) (teamtools.ProjectInspection, error) {
	var out teamtools.ProjectInspection
	if !memory.ID(projectID).Valid() {
		return out, memory.ErrInvalid
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if strings.TrimSpace(agent.ID) == "" {
		return out, memory.ErrForbidden
	}
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		proj, err := itemstore.GetItem(ctx, tx, scope, projectID)
		if err != nil {
			return err
		}
		if proj.Kind != "project" {
			return memory.ErrInvalid
		}
		filter, err := statestore.LoadGraphSensitivityFilterForAgentTx(ctx, tx, scope.OwnerID, agent)
		if err != nil {
			return err
		}
		items, err := kernel.QueryDocuments[workspace.Item](ctx, tx, `SELECT document FROM work_items
 WHERE owner_id=$1 AND project_id=$2::uuid
 ORDER BY coalesce(due_at, '9999-12-31'::timestamptz), updated_at DESC, id`, string(scope.OwnerID), projectID)
		if err != nil {
			return err
		}
		items = append(items, proj)
		inputs := slices.Clone(items)
		for i, item := range inputs {
			// Read-only inspection cannot repair legacy promoted notes.
			if item.Kind == "task" && item.IdeaID != "" {
				inputs[i].IdeaID, inputs[i].Notes = "", ""
			}
		}
		sanitized, err := accessstore.SanitizeItemsBatchTx(ctx, tx, scope, agent.ID, inputs)
		if err != nil {
			return err
		}
		visible := make([]string, 0, len(items))
		for i, item := range items {
			clean := sanitized[i].Item
			clean.IdeaID = item.IdeaID
			clean.ProjectHandover = nil
			err := checkItemEvidenceTx(ctx, tx, scope, agent, clean, sanitized[i].Dependencies, filter)
			if errors.Is(err, memory.ErrForbidden) && item.ID != projectID {
				continue
			}
			if err != nil {
				return err
			}
			if item.Title == clean.Title && item.Notes == clean.Notes && item.Body == clean.Body && item.Progress == clean.Progress && slices.Equal(item.Checklist, clean.Checklist) {
				visible = append(visible, item.ID)
			}
			if item.ID == projectID {
				out.Project = clean
			}
			if clean.Kind == "task" && clean.Status != "done" && clean.Status != "cancelled" && len(out.Tasks) < 25 {
				out.Tasks = append(out.Tasks, clean)
			}
		}
		// A summary can quote any project input, including closed tasks.
		if len(visible) == len(items) && !filter.Active {
			h, err := workspacestore.ProjectHandoverTx(ctx, tx, scope, projectID)
			if err != nil {
				return err
			}
			if h.WrittenAt != nil {
				allowed, err := handoverVisibleTx(ctx, tx, scope, agent, visible, h)
				if err != nil {
					return err
				}
				if allowed {
					out.Handover = &h
				}
			}
		}
		rows, err := tx.Query(ctx, `SELECT id::text, coalesce(document->>'title',''), coalesce((document->>'version')::int, 1), left(coalesce(document->>'body',''), 1200)
 FROM work_documents
 WHERE owner_id=$1 AND thing_id=ANY($2::uuid[])
 ORDER BY coalesce(document->>'updatedAt','') DESC, id DESC LIMIT 10`, string(scope.OwnerID), visible)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var doc teamtools.ProjectDocSummary
			if scanErr := rows.Scan(&doc.ID, &doc.Title, &doc.Version, &doc.Excerpt); scanErr != nil {
				return scanErr
			}
			out.Docs = append(out.Docs, doc)
		}
		if err := rows.Err(); err != nil {
			return err
		}

		vis := accessstore.TeamSourceVisibleSQL("$1", "f.source_id", "$3", "$2")
		ids, err := kernel.QueryDocuments[string](ctx, tx, `SELECT to_jsonb(f.source_id::text)
 FROM project_files f JOIN memory_records r ON (r.owner_id,r.id)=(f.owner_id,f.source_id)
 JOIN sources s ON (s.owner_id,s.id)=(r.owner_id,r.id)
 WHERE f.owner_id=$1 AND f.project_id=$2 AND r.state='active'
 AND NOT (s.connector = ANY($4::text[])) AND `+vis+`
 ORDER BY f.created_at DESC,f.source_id`, string(scope.OwnerID), projectID, agent.ID, filter.BlockedConnectorsSlice())
		if err != nil {
			return err
		}
		for _, id := range ids {
			file, err := projectFileTx(ctx, tx, scope, id)
			if err != nil {
				return err
			}
			out.Files = append(out.Files, file)
		}
		return nil
	})
	if err != nil {
		return teamtools.ProjectInspection{}, err
	}
	return out, nil
}

func handoverVisibleTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, agent workspace.Agent, visible []string, h workspace.ProjectHandover) (bool, error) {
	var refs []memory.Ref
	for _, line := range slices.Concat(h.Conclusion, h.Blockers, h.NextSteps) {
		for _, e := range line.Evidence {
			if !memory.ID(e.ID).Valid() {
				return false, nil
			}
			switch e.Kind {
			case "item":
				if !slices.Contains(visible, e.ID) {
					return false, nil
				}
			case "memory":
				refs = append(refs, memory.Ref{ID: memory.ID(e.ID), Version: e.Version, Kind: memory.ClaimKind})
			case "documentVersion":
				var ok bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_documents WHERE owner_id=$1 AND id=$2 AND thing_id=ANY($3::uuid[]) AND greatest(coalesce((document->>'version')::int,1),1)=$4)`, scope.OwnerID, e.ID, visible, e.Version).Scan(&ok); err != nil || !ok {
					return false, err
				}
			case "run":
				run, err := kernel.QueryDocument[workspace.Run](ctx, tx, `SELECT document FROM agent_runs WHERE owner_id=$1 AND id=$2 AND thing_id=ANY($3::uuid[]) AND status='done'`, scope.OwnerID, e.ID, visible)
				if errors.Is(err, memory.ErrNotFound) {
					return false, nil
				}
				if err != nil {
					return false, err
				}
				run.AgentID = agent.ID
				if err = accessstore.VerifyRunTx(ctx, tx, scope, run); err != nil {
					if errors.Is(err, memory.ErrConflict) || errors.Is(err, memory.ErrForbidden) || errors.Is(err, memory.ErrNotFound) {
						return false, nil
					}
					return false, err
				}
			default:
				return false, nil
			}
		}
	}
	if len(refs) == 0 {
		return true, nil
	}
	allowed, err := accessstore.VerifyReferenceSetsTx(ctx, tx, scope, agent.ID, h.ProjectID, [][]memory.Ref{refs})
	if errors.Is(err, memory.ErrNotFound) {
		return false, nil
	}
	return err == nil && allowed[0], err
}

func checkItemEvidenceTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, agent workspace.Agent, clean workspace.Item, refs []memory.Ref, filter statestore.GraphSensitivityFilter) error {
	// The batch sanitizer already verified adopted artifact dependencies.
	// Direct item provenance needs a separate grant and exclusion check.
	var provenance []memory.Ref
	addSource := func(id string) {
		if id != "" {
			provenance = append(provenance, memory.Ref{ID: memory.ID(id), Kind: memory.SourceKind})
		}
	}
	if clean.Creation != nil {
		for _, id := range clean.Creation.MemoryIDs {
			provenance = append(provenance, memory.Ref{ID: memory.ID(id), Kind: memory.ClaimKind})
		}
		if clean.Creation.Source != nil {
			addSource(clean.Creation.Source.SourceID)
		}
	}
	for _, source := range clean.Sources {
		addSource(source.SourceID)
	}
	for _, revisions := range [][]workspace.Revision{clean.History, clean.Evolution} {
		for _, revision := range revisions {
			addSource(revision.SourceID)
		}
	}
	for _, condition := range clean.Conditions {
		if condition.MetBy != nil {
			addSource(condition.MetBy.SourceID)
		}
	}
	if len(provenance) > 0 {
		for _, ref := range provenance {
			if !ref.ID.Valid() {
				return memory.ErrForbidden
			}
		}
		err := accessstore.VerifyRunAccessTx(ctx, tx, scope, workspace.Run{AgentID: agent.ID, ThingID: clean.ID, ContextVersions: provenance})
		if errors.Is(err, memory.ErrConflict) || errors.Is(err, memory.ErrNotFound) {
			return memory.ErrForbidden
		}
		if err != nil {
			return err
		}
	}
	if !filter.Active {
		return nil
	}
	var claims, sources []string
	for _, ref := range append(provenance, refs...) {
		if ref.Kind == memory.SourceKind {
			sources = append(sources, string(ref.ID))
		} else {
			claims = append(claims, string(ref.ID))
		}
	}
	blockedClaims, err := statestore.BlockedEvidenceClaimsTx(ctx, tx, string(scope.OwnerID), claims, filter)
	if err != nil {
		return err
	}
	blockedSources, err := statestore.BlockedEvidenceSourcesTx(ctx, tx, string(scope.OwnerID), sources, filter)
	if err != nil {
		return err
	}
	if len(blockedClaims) > 0 || len(blockedSources) > 0 {
		return memory.ErrForbidden
	}
	return nil
}

func (t teamToolsStore) ExistingExternalIDs(ctx context.Context, scope memory.Scope, connector string, externalIDs []string) (map[string]bool, error) {
	return t.store.ExistingExternalIDs(ctx, scope, connector, externalIDs)
}

func (t teamToolsStore) IngestConnectorRecord(ctx context.Context, scope memory.Scope, connector string, rec connectors.Record) (memory.IngestResult, error) {
	return t.store.IngestConnectorRecord(ctx, scope, connector, rec)
}

func (t teamToolsStore) ReadRoleConsultContext(ctx context.Context, scope memory.Scope, roleKey string) (teamtools.RoleConsultContext, error) {
	out := teamtools.RoleConsultContext{RoleKey: roleKey}
	name, rules, err := t.store.ReadRoleStandingRules(ctx, scope.OwnerID, roleKey)
	if err != nil {
		// Fail open on pre-069 schemas or missing overrides.
		return out, nil
	}
	out.Name = name
	out.StandingRules = rules
	return out, nil
}

func (t teamToolsStore) graphSensitivityContext(ctx context.Context, scope memory.Scope, agent workspace.Agent) (statestore.GraphSensitivityFilter, map[string]bool, error) {
	var f statestore.GraphSensitivityFilter
	var blocked map[string]bool
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var e error
		f, e = statestore.LoadGraphSensitivityFilterForAgentTx(ctx, tx, scope.OwnerID, agent)
		if e != nil || !f.Active {
			return e
		}
		blocked, e = statestore.ComputeBlockedEntitySetTx(ctx, tx, string(scope.OwnerID), f)
		return e
	})
	return f, blocked, err
}

func (t teamToolsStore) filterGraphEdgesForAgent(ctx context.Context, access statestore.EvidenceAccess, edges []workspace.KnowledgeGraphEdge, allowedKeys map[string]bool, f statestore.GraphSensitivityFilter) ([]workspace.KnowledgeGraphEdge, error) {
	var all statestore.EvidenceIDs
	var manual []string
	for _, e := range edges {
		if !allowedKeys[e.Source] || !allowedKeys[e.Target] {
			continue
		}
		all.Claims = append(all.Claims, e.EvidenceClaimIDs...)
		all.Sources = append(all.Sources, e.EvidenceSourceIDs...)
		if e.Origin == "manual" && len(e.EvidenceClaimIDs)+len(e.EvidenceSourceIDs) == 0 {
			for _, key := range []string{e.Source, e.Target} {
				_, id, _ := strings.Cut(key, ":")
				if memory.ID(id).Valid() {
					manual = append(manual, id)
				}
			}
		}
	}
	var visible statestore.VisibleEvidence
	granted := map[string]bool{}
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var err error
		visible, err = access.VisibleEvidenceTx(ctx, tx, f, all)
		if err != nil || len(manual) == 0 {
			return err
		}
		ids, err := kernel.QueryDocuments[string](ctx, tx, `SELECT to_jsonb(g.record_id::text) FROM record_grants g
 JOIN memory_records r ON (r.owner_id,r.id)=(g.owner_id,g.record_id)
 WHERE g.owner_id=$1 AND g.principal_id=$2 AND g.record_id=ANY($3::uuid[]) AND r.kind='entity' AND r.state='active'
 AND NOT EXISTS(SELECT 1 FROM context_exclusions ex WHERE ex.owner_id=g.owner_id AND ex.thing_id=$4 AND ex.memory_id=g.record_id)`, string(access.Scope.OwnerID), access.Agent.ID, manual, access.Thing)
		if err != nil {
			return err
		}
		for _, id := range ids {
			granted["entity:"+id] = true
			granted["place:"+id] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]workspace.KnowledgeGraphEdge, 0, len(edges))
	for _, e := range edges {
		if !allowedKeys[e.Source] || !allowedKeys[e.Target] {
			continue
		}
		refs, ok := visible.Refs(statestore.EvidenceIDs{Claims: e.EvidenceClaimIDs, Sources: e.EvidenceSourceIDs})
		if !ok && !(e.Origin == "manual" && len(e.EvidenceClaimIDs)+len(e.EvidenceSourceIDs) == 0 && granted[e.Source] && granted[e.Target]) {
			continue
		}
		e.EvidenceRefs = refs
		out = append(out, e)
	}
	return out, nil
}

func (t teamToolsStore) ResolveGraphEntityKey(ctx context.Context, scope memory.Scope, agent workspace.Agent, nameOrKey string) (string, error) {
	q := strings.TrimSpace(nameOrKey)
	if q == "" {
		return "", memory.ErrInvalid
	}
	f, blocked, err := t.graphSensitivityContext(ctx, scope, agent)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(q, "entity:") || strings.HasPrefix(q, "place:") || strings.HasPrefix(q, "project:") || q == "self" {
		raw := strings.TrimPrefix(strings.TrimPrefix(q, "entity:"), "place:")
		if f.Active && blocked[raw] {
			return "", memory.ErrNotFound
		}
		return q, nil
	}
	var entityID, entityType string
	escQ := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
	blockedSlice := make([]string, 0, len(blocked))
	for id := range blocked {
		blockedSlice = append(blockedSlice, id)
	}
	err = pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
SELECT er.id::text, ev.entity_type
FROM memory_records er
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE er.owner_id = $1 AND er.kind = 'entity' AND er.state = 'active'
  AND (cardinality($4::uuid[]) = 0 OR NOT (er.id = ANY($4::uuid[])))
  AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = er.owner_id AND m.merged_id = er.id AND m.undone_at IS NULL)
  AND (
    lower(ev.name) = lower($2)
    OR EXISTS (
      SELECT 1 FROM aliases a
      WHERE a.owner_id = er.owner_id AND a.entity_id = er.id AND lower(a.alias) = lower($2)
    )
    OR ev.name ILIKE '%' || $3 || '%' ESCAPE '\'
  )
ORDER BY
  CASE WHEN lower(ev.name) = lower($2) THEN 0
       WHEN EXISTS (SELECT 1 FROM aliases a WHERE a.owner_id = er.owner_id AND a.entity_id = er.id AND lower(a.alias) = lower($2)) THEN 1
       ELSE 2 END,
  length(ev.name) ASC
LIMIT 1`, string(scope.OwnerID), q, escQ, blockedSlice).Scan(&entityID, &entityType)
	})
	if err != nil {
		return "", memory.ErrNotFound
	}
	if entityType == "place" {
		return "place:" + entityID, nil
	}
	return "entity:" + entityID, nil
}

func (t teamToolsStore) ReadGraphSubgraph(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, key string, hops, limit int) (workspace.KnowledgeSubgraph, error) {
	f, blocked, err := t.graphSensitivityContext(ctx, scope, agent)
	if err != nil {
		return workspace.KnowledgeSubgraph{}, err
	}
	rawCenter := strings.TrimPrefix(strings.TrimPrefix(key, "entity:"), "place:")
	if f.Active && blocked[rawCenter] {
		return workspace.KnowledgeSubgraph{}, memory.ErrNotFound
	}
	sub, err := t.store.ReadKnowledgeSubgraph(ctx, scope, key, hops, limit)
	if err != nil {
		return workspace.KnowledgeSubgraph{}, err
	}
	allowedKeys := make(map[string]bool, len(sub.Nodes))
	keptNodes := make([]workspace.KnowledgeGraphNode, 0, len(sub.Nodes))
	for _, n := range sub.Nodes {
		if blocked[n.EntityID] {
			continue
		}
		// Community labels and alerts come from the unfiltered owner graph.
		n.CommunityName, n.HasAlert = "", false
		keptNodes = append(keptNodes, n)
		allowedKeys[n.Key] = true
	}
	keptEdges, err := t.filterGraphEdgesForAgent(ctx, statestore.EvidenceAccess{Scope: scope, Agent: agent, Thing: thing, Reader: t.store}, sub.Edges, allowedKeys, f)
	if err != nil {
		return workspace.KnowledgeSubgraph{}, err
	}
	// Do not return neighbors reachable only through a withheld edge.
	reachable := map[string]bool{sub.CenterKey: true}
	for range sub.Hops {
		next := map[string]bool{}
		for _, edge := range keptEdges {
			if reachable[edge.Source] || reachable[edge.Target] {
				next[edge.Source] = true
				next[edge.Target] = true
			}
		}
		for key := range next {
			reachable[key] = true
		}
	}
	sub.Nodes = slices.DeleteFunc(keptNodes, func(n workspace.KnowledgeGraphNode) bool { return !reachable[n.Key] })
	sub.Edges = slices.DeleteFunc(keptEdges, func(e workspace.KnowledgeGraphEdge) bool { return !reachable[e.Source] || !reachable[e.Target] })
	sub.Communities = nil
	return sub, nil
}

func (t teamToolsStore) ReadGraphPath(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, fromKey, toKey string) (workspace.KnowledgePathResult, error) {
	f, blocked, err := t.graphSensitivityContext(ctx, scope, agent)
	if err != nil {
		return workspace.KnowledgePathResult{}, err
	}
	rawFrom := strings.TrimPrefix(strings.TrimPrefix(fromKey, "entity:"), "place:")
	rawTo := strings.TrimPrefix(strings.TrimPrefix(toKey, "entity:"), "place:")
	if f.Active && (blocked[rawFrom] || blocked[rawTo]) {
		return workspace.KnowledgePathResult{}, memory.ErrNotFound
	}
	res, err := t.store.ReadKnowledgePath(ctx, scope, fromKey, toKey)
	if err != nil {
		return workspace.KnowledgePathResult{}, err
	}
	allowedKeys := make(map[string]bool, len(res.Nodes))
	for _, n := range res.Nodes {
		if blocked[n.EntityID] {
			// Path passes through a sensitive intermediate node; redact path completely.
			res.Found = false
			res.Hops = 0
			res.Nodes = []workspace.KnowledgeGraphNode{}
			res.Edges = []workspace.KnowledgeGraphEdge{}
			res.SemanticSimilarity = 0
			res.SemanticBridge = false
			return res, nil
		}
		allowedKeys[n.Key] = true
	}
	keptEdges, err := t.filterGraphEdgesForAgent(ctx, statestore.EvidenceAccess{Scope: scope, Agent: agent, Thing: thing, Reader: t.store}, res.Edges, allowedKeys, f)
	if err != nil {
		return workspace.KnowledgePathResult{}, err
	}
	if len(keptEdges) != len(res.Edges) || len(keptEdges) == 0 {
		return workspace.KnowledgePathResult{FromKey: fromKey, ToKey: toKey}, nil
	}
	res.Edges = keptEdges
	// Owner-wide embedding centroids can include denied claims.
	res.SemanticSimilarity, res.SemanticBridge = 0, false
	return res, nil
}

func (t teamToolsStore) ListGraphInsights(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, state string) ([]graphintel.Insight, error) {
	f, blocked, err := t.graphSensitivityContext(ctx, scope, agent)
	if err != nil {
		return nil, err
	}
	list, err := t.store.ListInsights(ctx, scope, state)
	if err != nil {
		return nil, err
	}
	access := statestore.EvidenceAccess{Scope: scope, Agent: agent, Thing: thing, Reader: t.store}
	var out []graphintel.Insight
	err = pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var err error
		out, err = access.FilterInsightsTx(ctx, tx, f, blocked, list)
		return err
	})
	return out, err
}

func (t teamToolsStore) LoadChannelOverviewForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, channel string, kinds []string) (persona.Dataset, error) {
	ds := persona.Dataset{Now: t.store.BusinessNow()}
	if !scope.IsOwner || !scope.Valid() || agent.ID == "" || channel != "x" {
		return ds, memory.ErrForbidden
	}
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		f, err := statestore.LoadGraphSensitivityFilterForAgentTx(ctx, tx, scope.OwnerID, agent)
		if err != nil {
			return err
		}
		return statestore.PersonaRecordsTx(ctx, tx, scope.OwnerID, f, statestore.PersonaQuery{AgentID: agent.ID, Agent: &agent, Thing: thing, Channel: channel, SubKinds: kinds, Limit: 1000}, &ds)
	})
	return ds, err
}

func (t teamToolsStore) ReadPersonaForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string) (teamtools.PersonaData, error) {
	var out teamtools.PersonaData
	if !scope.IsOwner || !scope.Valid() || agent.ID == "" {
		return out, memory.ErrForbidden
	}
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		f, err := statestore.LoadGraphSensitivityFilterForAgentTx(ctx, tx, scope.OwnerID, agent)
		if err != nil {
			return err
		}
		q := statestore.PersonaQuery{AgentID: agent.ID, Agent: &agent, Thing: thing, Limit: statestore.PersonaSampleLimit}
		row, err := statestore.ReadPersonaTx(ctx, tx, scope.OwnerID, f, q)
		if err != nil {
			return err
		}
		allowed := func(refs []memory.Ref) error {
			ids := []string{}
			for _, r := range refs {
				if r.Kind == memory.ClaimKind {
					ids = append(ids, string(r.ID))
				}
			}
			out.Memories = map[memory.Ref]workspace.Memory{}
			if len(ids) == 0 {
				return nil
			}
			ms, err := t.store.UseMemoriesTx(ctx, tx, scope, agent, thing, ids)
			if err != nil {
				return err
			}
			for _, m := range ms {
				out.Memories[memory.Ref{ID: memory.ID(m.ID), Version: m.Version, Kind: memory.ClaimKind}] = m
			}
			return nil
		}
		if row.Ready && !row.Stale {
			if err = allowed(row.Refs); err != nil {
				return err
			}
			if !slices.ContainsFunc(row.Refs, func(r memory.Ref) bool { _, ok := out.Memories[r]; return r.Kind == memory.ClaimKind && !ok }) {
				out.Mirror, out.Evidence = row.Mirror, row.Evidence
				return nil
			}
		}
		// A denied citation invalidates the whole synthesis. Rebuild statistics
		// using visible observations only, without owner-wide task or location data.
		out.Dataset.Now = t.store.BusinessNow()
		if err = statestore.PersonaRecordsTx(ctx, tx, scope.OwnerID, f, q, &out.Dataset); err != nil {
			return err
		}
		refs := make([]memory.Ref, 0, len(out.Dataset.Records))
		for _, r := range out.Dataset.Records {
			refs = append(refs, r.Ref)
		}
		if err = allowed(refs); err != nil {
			return err
		}
		out.Dataset.Records = slices.DeleteFunc(out.Dataset.Records, func(r persona.ObservationRecord) bool {
			_, ok := out.Memories[r.Ref]
			return r.Ref.Kind == memory.ClaimKind && !ok
		})
		return nil
	})
	return out, err
}
