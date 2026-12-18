-- Requires pgvector 0.7 or later. Preserve the legacy six-column layout.
CREATE INDEX IF NOT EXISTS embeddings_halfvec1536_hnsw_idx
 ON embeddings USING hnsw ((embedding::halfvec(1536)) halfvec_cosine_ops)
 WHERE dimensions = 1536;

CREATE TABLE IF NOT EXISTS embeddings_half (
 owner_id uuid NOT NULL,
 record_id uuid NOT NULL,
 record_version integer NOT NULL,
 model text NOT NULL,
 modality text NOT NULL DEFAULT 'text' CHECK (modality IN ('text','image','audio','pdf')),
 dimensions integer NOT NULL CHECK (dimensions = 3072),
 embedding halfvec(3072) NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (owner_id, record_id, record_version, model),
 FOREIGN KEY (owner_id, record_id, record_version) REFERENCES record_versions ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS embeddings_half_hnsw_idx ON embeddings_half USING hnsw (embedding halfvec_cosine_ops);
CREATE INDEX IF NOT EXISTS embeddings_half_owner_model_idx ON embeddings_half (owner_id, model, modality);

CREATE TABLE IF NOT EXISTS owner_embedding_state (
 owner_id uuid PRIMARY KEY,
 active_vector_store text NOT NULL DEFAULT 'legacy' CHECK (active_vector_store IN ('legacy','halfvec3072')),
 active_model text NOT NULL DEFAULT '',
 shadow_model text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now()
);

-- An ordered manifest binds inline results to the exact submitted versions.
-- It contains no source text. Invalidation can remove records during a batch.
CREATE TABLE IF NOT EXISTS embedding_backfill_batches (
 owner_id uuid NOT NULL REFERENCES owner_embedding_state ON DELETE CASCADE,
 id uuid NOT NULL DEFAULT gen_random_uuid(),
 model text NOT NULL,
 batch_job_name text NOT NULL DEFAULT '',
 state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','submitting','running','completed','failed')),
 total_records integer NOT NULL DEFAULT 0 CHECK (total_records >= 0),
 completed_records integer NOT NULL DEFAULT 0 CHECK (completed_records BETWEEN 0 AND total_records),
 record_refs jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(record_refs)='array'),
 error_code text NOT NULL DEFAULT '',
 cutover_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(owner_id,id)
);
CREATE INDEX IF NOT EXISTS embedding_backfill_pending_idx ON embedding_backfill_batches(owner_id,updated_at)
 WHERE state IN ('queued','submitting','running');
