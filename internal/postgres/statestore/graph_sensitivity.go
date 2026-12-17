package statestore

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
)

// GraphSensitivityFilter holds resolved owner_memory_policy sensitivity redlines
// for cloud/background graph AI pipelines and agent-scoped graph investigation tools.
type GraphSensitivityFilter struct {
	Active              bool
	SensitiveConnectors []string
	SensitiveConnSet    map[string]bool
	SensitiveEntityIDs  map[string]bool
	SensitiveCategories map[string]bool
}

func buildGraphSensitivityFilter(pol memorypolicy.Policy, active bool) GraphSensitivityFilter {
	f := GraphSensitivityFilter{
		Active:              active && pol.HasSensitivityRules(),
		SensitiveConnSet:    map[string]bool{},
		SensitiveEntityIDs:  map[string]bool{},
		SensitiveCategories: map[string]bool{},
	}
	if !f.Active {
		return f
	}
	for _, c := range pol.Sensitivity.SensitiveConnectors {
		c = strings.TrimSpace(c)
		if c != "" && !f.SensitiveConnSet[c] {
			f.SensitiveConnSet[c] = true
			f.SensitiveConnectors = append(f.SensitiveConnectors, c)
		}
	}
	for _, gk := range pol.Sensitivity.SensitiveGroups {
		gk = strings.TrimSpace(gk)
		switch {
		case strings.HasPrefix(gk, "entity:"):
			if id := strings.TrimPrefix(gk, "entity:"); memory.ID(id).Valid() {
				f.SensitiveEntityIDs[id] = true
			}
		case strings.HasPrefix(gk, "place:"):
			if id := strings.TrimPrefix(gk, "place:"); memory.ID(id).Valid() {
				f.SensitiveEntityIDs[id] = true
			}
		case strings.HasPrefix(gk, "self:"):
			if cat := strings.TrimPrefix(gk, "self:"); cat != "" {
				f.SensitiveCategories[cat] = true
			}
		}
	}
	return f
}

// LoadGraphSensitivityFilterTx loads sensitivity redlines for background/cloud graph AI
// pipelines (graph_weave, graph_detective, secretary situational cues).
func LoadGraphSensitivityFilterTx(ctx context.Context, tx pgx.Tx, ownerID memory.ID) (GraphSensitivityFilter, error) {
	pol, configured, err := memoryread.ReadMemoryPolicyTx(ctx, tx, ownerID)
	if err != nil {
		return GraphSensitivityFilter{}, err
	}
	if !configured || !pol.HasSensitivityRules() || pol.Sensitivity.AllowTrustedCloudSensitive {
		return GraphSensitivityFilter{}, nil
	}
	return buildGraphSensitivityFilter(pol, true), nil
}

// LoadGraphSensitivityFilterForAgentTx loads sensitivity redlines for a specific agent
// trust circle (local agents may read sensitive records; cloud/restricted obey policy).
func LoadGraphSensitivityFilterForAgentTx(ctx context.Context, tx pgx.Tx, ownerID memory.ID, agent workspace.Agent) (GraphSensitivityFilter, error) {
	pol, configured, err := memoryread.ReadMemoryPolicyTx(ctx, tx, ownerID)
	if err != nil {
		return GraphSensitivityFilter{}, err
	}
	if !configured || !pol.HasSensitivityRules() {
		return GraphSensitivityFilter{}, nil
	}
	tier := pol.ResolveModelTrustTier(agent.ID, agent.Channel, agent.Channel == "local")
	if pol.CanReadSensitive(tier) {
		return GraphSensitivityFilter{}, nil
	}
	return buildGraphSensitivityFilter(pol, true), nil
}

// EntityBlocked reports whether entityID is explicitly blocked by SensitiveGroups.
func (f GraphSensitivityFilter) EntityBlocked(entityID string) bool {
	return f.Active && entityID != "" && f.SensitiveEntityIDs[entityID]
}

// KeyBlocked reports whether a graph node key ("entity:<id>" or "place:<id>") is blocked.
func (f GraphSensitivityFilter) KeyBlocked(key string) bool {
	if !f.Active || key == "" {
		return false
	}
	raw := strings.TrimPrefix(strings.TrimPrefix(key, "entity:"), "place:")
	return f.SensitiveEntityIDs[raw]
}

// ConnectorBlocked reports whether a source connector is marked sensitive.
func (f GraphSensitivityFilter) ConnectorBlocked(connector string) bool {
	return f.Active && connector != "" && f.SensitiveConnSet[connector]
}

// CategoryBlocked reports whether a claim category (e.g. "identity", "health") is marked sensitive.
func (f GraphSensitivityFilter) CategoryBlocked(category string) bool {
	return f.Active && category != "" && f.SensitiveCategories[category]
}

// BlockedEntityIDsSlice returns explicitly sensitive entity UUIDs for SQL ANY($n::uuid[]) parameters.
func (f GraphSensitivityFilter) BlockedEntityIDsSlice() []string {
	out := make([]string, 0, len(f.SensitiveEntityIDs))
	for id := range f.SensitiveEntityIDs {
		out = append(out, id)
	}
	return out
}

// BlockedCategoriesSlice returns sensitive self:* categories for SQL ANY($n::text[]) parameters.
func (f GraphSensitivityFilter) BlockedCategoriesSlice() []string {
	out := make([]string, 0, len(f.SensitiveCategories))
	for cat := range f.SensitiveCategories {
		out = append(out, cat)
	}
	return out
}

