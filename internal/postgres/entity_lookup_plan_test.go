package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/interpretation/organize"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/claimstore"
	"github.com/soaringjerry/PCAS/internal/postgres/interpstore"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestEntityLookupGenericPlanAndSeedOrganizeGroupsIdempotency(t *testing.T) {
	s, scope := testStore(t), owner()
	ctx := context.Background()

	// Seed active projects (including leading/trailing whitespace) plus a large
	// volume of non-entity memory_records so PostgreSQL's planner has realistic
	// row-count statistics when choosing a generic prepared plan.
	workspaceCommand(t, s, scope, workspace.Command{Type: "addProject", Name: "合成项目甲"})
	workspaceCommand(t, s, scope, workspace.Command{Type: "addProject", Name: " 合成项目乙 "})

	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			WITH inserted AS (
				INSERT INTO memory_records(owner_id, id, kind, version, state, memory_origin)
				SELECT $1, gen_random_uuid(), 'chunk', 1, 'active', 'owner'
				FROM generate_series(1, 5000)
				RETURNING owner_id, id, version
			)
			INSERT INTO record_versions(owner_id, record_id, version)
			SELECT owner_id, id, version FROM inserted`, string(scope.OwnerID)); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, "ANALYZE memory_records, entity_versions, aliases"); err != nil {
		t.Fatal(err)
	}

	// First SeedOrganizeGroupsTx creates all areas and links both projects.
	var anchor1, anchor2 memory.Ref
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var e error
		anchor1, e = interpstore.SeedOrganizeGroupsTx(ctx, tx, scope.OwnerID)
		return e
	}); err != nil {
		t.Fatal("first SeedOrganizeGroupsTx:", err)
	}
	if !anchor1.ID.Valid() || anchor1.Kind != memory.EntityKind || anchor1.Version < 1 {
		t.Fatalf("unexpected first anchor: %+v", anchor1)
	}

	// Verify second pass hits the fast batch path and returns the exact same anchor.
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var e error
		anchor2, e = interpstore.SeedOrganizeGroupsTx(ctx, tx, scope.OwnerID)
		return e
	}); err != nil {
		t.Fatal("second SeedOrganizeGroupsTx:", err)
	}
	if anchor2 != anchor1 {
		t.Fatalf("anchor drifted between passes: first=%+v second=%+v", anchor1, anchor2)
	}

	// Both projects must have work_item_id linked on their active project entities.
	var linkedProjects int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*)
		FROM entity_versions e
		JOIN owner_memory_records r ON (r.owner_id,r.id,r.version)=(e.owner_id,e.entity_id,e.version)
		WHERE e.owner_id=$1 AND e.entity_type='project' AND r.kind='entity' AND r.state='active'
		  AND (e.disambiguation ? 'work_item_id')`, string(scope.OwnerID)).Scan(&linkedProjects); err != nil {
		t.Fatal(err)
	}
	if linkedProjects != 2 {
		t.Fatalf("expected 2 linked project entities, got %d", linkedProjects)
	}

	// Exercise EntityTx >5 times inside a single connection to force pgx's
	// generic prepared plan, and verify EXPLAIN under force_generic_plan never
	// falls back to a sequential scan of memory_records.
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL plan_cache_mode = force_generic_plan"); err != nil {
			return err
		}
		selfID, err := claimstore.SelfEntityTx(ctx, tx, scope.OwnerID)
		if err != nil || !selfID.Valid() {
			return fmt.Errorf("SelfEntityTx failed: id=%q err=%w", selfID, err)
		}
		for _, area := range organize.Areas {
			got, err := claimstore.EntityTx(ctx, tx, scope.OwnerID, "area", area)
			if err != nil || !got.Valid() {
				return fmt.Errorf("EntityTx(%q) failed: id=%q err=%w", area, got, err)
			}
		}
		if _, err := tx.Exec(ctx, `PREPARE test_entity_named(uuid, text, text, text) AS
			WITH matched AS MATERIALIZED (
				SELECT e.entity_id, e.version
				FROM entity_versions e
				WHERE e.owner_id=$1 AND e.entity_type=$2
				  AND EXISTS(SELECT 1 FROM aliases a WHERE a.owner_id=e.owner_id AND a.entity_id=e.entity_id
				    AND lower(btrim(a.alias,$4))=lower($3))
			)
			SELECT m.entity_id::text
			FROM matched m
			JOIN owner_memory_records r ON (r.owner_id,r.id,r.version)=($1,m.entity_id,m.version)
			WHERE r.kind='entity' AND r.state='active'
			ORDER BY r.created_at,r.id LIMIT 1`); err != nil {
			return err
		}
		var planRaw string
		if err := tx.QueryRow(ctx,
			fmt.Sprintf("EXPLAIN (FORMAT JSON) EXECUTE test_entity_named('%s', 'area', '%s', ' ')", scope.OwnerID, organize.Areas[0]),
		).Scan(&planRaw); err != nil {
			return err
		}
		type planNode struct {
			NodeType     string     `json:"Node Type"`
			RelationName string     `json:"Relation Name"`
			Plans        []planNode `json:"Plans"`
		}
		var doc []struct {
			Plan planNode `json:"Plan"`
		}
		if err := json.Unmarshal([]byte(planRaw), &doc); err != nil {
			return err
		}
		var checkNode func(n planNode) error
		checkNode = func(n planNode) error {
			if n.RelationName == "memory_records" && n.NodeType == "Seq Scan" {
				return fmt.Errorf("generic plan unexpectedly Seq Scanned memory_records:\n%s", planRaw)
			}
			for _, child := range n.Plans {
				if err := checkNode(child); err != nil {
					return err
				}
			}
			return nil
		}
		for _, root := range doc {
			if err := checkNode(root.Plan); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
