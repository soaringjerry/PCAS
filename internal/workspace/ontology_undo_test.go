package workspace_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres"
	"github.com/soaringjerry/PCAS/internal/postgres/claimstore"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// Use the production migration set in a private schema. The adapter's
// testStore helper is private to its integration test package.
func ontologyStore(t *testing.T) *postgres.Store {
	t.Helper()
	dsn := os.Getenv("PCAS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires PCAS_TEST_DATABASE_URL with pgvector")
	}
	ctx := t.Context()
	admin, err := postgres.Open(ctx, dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	if _, err := admin.Pool.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA public"); err != nil {
		t.Fatal(err)
	}
	schema := "ontology_" + string(memory.NewID())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Pool.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Pool.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", quoted+",public")
	u.RawQuery = q.Encode()
	store, err := postgres.Open(ctx, u.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return store
}

func TestOntologyBatchUndoRestoresSourceIdentitiesAndEveryLink(t *testing.T) {
	ctx, s := t.Context(), ontologyStore(t)
	owner, main, twin, c1, c2 := memory.NewID(), memory.NewID(), memory.NewID(), memory.NewID(), memory.NewID()
	scope := memory.Scope{OwnerID: owner, PrincipalID: "owner", IsOwner: true}
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, id := range []memory.ID{main, twin} {
			if err := claimstore.CreateRecord(ctx, tx, owner, id, memory.EntityKind, "user"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO entities(owner_id,id) VALUES($1,$2)`, owner, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO entity_versions(owner_id,entity_id,version,entity_type,name,disambiguation)
 VALUES($1,$2,1,'unknown','Speechmatics',jsonb_build_object('source_id',gen_random_uuid(),'note','preserve'))`, owner, id); err != nil {
				return err
			}
		}
		for _, id := range []memory.ID{c1, c2} {
			if err := claimstore.CreateRecord(ctx, tx, owner, id, memory.ClaimKind, "user"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO claims(owner_id,id) VALUES($1,$2)`, owner, id); err != nil {
				return err
			}
			subject := main
			if id == c2 {
				subject = twin
			}
			if _, err := tx.Exec(ctx, `INSERT INTO claim_revisions(owner_id,claim_id,version,subject_id,predicate,value,nature,acquisition,confirmation,change_type)
 VALUES($1,$2,1,$3,'statement','"sample"','fact','direct','confirmed','initial')`, owner, id, subject); err != nil {
				return err
			}
		}
		// A pre-existing normalized role, a shared claim, and a historical
		// alias that matches the alias introduced by this particular merge.
		for _, q := range []string{
			`INSERT INTO record_versions(owner_id,record_id,version,actor) VALUES($1,$2,2,'user')`,
			`INSERT INTO entity_versions(owner_id,entity_id,version,entity_type,name) VALUES($1,$2,2,'unknown','other')`,
			`INSERT INTO aliases VALUES($1,$2,2,'Speechmatics')`,
			`INSERT INTO entity_selectors(owner_id,entity_id,selector_kind,selector_value) VALUES($1,$2,'email_domain','speechmatics.com')`,
		} {
			if _, err := tx.Exec(ctx, q, owner, main); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO aliases VALUES($1,$2,1,'Existing'),($1,$3,1,'Existing'),($1,$3,1,'New')`, owner, main, twin); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO claim_mentions VALUES($1,$4,1,$2,'organization'),($1,$4,1,$2,'thing'),
 ($1,$5,1,$2,'thing'),($1,$5,1,$3,'thing')`, owner, main, twin, c1, c2); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO entity_relations(owner_id,from_entity_id,to_entity_id,relation_type,evidence_note,undone_at)
 VALUES($1,$2,$3,'related_to','live',NULL),($1,$3,$2,'related_to','retired',now())`, owner, main, twin)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() string {
		t.Helper()
		var data string
		if err := s.Pool.QueryRow(ctx, `SELECT jsonb_build_array(
 (SELECT jsonb_agg(e ORDER BY entity_id,version) FROM entity_versions e WHERE owner_id=$1),
 (SELECT jsonb_agg(c ORDER BY id) FROM claims c WHERE owner_id=$1),
 (SELECT jsonb_agg(c ORDER BY claim_id,version) FROM claim_revisions c WHERE owner_id=$1),
 (SELECT jsonb_agg(m ORDER BY claim_id,claim_version,entity_id,role) FROM claim_mentions m WHERE owner_id=$1),
 (SELECT jsonb_agg(a ORDER BY entity_id,entity_version,alias) FROM aliases a WHERE owner_id=$1),
 (SELECT jsonb_agg(r ORDER BY id) FROM entity_relations r WHERE owner_id=$1),
 (SELECT count(*) FROM entity_merges WHERE owner_id=$1 AND undone_at IS NULL))::text`, owner).Scan(&data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	before := snapshot()
	digest, err := s.ReadOntologyDigest(ctx, scope, 85)
	if err != nil || len(digest.Entities) != 2 {
		t.Fatal(digest, err)
	}
	report, err := s.AuditOntology(ctx, scope, true)
	if err != nil || len(report.Pending) != 2 {
		t.Fatal(report, err)
	}
	result, err := s.ApplyOntologyProposalsBatch(ctx, scope, workspace.OntologyBatchApplyRequest{})
	if err != nil || result.Applied != 2 || result.Items[0].Action != "retype" || result.Items[1].TargetEntityID != string(main) {
		t.Fatal(result, err)
	}
	var valid bool
	if err := s.Pool.QueryRow(ctx, `SELECT
 (SELECT entity_type='organization' FROM entity_versions WHERE owner_id=$1 AND entity_id=$2 AND version=1)
 AND (SELECT count(*)=2 FROM claim_revisions WHERE owner_id=$1 AND subject_id=$2)
 AND (SELECT count(*)=2 FROM claim_mentions WHERE owner_id=$1 AND entity_id=$2 AND role='organization')
 AND (SELECT count(*)=3 FROM aliases WHERE owner_id=$1 AND entity_id=$2 AND entity_version=1)
 AND NOT EXISTS(SELECT 1 FROM entity_relations WHERE owner_id=$1 AND undone_at IS NULL)`, owner, main).Scan(&valid); err != nil || !valid {
		t.Fatal(err, snapshot())
	}
	if _, err := s.UndoOntologyProposal(ctx, scope, result.Items[0].ID); !errors.Is(err, memory.ErrConflict) {
		t.Fatal("out-of-order undo", err)
	}
	for i := len(result.Items) - 1; i >= 0; i-- {
		if _, err := s.UndoOntologyProposal(ctx, scope, result.Items[i].ID); err != nil {
			t.Fatal(err)
		}
	}
	if after := snapshot(); after != before {
		t.Fatalf("before=%s\nafter=%s", before, after)
	}
}

func TestUnknownSweepPreviewDoesNotSeedAndUndoRestoresTypedTwin(t *testing.T) {
	ctx, s := t.Context(), ontologyStore(t)
	owner, org, twin, place := memory.NewID(), memory.NewID(), memory.NewID(), memory.NewID()
	scope := memory.Scope{OwnerID: owner, PrincipalID: "owner", IsOwner: true}
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, e := range []struct {
			id         memory.ID
			kind, name string
		}{
			{org, "organization", "艾克米"}, {twin, "unknown", "acme LLC"}, {place, "unknown", "海淀区"},
		} {
			if err := claimstore.CreateRecord(ctx, tx, owner, e.id, memory.EntityKind, "user"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO entities(owner_id,id) VALUES ($1,$2)`, owner, e.id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO entity_versions(owner_id,entity_id,version,entity_type,name) VALUES($1,$2,1,$3,$4)`, owner, e.id, e.kind, e.name); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO aliases VALUES($1,$2,1,'ACME Inc.')`, owner, org)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	opts := workspace.OntologyUnknownSweepOptions{DryRun: true, AutoApply: true}
	preview, err := workspace.RunOntologyUnknownSweep(ctx, scope, s, nil, opts)
	if err != nil || preview.ScannedUnknowns != 2 || preview.RemainingUnknowns != 2 || preview.ProposedRetypes != 1 || preview.ProposedMerges != 1 || len(preview.Report.Pending) != 0 || len(preview.Report.Applied) != 0 {
		t.Fatal(preview, err)
	}
	// A scan in another window can leave a pending proposal that predates
	// a manual correction. The original type must still match at apply time.
	audit, err := s.AuditOntology(ctx, scope, true)
	if err != nil || len(audit.Pending) != 2 || audit.Metrics.UnknownEntities != 2 {
		t.Fatal(audit, err)
	}
	change, err := s.RetypeEntity(ctx, scope, string(place), workspace.EntityRetypeRequest{EntityType: "topic"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApplyOntologyProposal(ctx, scope, audit.Pending[0].ID); !errors.Is(err, memory.ErrConflict) {
		t.Fatal("stale proposal", err)
	}
	if _, err = s.UndoOntologyProposal(ctx, scope, change.ID); err != nil {
		t.Fatal(err)
	}
	opts.DryRun = false
	got, err := workspace.RunOntologyUnknownSweep(ctx, scope, s, nil, opts)
	if err != nil || got.AutoApplied != 2 || got.RemainingUnknowns != 0 || len(got.AppliedProposalIDs) != 2 || len(got.Report.Applied) != 2 || len(got.Report.Pending) != 0 {
		t.Fatal(got, err)
	}
	if got.Report.Applied[0].TargetEntityID != string(org) || got.Report.Applied[1].SourceKind != "place" {
		t.Fatal(got.Report)
	}
	for i := len(got.AppliedProposalIDs) - 1; i >= 0; i-- {
		if _, err := s.UndoOntologyProposal(ctx, scope, got.AppliedProposalIDs[i]); err != nil {
			t.Fatal(err)
		}
	}
	replay, err := workspace.RunOntologyUnknownSweep(ctx, scope, s, nil, opts)
	if err != nil || replay.AutoApplied != 0 || replay.ProposedMerges != 0 || replay.ProposedRetypes != 0 || replay.RemainingUnknowns != 2 || len(replay.Report.Applied) != 0 || len(replay.Report.Pending) != 0 {
		t.Fatal(replay, err)
	}
}
