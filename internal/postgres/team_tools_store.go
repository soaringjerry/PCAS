package postgres

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/accessstore"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
	"github.com/soaringjerry/PCAS/internal/postgres/workspacestore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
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
	if q.Retired {
		out := make([]workspace.Memory, 0, len(page.Items))
		for _, m := range page.Items {
			if agent.IncludeInferred || (m.Trust != "inferred" && m.Acquisition != "inferred") {
				out = append(out, m)
			}
		}
		return out, nil
	}
	ids := make([]string, 0, len(page.Items))
	for _, m := range page.Items {
		ids = append(ids, m.ID)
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

func blockedSensitiveConnectorsTx(ctx context.Context, tx pgx.Tx, ownerID memory.ID, agent workspace.Agent) []string {
	pol, configured, err := memoryread.ReadMemoryPolicyTx(ctx, tx, ownerID)
	if err != nil || !configured || len(pol.Sensitivity.SensitiveConnectors) == 0 {
		return []string{}
	}
	tier := pol.ResolveModelTrustTier(agent.ID, agent.Channel, agent.Channel == "local")
	if pol.CanReadSensitive(tier) {
		return []string{}
	}
	return pol.Sensitivity.SensitiveConnectors
}

func (t teamToolsStore) ClaimEvidenceSources(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, claimID string, claimVersion int) ([]teamtools.SourceDetail, error) {
	if !memory.ID(claimID).Valid() {
		return []teamtools.SourceDetail{}, nil
	}
	var out []teamtools.SourceDetail
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		vis := accessstore.TeamSourceVisibleSQL("$1", "r.id", "$4", "$5")
		blocked := blockedSensitiveConnectorsTx(ctx, tx, scope.OwnerID, agent)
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
		blocked := blockedSensitiveConnectorsTx(ctx, tx, scope.OwnerID, agent)
		err := tx.QueryRow(ctx, `SELECT s.id::text, v.version, s.connector, v.title, v.body,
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
   AND `+vis+`
 ORDER BY coalesce(rv.expressed_at, rv.recorded_at) DESC, s.id DESC
 LIMIT 6`, string(scope.OwnerID), primary.ConversationKey, primary.Branch, agent.ID, thing, primary.ID)
			if sErr == nil {
				defer rows.Close()
				for rows.Next() {
					var sib teamtools.SourceDetail
					if scanErr := rows.Scan(&sib.ID, &sib.Version, &sib.Connector, &sib.Title, &sib.Body, &sib.Role, &sib.Branch, &sib.ConversationKey, &sib.ExpressedAt, &sib.RecordedAt); scanErr == nil {
						siblings = append(siblings, sib)
					}
				}
			}
		}
		return nil
	})
	return primary, siblings, err
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

