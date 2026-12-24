package postgres

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
)

// Exercise both sides of each privacy link across the view replacement.
// The synthetic system_self target must never enter the owner's vault view.
func TestVaultRefsMigrationPreservesOwnerLinks(t *testing.T) {
	ctx, s, scope := t.Context(), storeBeforeMigration(t, "086"), owner()
	source, chunk, derived, claim, self := b3FixedID(1), b3FixedID(2), b3FixedID(3), b3FixedID(4), b3FixedID(5)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := s.EnsureOwner(ctx, tx, scope); err != nil {
			return err
		}
		args := pgx.NamedArgs{"owner": scope.OwnerID, "source": source, "chunk": chunk, "derived": derived, "claim": claim, "self": self}
		for _, q := range []string{
			`INSERT INTO memory_records(owner_id,id,version,kind,memory_origin) VALUES
			 (@owner,@source,1,'source','owner'),(@owner,@chunk,1,'chunk','owner'),
			 (@owner,@derived,1,'source','external'),(@owner,@claim,1,'claim','owner'),(@owner,@self,1,'claim','system_self')`,
			`INSERT INTO record_versions(owner_id,record_id,version)
			 SELECT owner_id,id,version FROM memory_records WHERE owner_id=@owner`,
			`INSERT INTO sources(owner_id,id,connector,external_id) VALUES
			 (@owner,@source,'manual','original'),(@owner,@derived,'manual','derived')`,
			`INSERT INTO source_versions(owner_id,source_id,version,external_version,content_hash,media_type,derived_from_id,derived_from_version) VALUES
			 (@owner,@source,1,'1',decode(repeat('ab',32),'hex'),'text/plain',NULL,NULL),
			 (@owner,@derived,1,'1',decode(repeat('cd',32),'hex'),'text/plain',@source,1)`,
			`INSERT INTO chunks(owner_id,id,version,source_id,source_version,ordinal,start_rune,end_rune,body)
			 VALUES (@owner,@chunk,1,@source,1,0,0,1,'A')`,
			`INSERT INTO evidence(owner_id,id,source_id,source_version,target_id,target_version,locator,acquisition,stance) VALUES
			 (@owner,gen_random_uuid(),@source,1,@claim,1,'{}','direct','supports'),
			 (@owner,gen_random_uuid(),@source,1,@self,1,'{}','direct','supports')`,
		} {
			if _, err := tx.Exec(ctx, q, args); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	check := func(migrated bool) {
		t.Helper()
		for _, tc := range []struct {
			root memory.ID
			want []memory.ID
		}{
			{chunk, []memory.ID{source, chunk}},
			{derived, []memory.ID{source, derived}},
			{claim, []memory.ID{source, claim}},
			{self, nil},
			{source, []memory.ID{source, chunk, derived, claim}},
		} {
			b3Exec(t, s, `UPDATE memory_records SET privacy_drawer=CASE WHEN id=$2 THEN 'vault' ELSE 'work' END WHERE owner_id=$1`, scope.OwnerID, tc.root)
			var got []memory.ID
			if err := s.Pool.QueryRow(ctx, `SELECT array_agg(id::text ORDER BY id) FROM owner_vault_refs WHERE owner_id=$1`, scope.OwnerID).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("migrated=%t root=%s: got %v, want %v", migrated, tc.root, got, tc.want)
			}
			if migrated {
				var has bool
				if err := s.Pool.QueryRow(ctx, "SELECT owner_has_vault_records($1)", scope.OwnerID).Scan(&has); err != nil || has != (len(tc.want) > 0) {
					t.Fatalf("vault fast path disagrees with view: has=%t err=%v", has, err)
				}
			}
		}
	}
	check(false)
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}
	check(true)
}
