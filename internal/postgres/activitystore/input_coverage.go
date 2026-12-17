package activitystore

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
)

const inputCoverageSQL = `WITH active_sources AS (
 SELECT
   s.id,
   s.connector,
   r.version,
   rv.recorded_at,
   sv.title,
   (sv.blob_key IS NOT NULL AND sv.blob_key <> '') AS has_attachment,
   sv.attachment_redacted
 FROM sources s
 JOIN owner_memory_records r ON (r.owner_id, r.id) = (s.owner_id, s.id) AND r.state = 'active'
 JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version) AND rv.state = 'active'
 JOIN source_versions sv ON (sv.owner_id, sv.source_id, sv.version) = (r.owner_id, r.id, r.version)
 WHERE s.owner_id = $1
), connector_rows AS (
 SELECT
   connector,
   count(*) AS total,
   count(*) FILTER (WHERE has_attachment) AS attachments,
   count(*) FILTER (WHERE attachment_redacted) AS redacted,
   max(recorded_at) AS latest_at
 FROM active_sources
 GROUP BY connector
 ORDER BY total DESC, connector
), source_jobs AS (
 SELECT
   count(*) FILTER (WHERE state IN ('queued', 'leased')) AS queued,
   count(*) FILTER (WHERE state IN ('failed', 'blocked')) AS failed
 FROM memory_jobs
 WHERE owner_id = $1 AND stage LIKE 'source.%'
), batch_rows AS (
 SELECT id::text, name, state, total, stored, left_out, error_code, updated_at
 FROM import_batches
 WHERE owner_id = $1
 ORDER BY updated_at DESC
 LIMIT 20
), gap_rows AS (
 SELECT job_id, source_id, version, title, connector, reason, error_code, at FROM (
   SELECT
     '' AS job_id,
     a.id::text AS source_id,
     a.version,
     a.title,
     a.connector,
     'attachment_redacted' AS reason,
     '' AS error_code,
     a.recorded_at AS at
   FROM active_sources a
   WHERE a.attachment_redacted
   UNION ALL
   SELECT
     j.id::text AS job_id,
     j.record_id::text AS source_id,
     j.record_version AS version,
     coalesce(a.title, '') AS title,
     coalesce(a.connector, '') AS connector,
     CASE WHEN j.state = 'blocked' THEN 'job_blocked' ELSE 'job_failed' END AS reason,
     j.error_code,
     j.updated_at AS at
   FROM memory_jobs j
   LEFT JOIN active_sources a ON a.id = j.record_id
   WHERE j.owner_id = $1
     AND j.stage LIKE 'source.%'
     AND j.state IN ('failed', 'blocked')
 ) g
 ORDER BY at DESC
 LIMIT 40
)
SELECT jsonb_build_object(
 'sourcesTotal', (SELECT count(*) FROM active_sources),
 'attachmentsTotal', (SELECT count(*) FROM active_sources WHERE has_attachment),
 'redactedAttachments', (SELECT count(*) FROM active_sources WHERE attachment_redacted),
 'sourceJobsQueued', (SELECT queued FROM source_jobs),
 'sourceJobsFailed', (SELECT failed FROM source_jobs),
 'connectors', coalesce((SELECT jsonb_agg(jsonb_build_object(
   'connector', connector,
   'total', total,
   'attachments', attachments,
   'redacted', redacted,
   'latestAt', latest_at
 )) FROM connector_rows), '[]'::jsonb),
 'importBatches', coalesce((SELECT jsonb_agg(jsonb_build_object(
   'id', id,
   'name', name,
   'state', state,
   'total', total,
   'stored', stored,
   'leftOut', left_out,
   'errorCode', error_code,
   'updatedAt', updated_at
 )) FROM batch_rows), '[]'::jsonb),
 'gaps', coalesce((SELECT jsonb_agg(jsonb_strip_nulls(jsonb_build_object(
   'jobId', nullif(job_id, ''),
   'sourceId', source_id,
   'version', version,
   'title', title,
   'connector', connector,
   'reason', reason,
   'errorCode', error_code,
   'at', at
 ))) FROM gap_rows), '[]'::jsonb)
)`

// InputCoverage summarizes active source counts by connector, import batch
// completeness, source pipeline queue state, and concrete coverage gaps.
func (s *Activity) InputCoverage(ctx context.Context, scope memory.Scope) (json.RawMessage, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return nil, err
	}
	var out json.RawMessage
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, inputCoverageSQL, string(scope.OwnerID)).Scan(&out)
	})
	return out, err
}