func (t teamToolsStore) SearchSourcesForAgent(ctx context.Context, scope memory.Scope, agent workspace.Agent, thing *string, query, connector string, limit int) ([]teamtools.SourceDetail, error) {
	if limit <= 0 || limit > 20 {
		limit = 8
	}
	connector = strings.TrimSpace(connector)
	rawTerms := strings.Fields(strings.TrimSpace(query))
	patterns := make([]string, 0, min(len(rawTerms), 6))
	for _, tok := range rawTerms {
		upper := strings.ToUpper(tok)
		if upper == "OR" || upper == "AND" || strings.Contains(tok, ":") {
			// Skip Gmail operators like newer_than:14d or boolean words when doing local SQL ILIKE.
			if after, ok := strings.CutPrefix(strings.ToLower(tok), "from:"); ok && strings.TrimSpace(after) != "" {
				patterns = append(patterns, "%"+escapeLike(strings.TrimSpace(after))+"%")
			} else if after, ok := strings.CutPrefix(strings.ToLower(tok), "subject:"); ok && strings.TrimSpace(after) != "" {
				patterns = append(patterns, "%"+escapeLike(strings.TrimSpace(after))+"%")
			}
			continue
		}
		tok = strings.Trim(tok, `"'()`)
		if tok != "" {
			patterns = append(patterns, "%"+escapeLike(tok)+"%")
		}
		if len(patterns) >= 6 {
			break
		}
	}

	var out []teamtools.SourceDetail
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		vis := accessstore.TeamSourceVisibleSQL("$1", "r.id", "$3", "$4")
		blocked := blockedSensitiveConnectorsTx(ctx, tx, scope.OwnerID, agent)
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
   AND (cardinality($5::text[]) = 0 OR EXISTS (
     SELECT 1 FROM unnest($5::text[]) p WHERE v.title ILIKE p ESCAPE '\' OR v.body ILIKE p ESCAPE '\'
   ))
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

func buildSourceSearchPatterns(query string) []string {
	rawTerms := strings.Fields(strings.TrimSpace(query))
	patterns := make([]string, 0, min(len(rawTerms), 8))
	for _, tok := range rawTerms {
		upper := strings.ToUpper(tok)
		if upper == "OR" || upper == "AND" || strings.Contains(tok, ":") {
			if after, ok := strings.CutPrefix(strings.ToLower(tok), "from:"); ok && strings.TrimSpace(after) != "" {
				patterns = append(patterns, "%"+escapeLike(strings.TrimSpace(after))+"%")
			} else if after, ok := strings.CutPrefix(strings.ToLower(tok), "subject:"); ok && strings.TrimSpace(after) != "" {
				patterns = append(patterns, "%"+escapeLike(strings.TrimSpace(after))+"%")
			}
			continue
		}
		tok = strings.Trim(tok, `"'()`)
		if tok != "" {
			patterns = append(patterns, "%"+escapeLike(tok)+"%")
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
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		vis := accessstore.TeamSourceVisibleSQL("$1", "r.id", "$3", "$4")
		blocked := blockedSensitiveConnectorsTx(ctx, tx, scope.OwnerID, agent)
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
   AND (cardinality($5::text[]) = 0 OR EXISTS (
     SELECT 1 FROM unnest($5::text[]) p WHERE v.title ILIKE p ESCAPE '\' OR v.body ILIKE p ESCAPE '\'
   ))`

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
	err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		proj, err := itemstore.GetItem(ctx, tx, scope, projectID)
		if err != nil {
			return err
		}
		out.Project = proj
		h, hErr := workspacestore.ProjectHandoverTx(ctx, tx, scope, projectID)
		if hErr != nil {
			return hErr
		}
		if h.WrittenAt != nil {
			out.Handover = &h
		}
		tasks, err := kernel.QueryDocuments[workspace.Item](ctx, tx, `SELECT document FROM work_items
 WHERE owner_id=$1 AND kind='task' AND project_id=$2::uuid AND status NOT IN ('done','cancelled')
 ORDER BY coalesce(due_at, '9999-12-31'::timestamptz), updated_at DESC LIMIT 25`, string(scope.OwnerID), projectID)
		if err != nil {
			return err
		}
		out.Tasks = tasks

		rows, err := tx.Query(ctx, `SELECT id::text, coalesce(document->>'title',''), coalesce((document->>'version')::int, 1), left(coalesce(document->>'body',''), 1200)
 FROM work_documents
 WHERE owner_id=$1 AND (thing_id=$2::uuid OR thing_id IN (SELECT id FROM work_items WHERE owner_id=$1 AND project_id=$2::uuid))
 ORDER BY coalesce(document->>'updatedAt','') DESC, id DESC LIMIT 10`, string(scope.OwnerID), projectID)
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
		return rows.Err()
	})
	if err != nil {
		return out, err
	}
	if fl, fErr := t.store.ListProjectFiles(ctx, scope, projectID); fErr == nil {
		out.Files = fl.Items
	}
	_ = agent
	return out, nil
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

func (t teamToolsStore) filterGraphEdgesForAgent(ctx context.Context, scope memory.Scope, edges []workspace.KnowledgeGraphEdge, allowedKeys map[string]bool, f statestore.GraphSensitivityFilter) ([]workspace.KnowledgeGraphEdge, error) {
	if !f.Active {
		return edges, nil
	}
	var allClaims, allSources []string
	for _, e := range edges {
		if !allowedKeys[e.Source] || !allowedKeys[e.Target] {
			continue
		}
		allClaims = append(allClaims, e.EvidenceClaimIDs...)
		allSources = append(allSources, e.EvidenceSourceIDs...)
	}
	var blockedClaims, blockedSources map[string]bool
	if len(allClaims) > 0 || len(allSources) > 0 {
		err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			var e error
			blockedClaims, e = statestore.BlockedEvidenceClaimsTx(ctx, tx, string(scope.OwnerID), allClaims, f)
			if e != nil {
				return e
			}
			blockedSources, e = statestore.BlockedEvidenceSourcesTx(ctx, tx, string(scope.OwnerID), allSources, f)
			return e
		})
		if err != nil {
			return nil, err
		}
	}
	out := make([]workspace.KnowledgeGraphEdge, 0, len(edges))
	for _, e := range edges {
		if !allowedKeys[e.Source] || !allowedKeys[e.Target] {
			continue
		}
		sensitive := false
		for _, cid := range e.EvidenceClaimIDs {
			if blockedClaims[cid] {
				sensitive = true
				break
			}
		}
		if !sensitive {
			for _, sid := range e.EvidenceSourceIDs {
				if blockedSources[sid] {
					sensitive = true
					break
				}
			}
		}
		if sensitive {
			continue
		}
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

func (t teamToolsStore) ReadGraphSubgraph(ctx context.Context, scope memory.Scope, agent workspace.Agent, key string, hops, limit int) (workspace.KnowledgeSubgraph, error) {
	f, blocked, err := t.graphSensitivityContext(ctx, scope, agent)
	if err != nil {
		return workspace.KnowledgeSubgraph{}, err
	}
	rawCenter := strings.TrimPrefix(strings.TrimPrefix(key, "entity:"), "place:")
	if f.Active && blocked[rawCenter] {
		return workspace.KnowledgeSubgraph{}, memory.ErrNotFound
	}
	sub, err := t.store.ReadKnowledgeSubgraph(ctx, scope, key, hops, limit)
	if err != nil || !f.Active {
		return sub, err
	}
	allowedKeys := make(map[string]bool, len(sub.Nodes))
	keptNodes := make([]workspace.KnowledgeGraphNode, 0, len(sub.Nodes))
	for _, n := range sub.Nodes {
		if blocked[n.EntityID] {
			continue
		}
		keptNodes = append(keptNodes, n)
		allowedKeys[n.Key] = true
	}
	keptEdges, err := t.filterGraphEdgesForAgent(ctx, scope, sub.Edges, allowedKeys, f)
	if err != nil {
		return workspace.KnowledgeSubgraph{}, err
	}
	sub.Nodes = keptNodes
	sub.Edges = keptEdges
	return sub, nil
}

func (t teamToolsStore) ReadGraphPath(ctx context.Context, scope memory.Scope, agent workspace.Agent, fromKey, toKey string) (workspace.KnowledgePathResult, error) {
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
	if err != nil || !f.Active {
		return res, err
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
	keptEdges, err := t.filterGraphEdgesForAgent(ctx, scope, res.Edges, allowedKeys, f)
	if err != nil {
		return workspace.KnowledgePathResult{}, err
	}
	if len(keptEdges) != len(res.Edges) {
		res.Found = false
		res.Hops = 0
		res.Nodes = []workspace.KnowledgeGraphNode{}
		res.Edges = []workspace.KnowledgeGraphEdge{}
		return res, nil
	}
	return res, nil
}

func (t teamToolsStore) ListGraphInsights(ctx context.Context, scope memory.Scope, agent workspace.Agent, state string) ([]graphintel.Insight, error) {
	f, blocked, err := t.graphSensitivityContext(ctx, scope, agent)
	if err != nil {
		return nil, err
	}
	list, err := t.store.ListInsights(ctx, scope, state)
	if err != nil || !f.Active {
		return list, err
	}
	var allClaims, allSources []string
	for _, ins := range list {
		for _, ev := range ins.Evidence {
			if ev.ClaimID != "" {
				allClaims = append(allClaims, ev.ClaimID)
			}
			if ev.SourceID != "" {
				allSources = append(allSources, ev.SourceID)
			}
		}
	}
	var blockedClaims, blockedSources map[string]bool
	if len(allClaims) > 0 || len(allSources) > 0 {
		if err := pgx.BeginTxFunc(ctx, t.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			var e error
			blockedClaims, e = statestore.BlockedEvidenceClaimsTx(ctx, tx, string(scope.OwnerID), allClaims, f)
			if e != nil {
				return e
			}
			blockedSources, e = statestore.BlockedEvidenceSourcesTx(ctx, tx, string(scope.OwnerID), allSources, f)
			return e
		}); err != nil {
			return nil, err
		}
	}
	out := make([]graphintel.Insight, 0, len(list))
	for _, ins := range list {
		if (ins.EntityID != "" && blocked[ins.EntityID]) || (ins.SecondaryEntityID != "" && blocked[ins.SecondaryEntityID]) {
			continue
		}
		hitSensitive := false
		for _, ev := range ins.Evidence {
			if f.ConnectorBlocked(ev.Connector) || blockedClaims[ev.ClaimID] || blockedSources[ev.SourceID] {
				hitSensitive = true
				break
			}
		}
		if hitSensitive {
			continue
		}
		out = append(out, ins)
	}
	return out, nil
}
