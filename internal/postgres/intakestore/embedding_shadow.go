package intakestore

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/retrieval"
	"github.com/soaringjerry/PCAS/internal/worker"
)

func (s *Intake) ActiveEmbedding(ctx context.Context, owner memory.ID) (string, error) {
	var model string
	err := s.Pool.QueryRow(ctx, `SELECT active_model FROM owner_embedding_state WHERE owner_id=$1 AND active_vector_store='halfvec3072'`, string(owner)).Scan(&model)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return model, err
}

func (a indexStore) ActiveEmbedding(ctx context.Context, owner memory.ID) (string, error) {
	return a.store.ActiveEmbedding(ctx, owner)
}

// Only current, owner-visible versions with a legacy vector can enter a batch.
// Multiple legacy models for one revision require a single shadow vector.
const shadowEligible = `SELECT r.id,r.version,r.kind FROM owner_memory_records r
 WHERE r.owner_id=$1 AND r.state='active'
 AND NOT EXISTS(SELECT 1 FROM owner_vault_refs v WHERE v.owner_id=r.owner_id AND v.id=r.id)
 AND EXISTS(SELECT FROM embeddings e WHERE (e.owner_id,e.record_id,e.record_version)=(r.owner_id,r.id,r.version))
 AND (r.kind!='chunk' OR EXISTS(SELECT FROM chunks c JOIN owner_memory_records src
 ON (src.owner_id,src.id,src.version)=(c.owner_id,c.source_id,c.source_version)
 WHERE (c.owner_id,c.id,c.version)=(r.owner_id,r.id,r.version) AND src.state='active'))`

const shadowProgress = `WITH eligible AS (` + shadowEligible + `)
 SELECT count(*),count(h.record_id) FROM eligible e LEFT JOIN embeddings_half h
 ON (h.owner_id,h.record_id,h.record_version,h.model)=($1,e.id,e.version,$2)`

const pendingShadow = `SELECT FROM embedding_backfill_batches WHERE owner_id=$1 AND state IN ('queued','running','submitting')`

func (s *Intake) EmbeddingStatus(ctx context.Context, scope memory.Scope) (retrieval.ShadowStatus, error) {
	out := retrieval.ShadowStatus{ActiveStore: "legacy", Jobs: []retrieval.ShadowBatch{}}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT active_vector_store,active_model,shadow_model FROM owner_embedding_state WHERE owner_id=$1`, owner).Scan(&out.ActiveStore, &out.ActiveModel, &out.ShadowModel)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := tx.QueryRow(ctx, shadowProgress, owner, out.ShadowModel).Scan(&out.Total, &out.Completed); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM embeddings WHERE owner_id=$1),(SELECT count(*) FROM embeddings_half WHERE owner_id=$1)`, owner).Scan(&out.Legacy, &out.Half); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id::text,model,batch_job_name,state,total_records,completed_records,error_code,created_at,updated_at,cutover_at FROM embedding_backfill_batches WHERE owner_id=$1 ORDER BY created_at DESC,id`, owner)
		if err != nil {
			return err
		}
		defer rows.Close()
		out.Ready = out.ShadowModel != "" && out.Total > 0 && out.Completed == out.Total
		for rows.Next() {
			var j retrieval.ShadowBatch
			if err := rows.Scan(&j.ID, &j.Model, &j.Name, &j.State, &j.Total, &j.Completed, &j.ErrorCode, &j.CreatedAt, &j.UpdatedAt, &j.CutoverAt); err != nil {
				return err
			}
			if j.State == "queued" || j.State == "running" || j.State == "submitting" {
				out.Ready = false
			}
			out.Jobs = append(out.Jobs, j)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Intake) StartEmbeddingShadow(ctx context.Context, scope memory.Scope, model string) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	if model == "" {
		return memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO owner_embedding_state(owner_id) VALUES($1) ON CONFLICT DO NOTHING`, owner); err != nil {
			return err
		}
		var active string
		if err := tx.QueryRow(ctx, `SELECT active_vector_store FROM owner_embedding_state WHERE owner_id=$1 FOR UPDATE`, owner).Scan(&active); err != nil {
			return err
		}
		if active != "legacy" {
			return memory.ErrConflict
		}
		var pending bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS("+pendingShadow+")", owner).Scan(&pending); err != nil {
			return err
		}
		if pending {
			return memory.ErrConflict
		}
		if _, err := tx.Exec(ctx, `UPDATE owner_embedding_state SET shadow_model=$2,updated_at=now() WHERE owner_id=$1`, owner, model); err != nil {
			return err
		}
		// Keep inline responses below the provider transport's 8 MiB read limit.
		_, err := tx.Exec(ctx, `WITH eligible AS (`+shadowEligible+`), missing AS (
 SELECT e.*,(row_number() OVER(ORDER BY id)-1)/96 AS part FROM eligible e
 WHERE NOT EXISTS(SELECT FROM embeddings_half h WHERE (h.owner_id,h.record_id,h.record_version,h.model)=($1,e.id,e.version,$2)))
 INSERT INTO embedding_backfill_batches(owner_id,model,total_records,record_refs)
 SELECT $1,$2,count(*),jsonb_agg(jsonb_build_object('id',id,'kind',kind,'version',version) ORDER BY id)
 FROM missing GROUP BY part`, owner, model)
		return err
	})
}

