package selfstore

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/claimstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace/dream"
	sm "github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

var _ dream.Store = (*Self)(nil)

func (s *Self) ScheduleDreamReviews(ctx context.Context, now time.Time) (int, error) {
	// Check the local date before taking an owner lock on each scheduler tick.
	type candidate struct {
		ID       memory.ID
		Timezone string
		Hour     int
		Last     string
	}
	return schedule(ctx, s, `SELECT w.owner_id::text,coalesce(w.settings->>'timezone','UTC'),coalesce(dream_hour,3),
 coalesce((SELECT max(review_date)::text FROM dream_reviews d WHERE d.owner_id=w.owner_id),'')
 FROM workspace_owners w LEFT JOIN owner_self_settings USING(owner_id)
 WHERE coalesce(dream_enabled,true)`, pgx.RowToStructByPos[candidate], func(o candidate) (int, error) {
		if _, due, _ := dream.ScheduleDecision(now, o.Timezone, o.Hour, o.Last, string(o.ID)); !due {
			return 0, nil
		}
		return s.queueDream(ctx, workerScope(o.ID), now, false)
	})
}

func (s *Self) EnqueueManualDreamReview(ctx context.Context, scope memory.Scope) (int, error) {
	return s.queueDream(ctx, scope, s.BusinessNow(), true)
}

func (s *Self) queueDream(ctx context.Context, scope memory.Scope, now time.Time, manual bool) (int, error) {
	n := 0
	err := s.write(ctx, scope, func(tx pgx.Tx) error {
		owner := scope.OwnerID
		cfg, loc, err := configTx(ctx, tx, owner)
		if err != nil || !cfg.DreamEnabled && !manual {
			return err
		}
		var last string
		if err = tx.QueryRow(ctx, "SELECT coalesce(max(review_date)::text,'') FROM dream_reviews WHERE owner_id=$1", owner).Scan(&last); err != nil {
			return err
		}
		date, due, _ := dream.ScheduleDecision(now, loc.String(), cfg.DreamHour, last, string(owner))
		if date == last {
			if !manual {
				return nil
			}
			var retryable bool
			if err = tx.QueryRow(ctx, `SELECT EXISTS(
				SELECT 1 FROM dream_reviews d
				WHERE d.owner_id=$1 AND d.review_date=$2
				  AND (
				    d.status IN ('skipped','failed')
				    OR (d.status='running' AND NOT EXISTS(
				      SELECT 1 FROM memory_jobs j
				      WHERE j.owner_id=d.owner_id AND j.stage=$3 AND j.state IN ('queued','leased')
				    ))
				  )
			)`, owner, date, dream.Stage+":"+date).Scan(&retryable); err != nil || !retryable {
				return err
			}
		} else if !manual && !due {
			return nil
		}
		var alreadyQueued bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM memory_jobs WHERE owner_id=$1 AND stage=$2 AND state IN ('queued','leased'))", owner, dream.Stage+":"+date).Scan(&alreadyQueued); err != nil || alreadyQueued {
			return err
		}
		n, err = queueTx(ctx, tx, owner, memory.NewID(), dream.Stage, date)
		return err
	})
	return n, err
}

const dreamTurns = `SELECT json_build_object('question',left(t.question,1200),'answer',left(t.answer,1500))
 FROM desk_turns t WHERE t.owner_id=$1 AND t.created_at >= $2 AND t.created_at < $3
 AND (btrim(t.question)<>'' OR btrim(t.answer)<>'')
 AND NOT EXISTS(SELECT 1 FROM desk_smoke_requests sr WHERE sr.owner_id=t.owner_id AND sr.request_id=t.id)
 ORDER BY t.created_at DESC,t.id DESC LIMIT 60`

