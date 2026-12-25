package postgres

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func storeBeforeMigration(t *testing.T, until string) *Store {
	t.Helper()
	s, ctx := b1EmptyStore(t), t.Context()
	if _, err := s.Pool.Exec(ctx, "CREATE TABLE schema_migrations(name text PRIMARY KEY,checksum text NOT NULL,applied_at timestamptz NOT NULL DEFAULT now())"); err != nil {
		t.Fatal(err)
	}
	files, err := migrations.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.Name() >= until {
			break
		}
		body, err := migrations.ReadFile("migrations/" + file.Name())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.Pool.Exec(ctx, string(body)); err != nil {
			t.Fatal(file.Name(), err)
		}
		if _, err = s.Pool.Exec(ctx, "INSERT INTO schema_migrations(name,checksum) VALUES($1,$2)", file.Name(), fmt.Sprintf("%x", sha256.Sum256(body))); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func TestMigrationSeedsOnlyLiveObjectVersions(t *testing.T) {
	s, ctx := storeBeforeMigration(t, "080"), t.Context()
	finish := legacyMemoryFixture(t, s)
	scope := memory.Scope{OwnerID: memory.NewID(), PrincipalID: "synthetic", IsOwner: true}
	project := workspace.NewItem("project", "Example")
	project.Version = 7
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := s.EnsureOwner(ctx, tx, scope); err != nil {
			return err
		}
		if err := itemstore.SaveItem(ctx, tx, scope, project); err != nil {
			return err
		}
		args := pgx.NamedArgs{"owner": string(scope.OwnerID), "project": project.ID, "entity": string(memory.NewID()), "claim": string(memory.NewID())}
		for _, statement := range []string{
			"INSERT INTO handovers(owner_id,body,rule) VALUES(@owner,'global',1)",
			"INSERT INTO project_handovers(owner_id,project_id,body,written_at,input_events,input_hash) VALUES(@owner,@project,'{}',now(),0,'example')",
			"INSERT INTO memory_records(owner_id,id,kind,version,memory_origin) VALUES(@owner,@entity,'entity',2,'owner'),(@owner,@claim,'claim',2,'owner')",
			"INSERT INTO record_versions(owner_id,record_id,version) VALUES(@owner,@entity,1),(@owner,@entity,2),(@owner,@claim,1),(@owner,@claim,2)",
			"INSERT INTO entities(owner_id,id) VALUES(@owner,@entity)",
			"INSERT INTO entity_versions(owner_id,entity_id,version,entity_type,name) VALUES(@owner,@entity,1,'topic','older'),(@owner,@entity,2,'topic','current')",
			"INSERT INTO claims(owner_id,id) VALUES(@owner,@claim)",
			`INSERT INTO claim_revisions(owner_id,claim_id,version,subject_id,predicate,value,nature,acquisition,confirmation,change_type)
    VALUES(@owner,@claim,1,@entity,'example','"older"','fact','direct','confirmed','initial'),
          (@owner,@claim,2,@entity,'example','"current"','fact','direct','confirmed','correction')`,
		} {
			if _, err := tx.Exec(ctx, statement, args); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	finish()
	for range 2 {
		if err := s.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var count, kinds int
	err = s.Pool.QueryRow(ctx, `SELECT count(*),count(DISTINCT object_kind) FILTER(WHERE version=1 AND parent_version IS NULL AND
 CASE object_kind
 WHEN 'global_handover' THEN object_id=owner_id AND snapshot->>'body'='global'
 WHEN 'project_handover' THEN object_id=$2
 WHEN 'work_item' THEN object_id=$2 AND snapshot->>'recordVersion'='7'
 WHEN 'entity' THEN snapshot->>'name'='current'
 WHEN 'claim' THEN snapshot->>'value'='current' END)
 FROM object_versions WHERE owner_id=$1`, string(scope.OwnerID), project.ID).Scan(&count, &kinds)
	if err != nil || count != 5 || kinds != 5 {
		t.Fatal(count, kinds, err)
	}
}

// Older upgrade tests populate isolated schemas with current writers. Expose
// their write columns only during setup and remove them before taking the
// pre-upgrade snapshot. No schema compatibility path runs in production.
func legacyMemoryFixture(t *testing.T, s *Store) func() {
	t.Helper()
	if _, err := s.Pool.Exec(t.Context(), `
 ALTER TABLE memory_records ADD COLUMN memory_origin text,
 ADD COLUMN sensitivity_score double precision NOT NULL DEFAULT 0.25,
 ADD COLUMN privacy_drawer text NOT NULL DEFAULT 'work',
 ADD COLUMN privacy_manual boolean NOT NULL DEFAULT false,
 ADD COLUMN short_id bigint;
 CREATE TABLE embeddings_half (owner_id uuid, record_id uuid, record_version integer, model text);
 CREATE TABLE owner_embedding_state (owner_id uuid PRIMARY KEY, active_vector_store text NOT NULL DEFAULT 'legacy', active_model text NOT NULL DEFAULT '', shadow_model text NOT NULL DEFAULT '');
 CREATE FUNCTION owner_has_vault_records(p_owner uuid) RETURNS boolean LANGUAGE sql STABLE AS $$ SELECT EXISTS(SELECT 1 FROM memory_records WHERE owner_id=p_owner AND privacy_drawer='vault') $$;
 CREATE VIEW owner_privacy_links AS SELECT owner_id,target_id AS id,source_id AS linked_id FROM evidence;
 CREATE VIEW owner_vault_refs AS SELECT owner_id,id FROM memory_records WHERE privacy_drawer='vault';
 CREATE VIEW owner_memory_records AS SELECT * FROM memory_records;
 CREATE VIEW self_memory_records AS SELECT * FROM memory_records WHERE false;
 CREATE VIEW owner_memory_text AS SELECT * FROM memory_text;
 CREATE VIEW owner_sources AS SELECT s.*,r.memory_origin,r.version,r.state,r.sensitivity_score,r.privacy_drawer,r.privacy_manual,r.short_id FROM sources s JOIN memory_records r USING(owner_id,id);
 CREATE VIEW owner_claim_revisions AS SELECT * FROM claim_revisions;
 CREATE VIEW owner_claims AS SELECT c.*,r.memory_origin,r.version,r.state,r.short_id FROM claims c JOIN memory_records r USING(owner_id,id);`); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if _, err := s.Pool.Exec(t.Context(), `
  DROP VIEW owner_privacy_links,owner_vault_refs,owner_sources,owner_memory_text,self_memory_records,owner_memory_records,owner_claims,owner_claim_revisions;
  DROP FUNCTION owner_has_vault_records(uuid);
  DROP TABLE embeddings_half,owner_embedding_state;
  ALTER TABLE memory_records DROP COLUMN memory_origin,DROP COLUMN sensitivity_score,DROP COLUMN privacy_drawer,DROP COLUMN privacy_manual,DROP COLUMN short_id;`); err != nil {
			t.Fatal(err)
		}
	}
}
