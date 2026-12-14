package statestore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

var _ workspace.OntologyManager = (*State)(nil)

func isCourseCodeName(name string) bool {
	return workspace.IsCourseCodeName(name)
}

func isGenericDeliverableName(name string) bool {
	return workspace.IsGenericDeliverableName(name)
}

func roleForEntityType(entityType string) string { return workspace.RoleForEntityType(entityType) }
func validEntityKind(k string) bool              { return workspace.ValidEntityKind(k) }
func validRelationType(r string) bool            { return workspace.ValidRelationType(r) }
func kindMergePriority(kind string, hasWorkItem bool) int {
	return workspace.KindMergePriority(kind, hasWorkItem)
}

type auditEntity struct {
	id                        string
	version                   int
	kind                      string
	name                      string
	lowName                   string
	hasWorkItem               bool
	hidden                    bool
	claims                    map[string]bool
	convs                     map[string]bool
	parentID                  string
	degree                    int
	aliases, selectors, roles []string
}

type auditClaim struct {
	id        string
	version   int
	text      string
	convKey   string
	srcTitle  string
	entityIDs []string
	entitySet map[string]bool
}

// AuditOntology runs a deterministic 0-LLM structural health audit over the owner's
// knowledge graph, persists any newly discovered proposals into entity_curation_proposals
// (deduplicated so dismissed/applied items never reappear), and returns health metrics
// plus pending & applied governance proposals.
func (s *State) AuditOntology(ctx context.Context, scope memory.Scope, refresh bool) (workspace.OntologyAuditReport, error) {
	out := workspace.OntologyAuditReport{
		Pending: []workspace.OntologyProposal{},
		Applied: []workspace.OntologyProposal{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	owner := string(scope.OwnerID)

	// Fast read-only path when !refresh and proposals already exist: avoids blocking workspace writes with OwnerLock!
	if !refresh {
		var existingProposalCount int
		if qerr := s.Pool.QueryRow(ctx, `SELECT count(*) FROM entity_curation_proposals WHERE owner_id = $1`, owner).Scan(&existingProposalCount); qerr == nil && existingProposalCount > 0 {
			return s.ReadOntologyReport(ctx, scope)
		}
	}

	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}

		// Always compute fresh live metrics and (when refresh or empty) discover new proposals.
		entities, claims, convEntities, existingRels, err := loadOntologySnapshotTx(ctx, tx, owner)
		if err != nil {
			return err
		}

		var existingProposalCount int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM entity_curation_proposals WHERE owner_id = $1`, owner).Scan(&existingProposalCount); err != nil {
			return err
		}

		// Clean up stale pending proposals whose source/target entity no longer has active claims or was merged.
		if _, err := tx.Exec(ctx, `
DELETE FROM entity_curation_proposals p
WHERE p.owner_id = $1 AND p.state = 'pending'
  AND (
    EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = p.owner_id AND m.merged_id = p.source_entity_id AND m.undone_at IS NULL)
    OR (p.target_entity_id IS NOT NULL AND EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = p.owner_id AND m.merged_id = p.target_entity_id AND m.undone_at IS NULL))
  )`, owner); err != nil {
			return err
		}

		// Also re-generate pending auto_audit proposals cleanly on explicit refresh so improved heuristics replace stale pending ones.
		if refresh {
			if _, err := tx.Exec(ctx, `DELETE FROM entity_curation_proposals WHERE owner_id = $1 AND state = 'pending' AND origin = 'auto_audit'`, owner); err != nil {
				return err
			}
		}

		if refresh || existingProposalCount == 0 {
			if err := discoverAndStoreProposalsTx(ctx, tx, owner, entities, claims, convEntities, existingRels); err != nil {
				return err
			}
		}

		// Compute Ontology Health Metrics.
		out.Metrics = computeOntologyMetrics(entities, existingRels)

		// Load pending & recent applied proposals with hydrated live names/counts.
		pending, applied, dismissed, err := loadProposalsTx(ctx, tx, owner, entities)
		if err != nil {
			return err
		}
		out.Pending = pending
		out.Applied = applied
		out.Dismissed = dismissed
		return nil
	})
	return out, err
}

// ReadOntologyReport never seeds or refreshes proposals, even on a new workspace.
func (s *State) ReadOntologyReport(ctx context.Context, scope memory.Scope) (workspace.OntologyAuditReport, error) {
	var out workspace.OntologyAuditReport
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		entities, _, _, existingRels, err := loadOntologySnapshotTx(ctx, tx, owner)
		if err != nil {
			return err
		}
		out.Metrics = computeOntologyMetrics(entities, existingRels)
		pending, applied, dismissed, err := loadProposalsTx(ctx, tx, owner, entities)
		if err != nil {
			return err
		}
		out.Pending = pending
		out.Applied = applied
		out.Dismissed = dismissed
		return nil
	})
	return out, err
}

func loadOntologySnapshotTx(ctx context.Context, tx pgx.Tx, owner string) (
	map[string]*auditEntity,
	map[string]*auditClaim,
	map[string]map[string]int,
	map[string]string,
	error,
) {
	entities := map[string]*auditEntity{}
	eRows, err := tx.Query(ctx, `
SELECT er.id::text, er.version, ev.entity_type, ev.name,
  (coalesce(ev.disambiguation->>'work_item_id', '') <> '') AS has_work_item,
  (coalesce(ev.disambiguation->>'hidden_in_graph', 'false') = 'true') AS hidden,
  ARRAY(SELECT a.alias FROM aliases a
        WHERE (a.owner_id,a.entity_id,a.entity_version)=(er.owner_id,er.id,er.version)),
  ARRAY(SELECT s.selector_value FROM entity_selectors s
        WHERE (s.owner_id,s.entity_id)=(er.owner_id,er.id) AND ev.entity_type='unknown'
          AND s.selector_kind IN ('email_address','email_domain','url_host'))
FROM memory_records er
JOIN record_versions erver ON (erver.owner_id,erver.record_id,erver.version)=(er.owner_id,er.id,er.version) AND erver.state='active'
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE er.owner_id = $1 AND er.kind = 'entity' AND er.state = 'active'
  AND ev.entity_type IN ('area', 'project', 'person', 'place', 'topic', 'organization', 'unknown')
  AND NOT EXISTS (
    SELECT 1 FROM entity_merges m
    WHERE m.owner_id = er.owner_id AND m.merged_id = er.id AND m.undone_at IS NULL
  )`, owner)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for eRows.Next() {
		var e auditEntity
		if err := eRows.Scan(&e.id, &e.version, &e.kind, &e.name, &e.hasWorkItem, &e.hidden, &e.aliases, &e.selectors); err != nil {
			eRows.Close()
			return nil, nil, nil, nil, err
		}
		e.lowName = strings.ToLower(strings.TrimSpace(e.name))
		e.claims = map[string]bool{}
		e.convs = map[string]bool{}
		entities[e.id] = &e
	}
	if err := eRows.Err(); err != nil {
		eRows.Close()
		return nil, nil, nil, nil, err
	}
	eRows.Close()

	// Load existing active belongs_to / part_of parent links.
	existingParent := map[string]string{}
	rRows, err := tx.Query(ctx, `
SELECT from_entity_id::text, to_entity_id::text
FROM entity_relations
WHERE owner_id = $1 AND undone_at IS NULL AND relation_type IN ('belongs_to', 'part_of')`, owner)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for rRows.Next() {
		var fromID, toID string
		if err := rRows.Scan(&fromID, &toID); err != nil {
			rRows.Close()
			return nil, nil, nil, nil, err
		}
		if _, ok := existingParent[fromID]; !ok {
			existingParent[fromID] = toID
		}
		if e := entities[fromID]; e != nil {
			e.parentID = toID
		}
	}
	if err := rRows.Err(); err != nil {
		rRows.Close()
		return nil, nil, nil, nil, err
	}
	rRows.Close()

	// Load active claims + entity memberships + conversation_key + source title in one materialized pass.
	cRows, err := tx.Query(ctx, `
WITH current_claims AS MATERIALIZED (
  SELECT r.id AS claim_id, r.version AS claim_version, c.subject_id, coalesce(c.value #>> '{}', '') AS text
  FROM memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
),
claim_src AS MATERIALIZED (
  SELECT DISTINCT ON (c.claim_id) c.claim_id,
    coalesce(sc.conversation_key, '') AS conv_key,
    coalesce(sv.title, '') AS src_title
  FROM current_claims c
  JOIN evidence e ON (e.owner_id, e.target_id, e.target_version) = ($1, c.claim_id, c.claim_version)
  LEFT JOIN source_contexts sc ON (sc.owner_id, sc.source_id, sc.source_version) = ($1, e.source_id, e.source_version)
  LEFT JOIN source_versions sv ON (sv.owner_id, sv.source_id, sv.version) = ($1, e.source_id, e.source_version)
  ORDER BY c.claim_id, (coalesce(sc.conversation_key, '') = ''), e.id
),
links AS (
  SELECT c.claim_id, c.claim_version, c.text, cm.entity_id, cm.role
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version)
  UNION
  SELECT c.claim_id, c.claim_version, c.text, c.subject_id AS entity_id, '' AS role
  FROM current_claims c
  WHERE c.subject_id IS NOT NULL
)
SELECT l.claim_id::text, l.claim_version, l.text, l.entity_id::text,
  coalesce(cs.conv_key, ''), coalesce(cs.src_title, ''), l.role