const dreamXSignals = `SELECT json_build_object(
 'stream',coalesce(c.branch,'x'),
 'author',coalesce(c.role,''),
 'title',left(coalesce(v.title,''),160),
 'text',left(v.body,520)
)
 FROM owner_sources s
 JOIN source_versions v ON (v.owner_id,v.source_id,v.version)=(s.owner_id,s.id,s.version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(s.owner_id,s.id,s.version)
 LEFT JOIN source_contexts c ON (c.owner_id,c.source_id,c.source_version)=(s.owner_id,s.id,s.version)
 WHERE s.owner_id=$1 AND s.connector='x' AND s.state='active' AND rv.state='active'
   AND rv.recorded_at >= $2 AND rv.recorded_at < $3
 ORDER BY coalesce(rv.expressed_at, rv.recorded_at) DESC, s.id DESC LIMIT 12`

const dreamMailHighlights = `SELECT json_build_object(
 'from',left(coalesce(c.role,''),160),
 'subject',left(coalesce(v.title,''),200),
 'snippet',left(v.body,520)
)
 FROM owner_sources s
 JOIN source_versions v ON (v.owner_id,v.source_id,v.version)=(s.owner_id,s.id,s.version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(s.owner_id,s.id,s.version)
 LEFT JOIN source_contexts c ON (c.owner_id,c.source_id,c.source_version)=(s.owner_id,s.id,s.version)
 WHERE s.owner_id=$1 AND s.connector IN ('gmail','google_gmail','email') AND s.state='active' AND rv.state='active'
   AND rv.recorded_at >= $2 AND rv.recorded_at < $3
   AND lower(coalesce(c.role,'')) NOT LIKE '%no-reply%'
   AND lower(coalesce(c.role,'')) NOT LIKE '%noreply%'
   AND lower(coalesce(c.role,'')) NOT LIKE '%newsletter%'
 ORDER BY coalesce(rv.expressed_at, rv.recorded_at) DESC, s.id DESC LIMIT 10`

const dreamEdits = `WITH pairs AS (
 SELECT u.created_at, a.snapshot::text draft,u.snapshot::text revision
 FROM object_versions u JOIN object_versions a
 ON (a.owner_id,a.object_kind,a.object_id,a.version)=(u.owner_id,u.object_kind,u.object_id,coalesce(u.parent_version,u.version-1))
 WHERE u.owner_id=$1 AND u.actor='user' AND a.actor IN ('secretary','deputy','ai')
 AND u.created_at >= $2 AND u.created_at < $3 AND u.object_kind<>'self_state'
 AND coalesce(a.snapshot->>'memoryOrigin','owner')='owner'
 UNION ALL
 SELECT u.written_at, a.document->>'body',u.document->>'body'
 FROM document_versions u JOIN document_versions a
 ON (a.owner_id,a.document_id,a.version)=(u.owner_id,u.document_id,coalesce(u.based_on,u.version-1))
 WHERE u.owner_id=$1 AND u.author='user' AND a.author IN ('secretary','deputy')
 AND u.written_at >= $2 AND u.written_at < $3)
 SELECT json_build_object('draft',left(draft,900),'revision',left(revision,900))
 FROM pairs WHERE draft<>revision ORDER BY created_at DESC LIMIT 12`

const dreamHints = `SELECT coalesce(jsonb_object_agg(name,id),'{}') FROM (
 SELECT e.name,r.id FROM owner_memory_records r JOIN entity_versions e
 ON (e.owner_id,e.entity_id,e.version)=(r.owner_id,r.id,r.version)
 WHERE r.owner_id=$1 AND r.state='active' AND e.entity_type<>'self'
 AND NOT EXISTS(SELECT 1 FROM entity_merges m WHERE m.owner_id=r.owner_id AND m.merged_id=r.id AND m.undone_at IS NULL)
 ORDER BY r.updated_at DESC,r.id LIMIT 100) hints`

