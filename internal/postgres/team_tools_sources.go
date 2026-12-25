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
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

// Check before counting, ranking and limiting so hidden messages cannot
// displace visible results. Live Gmail imports use this same search path.
func (t teamToolsStore) sourceVisibleSQL(agent, principal, thing string) string {
	vis := accessstore.TeamSourceVisibleSQL("$1", "r.id", principal, thing)
	if !memoryread.CanReadVault(agent, t.store.DB) {
		vis += " AND " + memoryread.OutsideVaultSQL("r.owner_id", "r.id")
	}
	return vis
}

func (t teamToolsStore) ClaimEvidenceSources(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, claimID string, claimVersion int) ([]teamtools.SourceDetail, error) {
	if !memory.ID(claimID).Valid() {
		return []teamtools.SourceDetail{}, nil
	}
	var out []teamtools.SourceDetail
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		vis := t.sourceVisibleSQL(agent.ID, "$4", "$5")
		if !memoryread.CanReadVault(agent.ID, t.store.DB) {
			vis += " AND " + memoryread.OutsideVaultSQL("e.owner_id", "e.target_id")
		}
		blocked, err := blockedSensitiveConnectorsTx(ctx, tx, scope.OwnerID, agent)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT DISTINCT ON (s.id)
 s.id::text, v.version, coalesce(r.short_id,0), s.connector, v.title, v.body,
 coalesce(c.role,''), coalesce(c.branch,''), coalesce(c.conversation_key,''),
 rv.expressed_at, rv.recorded_at
 FROM evidence e
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(e.owner_id,e.source_id)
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
			if err := rows.Scan(&d.ID, &d.Version, &d.ShortID, &d.Connector, &d.Title, &d.Body, &d.Role, &d.Branch, &d.ConversationKey, &d.ExpressedAt, &d.RecordedAt); err != nil {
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
		vis := t.sourceVisibleSQL(agent.ID, "$4", "$5")
		blocked, err := blockedSensitiveConnectorsTx(ctx, tx, scope.OwnerID, agent)
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `SELECT s.id::text, v.version, coalesce(r.short_id,0), s.connector, v.title, v.body,
 coalesce(c.role,''), coalesce(c.branch,''), coalesce(c.conversation_key,''),
 rv.expressed_at, rv.recorded_at
 FROM owner_memory_records r
 JOIN sources s ON (s.owner_id,s.id)=(r.owner_id,r.id)
 JOIN source_versions v ON (v.owner_id,v.source_id)=(r.owner_id,r.id)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(v.owner_id,v.source_id,v.version)
 LEFT JOIN source_contexts c ON (c.owner_id,c.source_id,c.source_version)=(v.owner_id,v.source_id,v.version)
 WHERE r.owner_id=$1 AND r.id=$2::uuid AND r.state='active' AND rv.state='active'
   AND v.version=CASE WHEN $3=0 THEN r.version ELSE $3 END
   AND (cardinality($6::text[]) = 0 OR NOT (s.connector = ANY($6::text[])))
   AND `+vis, string(scope.OwnerID), sourceID, version, agent.ID, thing, blocked).Scan(
			&primary.ID, &primary.Version, &primary.ShortID, &primary.Connector, &primary.Title, &primary.Body,
			&primary.Role, &primary.Branch, &primary.ConversationKey, &primary.ExpressedAt, &primary.RecordedAt)
		if err == pgx.ErrNoRows {
			return memory.ErrNotFound
		}
		if err != nil {
			return err
		}
		if primary.ConversationKey != "" && primary.Branch != "historical" {
			rows, sErr := tx.Query(ctx, `SELECT s.id::text, v.version, coalesce(r.short_id,0), s.connector, v.title, v.body,
 coalesce(c.role,''), coalesce(c.branch,''), coalesce(c.conversation_key,''),
 rv.expressed_at, rv.recorded_at
 FROM source_contexts c
 JOIN owner_memory_records r ON (r.owner_id,r.id,r.version)=(c.owner_id,c.source_id,c.source_version)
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
				if err := rows.Scan(&sib.ID, &sib.Version, &sib.ShortID, &sib.Connector, &sib.Title, &sib.Body, &sib.Role, &sib.Branch, &sib.ConversationKey, &sib.ExpressedAt, &sib.RecordedAt); err != nil {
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

func (t teamToolsStore) ReadTurnForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, requestID string) (string, string, time.Time, error) {
	requestID = strings.ToLower(strings.TrimSpace(requestID))
	if !memory.ID(requestID).Valid() {
		return "", "", time.Time{}, memory.ErrInvalid
	}
	var q, a string
	var at time.Time
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		blocked, err := blockedSensitiveConnectorsTx(ctx, tx, scope.OwnerID, agent)
		if err != nil {
			return err
		}
		for _, bc := range blocked {
			if bc == "desk" || bc == "capture" {
				return memory.ErrForbidden
			}
		}
		vis := t.sourceVisibleSQL(agent.ID, "$3", "$4")
		var deps []memory.Ref
		if err := tx.QueryRow(ctx, `SELECT dt.question, dt.answer, dt.created_at, dt.dependencies
 FROM desk_turns dt
 WHERE dt.owner_id=$1 AND dt.request_id=$2::uuid
   AND (dt.question<>'' OR dt.answer<>'')
   AND (NOT EXISTS(SELECT 1 FROM owner_sources s WHERE s.owner_id=dt.owner_id AND lower(s.external_id)=dt.request_id::text AND s.connector IN ('desk','capture','desk-incomplete'))
     OR EXISTS(SELECT 1 FROM owner_memory_records r JOIN sources s ON (s.owner_id,s.id)=(r.owner_id,r.id)
       WHERE r.owner_id=$1 AND r.state='active' AND lower(s.external_id)=dt.request_id::text
         AND s.connector IN ('desk','capture','desk-incomplete') AND `+vis+`))`,
			string(scope.OwnerID), requestID, agent.ID, thing).Scan(&q, &a, &at, &deps); err != nil {
			return err
		}
		if len(deps) > 0 {
			vault, err := memoryread.VaultRefsTx(ctx, tx, t.store.DB, scope.OwnerID, agent.ID, deps)
			if err != nil {
				return err
			}
			if len(memoryread.FilterVaultRefs(ctx, deps, vault)) != len(deps) {
				return memory.ErrForbidden
			}
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", time.Time{}, memory.ErrNotFound
	}
	return q, a, at, err
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

func (t teamToolsStore) ResolveMemoryByShortID(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, shortID int64) (workspace.Memory, error) {
	if shortID <= 0 {
		return workspace.Memory{}, memory.ErrInvalid
	}
	var claimID string
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT r.id::text FROM owner_memory_records r
 WHERE r.owner_id=$1 AND r.kind='claim' AND r.short_id=$2 AND r.state='active'`, string(scope.OwnerID), shortID).Scan(&claimID)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return workspace.Memory{}, memory.ErrNotFound
	}
	if err != nil {
		return workspace.Memory{}, err
	}
	ms, err := t.GroupMemoriesForAgent(ctx, scope, agent, thing, "__ids__:"+claimID, "", 1)
	if err != nil {
		return workspace.Memory{}, err
	}
	if len(ms) == 0 {
		return workspace.Memory{}, memory.ErrNotFound
	}
	return ms[0], nil
}

