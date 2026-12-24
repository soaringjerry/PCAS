package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace/butler"
)

func (s *Store) ButlerOwners(ctx context.Context) ([]memory.ID, error) {
	rows, err := s.Pool.Query(ctx, "SELECT owner_id::text FROM workspace_owners ORDER BY owner_id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[memory.ID])
}

// Retain enough rows per raw header for the domain to merge display-name
// and case variants without losing any of the latest outcomes per address.
func (s *Store) ButlerSenderOutcomes(ctx context.Context, owner memory.ID, limit int) ([]butler.SenderOutcome, error) {
	rows, err := s.Pool.Query(ctx, `SELECT from_header,state FROM (
 SELECT from_header,state,created_at,id,
 row_number() OVER (PARTITION BY from_header ORDER BY created_at DESC,id DESC) AS position
 FROM butler_actions WHERE owner_id=$1 AND from_header<>''
) history WHERE position <= $2 ORDER BY created_at,id`, string(owner), limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[butler.SenderOutcome])
}

// Select the last imported message before filtering by record ID so that
// a later reply can invalidate a queued candidate.
const butlerInputs = `WITH mail AS (
 SELECT DISTINCT ON (coalesce(nullif(sc.conversation_key,''),s.id::text),sc.branch)
 s.id,sv.version,sv.title,sv.body,sc.branch,sc.conversation_key,sc.mail_headers
 FROM owner_sources s JOIN owner_memory_records r ON (r.owner_id,r.id)=(s.owner_id,s.id)
 JOIN source_versions sv ON (sv.owner_id,sv.source_id,sv.version)=(r.owner_id,r.id,r.version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN source_contexts sc ON (sc.owner_id,sc.source_id,sc.source_version)=(r.owner_id,r.id,r.version)
 WHERE s.owner_id=$1 AND (s.connector IN ('gmail','google_gmail','email','email-import') OR sc.role='email')
 AND r.state='active' AND rv.state='active' AND NOT sv.attachment_redacted
 AND coalesce(rv.expressed_at,rv.recorded_at) BETWEEN $2 AND $3
 ORDER BY coalesce(nullif(sc.conversation_key,''),s.id::text),sc.branch,coalesce(rv.expressed_at,rv.recorded_at) DESC,rv.recorded_at DESC,s.id
), due AS (
 SELECT d.claim_id,d.claim_version,d.id,d.title,d.at,coalesce(nullif(d.original_text,''),c.value #>> '{}','') AS body,
 e.source_id,e.source_version
 FROM deadlines d JOIN owner_memory_records r ON (r.owner_id,r.id,r.version)=(d.owner_id,d.claim_id,d.claim_version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 JOIN owner_claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id)
 JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN LATERAL (
 SELECT ev.source_id,ev.source_version FROM evidence ev JOIN owner_memory_records src
 ON (src.owner_id,src.id,src.version)=(ev.owner_id,ev.source_id,ev.source_version)
 WHERE (ev.owner_id,ev.target_id,ev.target_version)=(r.owner_id,r.id,r.version)
 AND ev.stance='supports' AND src.state='active' ORDER BY ev.id LIMIT 1
 ) e ON true
 WHERE d.owner_id=$1 AND d.at BETWEEN $3 AND $4 AND r.state='active' AND rv.state='active' AND cl.retired=''
 AND NOT(coalesce(c.scope->>'deadline_completed','false')='true' AND coalesce(c.scope->>'deadline_completed_version','')=c.version::text)
 AND (NOT owner_has_vault_records(r.owner_id) OR NOT EXISTS(SELECT 1 FROM owner_vault_refs v WHERE v.owner_id=r.owner_id AND v.id IN (r.id,e.source_id)))
 AND claim_source_is_current(r.owner_id,r.id,r.version,now())
)
SELECT claim_id::text,claim_version,'claim',coalesce(source_id::text,''),coalesce(source_version,0),
 id::text,title,body,'','','{}'::jsonb,at FROM due d
 WHERE ($5::uuid IS NULL OR claim_id=$5) AND NOT EXISTS(
 SELECT 1 FROM butler_actions b WHERE b.owner_id=$1 AND ((b.deadline_id=d.id AND b.expires_or_due_at=d.at) OR b.source_id=d.source_id))
UNION ALL
SELECT id::text,version,'source',id::text,version,'',title,body,coalesce(branch,''),coalesce(conversation_key,''),
 coalesce(nullif(mail_headers,'null'::jsonb),'{}'::jsonb),NULL FROM mail m
 WHERE ($5::uuid IS NULL OR id=$5) AND (NOT owner_has_vault_records($1::uuid) OR NOT EXISTS(SELECT 1 FROM owner_vault_refs v WHERE v.owner_id=$1 AND v.id=m.id)) AND NOT EXISTS(
 SELECT 1 FROM butler_actions b WHERE b.owner_id=$1 AND b.source_id=m.id)
ORDER BY 12 ASC NULLS LAST,1`

func (s *Store) ButlerInputs(ctx context.Context, owner memory.ID, start, now, end time.Time, id memory.ID) ([]butler.Candidate, error) {
	rows, err := s.Pool.Query(ctx, butlerInputs, string(owner), start, now, end, kernel.NullString(string(id)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []butler.Candidate
	for rows.Next() {
		var c butler.Candidate
		if err = rows.Scan(&c.Ref.ID, &c.Ref.Version, &c.Ref.Kind, &c.SourceID, &c.SourceVersion, &c.DeadlineID, &c.Subject, &c.Text, &c.Account, &c.Conversation, &c.Headers, &c.Due); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) QueueButler(ctx context.Context, owner memory.ID, inputs []butler.Candidate) (int, error) {
	if len(inputs) == 0 {
		return 0, nil
	}
	ids, records, stages := []string{}, []string{}, []string{}
	versions := []int32{}
	for _, c := range inputs {
		ids = append(ids, string(memory.NewID()))
		records = append(records, string(c.Ref.ID))
		versions = append(versions, int32(c.Ref.Version))
		stages = append(stages, c.StageName())
	}
	tag, err := s.Pool.Exec(ctx, `INSERT INTO memory_jobs(id,owner_id,record_id,record_version,stage,priority)
 SELECT j.id,$1,j.record_id,j.version,j.stage,$6 FROM unnest($2::uuid[],$3::uuid[],$4::int[],$5::text[]) j(id,record_id,version,stage)
 ON CONFLICT DO NOTHING`, string(owner), ids, records, versions, stages, kernel.HandoverPriority+1)
	return int(tag.RowsAffected()), err
}

func (s *Store) FinishButler(ctx context.Context, j worker.Job, a *butler.Action) error {
	return kernel.BackgroundResultTx(ctx, s.Pool, j.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, j); err != nil {
			return err
		}
		if a != nil {
			_, err := tx.Exec(ctx, `INSERT INTO butler_actions(owner_id,id,kind,state,callback_token,dedup_key,source_id,source_version,deadline_id,
 account_email,from_header,recipient,subject,thread_id,in_reply_to_message_id,references_header,draft_body,rationale,expires_or_due_at,claim_id)
 SELECT $1,$2,$3,$4,$5,$6,$7,nullif($8::integer,0),$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,CASE WHEN $9::uuid IS NOT NULL THEN $20::uuid END
 WHERE EXISTS(SELECT 1 FROM owner_memory_records WHERE owner_id=$1 AND id=$20 AND version=$21 AND state='active')
 AND ($7::uuid IS NULL OR EXISTS(SELECT 1 FROM owner_memory_records WHERE owner_id=$1 AND id=$7 AND version=$8 AND state='active'))
 AND ($9::uuid IS NULL OR EXISTS(SELECT 1 FROM deadlines WHERE owner_id=$1 AND id=$9 AND at=$19 AND claim_id=$20 AND claim_version=$21))
 ON CONFLICT DO NOTHING`, string(j.OwnerID), a.ID, a.Kind, a.State, a.Token, a.DedupKey, kernel.NullString(a.SourceID), a.SourceVersion, kernel.NullString(a.DeadlineID),
				a.AccountEmail, a.From, a.Recipient, a.Subject, a.ThreadID, a.InReplyTo, a.References, a.Body, a.Rationale, a.Due, string(j.Record.ID), j.Record.Version)
			if err != nil {
				return err
			}
		}
		return kernel.Acknowledge(ctx, tx, j)
	})
}