FROM links l
LEFT JOIN claim_src cs ON cs.claim_id = l.claim_id`, owner)
	if err != nil {
		return nil, nil, nil, nil, err
	}

	claims := map[string]*auditClaim{}
	convEntities := map[string]map[string]int{} // convKey -> entityID -> claimCount in conv

	for cRows.Next() {
		var cid, text, eid, convKey, srcTitle, role string
		var cver int
		if err := cRows.Scan(&cid, &cver, &text, &eid, &convKey, &srcTitle, &role); err != nil {
			cRows.Close()
			return nil, nil, nil, nil, err
		}
		e := entities[eid]
		if e == nil {
			continue
		}
		cl := claims[cid]
		if cl == nil {
			cl = &auditClaim{
				id:        cid,
				version:   cver,
				text:      text,
				convKey:   convKey,
				srcTitle:  srcTitle,
				entitySet: map[string]bool{},
			}
			claims[cid] = cl
		}
		if e.kind == "unknown" && role != "" {
			e.roles = append(e.roles, role)
		}
		if cl.entitySet[eid] {
			continue
		}

		cl.entitySet[eid] = true
		cl.entityIDs = append(cl.entityIDs, eid)
		e.claims[cid] = true
		if convKey != "" {
			e.convs[convKey] = true
			if convEntities[convKey] == nil {
				convEntities[convKey] = map[string]int{}
			}
			convEntities[convKey][eid]++
		}
	}
	if err := cRows.Err(); err != nil {
		cRows.Close()
		return nil, nil, nil, nil, err
	}
	cRows.Close()

	// Compute rough claim+conversation degree on active entities.
	neighbors := map[string]map[string]bool{}
	addNeighbor := func(a, b string) {
		if a == b {
			return
		}
		if neighbors[a] == nil {
			neighbors[a] = map[string]bool{}
		}
		neighbors[a][b] = true
	}
	for _, cl := range claims {
		if len(cl.entityIDs) < 2 {
			continue
		}
		for i := 0; i < len(cl.entityIDs); i++ {
			for j := i + 1; j < len(cl.entityIDs); j++ {
				addNeighbor(cl.entityIDs[i], cl.entityIDs[j])
				addNeighbor(cl.entityIDs[j], cl.entityIDs[i])
			}
		}
	}
	for fromID, toID := range existingParent {
		if entities[fromID] != nil && entities[toID] != nil {
			addNeighbor(fromID, toID)
			addNeighbor(toID, fromID)
		}
	}
	for eid, nb := range neighbors {
		if e := entities[eid]; e != nil {
			e.degree = len(nb)
		}
	}

	return entities, claims, convEntities, existingParent, nil
}

func computeOntologyMetrics(entities map[string]*auditEntity, existingParent map[string]string) workspace.OntologyHealthMetrics {
	nodes := make(map[string]workspace.OntologyMetricNode, len(entities))
	for id, e := range entities {
		nodes[id] = workspace.OntologyMetricNode{
			ID:         e.id,
			Kind:       e.kind,
			Name:       e.name,
			LowName:    e.lowName,
			Hidden:     e.hidden,
			ClaimCount: len(e.claims),
			Degree:     e.degree,
		}
	}
	return workspace.ComputeOntologyMetrics(nodes, existingParent)
}

func ontologyIdentities(entities map[string]*auditEntity) []workspace.OntologyIdentity {
	identities := make([]workspace.OntologyIdentity, 0, len(entities))
	for _, e := range entities {
		if !e.hidden {
			identities = append(identities, workspace.OntologyIdentity{ID: e.id, Name: e.name, Kind: e.kind, Claims: len(e.claims), Aliases: e.aliases, Selectors: e.selectors, Roles: e.roles})
		}
	}
	return identities
}

func discoverAndStoreProposalsTx(
	ctx context.Context,
	tx pgx.Tx,
	owner string,
	entities map[string]*auditEntity,
	claims map[string]*auditClaim,
	convEntities map[string]map[string]int,
	existingParent map[string]string,
) error {
	insertProposal := func(dedupeKey, action, srcID, tgtID string, payload workspace.OntologyProposalPayload, reason string, confidence float64) error {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		var tgtArg any
		if tgtID != "" {
			tgtArg = tgtID
		}
		_, err = tx.Exec(ctx, `
INSERT INTO entity_curation_proposals
  (owner_id, id, dedupe_key, action, source_entity_id, target_entity_id, payload, reason, confidence, origin, state)