func (s *Intake) CutoverEmbeddingShadow(ctx context.Context, scope memory.Scope, target, model string) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	if target != "legacy" && target != "halfvec3072" {
		return memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var shadow string
		err := tx.QueryRow(ctx, `SELECT shadow_model FROM owner_embedding_state WHERE owner_id=$1 FOR UPDATE`, owner).Scan(&shadow)
		if errors.Is(err, pgx.ErrNoRows) {
			return memory.ErrConflict
		}
		if err != nil {
			return err
		}
		if target == "halfvec3072" {
			if shadow == "" || shadow != model {
				return memory.ErrConflict
			}
			var total, completed int
			var pending bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS("+pendingShadow+")", owner).Scan(&pending); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, shadowProgress, owner, model).Scan(&total, &completed); err != nil {
				return err
			}
			if pending || total == 0 || total != completed {
				return memory.ErrConflict
			}
			if _, err := tx.Exec(ctx, `UPDATE embedding_backfill_batches SET cutover_at=now() WHERE owner_id=$1 AND model=$2 AND state='completed' AND cutover_at IS NULL`, owner, model); err != nil {
				return err
			}
		} else {
			model = ""
		}
		_, err = tx.Exec(ctx, `UPDATE owner_embedding_state SET active_vector_store=$2,active_model=$3,updated_at=now() WHERE owner_id=$1`, owner, target, model)
		return err
	})
}

