package postgres

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sort"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestMigrateReconcilesRolledBackPrivacyAndEmbeddingSchema(t *testing.T) {
	ctx := context.Background()

	fresh := b1EmptyStore(t)
	if err := fresh.Migrate(ctx); err != nil {
		t.Fatalf("fresh migrate failed: %v", err)
	}
	if err := fresh.CheckSchema(ctx); err != nil {
		t.Fatalf("fresh check schema failed: %v", err)
	}

	dirty := b1EmptyStore(t)
	if _, err := dirty.Pool.Exec(ctx, `CREATE TABLE schema_migrations (
		name text PRIMARY KEY, checksum text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	files, err := migrations.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name() < files[j].Name() })
	for _, file := range files {
		if file.Name() >= "082_" {
			continue
		}
		body, err := migrations.ReadFile("migrations/" + file.Name())
		if err != nil {
			t.Fatal(err)
		}
		err = pgx.BeginFunc(ctx, dirty.Pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, string(body)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "INSERT INTO schema_migrations(name,checksum) VALUES($1,$2)",
				file.Name(), fmt.Sprintf("%x", sha256.Sum256(body)))
			return err
		})
		if err != nil {
			t.Fatalf("apply %s: %v", file.Name(), err)
		}
	}

	// Simulate an instance that applied the rolled-back Wave 3.0 082 and 083 migrations.
	const old082 = `
CREATE INDEX IF NOT EXISTS embeddings_halfvec1536_hnsw_idx
 ON embeddings USING hnsw ((embedding::halfvec(1536)) halfvec_cosine_ops)
 WHERE dimensions = 1536;
CREATE TABLE IF NOT EXISTS embeddings_half (
 owner_id uuid NOT NULL,
 record_id uuid NOT NULL,
 record_version integer NOT NULL,
 model text NOT NULL,
 modality text NOT NULL DEFAULT 'text',
 dimensions integer NOT NULL CHECK (dimensions = 3072),
 embedding halfvec(3072) NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (owner_id, record_id, record_version, model),
 FOREIGN KEY (owner_id, record_id, record_version) REFERENCES record_versions ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS owner_embedding_state (
 owner_id uuid PRIMARY KEY,
 active_vector_store text NOT NULL DEFAULT 'legacy',
 active_model text NOT NULL DEFAULT '',
 shadow_model text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS embedding_backfill_batches (
 owner_id uuid NOT NULL REFERENCES owner_embedding_state ON DELETE CASCADE,
 id uuid NOT NULL DEFAULT gen_random_uuid(),
 model text NOT NULL,
 state text NOT NULL DEFAULT 'queued',
 PRIMARY KEY(owner_id,id)
);`

	const old083 = `
ALTER TABLE memory_records
 ADD COLUMN sensitivity_score double precision NOT NULL DEFAULT 0.25,
 ADD COLUMN privacy_drawer text NOT NULL DEFAULT 'work',
 ADD COLUMN privacy_manual boolean NOT NULL DEFAULT false;
CREATE OR REPLACE VIEW owner_memory_records AS SELECT * FROM memory_records WHERE memory_origin <> 'system_self';
CREATE OR REPLACE VIEW self_memory_records AS SELECT * FROM memory_records WHERE memory_origin = 'system_self';
CREATE OR REPLACE VIEW owner_sources AS
 SELECT s.*,r.memory_origin,r.version,r.state,r.sensitivity_score,r.privacy_drawer,r.privacy_manual FROM sources s
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(s.owner_id,s.id);
CREATE VIEW owner_privacy_links AS
 SELECT e.owner_id,e.target_id AS id,e.source_id AS linked_id FROM evidence e
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(e.owner_id,e.target_id)
 JOIN owner_sources s ON (s.owner_id,s.id)=(e.owner_id,e.source_id);
CREATE VIEW owner_vault_refs AS
 SELECT owner_id,id FROM owner_memory_records WHERE privacy_drawer='vault';
CREATE INDEX IF NOT EXISTS memory_records_owner_drawer_idx ON memory_records (owner_id, privacy_drawer) WHERE state = 'active';
ALTER TABLE object_versions DROP CONSTRAINT object_versions_actor_check,
 ADD CONSTRAINT object_versions_actor_check CHECK (actor IN ('user','secretary','deputy','system','import','ai','mcp')),
 DROP CONSTRAINT object_versions_object_kind_check,
 ADD CONSTRAINT object_versions_object_kind_check CHECK (object_kind IN
 ('global_handover','project_handover','work_item','entity','claim','self_state','memory_privacy'));
ALTER TABLE record_versions DROP CONSTRAINT record_versions_actor_check,
 ADD CONSTRAINT record_versions_actor_check CHECK (actor IN ('user','secretary','deputy','system','import','ai','mcp'));
CREATE TRIGGER retain_manual_drawer AFTER UPDATE OF privacy_drawer,privacy_manual ON memory_records
 FOR EACH ROW WHEN (NEW.privacy_manual AND NEW.memory_origin <> 'system_self')
 EXECUTE FUNCTION retain_object_version('memory_privacy');
CREATE TABLE IF NOT EXISTS mcp_keys (
 owner_id uuid NOT NULL REFERENCES workspace_owners(owner_id) ON DELETE CASCADE,
 id uuid NOT NULL,
 name text NOT NULL,
 PRIMARY KEY (owner_id, id)
);`

	for _, sim := range []struct{ name, sql string }{
		{"082_multimodal_halfvec_embeddings.sql", old082},
		{"083_privacy_drawers_and_mcp_keys.sql", old083},
	} {
		if _, err := dirty.Pool.Exec(ctx, sim.sql); err != nil {
			t.Fatalf("simulate %s: %v", sim.name, err)
		}
		if _, err := dirty.Pool.Exec(ctx, "INSERT INTO schema_migrations(name,checksum) VALUES($1,$2)", sim.name, "legacy-checksum"); err != nil {
			t.Fatal(err)
		}
	}

	if err := dirty.Migrate(ctx); err != nil {
		t.Fatalf("reconcile migrate failed: %v", err)
	}
	if err := dirty.CheckSchema(ctx); err != nil {
		t.Fatalf("reconcile check schema failed: %v", err)
	}

	for _, activeTable := range []string{"embeddings_half", "owner_embedding_state", "embedding_backfill_batches", "mcp_keys"} {
		var count int
		if err := dirty.Pool.QueryRow(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema=current_schema() AND table_name=$1", activeTable).Scan(&count); err != nil || count != 1 {
			t.Errorf("expected table %s reconciled to active Wave 3 v2 schema, got count=%d err=%v", activeTable, count, err)
		}
	}
	for _, activeView := range []string{"owner_vault_refs", "owner_privacy_links"} {
		var count int
		if err := dirty.Pool.QueryRow(ctx, "SELECT count(*) FROM information_schema.views WHERE table_schema=current_schema() AND table_name=$1", activeView).Scan(&count); err != nil || count != 1 {
			t.Errorf("expected view %s reconciled to active Wave 3 v2 schema, got count=%d err=%v", activeView, count, err)
		}
	}
	for _, activeCol := range []string{"sensitivity_score", "privacy_drawer", "privacy_manual"} {
		var count int
		if err := dirty.Pool.QueryRow(ctx, "SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='memory_records' AND column_name=$1", activeCol).Scan(&count); err != nil || count != 1 {
			t.Errorf("expected memory_records.%s reconciled to active Wave 3 v2 schema, got count=%d err=%v", activeCol, count, err)
		}
	}
	var orphanMigrations int
	if err := dirty.Pool.QueryRow(ctx, "SELECT count(*) FROM schema_migrations WHERE name IN ('082_multimodal_halfvec_embeddings.sql','083_privacy_drawers_and_mcp_keys.sql')").Scan(&orphanMigrations); err != nil || orphanMigrations != 0 {
		t.Errorf("expected rolled-back migration rows removed, got %d err=%v", orphanMigrations, err)
	}

	// Verify fresh and reconciled schemas have identical migration sets and table/view columns.
	compareCols := func(rel string) {
		query := "SELECT string_agg(column_name || ':' || data_type, ',' ORDER BY ordinal_position) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=$1"
		var a, b string
		if err := fresh.Pool.QueryRow(ctx, query, rel).Scan(&a); err != nil {
			t.Fatal(err)
		}
		if err := dirty.Pool.QueryRow(ctx, query, rel).Scan(&b); err != nil {
			t.Fatal(err)
		}
		if a != b {
			t.Errorf("%s columns differ:\nfresh: %s\ndirty: %s", rel, a, b)
		}
	}
	compareCols("memory_records")
	compareCols("owner_memory_records")
	compareCols("owner_sources")
	compareCols("embeddings_half")
	compareCols("mcp_keys")
}