VALUES ($1, $2, $3, $4, $5::uuid, $6::uuid, $7::jsonb, $8, $9, 'auto_audit', 'pending')
ON CONFLICT (owner_id, dedupe_key) DO NOTHING`,
			owner, string(memory.NewID()), dedupeKey, action, srcID, tgtArg, raw, reason, confidence)
		return err
	}

	for _, p := range workspace.UnknownIdentityProposals(ontologyIdentities(entities)) {
		key := workspace.IdentityProposalKey(p.Action, p.SourceEntityID, p.TargetEntityID, p.Payload.NewType)
		if err := insertProposal(key, p.Action, p.SourceEntityID, p.TargetEntityID, p.Payload, p.Reason, p.Confidence); err != nil {
			return err
		}
	}

	// -------------------------------------------------------------------------
	// Detector A: Cross-type exact duplicates (same lower(trim(name)), different types)
	// -------------------------------------------------------------------------
	byLowName := map[string][]*auditEntity{}
	for _, e := range entities {
		if e.kind == "unknown" || len(e.claims) == 0 || e.hidden || e.lowName == "" {
			continue
		}
		byLowName[e.lowName] = append(byLowName[e.lowName], e)
	}
	for _, group := range byLowName {
		if len(group) < 2 {
			continue
		}
		// Strict total-order ranking so keeper selection is deterministic and transitive:
		// 1. Linked Studios (hasWorkItem) always win
		// 2. Non-'organization' entities beat raw 'organization'
		// 3. Dominant claim mass bucket (log2 scale with kind tie-break) prevents 1-claim entity from absorbing a dominant topic
		// 4. Higher kindMergePriority, then claim count, then stable ID
		mergeRank := func(e *auditEntity) (int, int, int, int, string) {
			wi := 0
			if e.hasWorkItem {
				wi = 1
			}
			nonOrg := 1
			if e.kind == "organization" {
				nonOrg = 0
			}
			c := len(e.claims)
			// Score combines kind priority with logarithmic claim dominance so 10+ claims strictly outranks a 1-claim sibling
			// while keeping comparison strictly transitive (scalar score per entity).
			domScore := kindMergePriority(e.kind, e.hasWorkItem)
			if c >= 5 {
				domScore += int(math.Log2(float64(c)) * 25)
			}
			return wi, nonOrg, domScore, c, e.id
		}
		sort.Slice(group, func(i, j int) bool {
			wiI, orgI, scI, cI, idI := mergeRank(group[i])
			wiJ, orgJ, scJ, cJ, idJ := mergeRank(group[j])
			if wiI != wiJ {
				return wiI > wiJ
			}
			if orgI != orgJ {
				return orgI > orgJ
			}
			if scI != scJ {
				return scI > scJ
			}
			if cI != cJ {
				return cI > cJ
			}
			return idI < idJ
		})
		keeper := group[0]
		for _, dup := range group[1:] {
			if dup.kind == keeper.kind {
				continue
			}
			// Never merge an area into something else or vice-versa unless clear.
			if dup.kind == "area" || keeper.kind == "area" {
				continue
			}
			conf := 0.94
			if dup.kind == "organization" || keeper.kind == "project" {
				conf = 0.96
			}
			reason := workspace.OntologyMergeReason(dup.name, dup.kind, len(dup.claims), keeper.kind, len(keeper.claims))
			dedupe := fmt.Sprintf("merge:%s->%s", dup.id, keeper.id)
			if err := insertProposal(dedupe, "merge", dup.id, keeper.id, workspace.OntologyProposalPayload{}, reason, conf); err != nil {
				return err
			}
		}
	}

	// Build lookup of canonical non-generic parent projects (especially courses & real studios).
	var parentProjectCandidates []*auditEntity
	for _, e := range entities {
		if e.hidden || e.kind != "project" || len(e.claims) < 2 {
			continue
		}
		if isGenericDeliverableName(e.name) {
			continue
		}
		parentProjectCandidates = append(parentProjectCandidates, e)
	}
	sort.Slice(parentProjectCandidates, func(i, j int) bool {
		if len(parentProjectCandidates[i].claims) != len(parentProjectCandidates[j].claims) {
			return len(parentProjectCandidates[i].claims) > len(parentProjectCandidates[j].claims)
		}
		return parentProjectCandidates[i].name < parentProjectCandidates[j].name
	})

	// -------------------------------------------------------------------------
	// Detector B: Generic / Ambiguous Deliverable Splitter (e.g., "A1", "生态海报", "作业")
	// Uses conversation_key + source_versions.title + claim text to route each claim accurately!
	// -------------------------------------------------------------------------
	splitHandled := map[string]bool{}
	for _, e := range entities {
		if e.hidden || e.kind != "project" || len(e.claims) < 2 || existingParent[e.id] != "" {
			continue
		}
		if !isGenericDeliverableName(e.name) {
			continue
		}
		plan := buildSplitPlan(e, entities, claims, convEntities, parentProjectCandidates)
		matchedTotal := 0
		for _, t := range plan.SplitTargets {
			matchedTotal += t.ClaimCount
		}
		if matchedTotal == 0 {
			continue
		}
		ratio := float64(matchedTotal) / float64(len(e.claims))

		if len(plan.SplitTargets) >= 2 && matchedTotal >= 3 && ratio >= 0.30 {
			splitHandled[e.id] = true
			conf := 0.86
			if ratio >= 0.55 {
				conf = 0.93
			}
			reason := workspace.OntologySplitReason(e.name, matchedTotal, len(e.claims), plan.SplitTargets)
			dedupe := fmt.Sprintf("split:%s", e.id)
			if err := insertProposal(dedupe, "split_by_source", e.id, "", plan, reason, conf); err != nil {
				return err
			}
		} else if len(plan.SplitTargets) == 1 && ratio >= 0.45 {
			t := plan.SplitTargets[0]
			splitHandled[e.id] = true
			conf := 0.92
			reason := workspace.OntologyDeliverableReparentReason(e.name, t.ClaimCount, len(e.claims), t.TargetName)
			dedupe := fmt.Sprintf("reparent:%s->%s", e.id, t.TargetEntityID)
			if err := insertProposal(dedupe, "reparent", e.id, t.TargetEntityID, workspace.OntologyProposalPayload{
				RelationType: "belongs_to",
				SharedConvs:  t.ClaimCount,
				TotalConvs:   len(e.claims),
			}, reason, conf); err != nil {
				return err
			}
		}
	}

	// -------------------------------------------------------------------------
	// Detector C: Parent-Child Hierarchy Discovery (Sub-project -> Project, Project -> Area, Person -> Course/Project)
	// -------------------------------------------------------------------------
	for _, e := range entities {
		if e.hidden || len(e.claims) < 2 || existingParent[e.id] != "" || splitHandled[e.id] {
			continue
		}
		if e.kind == "unknown" || e.kind == "area" || e.kind == "place" || e.kind == "organization" {
			continue
		}

		// C1: Check strong single-project conversation dominance (sub-project/topic/person -> parent project/course).
		if len(e.convs) >= 2 && !isCourseCodeName(e.name) {
			bestProjID := ""
			bestShared := 0
			sharedByProj := map[string]int{}
			for convKey := range e.convs {
				for otherID := range convEntities[convKey] {
					if otherID == e.id {
						continue
					}
					other := entities[otherID]
					if other == nil || other.hidden || other.kind != "project" || isGenericDeliverableName(other.name) {
						continue
					}
					// Parent project must be strictly larger or a course code.
					if len(other.claims) < len(e.claims) && !isCourseCodeName(other.name) {
						continue
					}
					sharedByProj[otherID]++
				}
			}
			for pid, sc := range sharedByProj {
				if sc > bestShared || (sc == bestShared && bestProjID != "" && len(entities[pid].claims) > len(entities[bestProjID].claims)) {
					bestShared = sc
					bestProjID = pid
				}
			}
			if bestProjID != "" && bestShared >= 2 {
				dom := float64(bestShared) / float64(len(e.convs))
				threshold := 0.72
				if e.kind == "person" {
					threshold = 0.80
				}
				if dom >= threshold && (e.kind != "person" || len(e.claims) <= 30) {
					parent := entities[bestProjID]
					conf := 0.85 + math.Min(0.09, (dom-threshold)*0.3)
					relType := "belongs_to"
					reason := workspace.OntologyConvReparentReason(e.name, bestShared, len(e.convs), parent.name)
					dedupe := fmt.Sprintf("reparent:%s->%s", e.id, parent.id)
					if err := insertProposal(dedupe, "reparent", e.id, parent.id, workspace.OntologyProposalPayload{
						RelationType: relType,
						SharedConvs:  bestShared,
						TotalConvs:   len(e.convs),
					}, reason, conf); err != nil {
						return err
					}
					continue
				}
			}
		}

		// C2: Top-level project/course -> dominant Area (e.g., CS101 -> 学业, AcmeLabs -> 创业).
		if e.kind == "project" && len(e.claims) >= 4 {
			areaCounts := map[string]int{}
			for cid := range e.claims {
				cl := claims[cid]
				if cl == nil {
					continue
				}
				for _, oid := range cl.entityIDs {
					if oe := entities[oid]; oe != nil && oe.kind == "area" {
						areaCounts[oid]++
					}
				}
			}
			bestArea := ""
			bestCnt := 0
			for aid, cnt := range areaCounts {
				if cnt > bestCnt {
					bestCnt = cnt
					bestArea = aid
				}
			}
			if bestArea != "" {
				dom := float64(bestCnt) / float64(len(e.claims))
				if dom >= 0.72 {
					area := entities[bestArea]
					conf := 0.90
					if dom >= 0.85 {
						conf = 0.94
					}
					reason := workspace.OntologyAreaReparentReason(e.name, dom, area.name)
					dedupe := fmt.Sprintf("reparent:%s->%s", e.id, area.id)
					if err := insertProposal(dedupe, "reparent", e.id, area.id, workspace.OntologyProposalPayload{
						RelationType: "belongs_to",
						SharedConvs:  bestCnt,
						TotalConvs:   len(e.claims),
					}, reason, conf); err != nil {
						return err
					}
				}
			}
		}
	}

	// -------------------------------------------------------------------------
	// Detector D: Isolated 1-claim long-tail clutter (optional hide from graph; never deletes memory!)
	// -------------------------------------------------------------------------
	var isolatedTopics []*auditEntity
	for _, e := range entities {
		if e.hidden || e.kind != "topic" || len(e.claims) != 1 || e.degree > 0 {
			continue
		}
		isolatedTopics = append(isolatedTopics, e)
	}
	sort.Slice(isolatedTopics, func(i, j int) bool {
		if isolatedTopics[i].name != isolatedTopics[j].name {
			return isolatedTopics[i].name < isolatedTopics[j].name
		}
		return isolatedTopics[i].id < isolatedTopics[j].id
	})
	if len(isolatedTopics) > 25 {
		isolatedTopics = isolatedTopics[:25]
	}
	for _, e := range isolatedTopics {
		h := true
		reason := workspace.OntologyHideReason(e.name)
		dedupe := fmt.Sprintf("hide:%s", e.id)
		if err := insertProposal(dedupe, "hide", e.id, "", workspace.OntologyProposalPayload{Hidden: &h}, reason, 0.78); err != nil {
			return err
		}
	}

	return nil
}

func buildSplitPlan(
	src *auditEntity,
	entities map[string]*auditEntity,
	claims map[string]*auditClaim,
	convEntities map[string]map[string]int,
	parentProjects []*auditEntity,
) workspace.OntologyProposalPayload {
	type bucket struct {
		target   *auditEntity
		claimIDs []string
		titles   map[string]bool
	}
	buckets := map[string]*bucket{}
	unmatched := 0

	// Precompute course-code lookup by normalized token.
	projByCode := map[string]*auditEntity{}
	for _, p := range parentProjects {
		if isCourseCodeName(p.name) {
			projByCode[strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(p.name), " ", ""))] = p
		}
	}

	for cid := range src.claims {
		cl := claims[cid]
		if cl == nil {
			continue
		}
		scores := map[string]int{}

		// Signal 1: Explicit course code or project name inside source conversation title (+6).
		if cl.srcTitle != "" {
			lowTitle := strings.ToLower(cl.srcTitle)
			for _, match := range workspace.OntologyCourseCodeRe.FindAllString(cl.srcTitle, -1) {
				code := strings.ToUpper(strings.ReplaceAll(match, " ", ""))
				if p := projByCode[code]; p != nil && p.id != src.id {
					scores[p.id] += 6
				}
			}
			for _, p := range parentProjects {
				if p.id == src.id || len([]rune(p.name)) < 3 {
					continue
				}
				if strings.Contains(lowTitle, p.lowName) {
					scores[p.id] += 5
				}
			}
		}

		// Signal 2: Explicit course code or project name inside claim text (+5).
		if cl.text != "" {
			lowText := strings.ToLower(cl.text)
			for _, match := range workspace.OntologyCourseCodeRe.FindAllString(cl.text, -1) {
				code := strings.ToUpper(strings.ReplaceAll(match, " ", ""))
				if p := projByCode[code]; p != nil && p.id != src.id {
					scores[p.id] += 5
				}
			}
			for _, p := range parentProjects {
				if p.id == src.id || len([]rune(p.name)) < 4 {
					continue
				}
				if strings.Contains(lowText, p.lowName) {
					scores[p.id] += 4
				}
			}
		}

		// Signal 3: Direct claim co-occurrence with another non-generic project (+4).
		for _, oid := range cl.entityIDs {
			if oid == src.id {
				continue
			}
			if oe := entities[oid]; oe != nil && !oe.hidden && oe.kind == "project" && !isGenericDeliverableName(oe.name) {
				scores[oid] += 4
			}
		}

		// Signal 4: Same-conversation sibling project mentions (+3).
		if cl.convKey != "" {
			for oid, cnt := range convEntities[cl.convKey] {
				if oid == src.id {
					continue
				}
				if oe := entities[oid]; oe != nil && !oe.hidden && oe.kind == "project" && !isGenericDeliverableName(oe.name) {
					scores[oid] += 2 + min(3, cnt)
				}
			}
		}

		bestID := ""
		bestScore := 0
		for pid, sc := range scores {
			if sc > bestScore || (sc == bestScore && bestID != "" && len(entities[pid].claims) > len(entities[bestID].claims)) {
				bestScore = sc
				bestID = pid
			}
		}
		if bestID == "" || bestScore < 3 {
			unmatched++
			continue
		}
		b := buckets[bestID]
		if b == nil {
			b = &bucket{target: entities[bestID], titles: map[string]bool{}}
			buckets[bestID] = b
		}
		b.claimIDs = append(b.claimIDs, cid)
		if cl.srcTitle != "" {
			b.titles[cl.srcTitle] = true
		}
	}

	var targets []workspace.SplitTargetPreview
	for _, b := range buckets {
		sort.Strings(b.claimIDs)
		var titles []string
		for t := range b.titles {
			titles = append(titles, t)
		}
		sort.Strings(titles)
		if len(titles) > 3 {
			titles = titles[:3]
		}
		targets = append(targets, workspace.SplitTargetPreview{
			TargetEntityID:     b.target.id,
			TargetName:         b.target.name,
			TargetKind:         b.target.kind,
			ClaimCount:         len(b.claimIDs),
			ClaimIDs:           b.claimIDs,
			ConversationTitles: titles,
		})
	}
	sort.Slice(targets, func(i, j int) bool {
		if targets[i].ClaimCount != targets[j].ClaimCount {
			return targets[i].ClaimCount > targets[j].ClaimCount
		}
		return targets[i].TargetName < targets[j].TargetName
	})

	return workspace.OntologyProposalPayload{
		SplitTargets:   targets,
		UnmatchedCount: unmatched,
	}
}

func loadProposalsTx(ctx context.Context, tx pgx.Tx, owner string, entities map[string]*auditEntity) ([]workspace.OntologyProposal, []workspace.OntologyProposal, int, error) {
	rows, err := tx.Query(ctx, `
SELECT p.id::text, p.action, p.source_entity_id::text, coalesce(p.target_entity_id::text, ''),
  p.payload, p.reason, p.confidence, p.origin, p.state, p.created_at, p.applied_at, p.undone_at,
  coalesce(sev.name, ''), coalesce(sev.entity_type, ''),
  coalesce(tev.name, ''), coalesce(tev.entity_type, '')
FROM (
 SELECT * FROM entity_curation_proposals WHERE owner_id=$1 AND state='pending'
 UNION ALL
 (SELECT * FROM entity_curation_proposals WHERE owner_id=$1 AND state='applied'
  ORDER BY applied_at DESC LIMIT 1024)
) p
LEFT JOIN memory_records sr ON (sr.owner_id, sr.id) = (p.owner_id, p.source_entity_id)
LEFT JOIN entity_versions sev ON (sev.owner_id, sev.entity_id, sev.version) = (sr.owner_id, sr.id, sr.version)
LEFT JOIN memory_records tr ON (tr.owner_id, tr.id) = (p.owner_id, p.target_entity_id)
LEFT JOIN entity_versions tev ON (tev.owner_id, tev.entity_id, tev.version) = (tr.owner_id, tr.id, tr.version)
ORDER BY
  CASE p.state WHEN 'pending' THEN 0 ELSE 1 END,
  CASE WHEN p.state='applied' THEN p.applied_at END DESC,
  CASE p.action WHEN 'retype' THEN 0 WHEN 'split_by_source' THEN 1 WHEN 'merge' THEN 2 WHEN 'reparent' THEN 3 ELSE 5 END,
  p.confidence DESC,
  p.created_at DESC`, owner)
	if err != nil {
		return nil, nil, 0, err
	}
	defer rows.Close()

	pending := []workspace.OntologyProposal{}
	applied := []workspace.OntologyProposal{}
	for rows.Next() {
		var p workspace.OntologyProposal
		var rawPayload []byte
		var createdAt time.Time
		var appliedAt, undoneAt *time.Time
		if err := rows.Scan(
			&p.ID, &p.Action, &p.SourceEntityID, &p.TargetEntityID,
			&rawPayload, &p.Reason, &p.Confidence, &p.Origin, &p.State, &createdAt, &appliedAt, &undoneAt,
			&p.SourceName, &p.SourceKind, &p.TargetName, &p.TargetKind,
		); err != nil {
			return nil, nil, 0, err
		}
		_ = json.Unmarshal(rawPayload, &p.Payload)
		p.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		if appliedAt != nil {
			p.AppliedAt = appliedAt.UTC().Format(time.RFC3339)
		}
		if undoneAt != nil {
			p.UndoneAt = undoneAt.UTC().Format(time.RFC3339)
		}
		if se := entities[p.SourceEntityID]; se != nil {
			p.SourceCount = len(se.claims)
		}
		if te := entities[p.TargetEntityID]; te != nil {
			p.TargetCount = len(te.claims)
		}
		switch p.State {
		case "pending":
			pending = append(pending, p)
		case "applied":
			applied = append(applied, p)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, 0, err
	}
	var dismissed int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM entity_curation_proposals WHERE owner_id = $1 AND state = 'dismissed'`, owner).Scan(&dismissed); err != nil {
		return nil, nil, 0, err
	}
	return pending, applied, dismissed, nil
}