func (t teamToolsStore) ResolveSourceByShortID(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, shortID int64) (teamtools.SourceDetail, []teamtools.SourceDetail, error) {
	if shortID <= 0 {
		return teamtools.SourceDetail{}, nil, memory.ErrInvalid
	}
	var sourceID string
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT r.id::text FROM owner_memory_records r
 WHERE r.owner_id=$1 AND r.kind='source' AND r.short_id=$2 AND r.state='active'`, string(scope.OwnerID), shortID).Scan(&sourceID)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return teamtools.SourceDetail{}, nil, memory.ErrNotFound
	}
	if err != nil {
		return teamtools.SourceDetail{}, nil, err
	}
	return t.ReadSourceForAgent(ctx, scope, agent, thing, sourceID, 0)
}

func (t teamToolsStore) SearchSourcesForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, query, connector string, limit int) ([]teamtools.SourceDetail, error) {
	if ptrKind, shortID, ok := memory.ParsePointer(query); ok && ptrKind == memory.SourceKind {
		if primary, _, err := t.ResolveSourceByShortID(ctx, scope, agent, thing, shortID); err == nil {
			if connector == "" || primary.Connector == connector {
				return []teamtools.SourceDetail{primary}, nil
			}
			return []teamtools.SourceDetail{}, nil
		}
	}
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
		vis := t.sourceVisibleSQL(agent.ID, "$3", "$4")
		blocked, err := blockedSensitiveConnectorsTx(ctx, tx, scope.OwnerID, agent)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT s.id::text, v.version, coalesce(r.short_id,0), s.connector, v.title, v.body,
 coalesce(c.role,''), coalesce(c.branch,''), coalesce(c.conversation_key,''),
 rv.expressed_at, rv.recorded_at,
 CASE WHEN cardinality($5::text[]) = 0 THEN 0
      ELSE (SELECT count(*) FROM unnest($5::text[]) p WHERE v.title ILIKE p ESCAPE '\' OR v.body ILIKE p ESCAPE '\')
 END AS match_score
 FROM owner_memory_records r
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
			if err := rows.Scan(&d.ID, &d.Version, &d.ShortID, &d.Connector, &d.Title, &d.Body, &d.Role, &d.Branch, &d.ConversationKey, &d.ExpressedAt, &d.RecordedAt, &score); err != nil {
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
		vis := t.sourceVisibleSQL(agent.ID, "$3", "$4")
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
 FROM owner_memory_records r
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
		rows, err := tx.Query(ctx, `SELECT s.id::text, v.version, coalesce(r.short_id,0), s.connector, v.title, v.body,
 coalesce(c.role,''), coalesce(c.branch,''), coalesce(c.conversation_key,''),
 rv.expressed_at, rv.recorded_at,
 CASE WHEN cardinality($5::text[]) = 0 THEN 0
      ELSE (SELECT count(*)::int FROM unnest($5::text[]) p WHERE v.title ILIKE p ESCAPE '\' OR v.body ILIKE p ESCAPE '\')
 END AS match_score
 FROM owner_memory_records r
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
			if err := rows.Scan(&hit.ID, &hit.Version, &hit.ShortID, &hit.Connector, &hit.Title, &hit.Body, &hit.Role, &hit.Branch, &hit.ConversationKey, &hit.ExpressedAt, &hit.RecordedAt, &hit.MatchScore); err != nil {
				return err
			}
			out.Items = append(out.Items, hit)
		}
		return rows.Err()
	})
	return out, err
}

func (t teamToolsStore) ExistingExternalIDs(ctx context.Context, scope memory.Scope, connector string, externalIDs []string) (map[string]bool, error) {
	return t.store.ExistingExternalIDs(ctx, scope, connector, externalIDs)
}

func (t teamToolsStore) IngestConnectorRecord(ctx context.Context, scope memory.Scope, connector string, rec connectors.Record) (memory.IngestResult, error) {
	return t.store.IngestConnectorRecord(ctx, scope, connector, rec)
}
