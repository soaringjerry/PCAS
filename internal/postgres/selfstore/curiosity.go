package selfstore

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/budgetstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace/curiosity"
)

var _ curiosity.Store = (*Self)(nil)

func (s *Self) ScheduleCuriosity(ctx context.Context, now time.Time) (int, error) {
	return schedule(ctx, s, `SELECT w.owner_id::text
 FROM workspace_owners w LEFT JOIN owner_self_settings s USING(owner_id)
 WHERE coalesce(s.curiosity_enabled,true)`, pgx.RowTo[memory.ID], func(id memory.ID) (int, error) {
		return s.queueCuriosity(ctx, workerScope(id), "", now, false)
	})
}

func (s *Self) EnqueueManualCuriosity(ctx context.Context, scope memory.Scope, topic string) (int, error) {
	return s.queueCuriosity(ctx, scope, topic, s.BusinessNow(), true)
}

func privateTerms(ctx context.Context, tx pgx.Tx, owner memory.ID) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT DISTINCT unnest(ARRAY[e.name,coalesce(a.alias,e.name)]) FROM entity_versions e
 LEFT JOIN aliases a ON (a.owner_id,a.entity_id,a.entity_version)=(e.owner_id,e.entity_id,e.version)
 WHERE e.owner_id=$1 AND e.entity_type IN ('self','person')
 UNION SELECT settings->>'city' FROM workspace_owners WHERE owner_id=$1 AND settings->>'city'<>''`, owner)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *Self) queueCuriosity(ctx context.Context, scope memory.Scope, topic string, now time.Time, manual bool) (int, error) {
	n := 0
	err := s.write(ctx, scope, func(tx pgx.Tx) error {
		owner := scope.OwnerID
		cfg, loc, err := configTx(ctx, tx, owner)
		if err != nil {
			return err
		}
		if !cfg.CuriosityEnabled {
			if manual {
				return curiosity.ErrDisabled
			}
			return nil
		}
		if !manual {
			var activeJob bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(
				SELECT 1 FROM memory_jobs
				WHERE owner_id=$1 AND split_part(stage,':',1)=$2 AND state IN ('queued','leased')
			)`, owner, curiosity.Stage).Scan(&activeJob); err != nil || activeJob {
				return err
			}
			budget, err := budgetstore.CuriosityBudgetTx(ctx, tx, owner, now)
			if err != nil {
				return err
			}
			if budget.Check(curiosity.Estimate) != nil {
				return nil
			}
		}
		query := ""
		if strings.TrimSpace(topic) != "" {
			terms, err := privateTerms(ctx, tx, owner)
			if err != nil {
				return err
			}
			query = curiosity.SanitizeQuery(topic, terms)
			if query == "" {
				return memory.ErrInvalid
			}
		}
		id := memory.NewID()
		n, err = queueTx(ctx, tx, owner, id, curiosity.Stage, string(id))
		if err != nil || n == 0 {
			return err
		}
		// Keep the sanitized topic out of job names, logs and recorded events.
		// Migration 081 has no pending status. A queued row has not used a run.
		_, err = tx.Exec(ctx, `INSERT INTO curiosity_runs(owner_id,id,run_date,query,status,error_code)
 VALUES($1,$2,$3,$4,'skipped','queued')`, owner, id, now.In(loc).Format(time.DateOnly), query)
		return err
	})
	return n, err
}

func (s *Self) CuriosityInput(ctx context.Context, j worker.Job) (curiosity.Input, error) {
	var in curiosity.Input
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, j); err != nil {
			return err
		}
		var err error
		in.Budget, err = budgetstore.CuriosityBudgetTx(ctx, tx, j.OwnerID, s.BusinessNow())
		if err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, "SELECT query FROM curiosity_runs WHERE owner_id=$1 AND id=$2 AND error_code='queued'", j.OwnerID, j.ID).Scan(&in.Topic); err != nil {
			return err
		}
		in.PrivateTerms, err = privateTerms(ctx, tx, j.OwnerID)
		return err
	})
	return in, err
}