func (s *Self) DreamInput(ctx context.Context, j worker.Job) (dream.Input, error) {
	var in dream.Input
	in.Date = strings.TrimPrefix(j.Stage, dream.Stage+":")
	if _, err := time.Parse(time.DateOnly, in.Date); err != nil {
		return in, memory.ErrInvalid
	}
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, j); err != nil {
			return err
		}
		owner := j.OwnerID
		var end time.Time
		err := tx.QueryRow(ctx, `INSERT INTO dream_reviews(owner_id,review_date,status,started_at)
 VALUES($1,$2,'running',$3) ON CONFLICT(owner_id,review_date) DO UPDATE SET status='running',started_at=EXCLUDED.started_at,error_code=''
 WHERE dream_reviews.status IN ('running','skipped','failed') RETURNING started_at`, owner, in.Date, s.BusinessNow()).Scan(&end)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		_, loc, err := configTx(ctx, tx, owner)
		if err != nil {
			return err
		}
		var start time.Time
		if err = tx.QueryRow(ctx, `SELECT coalesce(max(started_at),$3::timestamptz) FROM dream_reviews
 WHERE owner_id=$1 AND review_date<$2 AND status IN ('done','skipped')`, owner, in.Date, end.In(loc).AddDate(0, 0, -1)).Scan(&start); err != nil {
			return err
		}
		in.Turns, err = kernel.QueryDocuments[dream.Turn](ctx, tx, dreamTurns, owner, start, end)
		if err != nil {
			return err
		}
		in.Edits, err = kernel.QueryDocuments[dream.Edit](ctx, tx, dreamEdits, owner, start, end)
		if err != nil {
			return err
		}
		in.XSignals, err = kernel.QueryDocuments[dream.XSignal](ctx, tx, dreamXSignals, owner, start, end)
		if err != nil {
			return err
		}
		in.MailHighlights, err = kernel.QueryDocuments[dream.MailSignal](ctx, tx, dreamMailHighlights, owner, start, end)
		if err != nil || len(in.Turns)+len(in.Edits)+len(in.XSignals)+len(in.MailHighlights) == 0 {
			return err
		}
		in.Card, err = readCard(ctx, tx, owner)
		if err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, "SELECT coalesce((SELECT body FROM handovers WHERE owner_id=$1),'')", owner).Scan(&in.Handover); err != nil {
			return err
		}
		return tx.QueryRow(ctx, dreamHints, owner).Scan(&in.Entities)
	})
	return in, err
}

func (s *Self) FinishDream(ctx context.Context, j worker.Job, r dream.Review) error {
	return s.finish(ctx, j, func(ctx context.Context, tx pgx.Tx) error {
		owner := j.OwnerID
		var running bool
		if err := tx.QueryRow(ctx, "SELECT status='running' FROM dream_reviews WHERE owner_id=$1 AND review_date=$2 FOR UPDATE", owner, r.Date).Scan(&running); err != nil || !running {
			return err
		}
		var summary any
		if r.Summary != "" {
			id := memory.NewID()
			if err := claimstore.CreateRecordWithOrigin(ctx, tx, owner, id, memory.SummaryKind, "ai", sm.OriginOwner); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO derived_views(owner_id,id,version,purpose,body) VALUES($1,$2,1,'summary',$3)", owner, id, r.Summary); err != nil {
				return err
			}
			summary = id
		}
		for _, q := range r.Questions {
			if _, err := tx.Exec(ctx, `INSERT INTO dream_clarifications(owner_id,id,review_date,topic,earlier_fact,today_statement,question,state)
 VALUES($1,$2,$3,$4,$5,$6,$7,'open')`, owner, memory.NewID(), r.Date, q.Topic, q.EarlierFact, q.TodayStatement, q.Question); err != nil {
				return err
			}
		}
		ids := []memory.ID{}
		for _, note := range r.Diary {
			if err := createSelfMemoryTx(ctx, tx, owner, &note); err != nil {
				return err
			}
			ids = append(ids, note.ID)
		}
		if r.Status == "done" {
			prior, err := readCard(ctx, tx, owner)
			if err != nil {
				return err
			}
			// Preserve an owner edit or reset that arrived during generation.
			if prior.UpdatedAt == nil && r.PreviousUpdate == nil || prior.UpdatedAt != nil && r.PreviousUpdate != nil && prior.UpdatedAt.Equal(*r.PreviousUpdate) {
				_, loc, err := configTx(ctx, tx, owner)
				if err != nil {
					return err
				}
				card := r.FrozenCard(prior, s.BusinessNow(), loc)
				if err = kernel.SetVersionMetaTx(ctx, tx, "ai", dream.Purpose, "", "", ""); err != nil {
					return err
				}
				if err = saveCard(ctx, tx, owner, &card); err != nil {
					return err
				}
			}
		}
		_, err := tx.Exec(ctx, `UPDATE dream_reviews SET status=$3,input_hash=$4,owner_summary_ref=$5,self_claim_ids=$6,
 contradiction_count=$7,completed_at=clock_timestamp(),error_code=$8 WHERE owner_id=$1 AND review_date=$2`, owner, r.Date, r.Status, r.Hash, summary, kernel.JSON(ids), len(r.Questions), r.ErrorCode)
		return err
	})
}