// -----------------------------------------------------------------------------
// Reversible Governance Execution & Undo Engine
// -----------------------------------------------------------------------------

type governanceSnapshot struct {
	Action string `json:"action"`
	// Reparent snapshot
	PrevParentID string `json:"prevParentId,omitempty"`
	PrevRelType  string `json:"prevRelType,omitempty"`
	NewParentID  string `json:"newParentId,omitempty"`
	NewRelType   string `json:"newRelType,omitempty"`
	// Merge snapshot
	MergedID        string             `json:"mergedId,omitempty"`
	KeptID          string             `json:"keptId,omitempty"`
	KeptVersion     int                `json:"keptVersion,omitempty"`
	KeptRole        string             `json:"keptRole,omitempty"`
	Subjects        []govClaimRef      `json:"subjects,omitempty"`
	Mentions        []govMentionChange `json:"mentions,omitempty"`
	AddedAliases    []string           `json:"addedAliases,omitempty"`
	MergedRelations []govRelationRef   `json:"mergedRelations,omitempty"`
	// Split-by-source snapshot
	SplitMoves    []govSplitMove        `json:"splitMoves,omitempty"`
	SplitSubjects []govSplitSubjectMove `json:"splitSubjects,omitempty"`
	PrevHidden    *bool                 `json:"prevHidden,omitempty"`
	// Retype snapshot
	EntityVersion int                `json:"entityVersion,omitempty"`
	OldType       string             `json:"oldType,omitempty"`
	NewType       string             `json:"newType,omitempty"`
	OldRoles      []govMentionChange `json:"oldRoles,omitempty"`
}

type govRelationRef struct {
	UpdatedAt    *time.Time `json:"updatedAt,omitempty"`
	FromEntityID string     `json:"fromEntityId"`
	ToEntityID   string     `json:"toEntityId"`
	RelationType string     `json:"relationType"`
}

type govSplitSubjectMove struct {
	ClaimID        string `json:"claimId"`
	Version        int    `json:"version"`
	TargetEntityID string `json:"targetEntityId"`
}

type govClaimRef struct {
	ClaimID string `json:"claimId"`
	Version int    `json:"version"`
}

type govMentionChange struct {
	ClaimID    string `json:"claimId"`
	Version    int    `json:"version"`
	Role       string `json:"role"`
	KeptBefore bool   `json:"keptBefore,omitempty"`
}

type govSplitMove struct {
	ClaimID        string `json:"claimId"`
	Version        int    `json:"version"`
	SourceRole     string `json:"sourceRole"`
	TargetEntityID string `json:"targetEntityId"`
	TargetRole     string `json:"targetRole"`
	TargetExisted  bool   `json:"targetExisted"`
}

func (s *State) ApplyOntologyProposal(ctx context.Context, scope memory.Scope, proposalID string) (workspace.OntologyProposal, error) {
	var out workspace.OntologyProposal
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(proposalID).Valid() {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		var err error
		out, err = applyProposalTx(ctx, tx, owner, proposalID)
		return err
	})
	return out, err
}

func (s *State) ApplyOntologyProposalsBatch(ctx context.Context, scope memory.Scope, req workspace.OntologyBatchApplyRequest) (workspace.OntologyBatchApplyResult, error) {
	out := workspace.OntologyBatchApplyResult{Items: []workspace.OntologyProposal{}}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		var ids []string
		if len(req.ProposalIDs) > 0 {
			for _, id := range req.ProposalIDs {
				if memory.ID(id).Valid() {
					ids = append(ids, id)
				}
			}
		} else {
			minConf := req.MinConfidence
			if minConf <= 0 {
				minConf = 0.88
			}
			var actionFilter []string
			for _, a := range req.Actions {
				actionFilter = append(actionFilter, a)
			}
			rows, err := tx.Query(ctx, `
SELECT id::text
FROM entity_curation_proposals
WHERE owner_id = $1 AND state = 'pending' AND confidence >= $2
  AND ($3::text[] IS NULL OR cardinality($3::text[]) = 0 OR action = ANY($3::text[]))
ORDER BY
  CASE action WHEN 'retype' THEN 0 WHEN 'split_by_source' THEN 1 WHEN 'merge' THEN 2 WHEN 'reparent' THEN 3 ELSE 5 END,
  confidence DESC, created_at
LIMIT 512`, owner, minConf, actionFilter)
			if err != nil {
				return err
			}
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					rows.Close()
					return err
				}
				ids = append(ids, id)
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			rows.Close()
		}

		for idx, id := range ids {
			sp := fmt.Sprintf("sp_ont_batch_%d", idx)
			if _, err := tx.Exec(ctx, "SAVEPOINT "+sp); err != nil {
				return err
			}
			item, err := applyProposalTx(ctx, tx, owner, id)
			if err != nil {
				if _, rerr := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT "+sp); rerr != nil {
					return rerr
				}
				_, _ = tx.Exec(ctx, "RELEASE SAVEPOINT "+sp)
				out.Skipped++
				continue
			}
			if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT "+sp); err != nil {
				return err
			}
			out.Applied++
			out.Items = append(out.Items, item)
		}
		return nil
	})
	return out, err
}

func (s *State) DismissOntologyProposal(ctx context.Context, scope memory.Scope, proposalID string) (workspace.OntologyProposal, error) {
	var out workspace.OntologyProposal
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(proposalID).Valid() {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
UPDATE entity_curation_proposals
SET state = 'dismissed', updated_at = now()
WHERE owner_id = $1 AND id = $2::uuid AND state = 'pending'`, owner, proposalID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return memory.ErrNotFound
		}
		out, err = readSingleProposalTx(ctx, tx, owner, proposalID)
		return err
	})
	return out, err
}

func (s *State) UndoOntologyProposal(ctx context.Context, scope memory.Scope, proposalID string) (workspace.OntologyProposal, error) {
	var out workspace.OntologyProposal
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(proposalID).Valid() {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		var action, srcID, state string
		var rawSnap []byte
		err := tx.QueryRow(ctx, `
SELECT action, source_entity_id::text, state, snapshot
FROM entity_curation_proposals
WHERE owner_id = $1 AND id = $2::uuid
FOR UPDATE`, owner, proposalID).Scan(&action, &srcID, &state, &rawSnap)
		if errors.Is(err, pgx.ErrNoRows) {
			return memory.ErrNotFound
		}
		if err != nil {
			return err
		}
		if state != "applied" {
			return memory.ErrInvalid
		}
		var snap governanceSnapshot
		if err := json.Unmarshal(rawSnap, &snap); err != nil {
			return err
		}

		if action == "merge" || action == "retype" {
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", owner+":entities"); err != nil {
				return err
			}
			// A later merge can reuse an alias or mention created by this
			// proposal. Undo dependent changes in reverse application order.
			var dependent bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM entity_curation_proposals p
 JOIN entity_curation_proposals later ON later.owner_id=p.owner_id
 WHERE p.owner_id=$1 AND p.id=$2 AND later.state='applied'
 AND later.applied_at>p.applied_at AND later.action IN ('merge','retype')
 AND (later.source_entity_id IN (p.source_entity_id,p.target_entity_id)
 OR later.target_entity_id IN (p.source_entity_id,p.target_entity_id)))`, owner, proposalID).Scan(&dependent); err != nil {
				return err
			}
			if dependent {
				return memory.ErrConflict
			}
		}

		switch action {
		case "reparent":
			if snap.NewParentID != "" {
				if _, err := tx.Exec(ctx, `
UPDATE entity_relations SET undone_at = now(), updated_at = now()
WHERE owner_id = $1 AND from_entity_id = $2::uuid AND to_entity_id = $3::uuid AND relation_type = $4`,
					owner, srcID, snap.NewParentID, snap.NewRelType); err != nil {
					return err
				}
			}
			if snap.PrevParentID != "" {
				prevType := snap.PrevRelType
				if prevType == "" {
					prevType = "belongs_to"
				}
				// Ensure restoring previous parent does not leave two simultaneous active hierarchy parents.
				if prevType == "belongs_to" || prevType == "part_of" {
					if _, err := tx.Exec(ctx, `
UPDATE entity_relations SET undone_at = now(), updated_at = now()
WHERE owner_id = $1 AND from_entity_id = $2::uuid AND undone_at IS NULL AND relation_type IN ('belongs_to', 'part_of')`,
						owner, srcID); err != nil {
						return err
					}
				}
				if _, err := tx.Exec(ctx, `
INSERT INTO entity_relations (owner_id, from_entity_id, to_entity_id, relation_type, origin, undone_at, updated_at)
VALUES ($1, $2::uuid, $3::uuid, $4, 'manual', NULL, now())
ON CONFLICT (owner_id, from_entity_id, to_entity_id, relation_type)
DO UPDATE SET undone_at = NULL, updated_at = now()`,
					owner, srcID, snap.PrevParentID, prevType); err != nil {
					return err
				}
			}

		case "merge":
			// Restore subjects, mentions (role-scoped), aliases, relations, and mark entity_merges undone.
			for _, sub := range snap.Subjects {
				tag, err := tx.Exec(ctx, `
UPDATE claim_revisions SET subject_id = $3::uuid
WHERE owner_id = $1 AND claim_id = $2::uuid AND version = $4 AND subject_id=$5::uuid`,
					owner, sub.ClaimID, snap.MergedID, sub.Version, snap.KeptID)
				if err != nil {
					return err
				}
				if tag.RowsAffected() != 1 {
					return memory.ErrConflict
				}
			}
			for _, mc := range snap.Mentions {
				if !mc.KeptBefore {
					if snap.KeptRole != "" {
						if _, err := tx.Exec(ctx, `
DELETE FROM claim_mentions
WHERE owner_id = $1 AND claim_id = $2::uuid AND claim_version = $3 AND entity_id = $4::uuid AND role = $5`,
							owner, mc.ClaimID, mc.Version, snap.KeptID, snap.KeptRole); err != nil {
							return err
						}
					} else {
						if _, err := tx.Exec(ctx, `
DELETE FROM claim_mentions
WHERE owner_id = $1 AND claim_id = $2::uuid AND claim_version = $3 AND entity_id = $4::uuid`,
							owner, mc.ClaimID, mc.Version, snap.KeptID); err != nil {
							return err
						}
					}
				}
				if _, err := tx.Exec(ctx, `
INSERT INTO claim_mentions (owner_id, claim_id, claim_version, entity_id, role)
VALUES ($1, $2::uuid, $3, $4::uuid, $5)
ON CONFLICT DO NOTHING`,
					owner, mc.ClaimID, mc.Version, snap.MergedID, mc.Role); err != nil {
					return err
				}
			}
			for _, al := range snap.AddedAliases {
				if _, err := tx.Exec(ctx, `
DELETE FROM aliases WHERE owner_id = $1 AND entity_id = $2::uuid AND alias = $3
 AND entity_version=coalesce(nullif($4::int,0),(SELECT version FROM memory_records WHERE owner_id=$1 AND id=$2::uuid))`,
					owner, snap.KeptID, al, snap.KeptVersion); err != nil {
					return err
				}
			}
			for _, rel := range snap.MergedRelations {
				if _, err := tx.Exec(ctx, `
UPDATE entity_relations SET undone_at = NULL, updated_at = coalesce($5::timestamptz,now())
WHERE owner_id = $1 AND from_entity_id = $2::uuid AND to_entity_id = $3::uuid AND relation_type = $4 AND undone_at IS NOT NULL`,
					owner, rel.FromEntityID, rel.ToEntityID, rel.RelationType, rel.UpdatedAt); err != nil {
					return err
				}
			}
			tag, err := tx.Exec(ctx, `UPDATE entity_merges SET undone_at=now()
 WHERE owner_id=$1 AND merged_id=$2 AND kept_id=$3 AND rule=99 AND undone_at IS NULL`, owner, snap.MergedID, snap.KeptID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return memory.ErrConflict
			}

		case "split_by_source":
			for _, mv := range snap.SplitMoves {
				if !mv.TargetExisted {
					if _, err := tx.Exec(ctx, `
DELETE FROM claim_mentions
WHERE owner_id = $1 AND claim_id = $2::uuid AND claim_version = $3 AND entity_id = $4::uuid AND role = $5`,
						owner, mv.ClaimID, mv.Version, mv.TargetEntityID, mv.TargetRole); err != nil {
						return err
					}
				}
				if _, err := tx.Exec(ctx, `
INSERT INTO claim_mentions (owner_id, claim_id, claim_version, entity_id, role)
VALUES ($1, $2::uuid, $3, $4::uuid, $5)
ON CONFLICT DO NOTHING`,
					owner, mv.ClaimID, mv.Version, srcID, mv.SourceRole); err != nil {
					return err
				}
			}
			for _, sm := range snap.SplitSubjects {
				if _, err := tx.Exec(ctx, `
UPDATE claim_revisions SET subject_id = $3::uuid
WHERE owner_id = $1 AND claim_id = $2::uuid AND version = $4 AND subject_id = $5::uuid`,
					owner, sm.ClaimID, srcID, sm.Version, sm.TargetEntityID); err != nil {
					return err
				}
			}
			if snap.PrevHidden != nil {
				if err := setEntityHiddenTx(ctx, tx, owner, srcID, *snap.PrevHidden); err != nil {
					return err
				}
			}

		case "retype":
			if snap.OldType != "" {
				// Neither direction rewrites disambiguation, including source_id.
				tag, err := tx.Exec(ctx, `UPDATE entity_versions ev SET entity_type=$3
 FROM memory_records r WHERE (ev.owner_id,ev.entity_id,ev.version)=(r.owner_id,r.id,r.version)
 AND ev.owner_id=$1 AND ev.entity_id=$2 AND ev.entity_type=$4 AND ($5::int=0 OR ev.version=$5)`, owner, srcID, snap.OldType, snap.NewType, snap.EntityVersion)
				if err != nil {
					return err
				}
				if tag.RowsAffected() != 1 {
					return memory.ErrConflict
				}
				// Restore ONLY the snapshotted claim mentions so newly extracted mentions after retype are preserved!
				newRole := roleForEntityType(snap.NewType)
				for _, mc := range snap.OldRoles {
					if newRole != "" && newRole != mc.Role {
						if _, err := tx.Exec(ctx, `
DELETE FROM claim_mentions
WHERE owner_id = $1 AND claim_id = $2::uuid AND claim_version = $3 AND entity_id = $4::uuid AND role = $5`,
							owner, mc.ClaimID, mc.Version, srcID, newRole); err != nil {
							return err
						}
					}
				}
				// Insert after all deletes: the original set can contain the new role too.
				for _, mc := range snap.OldRoles {
					if _, err := tx.Exec(ctx, `
INSERT INTO claim_mentions (owner_id, claim_id, claim_version, entity_id, role)
VALUES ($1, $2::uuid, $3, $4::uuid, $5) ON CONFLICT DO NOTHING`,
						owner, mc.ClaimID, mc.Version, srcID, mc.Role); err != nil {
						return err
					}
				}
			}

		case "hide":
			prev := false
			if snap.PrevHidden != nil {
				prev = *snap.PrevHidden
			}
			if err := setEntityHiddenTx(ctx, tx, owner, srcID, prev); err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx, `
UPDATE entity_curation_proposals
SET state = 'undone', undone_at = now(), updated_at = now()
WHERE owner_id = $1 AND id = $2::uuid`, owner, proposalID); err != nil {
			return err
		}
		out, err = readSingleProposalTx(ctx, tx, owner, proposalID)
		return err
	})
	return out, err
}

