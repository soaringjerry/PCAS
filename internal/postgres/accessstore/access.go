// Package accessstore is the storage of the access checks of an agent: what a
// run may still use, which sources a team reader sees, and what an item shows
// to an agent.
package accessstore

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/access"
)

// PromoteArtifactsTx repairs a legacy promotion that used two item IDs.
func PromoteArtifactsTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, ideaID, taskID string) error {
	return CopyArtifactFieldsTx(ctx, tx, scope, []string{ideaID}, []string{taskID}, "body", "notes")
}

// CopyArtifactFieldsTx preserves run dependencies on copied text. A conversion
// fills an empty field, which may still have empty blocks after an undo.
// Legacy cross-item repairs must leave edited destination blocks intact.
func CopyArtifactFieldsTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, sources, targets []string, from, to string) error {
	if len(targets) == 0 {
		return nil
	}
	args := []any{string(scope.OwnerID), sources, targets, from, to}
	if _, err := tx.Exec(ctx, `INSERT INTO artifact_fields(owner_id,thing_id,field,blocks)
 SELECT f.owner_id,p.target,$5,f.blocks FROM artifact_fields f
 JOIN unnest($2::uuid[],$3::uuid[]) p(source,target) ON p.source=f.thing_id
 WHERE f.owner_id=$1 AND f.field=$4
 ON CONFLICT(owner_id,thing_id,field) DO UPDATE SET blocks=excluded.blocks
 WHERE $2::uuid[]=$3::uuid[]`, args...); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO adopted_artifacts(owner_id,run_id,thing_id,kind,artifact_id,body)
 SELECT a.owner_id,a.run_id,p.target,$5,a.artifact_id,a.body FROM adopted_artifacts a
 JOIN unnest($2::uuid[],$3::uuid[]) p(source,target) ON p.source=a.thing_id
 WHERE a.owner_id=$1 AND a.kind=$4 ON CONFLICT DO NOTHING`, args...)
	return err
}

func SanitizeItemTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, principal string, item workspace.Item, db ...*kernel.DB) (workspace.Item, []memory.Ref, error) {
	results, err := SanitizeItemsBatchTx(ctx, tx, scope, principal, []workspace.Item{item}, db...)
	if err != nil {
		return item, nil, err
	}
	return results[0].Item, results[0].Dependencies, nil
}

type SanitizedItem struct {
	Withheld     bool
	Item         workspace.Item
	Dependencies []memory.Ref
	repeated     []memory.Ref
}

// References preserves the second pass over an already filtered task. Legacy
// fields can lose a dependency when another run removed their entire contents.
func (s SanitizedItem) References(input workspace.Item) []memory.Ref {
	if s.repeated != nil && input.Notes == s.Item.Notes && input.Body == s.Item.Body &&
		input.Progress == s.Item.Progress && len(input.Checklist) == len(s.Item.Checklist) {
		return s.repeated
	}
	return s.Dependencies
}

type adoption struct {
	kind, id, runID string
	allowed         bool
	refs            []memory.Ref
}

// ItemProvenance collects direct evidence outside adopted artifacts.
func ItemProvenance(clean workspace.Item) []memory.Ref {
	var provenance []memory.Ref
	addSource := func(id string) {
		if id != "" {
			provenance = append(provenance, memory.Ref{ID: memory.ID(id), Kind: memory.SourceKind})
		}
	}
	if clean.Creation != nil {
		for _, id := range clean.Creation.MemoryIDs {
			provenance = append(provenance, memory.Ref{ID: memory.ID(id), Kind: memory.ClaimKind})
		}
		if clean.Creation.Source != nil {
			addSource(clean.Creation.Source.SourceID)
		}
	}
	for _, source := range clean.Sources {
		addSource(source.SourceID)
	}
	for _, revisions := range [][]workspace.Revision{clean.History, clean.Evolution} {
		for _, revision := range revisions {
			addSource(revision.SourceID)
		}
	}
	for _, condition := range clean.Conditions {
		if condition.MetBy != nil {
			addSource(condition.MetBy.SourceID)
		}
	}
	return provenance
}

// SanitizeItemsBatchTx returns one result per input in the same order. Both
// item exclusions and project scopes belong to the destination of each copy.
func SanitizeItemsBatchTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, principal string, items []workspace.Item, db ...*kernel.DB) ([]SanitizedItem, error) {
	results := make([]SanitizedItem, len(items))
	if len(items) == 0 {
		return results, nil
	}
	var ids, projects, ideas, tasks []string
	seen := make(map[string]int, len(items))
	for i, item := range items {
		id := strings.ToLower(item.ID)
		if !memory.ID(id).Valid() {
			return nil, memory.ErrInvalid
		}
		if j, ok := seen[id]; ok {
			other := items[j]
			if other.Kind != item.Kind || other.ProjectID != item.ProjectID || other.IdeaID != item.IdeaID {
				return nil, memory.ErrConflict
			}
			continue
		}
		seen[id] = i
		ids = append(ids, id)
		project := item.ProjectID
		if item.Kind == "project" {
			project = item.ID
		}
		projects = append(projects, project)
		if item.Kind == "task" && item.IdeaID != "" {
			ideas, tasks = append(ideas, item.IdeaID), append(tasks, id)
		}
	}
	// Older promotions retained ideaId but not artifact links. Both repairs
	// must be visible to the following reads in this transaction.
	if err := CopyArtifactFieldsTx(ctx, tx, scope, ideas, tasks, "body", "notes"); err != nil {
		return nil, err
	}
	type fieldBlocks struct {
		ID, Field string
		Blocks    []itemstore.ArtifactBlock
	}
	fields, err := kernel.QueryDocuments[fieldBlocks](ctx, tx, `SELECT jsonb_build_object('id',thing_id,'field',field,'blocks',blocks)
 FROM artifact_fields WHERE owner_id=$1 AND thing_id=ANY($2::uuid[])`, string(scope.OwnerID), ids)
	if err != nil {
		return nil, err
	}
	owned := map[string]map[string][]itemstore.ArtifactBlock{}
	for _, f := range fields {
		if owned[f.ID] == nil {
			owned[f.ID] = map[string][]itemstore.ArtifactBlock{}
		}
		owned[f.ID][f.Field] = f.Blocks
	}
	// Resolve current versions only for the supplied items' dependencies, once
	// for the statement. Materializing every claim here repeated a user-wide
	// scan for each adopted item and each before/after permission check.
	// Source dependencies must still resolve their evidenced claims separately:
	// those claim identities are not direct run dependencies in this CTE.
	rows, err := tx.Query(ctx, `WITH applicable AS MATERIALIZED (
 SELECT claim_id,version FROM applicable_claim_versions($1,now(),now())
 WHERE claim_id=ANY(ARRAY(SELECT d.memory_id FROM run_dependencies d JOIN adopted_artifacts adopted
 ON (adopted.owner_id,adopted.run_id)=(d.owner_id,d.run_id)
 WHERE adopted.owner_id=$1 AND adopted.thing_id=ANY($2::uuid[]))))
 SELECT a.thing_id::text,a.kind,a.artifact_id,a.run_id::text, NOT EXISTS(
        SELECT 1 FROM run_dependencies d LEFT JOIN owner_memory_records r ON (r.owner_id,r.id)=(d.owner_id,d.memory_id)
        WHERE (d.owner_id,d.run_id)=(a.owner_id,a.run_id) AND (r.state IS DISTINCT FROM 'active'
        OR EXISTS(SELECT 1 FROM context_exclusions x WHERE x.owner_id=d.owner_id AND x.thing_id=a.thing_id AND x.memory_id=d.memory_id)
        OR CASE WHEN r.kind='source' THEN d.memory_version IS DISTINCT FROM r.version
        OR NOT (`+TeamSourceVisibleSQL("$1", "d.memory_id", "$3", "a.thing_id")+`) ELSE (
        d.memory_version IS DISTINCT FROM (SELECT v.version FROM applicable v WHERE v.claim_id=d.memory_id)
        OR NOT (`+memoryread.DependencyMemorySQL("d.owner_id", "d.memory_id")+`)
        OR NOT EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=d.owner_id AND g.record_id=d.memory_id AND g.principal_id=$3)
        OR NOT EXISTS(SELECT 1 FROM workspace_agents ag JOIN claim_revisions c ON c.owner_id=ag.owner_id WHERE ag.owner_id=$1 AND ag.id=$3 AND c.claim_id=d.memory_id AND c.version=d.memory_version AND ag.document->'memoryKinds' ? c.nature AND (coalesce(c.scope->>'project_id','')='' OR c.scope->>'project_id'=target.project) AND (`+memoryread.HumanMemorySQL("c")+` OR (ag.document->>'includeInferred')::boolean))
        ) END
        )),coalesce((SELECT jsonb_agg(jsonb_build_object('id',d.memory_id,'version',d.memory_version,'kind',r.kind)) FROM run_dependencies d JOIN owner_memory_records r ON (r.owner_id,r.id)=(d.owner_id,d.memory_id) WHERE (d.owner_id,d.run_id)=(a.owner_id,a.run_id)),'[]'::jsonb)
        FROM adopted_artifacts a JOIN unnest($2::uuid[],$4::text[]) target(thing,project) ON target.thing=a.thing_id
        WHERE a.owner_id=$1`, string(scope.OwnerID), ids, principal, projects)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	adoptions := map[string][]adoption{}
	var sets [][]memory.Ref
	for rows.Next() {
		var thing string
		var a adoption
		if err := rows.Scan(&thing, &a.kind, &a.id, &a.runID, &a.allowed, &a.refs); err != nil {
			return nil, err
		}
		if a.allowed {
			sets = append(sets, a.refs)
		}
		adoptions[thing] = append(adoptions[thing], a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, item := range items {
		sets = append(sets, ItemProvenance(item))
	}
	var vault map[memory.ID]bool
	if !memoryread.CanReadVault(principal, db...) {
		vault, err = memoryread.VaultRefsTx(ctx, tx, nil, scope.OwnerID, principal, sets...)
		if err != nil {
			return nil, err
		}
	}
	for _, group := range adoptions {
		for i, a := range group {
			if a.allowed && len(memoryread.FilterVaultRefs(ctx, a.refs, vault)) != len(a.refs) {
				group[i].allowed = false
			}
		}
	}
	for i, item := range items {
		id := strings.ToLower(item.ID)
		if len(vault) > 0 {
			refs := ItemProvenance(item)
			if len(memoryread.FilterVaultRefs(ctx, refs, vault)) != len(refs) {
				// A title, note or progress field can itself quote the source.
				results[i].Withheld = true
				results[i].Item = workspace.Item{ID: item.ID, Kind: item.Kind, ProjectID: item.ProjectID, Status: item.Status, Version: item.Version, Title: workspace.ReauthorizeTitle}
				continue
			}
		}
		result := sanitize(item, maps.Clone(owned[id]), adoptions[id])
		clean := result.Item
		if item.Kind == "task" && len(result.Dependencies) > 0 &&
			(item.Notes != clean.Notes || item.Body != clean.Body || item.Progress != clean.Progress || len(item.Checklist) != len(clean.Checklist)) {
			result.repeated = sanitize(clean, maps.Clone(owned[id]), adoptions[id]).Dependencies
		}
		results[i] = result
	}
	return results, nil
}

// New fields carry ownership blocks through edits and promotions. Pre-block
// fields are conservatively protected until ownership can be reviewed.
func sanitize(item workspace.Item, owned map[string][]itemstore.ArtifactBlock, adoptions []adoption) SanitizedItem {
	dependencies := []memory.Ref{}
	for _, a := range adoptions {
		kind, id, runID, allowed, refs := a.kind, a.id, a.runID, a.allowed, a.refs
		used := false
		field := kind
		if kind == "task" {
			field = "title"
		}
		if blocks, ok := owned[field]; ok {
			kept := []itemstore.ArtifactBlock{}
			for _, block := range blocks {
				dependent := kernel.OneOf(runID, block.Runs...)
				used = used || dependent
				if allowed || !dependent {
					kept = append(kept, block)
				}
			}
			owned[field] = kept
			if used && allowed {
				dependencies = append(dependencies, refs...)
			}
			continue
		}
		used = access.Withhold(&item, kind, id, allowed)
		if used && allowed {
			dependencies = append(dependencies, refs...)
		}
	}
	for field, blocks := range owned {
		text := itemstore.BlockText(blocks)
		if field == "title" && text == "" {
			text = workspace.ReauthorizeTitle
		}
		itemstore.SetField(&item, field, text)
	}
	return SanitizedItem{Item: item, Dependencies: dependencies}
}

// teamSourceVisibleSQL follows explicit visibility and item exclusions on any
// currently applicable claim evidenced by the source. Its arguments are trusted
// SQL expressions, never request values; category and project filters do not apply.
// Keep the temporal lookup correlated to this source's evidence targets.
// Pulling it into a user-wide join repeated all current claims for each window
// and each source dependency verification. OFFSET 0 preserves the bounded plan.
func TeamSourceVisibleSQL(ownerID, sourceID, principalID, thingID string) string {
	return fmt.Sprintf(`NOT EXISTS (
 SELECT 1 FROM evidence source_evidence
 JOIN LATERAL (
 SELECT current_claim.claim_id,current_claim.version
 FROM applicable_claim_versions(%[1]s,now(),now()) current_claim
 WHERE current_claim.claim_id=source_evidence.target_id OFFSET 0
 ) source_claim ON source_claim.version=source_evidence.target_version
 WHERE source_evidence.owner_id=%[1]s AND source_evidence.source_id=%[2]s
 AND (NOT EXISTS (SELECT 1 FROM record_grants source_grant
  WHERE source_grant.owner_id=source_evidence.owner_id AND source_grant.record_id=source_evidence.target_id AND source_grant.principal_id=%[3]s)
 OR EXISTS (SELECT 1 FROM context_exclusions source_exclusion
  WHERE source_exclusion.owner_id=source_evidence.owner_id AND source_exclusion.memory_id=source_evidence.target_id AND source_exclusion.thing_id=%[4]s::uuid))
)`, ownerID, sourceID, principalID, thingID)
}

// DocumentVisibleSQL checks the evidence of the run that wrote document d.
func DocumentVisibleSQL(agent string, db *kernel.DB) string {
	if memoryread.CanReadVault(agent, db) {
		return "true"
	}
	return `(NOT owner_has_vault_records(d.owner_id) OR NOT EXISTS(SELECT 1 FROM run_dependencies dep JOIN owner_vault_refs v
 ON (v.owner_id,v.id)=(dep.owner_id,dep.memory_id)
 WHERE dep.owner_id=d.owner_id AND dep.run_id=nullif(d.document->>'runId','')::uuid))`
}

func VerifyRunTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, run workspace.Run) error {
	return verify(ctx, tx, scope, run, false)
}

func verify(ctx context.Context, tx pgx.Tx, scope memory.Scope, run workspace.Run, recheck bool) error {
	var item *workspace.Item
	if run.ThingID != "" {
		current, err := itemstore.GetItem(ctx, tx, scope, run.ThingID)
		if err != nil {
			return err
		}
		item = &current
	}
	return access.Verify(ctx, accessUnit{tx: tx, scope: scope}, run, item, recheck)
}

// VerifyRunForItemTx checks a run against the item it serves. access.Verify
// decides; accessUnit reads.
func VerifyRunForItemTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, run workspace.Run, item *workspace.Item) error {
	return access.Verify(ctx, accessUnit{tx: tx, scope: scope}, run, item, false)
}

// accessUnit is the storage of one access check.
type accessUnit struct {
	tx    pgx.Tx
	scope memory.Scope
}

func (u accessUnit) Agent(ctx context.Context, id string) (workspace.Agent, error) {
	return kernel.QueryDocument[workspace.Agent](ctx, u.tx, "SELECT document FROM workspace_agents WHERE owner_id=$1 AND id=$2", string(u.scope.OwnerID), id)
}

func (u accessUnit) Excluded(ctx context.Context, item string) ([]string, error) {
	return kernel.QueryDocuments[string](ctx, u.tx, "SELECT to_jsonb(memory_id::text) FROM context_exclusions WHERE owner_id=$1 AND thing_id=$2", string(u.scope.OwnerID), item)
}

func (u accessUnit) Claims(ctx context.Context, agent string, ids []string) (map[string]access.Claim, error) {
	statuses, err := memoryread.ClaimStatusesTx(ctx, u.tx, u.scope.OwnerID, ids)
	if err != nil {
		return nil, err
	}
	type dependency struct {
		ID                  string
		Version             int
		Nature, Acquisition string
		Scope               map[string]json.RawMessage
	}
	// Resolve applicable versions once, with the grant, revision, nature,
	// inference, and project of every supplied identity.
	rows, err := kernel.QueryDocuments[dependency](ctx, u.tx, `WITH applicable AS MATERIALIZED (
 SELECT claim_id,version FROM applicable_claim_versions($1,now(),now()) WHERE claim_id=ANY($2::uuid[])
) SELECT jsonb_build_object('id',r.id,'version',c.version,'nature',c.nature,'acquisition',c.acquisition,'scope',c.scope)
 FROM applicable a JOIN owner_memory_records r ON r.owner_id=$1 AND r.id=a.claim_id
 JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,a.version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(c.owner_id,c.claim_id,c.version)
 WHERE r.state='active' AND EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=r.owner_id AND g.record_id=r.id AND g.principal_id=$3)`, string(u.scope.OwnerID), ids, agent)
	if err != nil {
		return nil, err
	}
	claims := map[string]access.Claim{}
	for _, d := range rows {
		status := statuses[d.ID]
		claims[d.ID] = access.Claim{Version: d.Version, Nature: d.Nature, Acquisition: d.Acquisition, Scope: d.Scope, AI: status.AI, Retired: status.Retired, KeeperCurrent: status.KeeperCurrent}
	}
	return claims, nil
}

func (u accessUnit) Sources(ctx context.Context, agent string, item *string, ids []string) (map[string]int, error) {
	rows, err := kernel.QueryDocuments[struct {
		ID      string
		Version int
	}](ctx, u.tx, `SELECT jsonb_build_object('id',r.id,'version',r.version)
 FROM owner_memory_records r JOIN record_versions v ON (v.owner_id,v.record_id,v.version)=(r.owner_id,r.id,r.version)
 WHERE r.owner_id=$1 AND r.id=ANY($2::uuid[]) AND r.kind='source' AND r.state='active' AND v.state='active' AND `+TeamSourceVisibleSQL("$1", "r.id", "$3", "$4"), string(u.scope.OwnerID), ids, agent, item)
	if err != nil {
		return nil, err
	}
	sources := map[string]int{}
	for _, source := range rows {
		sources[source.ID] = source.Version
	}
	return sources, nil
}

// A version change alone makes an answer outdated. Recheck every dependency
// against its current version before deciding whether old content is safe to
// retain; a removed grant or deleted dependency must dominate any correction.
func VerifyRunAccessTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, run workspace.Run) error {
	run.ContextVersions = append([]memory.Ref(nil), run.ContextVersions...)
	ids := make([]string, len(run.ContextVersions))
	for i, ref := range run.ContextVersions {
		ids[i] = string(ref.ID)
	}
	rows, err := kernel.QueryDocuments[struct {
		ID      string
		Version int
	}](ctx, tx, `SELECT jsonb_build_object('id',id,'version',version) FROM owner_memory_records WHERE owner_id=$1 AND id=ANY($2::uuid[]) AND state='active'`, string(scope.OwnerID), ids)
	if err != nil {
		return err
	}
	versions := map[string]int{}
	for _, row := range rows {
		versions[row.ID] = row.Version
	}
	for i, ref := range run.ContextVersions {
		version, ok := versions[string(ref.ID)]
		if !ok {
			return memory.ErrConflict
		}
		run.ContextVersions[i].Version = version
	}
	return verify(ctx, tx, scope, run, true)
}

// TeamClaimVisibleSQL applies grants, item exclusions and the destination
// project to a claim_revisions alias before ranking or hydration.
func TeamClaimVisibleSQL(claim, principal, thing string) string {
	return fmt.Sprintf(`EXISTS (SELECT 1 FROM record_grants g WHERE g.owner_id=%[1]s.owner_id AND g.record_id=%[1]s.claim_id AND g.principal_id=%[2]s)
 AND `, claim, principal) + destinationVisibleSQL(claim+".owner_id", claim+".claim_id", claim+".scope", thing)
}

// TeamEvidenceSourceVisibleSQL also checks the source's own file scope and
// the destination of claims supported by the current source version.
func TeamEvidenceSourceVisibleSQL(record, principal, thing string) string {
	owner, id := record+".owner_id", record+".id"
	return TeamSourceVisibleSQL(owner, id, principal, thing) +
		` AND EXISTS(SELECT 1 FROM source_versions file WHERE (file.owner_id,file.source_id,file.version)=(` + owner + "," + id + "," + record + `.version)
 AND ` + destinationVisibleSQL("file.owner_id", "file.source_id", "file.scope", thing) + `)
 AND NOT EXISTS(SELECT 1 FROM evidence ev
 JOIN owner_memory_records cr ON (cr.owner_id,cr.id,cr.version)=(ev.owner_id,ev.target_id,ev.target_version) AND cr.state='active'
 JOIN claim_revisions rev ON (rev.owner_id,rev.claim_id,rev.version)=(cr.owner_id,cr.id,cr.version)
 WHERE (ev.owner_id,ev.source_id,ev.source_version)=(` + owner + "," + id + "," + record + `.version)
 AND (` + destinationVisibleSQL("rev.owner_id", "rev.claim_id", "rev.scope", thing) + `) IS NOT TRUE)`
}

func destinationVisibleSQL(owner, id, scope, thing string) string {
	return fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM context_exclusions ex WHERE ex.owner_id=%[1]s AND ex.thing_id=%[4]s::uuid AND ex.memory_id=%[2]s)
 AND (%[4]s::uuid IS NULL OR coalesce(%[3]s->>'project_id','')='' OR %[3]s->>'project_id'=
 (SELECT CASE WHEN w.kind='project' THEN w.id::text ELSE w.project_id::text END FROM work_items w WHERE w.owner_id=%[1]s AND w.id=%[4]s))`, owner, id, scope, thing)
}