func (s *Self) ListDreamStatus(ctx context.Context, scope memory.Scope) (dream.Status, error) {
	out := dream.Status{Clarifications: []dream.Clarification{}}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	err := s.Pool.QueryRow(ctx, `SELECT d.review_date::text,
 CASE
   WHEN d.status='running' AND j.state IN ('failed','blocked') THEN j.state
   WHEN d.status='running' AND j.state IS NULL THEN 'failed'
   ELSE d.status
 END,
 CASE
   WHEN d.status='running' AND d.error_code='' AND j.state IN ('failed','blocked') THEN coalesce(nullif(j.error_code,''), j.state)
   WHEN d.status='running' AND d.error_code='' AND j.state IS NULL THEN 'job_missing'
   ELSE d.error_code
 END,
 coalesce(v.body,''),
 coalesce(jsonb_array_length(d.self_claim_ids),0),d.contradiction_count
 FROM dream_reviews d
 LEFT JOIN derived_views v ON (v.owner_id,v.id,v.version)=(d.owner_id,d.owner_summary_ref,1)
 LEFT JOIN LATERAL (
   SELECT state, error_code FROM memory_jobs j
   WHERE j.owner_id=d.owner_id AND j.stage=('dream.review:' || d.review_date::text)
   ORDER BY CASE WHEN j.state IN ('queued','leased') THEN 0 ELSE 1 END, j.updated_at DESC
   LIMIT 1
 ) j ON TRUE
 WHERE d.owner_id=$1 ORDER BY d.review_date DESC LIMIT 1`, scope.OwnerID).Scan(&out.ReviewDate, &out.Status, &out.ErrorCode, &out.DailySummary, &out.DiaryCount, &out.ContradictionCount)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT id::text,review_date::text,topic,earlier_fact,today_statement,question,state
 FROM dream_clarifications WHERE owner_id=$1 AND state='open' ORDER BY created_at DESC`, scope.OwnerID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var c dream.Clarification
		if err = rows.Scan(&c.ID, &c.ReviewDate, &c.Topic, &c.EarlierFact, &c.TodayStatement, &c.Question, &c.State); err != nil {
			return out, err
		}
		out.Clarifications = append(out.Clarifications, c)
	}
	return out, rows.Err()
}

func (s *Self) ResolveDreamClarification(ctx context.Context, scope memory.Scope, id memory.ID, state string) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	if !id.Valid() || !kernel.OneOf(state, "resolved", "dismissed") {
		return memory.ErrInvalid
	}
	tag, err := s.Pool.Exec(ctx, "UPDATE dream_clarifications SET state=$3,resolved_at=clock_timestamp() WHERE owner_id=$1 AND id=$2 AND state='open'", scope.OwnerID, id, state)
	if err == nil && tag.RowsAffected() == 0 {
		return memory.ErrNotFound
	}
	return err
}