func applyProposalTx(ctx context.Context, tx pgx.Tx, owner, proposalID string) (workspace.OntologyProposal, error) {
	var action, srcID, tgtID, state string
	var rawPayload []byte
	err := tx.QueryRow(ctx, `
SELECT action, source_entity_id::text, coalesce(target_entity_id::text, ''), payload, state
FROM entity_curation_proposals
WHERE owner_id = $1 AND id = $2::uuid
FOR UPDATE`, owner, proposalID).Scan(&action, &srcID, &tgtID, &rawPayload, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return workspace.OntologyProposal{}, memory.ErrNotFound
	}
	if err != nil {
		return workspace.OntologyProposal{}, err
	}
	if state != "pending" {
		return workspace.OntologyProposal{}, memory.ErrInvalid
	}
	var payload workspace.OntologyProposalPayload
	if err := json.Unmarshal(rawPayload, &payload); err != nil {
		return workspace.OntologyProposal{}, err
	}

	// Validate the saved preconditions inside the same transaction as the
	// snapshot. Another request can change a type while the model is running.
	if payload.ExpectedSourceKind != "" {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", owner+":entities"); err != nil {
			return workspace.OntologyProposal{}, err
		}
		for _, ref := range []struct{ id, kind string }{{srcID, payload.ExpectedSourceKind}, {tgtID, payload.ExpectedTargetKind}} {
			if ref.kind == "" {
				continue
			}
			var current bool
			err := tx.QueryRow(ctx, `SELECT true FROM memory_records r
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(r.owner_id,r.id,r.version)
 WHERE r.owner_id=$1 AND r.id=$2 AND r.state='active' AND rv.state='active'
 AND ev.entity_type=$3 AND coalesce(ev.disambiguation->>'hidden_in_graph','false')<>'true'
 FOR UPDATE OF r,ev`, owner, ref.id, ref.kind).Scan(&current)
			if errors.Is(err, pgx.ErrNoRows) {
				return workspace.OntologyProposal{}, memory.ErrConflict
			}
			if err != nil {
				return workspace.OntologyProposal{}, err
			}
		}
	}

	var snap governanceSnapshot
	switch action {
	case "reparent":
		relType := payload.RelationType
		if !validRelationType(relType) {
			relType = "belongs_to"
		}
		snap, err = execReparentTx(ctx, tx, owner, srcID, tgtID, relType, "auto_context", "ontology_curator")
	case "merge":
		snap, err = execCrossTypeMergeTx(ctx, tx, owner, srcID, tgtID)
	case "split_by_source":
		snap, err = execSplitBySourceTx(ctx, tx, owner, srcID, payload.SplitTargets)
	case "retype":
		snap, err = execRetypeTx(ctx, tx, owner, srcID, payload.NewType)
	case "hide":
		hidden := true
		if payload.Hidden != nil {
			hidden = *payload.Hidden
		}
		snap, err = execSetHiddenTx(ctx, tx, owner, srcID, hidden)
	default:
		return workspace.OntologyProposal{}, memory.ErrInvalid
	}
	if err != nil {
		return workspace.OntologyProposal{}, err
	}

	rawSnap, err := json.Marshal(snap)
	if err != nil {
		return workspace.OntologyProposal{}, err
	}
	if _, err := tx.Exec(ctx, `
UPDATE entity_curation_proposals
SET state = 'applied', snapshot = $3::jsonb, applied_at = clock_timestamp(), updated_at = now()
WHERE owner_id = $1 AND id = $2::uuid`, owner, proposalID, rawSnap); err != nil {
		return workspace.OntologyProposal{}, err
	}
	// Record in canonical action_log for complete observability.
	if err := ensureOwnerTx(ctx, tx, owner); err != nil {
		return workspace.OntologyProposal{}, err
	}
	changes := kernel.JSON([]map[string]any{{"table": "entity_curation_proposals", "id": proposalID, "action": action, "source": srcID, "target": tgtID}})
	if _, err := tx.Exec(ctx, `INSERT INTO action_log (owner_id, id, source, summary, changes) VALUES ($1, $2, 'command', $3, $4)`,
		owner, string(memory.NewID()), workspace.OntologyActionSummary(action), changes); err != nil {
		return workspace.OntologyProposal{}, err
	}

	return readSingleProposalTx(ctx, tx, owner, proposalID)
}

func readSingleProposalTx(ctx context.Context, tx pgx.Tx, owner, proposalID string) (workspace.OntologyProposal, error) {
	var p workspace.OntologyProposal
	var rawPayload []byte
	var createdAt time.Time
	var appliedAt, undoneAt *time.Time
	err := tx.QueryRow(ctx, `
SELECT p.id::text, p.action, p.source_entity_id::text, coalesce(p.target_entity_id::text, ''),
  p.payload, p.reason, p.confidence, p.origin, p.state, p.created_at, p.applied_at, p.undone_at,
  coalesce(sev.name, ''), coalesce(sev.entity_type, ''),
  coalesce(tev.name, ''), coalesce(tev.entity_type, '')
FROM entity_curation_proposals p
LEFT JOIN memory_records sr ON (sr.owner_id, sr.id) = (p.owner_id, p.source_entity_id)
LEFT JOIN entity_versions sev ON (sev.owner_id, sev.entity_id, sev.version) = (sr.owner_id, sr.id, sr.version)
LEFT JOIN memory_records tr ON (tr.owner_id, tr.id) = (p.owner_id, p.target_entity_id)
LEFT JOIN entity_versions tev ON (tev.owner_id, tev.entity_id, tev.version) = (tr.owner_id, tr.id, tr.version)
WHERE p.owner_id = $1 AND p.id = $2::uuid`, owner, proposalID).Scan(
		&p.ID, &p.Action, &p.SourceEntityID, &p.TargetEntityID,
		&rawPayload, &p.Reason, &p.Confidence, &p.Origin, &p.State, &createdAt, &appliedAt, &undoneAt,
		&p.SourceName, &p.SourceKind, &p.TargetName, &p.TargetKind,
	)
	if err != nil {
		return p, err
	}
	_ = json.Unmarshal(rawPayload, &p.Payload)
	p.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	if appliedAt != nil {
		p.AppliedAt = appliedAt.UTC().Format(time.RFC3339)
	}
	if undoneAt != nil {
		p.UndoneAt = undoneAt.UTC().Format(time.RFC3339)
	}
	return p, nil
}

