package workspace

import "math"

// RoleForEntityType maps a canonical entity kind to its claim_mentions role.
func RoleForEntityType(entityType string) string {
	switch entityType {
	case "project", "area", "topic", "person", "place", "organization":
		return entityType
	default:
		return "thing"
	}
}

// ValidEntityKind reports whether k is an editable knowledge-graph entity kind.
func ValidEntityKind(k string) bool {
	switch k {
	case "area", "project", "organization", "person", "place", "topic":
		return true
	default:
		return false
	}
}

// ValidRelationType reports whether r is a supported entity_relations edge type.
func ValidRelationType(r string) bool {
	switch r {
	case "belongs_to", "part_of", "located_in",
		"works_at", "represents", "manages", "teaches", "collaborates_with", "knows",
		"works_on", "uses", "depends_on", "funds_or_grants", "produces", "applies_to",
		"causes", "blocks", "related_to":
		return true
	default:
		return false
	}
}

// KindMergePriority defines the canonical keeper precedence during cross-type entity merges.
func KindMergePriority(kind string, hasWorkItem bool) int {
	if kind == "project" && hasWorkItem {
		return 100
	}
	switch kind {
	case "area":
		return 90
	case "project":
		return 80
	case "place":
		return 60
	case "person":
		return 50
	case "topic":
		return 40
	case "organization":
		return 30
	default:
		return 10
	}
}

// OntologyMetricNode is the pure domain input for computing ontology health metrics.
type OntologyMetricNode struct {
	ID         string
	Kind       string
	Name       string
	LowName    string
	Hidden     bool
	ClaimCount int
	Degree     int
}

// ComputeOntologyMetrics evaluates the transparent 0..100 ontology health score
// from active entity summaries and active parent hierarchy links.
func ComputeOntologyMetrics(nodes map[string]OntologyMetricNode, existingParent map[string]string) OntologyHealthMetrics {
	m := OntologyHealthMetrics{}
	byLowName := map[string]map[string]bool{}
	for _, e := range nodes {
		// The backlog includes active source-local identities without live claims.
		if e.Kind == "unknown" {
			m.UnknownEntities++
		}
		if e.ClaimCount == 0 {
			continue
		}
		if e.Hidden {
			m.HiddenEntities++
			continue
		}
		m.TotalEntities++
		if e.Degree > 0 {
			m.ConnectedEntities++
		} else {
			m.OrphanEntities++
		}
		if e.Kind == "project" && IsGenericDeliverableName(e.Name) && existingParent[e.ID] == "" {
			m.GenericLabels++
		}
		if e.LowName != "" {
			if byLowName[e.LowName] == nil {
				byLowName[e.LowName] = map[string]bool{}
			}
			byLowName[e.LowName][e.Kind] = true
		}
	}
	for _, kinds := range byLowName {
		if len(kinds) > 1 {
			m.CrossTypeDuplicates++
		}
	}
	for childID, parentID := range existingParent {
		c, okC := nodes[childID]
		_, okP := nodes[parentID]
		if okC && okP && c.ClaimCount > 0 && !c.Hidden {
			m.HierarchyLinks++
		}
	}
	if m.TotalEntities == 0 {
		m.Score = 100
		return m
	}
	connRatio := float64(m.ConnectedEntities) / float64(m.TotalEntities)
	hierBonus := math.Min(25.0, float64(m.HierarchyLinks)*1.2)
	dupPenalty := math.Min(28.0, float64(m.CrossTypeDuplicates)*2.2)
	genPenalty := math.Min(22.0, float64(m.GenericLabels)*3.0)
	score := int(math.Round(connRatio*75.0 + hierBonus - dupPenalty - genPenalty))
	if score < 12 {
		score = 12
	}
	if score > 100 {
		score = 100
	}
	m.Score = score
	return m
}
