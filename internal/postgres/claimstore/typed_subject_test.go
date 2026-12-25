package claimstore

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestTypedSubjectMatchesOnlyCurrentUnmergedOwnerNamesAndAliases(t *testing.T) {
	dsn := os.Getenv("PCAS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set PCAS_TEST_DATABASE_URL for PostgreSQL lookup tests")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	// Session-local fixtures work even if the test database has no migrated
	// public schema. The transaction never writes to existing tables.
	_, err = tx.Exec(ctx, `
CREATE TEMP TABLE memory_records (owner_id uuid,id uuid,version int,state text,memory_origin text);
CREATE TEMP VIEW owner_memory_records AS SELECT * FROM memory_records WHERE memory_origin <> 'system_self';
CREATE TEMP TABLE record_versions (owner_id uuid,record_id uuid,version int,state text);
CREATE TEMP TABLE entity_versions (owner_id uuid,entity_id uuid,version int,entity_type text,name text);
CREATE TEMP TABLE aliases (owner_id uuid,entity_id uuid,entity_version int,alias text);
CREATE TEMP TABLE entity_merges (owner_id uuid,merged_id uuid,undone_at timestamptz);`)
	if err != nil {
		t.Fatal(err)
	}
	owner := memory.NewID()
	u := rememberUnit{tx: tx, scope: memory.Scope{OwnerID: owner}}
	add := func(who memory.ID, kind, name, state string) memory.ID {
		t.Helper()
		id := memory.NewID()
		_, err := tx.Exec(ctx, `WITH r AS (
 INSERT INTO memory_records VALUES ($1,$2,2,'active','owner') RETURNING *
), v AS (
 INSERT INTO record_versions SELECT owner_id,id,version,$3 FROM r RETURNING *
) INSERT INTO entity_versions SELECT owner_id,record_id,version,$4,$5 FROM v`, string(who), string(id), state, kind, name)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	add(memory.NewID(), "organization", "GoDaddy", "active")
	add(owner, "self", "GoDaddy", "active")
	add(owner, "unknown", "GoDaddy", "active")
	add(owner, "person", "GoDaddy", "withdrawn")
	merged := add(owner, "topic", "GoDaddy", "active")
	if _, err := tx.Exec(ctx, "INSERT INTO entity_merges VALUES ($1,$2, NULL)", string(owner), string(merged)); err != nil {
		t.Fatal(err)
	}
	company := add(owner, "organization", "　GoDaddy Inc. ", "active")
	if _, err := tx.Exec(ctx, `INSERT INTO aliases VALUES ($1,$2,2,' GoDaddy '),($1,$2,2,'GODADDY'),($1,$2,1,'old alias')`, string(owner), string(company)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"godaddy", "GODADDY INC."} {
		ids, err := u.TypedEntities(ctx, name)
		if err != nil || len(ids) != 1 || ids[0] != company {
			t.Fatalf("name=%q matches=%v err=%v", name, ids, err)
		}
	}
	for _, name := range []string{"old alias", "GoDad"} {
		ids, err := u.TypedEntities(ctx, name)
		if err != nil || len(ids) != 0 {
			t.Fatalf("name=%q matches=%v err=%v", name, ids, err)
		}
	}
	add(owner, "place", "godaddy", "active")
	if ids, err := u.TypedEntities(ctx, "GoDaddy"); err != nil || len(ids) != 2 {
		t.Fatalf("ambiguous matches=%v err=%v", ids, err)
	}
}

func TestSourceEntityFollowsActiveMergesToKeeper(t *testing.T) {
	dsn := os.Getenv("PCAS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set PCAS_TEST_DATABASE_URL for PostgreSQL lookup tests")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	_, err = tx.Exec(ctx, `
CREATE TEMP TABLE memory_records(owner_id uuid,id uuid,version int,state text,created_at timestamptz,memory_origin text,kind text NOT NULL DEFAULT 'entity');
CREATE TEMP VIEW owner_memory_records AS SELECT * FROM memory_records WHERE memory_origin <> 'system_self';
CREATE TEMP TABLE entity_versions(owner_id uuid,entity_id uuid,version int,entity_type text,name text,disambiguation jsonb);
CREATE TEMP TABLE entity_merges(owner_id uuid,merged_id uuid,kept_id uuid,undone_at timestamptz);`)
	if err != nil {
		t.Fatal(err)
	}
	owner, source, old, mid, keeper := memory.NewID(), memory.NewID(), memory.NewID(), memory.NewID(), memory.NewID()
	u := rememberUnit{tx: tx, scope: memory.Scope{OwnerID: owner}}
	if _, err = tx.Exec(ctx, `WITH original AS (INSERT INTO memory_records(owner_id,id,version,state,created_at,memory_origin,kind) VALUES ($1,$2,1,'active',now(),'owner','entity') RETURNING *)
INSERT INTO entity_versions SELECT owner_id,id,version,'unknown','Acme',jsonb_build_object('source_id',$3::text) FROM original`, owner, old, string(source)); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO entity_merges VALUES ($1,$2,$3,NULL),($1,$3,$4,NULL),($1,$4,$2,now())`, owner, old, mid, keeper); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := u.SourceEntity(ctx, "Acme", source); err != nil || !ok || got != keeper {
		t.Fatal(got, ok, err)
	}
}