// -----------------------------------------------------------------------------
// Direct Manual Entity Governance Operations (accessible right from Node Drawer)
// -----------------------------------------------------------------------------

func (s *State) ReparentEntity(ctx context.Context, scope memory.Scope, entityID string, req workspace.EntityReparentRequest) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	if !memory.ID(entityID).Valid() {
		return memory.ErrInvalid
	}
	if req.ParentEntityID != "" && !memory.ID(req.ParentEntityID).Valid() {
		return memory.ErrInvalid
	}
	relType := req.RelationType
	if relType == "" {
		relType = "belongs_to"
	}
	if !validRelationType(relType) {
		return memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		_, err := execReparentTx(ctx, tx, owner, entityID, req.ParentEntityID, relType, "manual", req.Note)
		return err
	})
}

func (s *State) MergeEntityGovernance(ctx context.Context, scope memory.Scope, sourceEntityID string, req workspace.EntityMergeRequest) (workspace.OntologyProposal, error) {
	var out workspace.OntologyProposal
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(sourceEntityID).Valid() || !memory.ID(req.TargetEntityID).Valid() || sourceEntityID == req.TargetEntityID {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		snap, err := execCrossTypeMergeTx(ctx, tx, owner, sourceEntityID, req.TargetEntityID)
		if err != nil {
			return err
		}
		rawSnap, _ := json.Marshal(snap)
		pid := string(memory.NewID())
		reason := req.Reason
		if reason == "" {
			reason = workspace.OntologyManualMergeReason()
		}
		dedupe := fmt.Sprintf("manual_merge:%s->%s:%s", sourceEntityID, req.TargetEntityID, pid[:8])
		if _, err := tx.Exec(ctx, `
INSERT INTO entity_curation_proposals
  (owner_id, id, dedupe_key, action, source_entity_id, target_entity_id, payload, reason, confidence, origin, state, snapshot, applied_at)
VALUES ($1, $2::uuid, $3, 'merge', $4::uuid, $5::uuid, '{}'::jsonb, $6, 1.0, 'manual', 'applied', $7::jsonb, now())`,
			owner, pid, dedupe, sourceEntityID, req.TargetEntityID, reason, rawSnap); err != nil {
			return err
		}
		out, err = readSingleProposalTx(ctx, tx, owner, pid)
		return err
	})
	return out, err
}

func (s *State) RetypeEntity(ctx context.Context, scope memory.Scope, entityID string, req workspace.EntityRetypeRequest) (workspace.OntologyProposal, error) {
	var out workspace.OntologyProposal
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(entityID).Valid() || !validEntityKind(req.EntityType) {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		snap, err := execRetypeTx(ctx, tx, owner, entityID, req.EntityType)
		if err != nil {
			return err
		}
		rawSnap, _ := json.Marshal(snap)
		rawPayload, _ := json.Marshal(workspace.OntologyProposalPayload{NewType: req.EntityType})
		pid := string(memory.NewID())
		dedupe := fmt.Sprintf("manual_retype:%s->%s:%s", entityID, req.EntityType, pid[:8])
		if _, err := tx.Exec(ctx, `
INSERT INTO entity_curation_proposals
  (owner_id, id, dedupe_key, action, source_entity_id, payload, reason, confidence, origin, state, snapshot, applied_at)
VALUES ($1, $2::uuid, $3, 'retype', $4::uuid, $5::jsonb, $6, 1.0, 'manual', 'applied', $7::jsonb, now())`,
			owner, pid, dedupe, entityID, rawPayload, workspace.OntologyManualRetypeReason(req.EntityType), rawSnap); err != nil {
			return err
		}
		out, err = readSingleProposalTx(ctx, tx, owner, pid)
		return err
	})
	return out, err
}

func (s *State) SetEntityVisibility(ctx context.Context, scope memory.Scope, entityID string, hidden bool) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	if !memory.ID(entityID).Valid() {
		return memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		_, err := execSetHiddenTx(ctx, tx, owner, entityID, hidden)
		return err
	})
}

func (s *State) SplitEntityBySource(ctx context.Context, scope memory.Scope, entityID string) (workspace.OntologyProposal, error) {
	var out workspace.OntologyProposal
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(entityID).Valid() {
		return out, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		entities, claims, convEntities, _, err := loadOntologySnapshotTx(ctx, tx, owner)
		if err != nil {
			return err
		}
		src := entities[entityID]
		if src == nil {
			return memory.ErrNotFound
		}
		var parentProjects []*auditEntity
		for _, e := range entities {
			if !e.hidden && e.kind == "project" && e.id != entityID && !isGenericDeliverableName(e.name) && len(e.claims) >= 1 {
				parentProjects = append(parentProjects, e)
			}
		}
		plan := buildSplitPlan(src, entities, claims, convEntities, parentProjects)
		if len(plan.SplitTargets) == 0 {
			return memory.ErrInvalid
		}
		snap, err := execSplitBySourceTx(ctx, tx, owner, entityID, plan.SplitTargets)
		if err != nil {
			return err
		}
		rawSnap, _ := json.Marshal(snap)
		rawPayload, _ := json.Marshal(plan)
		pid := string(memory.NewID())
		dedupe := fmt.Sprintf("manual_split:%s:%s", entityID, pid[:8])
		if _, err := tx.Exec(ctx, `
INSERT INTO entity_curation_proposals
  (owner_id, id, dedupe_key, action, source_entity_id, payload, reason, confidence, origin, state, snapshot, applied_at)
VALUES ($1, $2::uuid, $3, 'split_by_source', $4::uuid, $5::jsonb, $6, 1.0, 'manual', 'applied', $7::jsonb, now())`,
			owner, pid, dedupe, entityID, rawPayload, workspace.OntologyManualSplitReason(), rawSnap); err != nil {
			return err
		}
		out, err = readSingleProposalTx(ctx, tx, owner, pid)
		return err
	})
	return out, err
}

// -----------------------------------------------------------------------------
// Low-level transactional primitives (all cycle-safe & fully reversible)
// -----------------------------------------------------------------------------

func execReparentTx(ctx context.Context, tx pgx.Tx, owner, childID, parentID, relType, origin, note string) (governanceSnapshot, error) {
	snap := governanceSnapshot{Action: "reparent", NewParentID: parentID, NewRelType: relType}
	if childID == parentID {
		return snap, memory.ErrInvalid
	}
	// Reject already-merged entities cleanly.
	var childMerged bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM entity_merges WHERE owner_id = $1 AND merged_id = $2::uuid AND undone_at IS NULL)`, owner, childID).Scan(&childMerged); err != nil {
		return snap, err
	}
	if childMerged {
		return snap, memory.ErrNotFound
	}
	// Cycle guard: unbounded BFS over active hierarchy edges using visited set (no hop cap bypass).
	if parentID != "" {
		var parentMerged bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM entity_merges WHERE owner_id = $1 AND merged_id = $2::uuid AND undone_at IS NULL)`, owner, parentID).Scan(&parentMerged); err != nil {
			return snap, err
		}
		if parentMerged {
			return snap, memory.ErrNotFound
		}
		if relType == "belongs_to" || relType == "part_of" {
			visited := map[string]bool{parentID: true}
			queue := []string{parentID}
			for len(queue) > 0 {
				cur := queue[0]
				queue = queue[1:]
				rRows, err := tx.Query(ctx, `
SELECT to_entity_id::text FROM entity_relations
WHERE owner_id = $1 AND from_entity_id = $2::uuid AND undone_at IS NULL AND relation_type IN ('belongs_to', 'part_of')`, owner, cur)
				if err != nil {
					return snap, err
				}
				var nexts []string
				for rRows.Next() {
					var nxt string
					if err := rRows.Scan(&nxt); err != nil {
						rRows.Close()
						return snap, err
					}
					nexts = append(nexts, nxt)
				}
				rRows.Close()
				for _, nxt := range nexts {
					if nxt == childID {
						return snap, memory.ErrInvalid
					}
					if !visited[nxt] {
						visited[nxt] = true
						queue = append(queue, nxt)
					}
				}
			}
		}
	}

	isHierarchy := parentID == "" || relType == "belongs_to" || relType == "part_of"
	if isHierarchy {
		// Capture any existing active hierarchy parent so Undo restores it cleanly.
		var prevParent, prevType string
		if err := tx.QueryRow(ctx, `
SELECT to_entity_id::text, relation_type FROM entity_relations
WHERE owner_id = $1 AND from_entity_id = $2::uuid AND undone_at IS NULL AND relation_type IN ('belongs_to', 'part_of')
ORDER BY updated_at DESC LIMIT 1`, owner, childID).Scan(&prevParent, &prevType); err == nil {
			snap.PrevParentID = prevParent
			snap.PrevRelType = prevType
		}

		// Clear old parent belongs_to/part_of links only when modifying hierarchy.
		if _, err := tx.Exec(ctx, `
UPDATE entity_relations SET undone_at = now(), updated_at = now()
WHERE owner_id = $1 AND from_entity_id = $2::uuid AND undone_at IS NULL AND relation_type IN ('belongs_to', 'part_of')`,
			owner, childID); err != nil {
			return snap, err
		}
	}

	if parentID != "" {
		if _, err := tx.Exec(ctx, `
INSERT INTO entity_relations (owner_id, from_entity_id, to_entity_id, relation_type, origin, evidence_note, undone_at, updated_at)
VALUES ($1, $2::uuid, $3::uuid, $4, $5, $6, NULL, now())
ON CONFLICT (owner_id, from_entity_id, to_entity_id, relation_type)
DO UPDATE SET origin = excluded.origin, evidence_note = excluded.evidence_note, undone_at = NULL, updated_at = now()`,
			owner, childID, parentID, relType, origin, note); err != nil {
			return snap, err
		}
	}
	return snap, nil
}