// BlockedConnectorsSlice returns sensitive connectors for SQL ANY($n::text[]) parameters.
func (f GraphSensitivityFilter) BlockedConnectorsSlice() []string {
	if !f.Active || len(f.SensitiveConnectors) == 0 {
		return []string{}
	}
	return f.SensitiveConnectors
}

// ComputeBlockedEntitySetTx returns the full set of entity IDs that must be hidden under f:
// (1) entities explicitly listed in SensitiveGroups, plus
// (2) entities whose active claims are exclusively backed by SensitiveConnectors or SensitiveCategories.
func ComputeBlockedEntitySetTx(ctx context.Context, tx pgx.Tx, ownerStr string, f GraphSensitivityFilter) (map[string]bool, error) {
	blocked := map[string]bool{}
	if !f.Active {
		return blocked, nil
	}
	for id := range f.SensitiveEntityIDs {
		blocked[id] = true
	}
	conns := f.BlockedConnectorsSlice()
	cats := f.BlockedCategoriesSlice()
	if len(conns) == 0 && len(cats) == 0 {
		return blocked, nil
	}
	rows, err := tx.Query(ctx, `
WITH ent_claims AS (
  SELECT cm.entity_id, r.id AS claim_id, r.version AS claim_version, c.category
  FROM claim_mentions cm
  JOIN owner_memory_records r ON (r.owner_id, r.id, r.version) = (cm.owner_id, cm.claim_id, cm.claim_version)
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  WHERE cm.owner_id = $1 AND r.state = 'active' AND cl.retired = ''
  UNION
  SELECT c.subject_id AS entity_id, r.id AS claim_id, r.version AS claim_version, c.category
  FROM claim_revisions c
  JOIN owner_memory_records r ON (r.owner_id, r.id, r.version) = (c.owner_id, c.claim_id, c.version)
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  WHERE c.owner_id = $1 AND c.subject_id IS NOT NULL AND r.state = 'active' AND cl.retired = ''
),
tagged AS (
  SELECT ec.entity_id,
    (
      (cardinality($3::text[]) > 0 AND ec.category = ANY($3::text[]))
      OR (cardinality($2::text[]) > 0 AND EXISTS (
        SELECT 1 FROM evidence e
        JOIN sources s ON (s.owner_id, s.id) = (e.owner_id, e.source_id)
        WHERE e.owner_id = $1 AND e.target_id = ec.claim_id AND e.target_version = ec.claim_version
          AND s.connector = ANY($2::text[])
      ))
    ) AS is_sensitive
  FROM ent_claims ec
)
SELECT entity_id::text
FROM tagged
GROUP BY entity_id
HAVING bool_and(is_sensitive)`, ownerStr, conns, cats)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var eid string
		if err := rows.Scan(&eid); err != nil {
			return nil, err
		}
		blocked[eid] = true
	}
	return blocked, rows.Err()
}

// BlockedEvidenceSourcesTx returns the subset of sourceIDs whose connector is blocked by f.
func BlockedEvidenceSourcesTx(ctx context.Context, tx pgx.Tx, ownerStr string, sourceIDs []string, f GraphSensitivityFilter) (map[string]bool, error) {
	out := map[string]bool{}
	if !f.Active || len(sourceIDs) == 0 || len(f.SensitiveConnectors) == 0 {
		return out, nil
	}
	valid := make([]string, 0, len(sourceIDs))
	for _, id := range sourceIDs {
		if memory.ID(id).Valid() {
			valid = append(valid, id)
		}
	}
	if len(valid) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `
SELECT id::text
FROM sources
WHERE owner_id = $1 AND id = ANY($2::uuid[]) AND connector = ANY($3::text[])`,
		ownerStr, valid, f.BlockedConnectorsSlice())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// BlockedEvidenceClaimsTx returns the subset of claimIDs that hit a sensitive connector, category, or entity group.
func BlockedEvidenceClaimsTx(ctx context.Context, tx pgx.Tx, ownerStr string, claimIDs []string, f GraphSensitivityFilter) (map[string]bool, error) {
	out := map[string]bool{}
	if !f.Active || len(claimIDs) == 0 {
		return out, nil
	}
	valid := make([]string, 0, len(claimIDs))
	for _, id := range claimIDs {
		if memory.ID(id).Valid() {
			valid = append(valid, id)
		}
	}
	if len(valid) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `
SELECT DISTINCT r.id::text
FROM owner_memory_records r
JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
WHERE r.owner_id = $1 AND r.id = ANY($2::uuid[])
  AND (
    (cardinality($3::text[]) > 0 AND c.category = ANY($3::text[]))
    OR (cardinality($4::text[]) > 0 AND EXISTS (
      SELECT 1 FROM evidence e
      JOIN sources s ON (s.owner_id, s.id) = (e.owner_id, e.source_id)
      WHERE e.owner_id = $1 AND e.target_id = r.id AND e.target_version = r.version
        AND s.connector = ANY($4::text[])
    ))
    OR (cardinality($5::uuid[]) > 0 AND (
      c.subject_id = ANY($5::uuid[])
      OR EXISTS (
        SELECT 1 FROM claim_mentions cm
        WHERE cm.owner_id = $1 AND cm.claim_id = r.id AND cm.claim_version = r.version
          AND cm.entity_id = ANY($5::uuid[])
      )
    ))
  )`, ownerStr, valid, f.BlockedCategoriesSlice(), f.BlockedConnectorsSlice(), f.BlockedEntityIDsSlice())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