// The submission claim is never automatically retried. Reclaiming a poll
// is safe because its external operation already has an immutable name.
func (s *Intake) ClaimEmbeddingBatch(ctx context.Context) (*retrieval.ShadowBatch, error) {
	var j retrieval.ShadowBatch
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE embedding_backfill_batches SET state='failed',error_code='submission_unknown',updated_at=now()
 WHERE state='submitting' AND updated_at<now()-interval '10 minutes'`); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `WITH candidate AS (
 SELECT owner_id,id FROM embedding_backfill_batches WHERE state='queued' OR (state='running' AND updated_at<now()-interval '1 minute')
 ORDER BY updated_at,id LIMIT 1 FOR UPDATE SKIP LOCKED)
 UPDATE embedding_backfill_batches b SET state=CASE WHEN b.state='queued' THEN 'submitting' ELSE 'running' END,updated_at=clock_timestamp()
 FROM candidate c WHERE (c.owner_id,c.id)=(b.owner_id,b.id)
 RETURNING b.owner_id::text,b.id::text,b.model,b.batch_job_name,b.record_refs,b.updated_at`).Scan(&j.OwnerID, &j.ID, &j.Model, &j.Name, &j.Refs, &j.UpdatedAt)
		if err != nil || j.Name != "" {
			return err
		}
		rows, err := tx.Query(ctx, `WITH eligible AS (`+shadowEligible+`)
 SELECT e.id::text,e.version,e.kind,coalesce(c.body,t.body,'') FROM eligible e
 JOIN jsonb_to_recordset($2::jsonb) ref(id uuid,version int) USING(id,version)
 LEFT JOIN chunks c ON (c.owner_id,c.id,c.version)=($1,e.id,e.version)
 LEFT JOIN owner_memory_text t ON (t.owner_id,t.id,t.version)=($1,e.id,e.version)
 ORDER BY e.id`, string(j.OwnerID), kernel.JSON(j.Refs))
		if err != nil {
			return err
		}
		defer rows.Close()
		j.Refs = nil
		for rows.Next() {
			var ref memory.Ref
			var body string
			if err := rows.Scan(&ref.ID, &ref.Version, &ref.Kind, &body); err != nil {
				return err
			}
			j.Refs = append(j.Refs, ref)
			j.Texts = append(j.Texts, body)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		// Use the same member-title fallback as incremental episode indexing.
		for i, ref := range j.Refs {
			body, err := indexText(ctx, tx, worker.Job{OwnerID: j.OwnerID, Record: ref}, j.Texts[i])
			if err != nil {
				return err
			}
			if strings.TrimSpace(body) == "" {
				j.State = "failed"
				_, err = tx.Exec(ctx, `UPDATE embedding_backfill_batches SET state='failed',error_code='empty_input',updated_at=clock_timestamp()
 WHERE owner_id=$1 AND id=$2`, string(j.OwnerID), string(j.ID))
				return err
			}
			j.Texts[i] = body
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && j.State == "failed" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

const insertHalf = `INSERT INTO embeddings_half(owner_id,record_id,record_version,model,dimensions,embedding)
 VALUES($1,$2,$3,$4,3072,$5::halfvec(3072)) ON CONFLICT DO NOTHING`

func (s *Intake) SaveEmbeddingBatch(ctx context.Context, j retrieval.ShadowBatch, result ai.EmbeddingBatch, code string) error {
	if result.State == "completed" && len(result.Vectors) != len(j.Refs) {
		return memory.ErrInvalid
	}
	if result.Name == "" {
		result.Name = j.Name
	}
	if j.Refs == nil {
		j.Refs = []memory.Ref{}
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		owner := string(j.OwnerID)
		if err := kernel.OwnerLock(ctx, tx, j.OwnerID); err != nil {
			return err
		}
		completed := 0
		for i, v := range result.Vectors {
			if i >= len(j.Refs) || v.Model != j.Model || len(v.Values) != 3072 || result.State != "completed" {
				return memory.ErrInvalid
			}
			ref := j.Refs[i]
			var current bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM (`+shadowEligible+`) eligible WHERE id=$2 AND version=$3)`, owner, string(ref.ID), ref.Version).Scan(&current); err != nil {
				return err
			}
			if !current {
				continue
			}
			if _, err := tx.Exec(ctx, insertHalf, owner, string(ref.ID), ref.Version, v.Model, string(kernel.JSON(v.Values))); err != nil {
				return err
			}
			completed++
		}
		tag, err := tx.Exec(ctx, `UPDATE embedding_backfill_batches SET state=$3,batch_job_name=$4,record_refs=$5,completed_records=$6,error_code=$7,updated_at=clock_timestamp()
 WHERE owner_id=$1 AND id=$2 AND updated_at=$8 AND state IN ('submitting','running')`, owner, string(j.ID), result.State, result.Name, kernel.JSON(j.Refs), completed, code, j.UpdatedAt)
		if err == nil && tag.RowsAffected() != 1 {
			return memory.ErrConflict
		}
		return err
	})
}