func execCrossTypeMergeTx(ctx context.Context, tx pgx.Tx, owner, mergedID, keptID string) (governanceSnapshot, error) {
	snap := governanceSnapshot{Action: "merge", MergedID: mergedID, KeptID: keptID}
	if mergedID == keptID {
		return snap, memory.ErrInvalid
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", owner+":entities"); err != nil {
		return snap, err
	}
	var mergedVer, keptVer int
	var keptType string
	if err := tx.QueryRow(ctx, `
SELECT r.version FROM memory_records r
WHERE r.owner_id = $1 AND r.id = $2::uuid AND r.state = 'active'
  AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = r.owner_id AND m.merged_id = r.id AND m.undone_at IS NULL)`, owner, mergedID).Scan(&mergedVer); err != nil {
		return snap, memory.ErrNotFound
	}
	if err := tx.QueryRow(ctx, `
SELECT r.version, ev.entity_type FROM memory_records r
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (r.owner_id, r.id, r.version)
WHERE r.owner_id = $1 AND r.id = $2::uuid AND r.state = 'active'
  AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id = r.owner_id AND m.merged_id = r.id AND m.undone_at IS NULL)`, owner, keptID).Scan(&keptVer, &keptType); err != nil {
		return snap, memory.ErrNotFound
	}
	keptRole := roleForEntityType(keptType)
	snap.KeptRole = keptRole

	snap.KeptVersion = keptVer
	// Capture exactly the revisions moved, including historical revisions.
	sRows, err := tx.Query(ctx, `UPDATE claim_revisions SET subject_id=$3
 WHERE owner_id=$1 AND subject_id=$2 RETURNING claim_id::text,version`, owner, mergedID, keptID)
	if err != nil {
		return snap, err
	}
	snap.Subjects, err = pgx.CollectRows(sRows, pgx.RowToStructByPos[govClaimRef])
	if err != nil {
		return snap, err
	}

	// The statement snapshot sees the target roles before the insert.
	mRows, err := tx.Query(ctx, `WITH moved AS (
 DELETE FROM claim_mentions WHERE owner_id=$1 AND entity_id=$2
 RETURNING owner_id,claim_id,claim_version,role
), added AS (
 INSERT INTO claim_mentions(owner_id,claim_id,claim_version,entity_id,role)
 SELECT owner_id,claim_id,claim_version,$3::uuid,$4 FROM moved ON CONFLICT DO NOTHING
)
SELECT m.claim_id::text,m.claim_version,m.role,EXISTS(
 SELECT 1 FROM claim_mentions k WHERE (k.owner_id,k.claim_id,k.claim_version)=(m.owner_id,m.claim_id,m.claim_version)
 AND k.entity_id=$3::uuid AND k.role=$4)
FROM moved m`, owner, mergedID, keptID, keptRole)
	if err != nil {
		return snap, err
	}
	snap.Mentions, err = pgx.CollectRows(mRows, pgx.RowToStructByPos[govMentionChange])
	if err != nil {
		return snap, err
	}

	// Only aliases actually inserted on the keeper's current version belong to this undo.
	aRows, err := tx.Query(ctx, `INSERT INTO aliases(owner_id,entity_id,entity_version,alias)
 SELECT $1::uuid,$4::uuid,$5::int,n FROM (
 SELECT alias AS n FROM aliases WHERE owner_id=$1 AND entity_id=$2 AND entity_version=$3
 UNION SELECT name FROM entity_versions WHERE owner_id=$1 AND entity_id=$2 AND version=$3
 ) names ON CONFLICT DO NOTHING RETURNING alias`, owner, mergedID, mergedVer, keptID, keptVer)
	if err != nil {
		return snap, err
	}
	snap.AddedAliases, err = pgx.CollectRows(aRows, pgx.RowTo[string])
	if err != nil {
		return snap, err
	}

	// Soft-retire only active edges. All provenance and the original
	// updated_at stay on the same row, including v2 relationship metadata.
	relRows, err := tx.Query(ctx, `UPDATE entity_relations SET undone_at=now()
 WHERE owner_id=$1 AND undone_at IS NULL AND (from_entity_id=$2 OR to_entity_id=$2)
 RETURNING updated_at,from_entity_id::text,to_entity_id::text,relation_type`, owner, mergedID)
	if err != nil {
		return snap, err
	}
	snap.MergedRelations, err = pgx.CollectRows(relRows, pgx.RowToStructByPos[govRelationRef])
	if err != nil {
		return snap, err
	}

	// 5. Record canonical entity_merges row (rule 99 = ontology governance).
	if _, err := tx.Exec(ctx, `
INSERT INTO entity_merges (owner_id, merged_id, kept_id, rule, undone_at)
VALUES ($1, $2::uuid, $3::uuid, 99, NULL)
ON CONFLICT (owner_id, merged_id)
DO UPDATE SET kept_id = excluded.kept_id, merged_at = now(), rule = 99, undone_at = NULL`, owner, mergedID, keptID); err != nil {
		return snap, err
	}
	return snap, nil
}

func execSplitBySourceTx(ctx context.Context, tx pgx.Tx, owner, srcID string, targets []workspace.SplitTargetPreview) (governanceSnapshot, error) {
	snap := governanceSnapshot{Action: "split_by_source"}
	if len(targets) == 0 {
		return snap, memory.ErrInvalid
	}

	for _, t := range targets {
		if !memory.ID(t.TargetEntityID).Valid() || t.TargetEntityID == srcID || len(t.ClaimIDs) == 0 {
			continue
		}
		var targetType string
		if err := tx.QueryRow(ctx, `
SELECT ev.entity_type FROM memory_records r
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (r.owner_id, r.id, r.version)
WHERE r.owner_id = $1 AND r.id = $2::uuid AND r.state = 'active'`, owner, t.TargetEntityID).Scan(&targetType); err != nil {
			continue
		}
		targetRole := roleForEntityType(targetType)

		rows, err := tx.Query(ctx, `
SELECT m.claim_id::text, m.claim_version, m.role,
  EXISTS (
    SELECT 1 FROM claim_mentions k
    WHERE (k.owner_id, k.claim_id, k.claim_version) = (m.owner_id, m.claim_id, m.claim_version)
      AND k.entity_id = $4::uuid AND k.role = $5
  )
FROM claim_mentions m
WHERE m.owner_id = $1 AND m.entity_id = $2::uuid AND m.claim_id = ANY($3::uuid[])`,
			owner, srcID, t.ClaimIDs, t.TargetEntityID, targetRole)
		if err != nil {
			return snap, err
		}
		var moves []govSplitMove
		for rows.Next() {
			var mv govSplitMove
			mv.TargetEntityID = t.TargetEntityID
			mv.TargetRole = targetRole
			if err := rows.Scan(&mv.ClaimID, &mv.Version, &mv.SourceRole, &mv.TargetExisted); err != nil {
				rows.Close()
				return snap, err
			}
			moves = append(moves, mv)
		}
		rows.Close()

		for _, mv := range moves {
			if _, err := tx.Exec(ctx, `
INSERT INTO claim_mentions (owner_id, claim_id, claim_version, entity_id, role)
VALUES ($1, $2::uuid, $3, $4::uuid, $5) ON CONFLICT DO NOTHING`,
				owner, mv.ClaimID, mv.Version, mv.TargetEntityID, mv.TargetRole); err != nil {
				return snap, err
			}
			if _, err := tx.Exec(ctx, `
DELETE FROM claim_mentions
WHERE owner_id = $1 AND claim_id = $2::uuid AND claim_version = $3 AND entity_id = $4::uuid AND role = $5`,
				owner, mv.ClaimID, mv.Version, srcID, mv.SourceRole); err != nil {
				return snap, err
			}
			snap.SplitMoves = append(snap.SplitMoves, mv)
		}

		// Also migrate subject_id on claim_revisions when this claim's subject is srcID.
		subRows, err := tx.Query(ctx, `
SELECT claim_id::text, version FROM claim_revisions
WHERE owner_id = $1 AND subject_id = $2::uuid AND claim_id = ANY($3::uuid[])`,
			owner, srcID, t.ClaimIDs)
		if err != nil {
			return snap, err
		}
		var subMoves []govSplitSubjectMove
		for subRows.Next() {
			var sm govSplitSubjectMove
			sm.TargetEntityID = t.TargetEntityID
			if err := subRows.Scan(&sm.ClaimID, &sm.Version); err != nil {
				subRows.Close()
				return snap, err
			}
			subMoves = append(subMoves, sm)
		}
		subRows.Close()
		for _, sm := range subMoves {
			if _, err := tx.Exec(ctx, `
UPDATE claim_revisions SET subject_id = $3::uuid
WHERE owner_id = $1 AND claim_id = $2::uuid AND version = $4 AND subject_id = $5::uuid`,
				owner, sm.ClaimID, sm.TargetEntityID, sm.Version, srcID); err != nil {
				return snap, err
			}
			snap.SplitSubjects = append(snap.SplitSubjects, sm)
		}
	}

	if len(snap.SplitMoves) == 0 && len(snap.SplitSubjects) == 0 {
		return snap, memory.ErrInvalid
	}

	// If the generic shell now has very few remaining mentions, fold it out of the graph cleanly (undoable).
	var remaining int
	_ = tx.QueryRow(ctx, `
SELECT count(DISTINCT cm.claim_id)
FROM claim_mentions cm
JOIN memory_records r ON (r.owner_id, r.id, r.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
WHERE cm.owner_id = $1 AND cm.entity_id = $2::uuid AND r.state = 'active'`, owner, srcID).Scan(&remaining)
	if remaining <= 3 || float64(len(snap.SplitMoves)) >= float64(remaining)*2.0 {
		prev := getEntityHiddenTx(ctx, tx, owner, srcID)
		snap.PrevHidden = &prev
		if err := setEntityHiddenTx(ctx, tx, owner, srcID, true); err != nil {
			return snap, err
		}
	}
	return snap, nil
}

func execRetypeTx(ctx context.Context, tx pgx.Tx, owner, entityID, newType string) (governanceSnapshot, error) {
	snap := governanceSnapshot{Action: "retype", NewType: newType}
	if !validEntityKind(newType) {
		return snap, memory.ErrInvalid
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", owner+":entities"); err != nil {
		return snap, err
	}
	// Keep the original source disambiguation on the entity in both directions.
	err := tx.QueryRow(ctx, `
SELECT ev.entity_type,ev.version FROM memory_records r
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (r.owner_id, r.id, r.version)
WHERE r.owner_id = $1 AND r.id = $2::uuid AND r.state = 'active'
 AND NOT EXISTS(SELECT 1 FROM entity_merges m WHERE m.owner_id=r.owner_id AND m.merged_id=r.id AND m.undone_at IS NULL)
 FOR UPDATE OF r,ev`, owner, entityID).Scan(&snap.OldType, &snap.EntityVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return snap, memory.ErrNotFound
	}
	if err != nil {
		return snap, err
	}
	if snap.OldType == newType {
		return snap, memory.ErrInvalid
	}

	mRows, err := tx.Query(ctx, `SELECT claim_id::text, claim_version, role FROM claim_mentions WHERE owner_id = $1 AND entity_id = $2::uuid`, owner, entityID)
	if err != nil {
		return snap, err
	}
	for mRows.Next() {
		var mc govMentionChange
		if err := mRows.Scan(&mc.ClaimID, &mc.Version, &mc.Role); err != nil {
			mRows.Close()
			return snap, err
		}
		snap.OldRoles = append(snap.OldRoles, mc)
	}
	if err := mRows.Err(); err != nil {
		return snap, err
	}
	mRows.Close()

	if _, err := tx.Exec(ctx, `
UPDATE entity_versions ev SET entity_type = $3
FROM memory_records r
WHERE (ev.owner_id, ev.entity_id, ev.version) = (r.owner_id, r.id, r.version)
  AND ev.owner_id = $1 AND ev.entity_id = $2::uuid`, owner, entityID, newType); err != nil {
		return snap, err
	}

	newRole := roleForEntityType(newType)
	if _, err := tx.Exec(ctx, `
INSERT INTO claim_mentions (owner_id, claim_id, claim_version, entity_id, role)
SELECT owner_id, claim_id, claim_version, entity_id, $3
FROM claim_mentions WHERE owner_id = $1 AND entity_id = $2::uuid
ON CONFLICT DO NOTHING`, owner, entityID, newRole); err != nil {
		return snap, err
	}
	if _, err := tx.Exec(ctx, `
DELETE FROM claim_mentions WHERE owner_id = $1 AND entity_id = $2::uuid AND role <> $3`, owner, entityID, newRole); err != nil {
		return snap, err
	}
	return snap, nil
}