func (s *Self) LocalXHighlights(ctx context.Context, owner memory.ID) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `SELECT v.body FROM owner_sources s
 JOIN source_versions v ON (v.owner_id,v.source_id,v.version)=(s.owner_id,s.id,s.version)
 JOIN record_versions r ON (r.owner_id,r.record_id,r.version)=(s.owner_id,s.id,s.version)
 WHERE s.owner_id=$1 AND s.connector='x' AND s.state='active' AND r.state='active'
 AND v.body LIKE '%https://x.com/i/status/%'
 AND NOT EXISTS(
   SELECT 1 FROM curiosity_runs c, jsonb_array_elements_text(c.fetched_urls) u
   WHERE c.owner_id=s.owner_id AND c.status='done' AND u<>'' AND position(u in v.body)>0
 )
 ORDER BY r.recorded_at DESC LIMIT 5`, owner)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *Self) FinishCuriosity(ctx context.Context, j worker.Job, r curiosity.Result) error {
	return s.finish(ctx, j, func(ctx context.Context, tx pgx.Tx) error {
		owner := j.OwnerID
		_, loc, err := configTx(ctx, tx, owner)
		if err != nil {
			return err
		}
		now := s.BusinessNow()
		start, end := curiosity.Day(now, loc)
		var claim any
		urls := []string{}
		if r.Status == "done" {
			if err = curiosity.ValidateDigest(r.Digest, r.SourceURL); err != nil {
				return err
			}
			urls = append(urls, r.SourceURL)
			note := r.Note()
			if err = createSelfMemoryTx(ctx, tx, owner, &note); err != nil {
				return err
			}
			claim = note.ID
			// Serialize a possible nudge with another finishing run, including a retried job.
			if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", string(owner)+":curiosity_nudge"); err != nil {
				return err
			}
			var count int
			if err = tx.QueryRow(ctx, "SELECT count(*) FROM curiosity_nudges WHERE owner_id=$1 AND created_at >= $2 AND created_at < $3", owner, start, end).Scan(&count); err != nil {
				return err
			}
			if r.ShouldNudge(count) {
				d := r.Digest.Normalize()
				_, err = tx.Exec(ctx, `INSERT INTO curiosity_nudges(owner_id,id,claim_id,title,share_line,source_url,relevance,state,created_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,'pending',$8)`, owner, memory.NewID(), claim, d.Title, d.CasualShareLine, r.SourceURL, d.RelevanceScore, now)
				if err != nil {
					return err
				}
			}
		}
		tag, err := tx.Exec(ctx, `UPDATE curiosity_runs SET status=$3,error_code=$4,note_claim_id=$5,fetched_urls=$6,run_date=$7,
 cost=(SELECT coalesce(sum(cost),0) FROM model_usage WHERE owner_id=$1 AND job_id=$2 AND purpose='curiosity')
 WHERE owner_id=$1 AND id=$2 AND error_code='queued'`, owner, j.ID, r.Status, r.ErrorCode, claim, kernel.JSON(urls), start.Format(time.DateOnly))
		if err == nil && tag.RowsAffected() != 1 {
			return memory.ErrConflict
		}
		return err
	})
}

func (s *Self) GetCuriosityStatus(ctx context.Context, scope memory.Scope) (curiosity.Status, error) {
	out := curiosity.Status{Nudges: []curiosity.Nudge{}}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var err error
		out.Budget, err = budgetstore.CuriosityBudgetTx(ctx, tx, scope.OwnerID, s.BusinessNow())
		if err != nil && !errors.Is(err, memory.ErrNotFound) {
			return err
		}
		err = tx.QueryRow(ctx, `SELECT CASE WHEN c.error_code='queued' THEN coalesce(j.state,'queued') ELSE c.status END,
 CASE WHEN c.error_code='queued' THEN coalesce(j.error_code,'') ELSE c.error_code END FROM curiosity_runs c
 LEFT JOIN memory_jobs j ON (j.owner_id,j.id)=(c.owner_id,c.id)
 WHERE c.owner_id=$1 ORDER BY c.created_at DESC LIMIT 1`, scope.OwnerID).Scan(&out.Status, &out.ErrorCode)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id::text,title,share_line,source_url,relevance,state FROM curiosity_nudges
 WHERE owner_id=$1 AND state IN ('pending','shown') ORDER BY created_at DESC`, scope.OwnerID)
		if err != nil {
			return err
		}
		out.Nudges, err = pgx.CollectRows(rows, pgx.RowToStructByPos[curiosity.Nudge])
		return err
	})
	return out, err
}

func (s *Self) RespondCuriosityNudge(ctx context.Context, scope memory.Scope, id memory.ID, state string) error {
	if !id.Valid() || !kernel.OneOf(state, "shown", "liked", "dismissed") {
		return memory.ErrInvalid
	}
	return s.write(ctx, scope, func(tx pgx.Tx) error {
		var title string
		err := tx.QueryRow(ctx, `UPDATE curiosity_nudges SET state=$3,responded_at=CASE WHEN $3<>'shown' THEN clock_timestamp() END
 WHERE owner_id=$1 AND id=$2 AND state IN ('pending','shown') RETURNING title`, scope.OwnerID, id, state).Scan(&title)
		if errors.Is(err, pgx.ErrNoRows) {
			return memory.ErrNotFound
		}
		if err != nil || state == "shown" {
			return err
		}
		note := curiosity.Feedback(title, state)
		return createSelfMemoryTx(ctx, tx, scope.OwnerID, &note)
	})
}
