package memorystore

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/activity"
)

// The library lists where material came from, not every record: everything
// said to the secretary is one entry, each import is one entry, each synced
// email/connector channel is one entry, and a standalone document stands on
// its own. Records the system writes about its own actions stay out.
func SourceGroupsTx(ctx context.Context, tx pgx.Tx, scope memory.Scope) ([]workspace.Source, error) {
	if _, err := tx.Exec(ctx, "SET LOCAL jit = off"); err != nil {
		return nil, err
	}
	// An import is counted from its archive's listing, in one pass; only the
	// material outside archives, which stays small, is read row by row.
	rows, err := tx.Query(ctx, `WITH bad AS MATERIALIZED (SELECT DISTINCT record_id FROM memory_jobs WHERE owner_id=$1 AND state IN ('failed','blocked')),
 pending AS (SELECT DISTINCT record_id FROM memory_jobs WHERE owner_id=$1 AND state IN ('queued','leased')),
 member AS (SELECT DISTINCT source_id FROM archive_entries WHERE owner_id=$1),
 root AS (SELECT DISTINCT archive_id FROM archive_entries WHERE owner_id=$1),
 imports AS (
  SELECT 'import:'||ae.archive_id::text AS key,'import' AS connector,count(*) AS items,max(r.updated_at) AS at,'' AS title,
   bool_or(b.record_id IS NOT NULL) AS blocked,false AS pending,ae.archive_id
  FROM archive_entries ae
  JOIN owner_memory_records r ON (r.owner_id,r.id)=(ae.owner_id,ae.source_id)
  LEFT JOIN bad b ON b.record_id=ae.source_id
  WHERE ae.owner_id=$1 AND r.state='active' AND r.version=ae.source_version GROUP BY ae.archive_id),
 rest AS (
  SELECT CASE
    WHEN s.connector IN ('desk','desk-incomplete') THEN 'said'
    WHEN s.connector IN ('memory-input','telegram','capture','gmail','email-import') THEN s.connector
    WHEN s.connector LIKE 'connection:%' THEN s.connector
    ELSE s.id::text END AS key,
   s.connector,s.id,r.updated_at,v.title
  FROM sources s
  JOIN owner_memory_records r ON (r.owner_id,r.id)=(s.owner_id,s.id)
  JOIN source_versions v ON (v.owner_id,v.source_id,v.version)=(r.owner_id,r.id,r.version)
  LEFT JOIN member m ON m.source_id=s.id
  LEFT JOIN root rt ON rt.archive_id=s.id
  WHERE s.owner_id=$1 AND r.state='active' AND s.connector NOT IN ('actions','corrections','gmail-attachment')
   AND m.source_id IS NULL AND rt.archive_id IS NULL),
 others AS (
  SELECT k.key,min(k.connector) AS connector,count(*) AS items,max(k.updated_at) AS at,min(k.title) AS title,
   bool_or(b.record_id IS NOT NULL) AS blocked,
   bool_or(p.record_id IS NOT NULL) AS pending,NULL::uuid AS archive_id
  FROM rest k
  LEFT JOIN bad b ON b.record_id=k.id
  LEFT JOIN pending p ON p.record_id=k.id
  GROUP BY k.key)
SELECT g.key,g.connector,g.items,g.at,g.title,g.blocked,g.pending,
 CASE
  WHEN g.archive_id IS NOT NULL THEN coalesce((SELECT v.title FROM owner_memory_records r JOIN source_versions v ON (v.owner_id,v.source_id,v.version)=(r.owner_id,r.id,r.version) WHERE r.owner_id=$1 AND r.id=g.archive_id),'')
  WHEN g.key LIKE 'connection:%' THEN coalesce((SELECT c.name FROM connector_configs c WHERE c.owner_id=$1 AND 'connection:'||c.id::text=g.key),'')
  ELSE ''
 END
FROM (SELECT * FROM imports UNION ALL SELECT * FROM others) g ORDER BY g.at DESC,g.key`, string(scope.OwnerID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []workspace.Source{}
	for rows.Next() {
		var id, connector, title, archive string
		var items int
		var at time.Time
		var blocked, pending bool
		if err := rows.Scan(&id, &connector, &items, &at, &title, &blocked, &pending, &archive); err != nil {
			return nil, err
		}
		out = append(out, activity.SourceGroup(id, title, archive, items, at, blocked, pending))
	}
	return out, rows.Err()
}

// SourceGroupItems pages through one library entry, newest first. Each item
// is one stored original; the page opens it by ID like any other original.
// find keeps only the originals whose words or title contain it.
func (s *Memory) SourceGroupItems(ctx context.Context, scope memory.Scope, key, find, cursor string, limit int) (workspace.SourceItems, error) {
	out := workspace.SourceItems{Items: []workspace.SourceItem{}}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if limit < 1 || limit > 100 {
		limit = 50
	}
	archive, grouped := strings.CutPrefix(key, "import:")
	connID, isConn := strings.CutPrefix(key, "connection:")
	validKey := (grouped && memory.ID(archive).Valid()) ||
		(isConn && memory.ID(connID).Valid()) ||
		(!grouped && !isConn && kernel.OneOf(key, "said", "memory-input", "telegram", "capture", "gmail", "email-import"))
	if !validKey {
		return out, memory.ErrInvalid
	}
	find = strings.TrimSpace(find)
	if len(find) > 200 {
		return out, memory.ErrInvalid
	}
	pattern := ""
	if find != "" {
		pattern = "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(find) + "%"
	}
	before, beforeID := time.Now().UTC().Add(24*time.Hour), "ffffffff-ffff-ffff-ffff-ffffffffffff"
	if cursor != "" {
		at, id, ok := strings.Cut(cursor, "|")
		parsed, err := time.Parse(time.RFC3339Nano, at)
		if !ok || err != nil || !memory.ID(id).Valid() {
			return out, memory.ErrInvalid
		}
		before, beforeID = parsed, id
	}
	// The originals of one entry are found from where that entry lives: an
	// archive's listing, or the connectors that are grouped.
	from := `sources s JOIN owner_memory_records r ON (r.owner_id,r.id)=(s.owner_id,s.id)
 WHERE s.owner_id=$1 AND r.state='active' AND s.connector=ANY($2::text[])
  AND NOT EXISTS(SELECT 1 FROM archive_entries ae WHERE ae.owner_id=s.owner_id AND ae.source_id=s.id)`
	var member any = []string{key}
	if key == "said" {
		member = []string{"desk", "desk-incomplete"}
	}
	if grouped {
		from = `archive_entries ae JOIN owner_memory_records r ON (r.owner_id,r.id)=(ae.owner_id,ae.source_id)
 WHERE ae.owner_id=$1 AND ae.archive_id=$2::uuid AND r.state='active' AND r.version=ae.source_version`
		member = archive
	}
	rows, err := s.Pool.Query(ctx, `SELECT r.id::text,v.title,left(v.body,160),coalesce(c.role,''),coalesce(rv.expressed_at,r.created_at) AS at
FROM (SELECT r.id,r.version,r.created_at FROM `+from+`) r
JOIN source_versions v ON (v.owner_id,v.source_id,v.version)=($1,r.id,r.version)
JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=($1,r.id,r.version)
LEFT JOIN source_contexts c ON (c.owner_id,c.source_id,c.source_version)=($1,r.id,r.version)
WHERE (coalesce(rv.expressed_at,r.created_at),r.id)<($3,$4::uuid)
 AND ($6='' OR v.body ILIKE $6 ESCAPE '\' OR v.title ILIKE $6 ESCAPE '\')
ORDER BY at DESC,r.id DESC LIMIT $5`, string(scope.OwnerID), member, before, beforeID, limit+1, pattern)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item workspace.SourceItem
		var at time.Time
		if err := rows.Scan(&item.ID, &item.Title, &item.Excerpt, &item.Role, &at); err != nil {
			return out, err
		}
		item.At = at.UTC().Format(time.RFC3339Nano)
		out.Items = append(out.Items, item)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > limit {
		out.Items = out.Items[:limit]
		last := out.Items[limit-1]
		out.Next = last.At + "|" + last.ID
	}
	return out, nil
}

// ListChannelSources returns rich, searchable, paginated source records synced
// from a channel (e.g. "gmail", "email-import", "connection:<uuid>") along with
// extraction status, memory counts, derived attachment counts, and health counters.
func (s *Memory) ListChannelSources(ctx context.Context, scope memory.Scope, q workspace.ChannelSourceQuery) (workspace.ChannelSourcePage, error) {
	out := workspace.ChannelSourcePage{Items: []workspace.ChannelSourceItem{}}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	connector := strings.TrimSpace(q.Connector)
	if connector == "" {
		return out, memory.ErrInvalid
	}
	status := strings.TrimSpace(q.Status)
	if status != "" && !kernel.OneOf(status, "done", "processing", "failed", "extracted") {
		return out, memory.ErrInvalid
	}
	account := strings.TrimSpace(q.Account)
	find := strings.TrimSpace(q.Q)
	if len(find) > 200 {
		return out, memory.ErrInvalid
	}
	pattern := ""
	if find != "" {
		pattern = "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(find) + "%"
	}
	limit := q.Limit
	if limit < 1 || limit > 100 {
		limit = 30
	}
	before, beforeID := time.Now().UTC().Add(24*time.Hour), "ffffffff-ffff-ffff-ffff-ffffffffffff"
	if q.Cursor != "" {
		at, id, ok := strings.Cut(q.Cursor, "|")
		parsed, err := time.Parse(time.RFC3339Nano, at)
		if !ok || err != nil || !memory.ID(id).Valid() {
			return out, memory.ErrInvalid
		}
		before, beforeID = parsed, id
	}
	owner := string(scope.OwnerID)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		// 1. Channel-wide health counters (scoped by optional account branch).
		err := tx.QueryRow(ctx, `
WITH base AS (
  SELECT s.id, r.version
  FROM sources s
  JOIN owner_memory_records r ON (r.owner_id, r.id) = (s.owner_id, s.id)
  LEFT JOIN source_contexts c ON (c.owner_id, c.source_id, c.source_version) = (s.owner_id, s.id, r.version)
  WHERE s.owner_id = $1 AND s.connector = $2 AND r.state = 'active'
    AND ($3 = '' OR coalesce(c.branch, '') = $3)
)
SELECT
  count(*),
  count(*) FILTER (WHERE EXISTS (
    SELECT 1 FROM evidence e
    JOIN owner_memory_records cr ON (cr.owner_id, cr.id) = (e.owner_id, e.target_id)
    WHERE e.owner_id = $1 AND e.source_id = base.id AND e.source_version = base.version AND cr.kind = 'claim' AND cr.state = 'active'
  )),
  count(*) FILTER (WHERE EXISTS (
    SELECT 1 FROM memory_jobs j
    WHERE j.owner_id = $1 AND j.record_id = base.id AND j.record_version = base.version AND j.state IN ('queued', 'leased')
  )),
  count(*) FILTER (WHERE EXISTS (
    SELECT 1 FROM memory_jobs j
    WHERE j.owner_id = $1 AND j.record_id = base.id AND j.record_version = base.version AND j.state IN ('failed', 'blocked')
  ) AND NOT EXISTS (
    SELECT 1 FROM memory_jobs j
    WHERE j.owner_id = $1 AND j.record_id = base.id AND j.record_version = base.version AND j.state IN ('queued', 'leased')
  ))
FROM base`, owner, connector, account).Scan(&out.Total, &out.ExtractedCount, &out.ProcessingCount, &out.FailedCount)
		if err != nil {
			return err
		}

		// 2. Paginated items with metadata, job status, memory count, and derived count.
		rows, err := tx.Query(ctx, `
WITH enriched AS (
  SELECT
    s.id,
    r.version,
    s.connector,
    s.external_id,
    v.title,
    left(v.body, 800) AS head,
    coalesce(rv.expressed_at, r.created_at) AS expressed_at,
    rv.recorded_at,
    coalesce(c.branch, '') AS account,
    coalesce(c.conversation_key, '') AS conv_key,
    coalesce(c.gaps, '[]'::jsonb) AS gaps,
    CASE
      WHEN EXISTS (SELECT 1 FROM memory_jobs j WHERE j.owner_id = $1 AND j.record_id = s.id AND j.record_version = r.version AND j.state IN ('queued', 'leased')) THEN 'processing'
      WHEN EXISTS (SELECT 1 FROM memory_jobs j WHERE j.owner_id = $1 AND j.record_id = s.id AND j.record_version = r.version AND j.state IN ('failed', 'blocked')) THEN 'failed'
      ELSE 'done'
    END AS job_state,
    coalesce((
      SELECT j.error_code FROM memory_jobs j
      WHERE j.owner_id = $1 AND j.record_id = s.id AND j.record_version = r.version AND j.state IN ('failed', 'blocked') AND j.error_code <> ''
      ORDER BY j.updated_at DESC LIMIT 1
    ), '') AS job_error,
    (
      SELECT count(DISTINCT e.target_id)::int FROM evidence e
      JOIN owner_memory_records cr ON (cr.owner_id, cr.id) = (e.owner_id, e.target_id)
      WHERE e.owner_id = $1 AND e.source_id = s.id AND e.source_version = r.version AND cr.kind = 'claim' AND cr.state = 'active'
    ) AS memory_count,
    (
      SELECT count(*)::int FROM source_versions dv
      JOIN owner_memory_records dr ON (dr.owner_id, dr.id) = (dv.owner_id, dv.source_id)
      WHERE dv.owner_id = $1 AND dv.derived_from_id = s.id AND dv.derived_from_version = r.version AND dr.state = 'active'
    ) AS derived_count
  FROM sources s
  JOIN owner_memory_records r ON (r.owner_id, r.id) = (s.owner_id, s.id)
  JOIN source_versions v ON (v.owner_id, v.source_id, v.version) = (s.owner_id, s.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (s.owner_id, s.id, r.version)
  LEFT JOIN source_contexts c ON (c.owner_id, c.source_id, c.source_version) = (s.owner_id, s.id, r.version)
  WHERE s.owner_id = $1 AND s.connector = $2 AND r.state = 'active'
    AND ($3 = '' OR coalesce(c.branch, '') = $3)
    AND ($4 = '' OR v.title ILIKE $4 ESCAPE '\' OR v.body ILIKE $4 ESCAPE '\')
    AND (coalesce(rv.expressed_at, r.created_at), s.id) < ($5, $6::uuid)
)
SELECT id::text, version, connector, external_id, title, head, expressed_at, recorded_at,
  account, conv_key, gaps, job_state, job_error, memory_count, derived_count
FROM enriched
WHERE ($7 = '' OR ($7 = 'extracted' AND memory_count > 0) OR ($7 <> 'extracted' AND job_state = $7))
ORDER BY expressed_at DESC, id DESC
LIMIT $8`, owner, connector, account, pattern, before, beforeID, status, limit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item workspace.ChannelSourceItem
			var head string
			var expressedAt, recordedAt time.Time
			var rawGaps []byte
			if err := rows.Scan(
				&item.ID, &item.Version, &item.Connector, &item.ExternalID, &item.Title, &head,
				&expressedAt, &recordedAt, &item.Account, &item.ConversationKey, &rawGaps,
				&item.JobState, &item.JobError, &item.MemoryCount, &item.DerivedCount,
			); err != nil {
				return err
			}
			item.ExpressedAt = expressedAt.UTC().Format(time.RFC3339Nano)
			item.RecordedAt = recordedAt.UTC().Format(time.RFC3339Nano)
			if len(rawGaps) > 0 {
				var gaps []string
				if json.Unmarshal(rawGaps, &gaps) == nil && len(gaps) > 0 {
					item.Gaps = gaps
				}
			}
			activity.EnrichChannelSource(&item, head)
			out.Items = append(out.Items, item)
		}
		return rows.Err()
	})
	if err != nil {
		return out, err
	}
	if len(out.Items) > limit {
		out.Items = out.Items[:limit]
		last := out.Items[limit-1]
		out.Next = last.ExpressedAt + "|" + last.ID
	}
	return out, nil
}