func getEntityHiddenTx(ctx context.Context, tx pgx.Tx, owner, entityID string) bool {
	var raw string
	_ = tx.QueryRow(ctx, `
SELECT coalesce(ev.disambiguation->>'hidden_in_graph', 'false')
FROM memory_records r
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (r.owner_id, r.id, r.version)
WHERE r.owner_id = $1 AND r.id = $2::uuid AND r.state = 'active'`, owner, entityID).Scan(&raw)
	return raw == "true"
}

func setEntityHiddenTx(ctx context.Context, tx pgx.Tx, owner, entityID string, hidden bool) error {
	_, err := tx.Exec(ctx, `
UPDATE entity_versions ev
SET disambiguation = ev.disambiguation || jsonb_build_object('hidden_in_graph', $3::boolean)
FROM memory_records r
WHERE (ev.owner_id, ev.entity_id, ev.version) = (r.owner_id, r.id, r.version)
  AND ev.owner_id = $1 AND ev.entity_id = $2::uuid`, owner, entityID, hidden)
	return err
}

func execSetHiddenTx(ctx context.Context, tx pgx.Tx, owner, entityID string, hidden bool) (governanceSnapshot, error) {
	prev := getEntityHiddenTx(ctx, tx, owner, entityID)
	snap := governanceSnapshot{Action: "hide", PrevHidden: &prev}
	if err := setEntityHiddenTx(ctx, tx, owner, entityID, hidden); err != nil {
		return snap, err
	}
	return snap, nil
}

// -----------------------------------------------------------------------------
// Compact Digest Reader & LLM Proposal Persistence (Zero Model Calls in Storage)
// -----------------------------------------------------------------------------

var _ workspace.OntologyDigestStore = (*State)(nil)

func trimRunes(s string, maxLen int) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\r", " "))
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen]) + "…"
}

func (s *State) ReadOntologyDigest(ctx context.Context, scope memory.Scope, maxEntities int) (workspace.OntologyDigest, error) {
	out := workspace.OntologyDigest{Entities: []workspace.OntologyDigestEntity{}}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if maxEntities <= 0 || maxEntities > 120 {
		maxEntities = 85
	}
	owner := string(scope.OwnerID)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		entities, claims, _, existingParent, err := loadOntologySnapshotTx(ctx, tx, owner)
		if err != nil {
			return err
		}

		byKind := map[string][]*auditEntity{}
		frequency := map[string]int{}
		for _, e := range entities {
			if !e.hidden {
				frequency[workspace.OntologyNameKey(e.name)]++
			}
		}
		for _, e := range entities {
			if e.hidden {
				continue
			}
			if e.kind == "unknown" {
				key := workspace.OntologyNameKey(e.name)
				if key == "" || len(e.claims) < 2 && frequency[key] < 2 {
					continue
				}
			} else if len(e.claims) == 0 {
				continue
			}
			byKind[e.kind] = append(byKind[e.kind], e)
		}
		for k := range byKind {
			sort.Slice(byKind[k], func(i, j int) bool {
				if len(byKind[k][i].claims) != len(byKind[k][j].claims) {
					return len(byKind[k][i].claims) > len(byKind[k][j].claims)
				}
				if byKind[k][i].name == byKind[k][j].name {
					return byKind[k][i].id < byKind[k][j].id
				}
				return byKind[k][i].name < byKind[k][j].name
			})
		}

		picked := []*auditEntity{}
		pickedSet := map[string]bool{}
		take := func(kind string, quota int) {
			for i := 0; i < len(byKind[kind]) && i < quota && len(picked) < maxEntities; i++ {
				e := byKind[kind][i]
				if !pickedSet[e.id] {
					pickedSet[e.id] = true
					picked = append(picked, e)
				}
			}
		}
		// Reserve room for repeated unknowns and typed organization targets
		// even when projects fill their quota. Reuse spare slots below.
		take("unknown", min(20, max(2, maxEntities/4)))
		take("organization", min(8, max(1, maxEntities/10)))
		take("area", 12)
		take("project", 45)
		take("person", 14)
		take("place", 8)
		take("topic", maxEntities-len(picked))
		take("unknown", maxEntities)
		take("organization", maxEntities)

		for i, e := range picked {
			out.Entities = append(out.Entities, ontologyDigestEntity(i+1, e, entities, claims, existingParent))
		}
		return nil
	})
	return out, err
}

func ontologyDigestEntity(n int, e *auditEntity, entities map[string]*auditEntity, claims map[string]*auditClaim, existingParent map[string]string) workspace.OntologyDigestEntity {
	item := workspace.OntologyDigestEntity{
		N:         n,
		EntityID:  e.id,
		Kind:      e.kind,
		Name:      e.name,
		Count:     len(e.claims),
		Aliases:   e.aliases,
		Selectors: e.selectors,
		Roles:     e.roles,
	}
	if pid := existingParent[e.id]; pid != "" {
		if p := entities[pid]; p != nil {
			item.CurrentParent = p.name
		}
	}
	// Collect up to 3 concise sample memory texts and 2 distinct conversation titles.
	cids := make([]string, 0, len(e.claims))
	for cid := range e.claims {
		cids = append(cids, cid)
	}
	sort.Strings(cids)
	titleSeen := map[string]bool{}
	for _, cid := range cids {
		cl := claims[cid]
		if cl == nil {
			continue
		}
		if len(item.Samples) < 3 && strings.TrimSpace(cl.text) != "" {
			item.Samples = append(item.Samples, trimRunes(cl.text, 85))
		}
		if len(item.Titles) < 2 && strings.TrimSpace(cl.srcTitle) != "" {
			t := trimRunes(cl.srcTitle, 48)
			if !titleSeen[t] {
				titleSeen[t] = true
				item.Titles = append(item.Titles, t)
			}
		}
		if len(item.Samples) >= 3 && len(item.Titles) >= 2 {
			break
		}
	}
	return item
}

func (s *State) ReadUnknownOntologyDigest(ctx context.Context, scope memory.Scope, limit int) (workspace.OntologyDigest, error) {
	var out workspace.OntologyDigest
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		entities, claims, _, parents, err := loadOntologySnapshotTx(ctx, tx, string(scope.OwnerID))
		if err != nil {
			return err
		}
		for i, node := range workspace.SelectUnknownOntologyEntities(ontologyIdentities(entities), limit) {
			out.Entities = append(out.Entities, ontologyDigestEntity(i+1, entities[node.ID], entities, claims, parents))
		}
		rows, err := tx.Query(ctx, `SELECT dedupe_key FROM entity_curation_proposals
 WHERE owner_id=$1 AND action IN ('retype','merge') AND state IN ('dismissed','undone')`, string(scope.OwnerID))
		if err != nil {
			return err
		}
		out.ClosedProposalKeys, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return out, err
}

func (s *State) SaveLLMOntologyProposals(ctx context.Context, scope memory.Scope, items []workspace.OntologyLLMProposalInput) (int, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return 0, err
	}
	if len(items) == 0 {
		return 0, nil
	}
	owner := string(scope.OwnerID)
	added := 0
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		for _, it := range items {
			if !memory.ID(it.SourceEntityID).Valid() {
				continue
			}
			if it.TargetEntityID != "" && !memory.ID(it.TargetEntityID).Valid() {
				continue
			}
			var srcExists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM entities WHERE owner_id = $1 AND id = $2::uuid)`, owner, it.SourceEntityID).Scan(&srcExists); err != nil || !srcExists {
				continue
			}
			if it.TargetEntityID != "" {
				var tgtExists bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM entities WHERE owner_id = $1 AND id = $2::uuid)`, owner, it.TargetEntityID).Scan(&tgtExists); err != nil || !tgtExists {
					continue
				}
			}
			payload := workspace.OntologyProposalPayload{ExpectedSourceKind: it.ExpectedSourceKind, ExpectedTargetKind: it.ExpectedTargetKind}
			var dedupe string
			var tgtArg any
			switch it.Action {
			case "reparent":
				if it.TargetEntityID == "" || it.TargetEntityID == it.SourceEntityID {
					continue
				}
				rel := it.RelationType
				if !validRelationType(rel) {
					rel = "belongs_to"
				}
				payload.RelationType = rel
				dedupe = fmt.Sprintf("reparent:%s->%s", it.SourceEntityID, it.TargetEntityID)
				tgtArg = it.TargetEntityID
			case "merge":
				if it.TargetEntityID == "" || it.TargetEntityID == it.SourceEntityID {
					continue
				}
				dedupe = workspace.IdentityProposalKey(it.Action, it.SourceEntityID, it.TargetEntityID, it.NewType)
				tgtArg = it.TargetEntityID
			case "retype":
				if !validEntityKind(it.NewType) {
					continue
				}
				payload.NewType = it.NewType
				dedupe = workspace.IdentityProposalKey(it.Action, it.SourceEntityID, it.TargetEntityID, it.NewType)
			default:
				continue
			}
			rawPayload, err := json.Marshal(payload)
			if err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `
INSERT INTO entity_curation_proposals
  (owner_id, id, dedupe_key, action, source_entity_id, target_entity_id, payload, reason, confidence, origin, state)
VALUES ($1, $2, $3, $4, $5::uuid, $6::uuid, $7::jsonb, $8, $9, coalesce(nullif($10,''),'llm_curator'), 'pending')
ON CONFLICT (owner_id, dedupe_key) DO NOTHING`,
				owner, string(memory.NewID()), dedupe, it.Action, it.SourceEntityID, tgtArg, rawPayload, it.Reason, it.Confidence, it.Origin)
			if err != nil {
				return err
			}
			if tag.RowsAffected() > 0 {
				added++
			}
		}
		return nil
	})
	return added, err
}
