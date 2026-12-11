// Package graphintel owns PCAS's investigative relational-graph domain:
// property-graph predicates, deterministic hard-selector linking, ego-debiased
// PMI topology, Louvain community detection, Brandes betweenness centrality,
// autonomous AI graph weaving, and criminological/behavioral detective mining.
// It contains zero SQL or database driver imports.
package graphintel

import (
	"strings"
	"time"
)

const (
	// WeaveStage is the background queue stage for incremental AI graph weaving.
	WeaveStage = "memory.graph_weave"
	// WeaveHourlyCalls bounds autonomous background graph-weaving calls per hour.
	WeaveHourlyCalls = 20
	// WeaveRuleVersion bumps when weaver prompt/output contracts change materially.
	WeaveRuleVersion = 1

	// DetectiveStage is the background queue stage for criminological/behavioral insight discovery.
	DetectiveStage = "memory.graph_detective"
	// DetectiveHourlyCalls bounds autonomous detective verification calls per hour.
	DetectiveHourlyCalls = 4
)

// Epistemic tiers strictly isolate observed facts & hard selectors from statistical hypotheses.
const (
	TierFact       = "fact"
	TierSelector   = "selector"
	TierHypothesis = "hypothesis"
)

// Detective insight kinds persisted in memory_patterns.
const (
	InsightSayDoGap          = "say_do_gap"
	InsightSilenceCliff      = "silence_cliff"
	InsightSemanticBridge    = "semantic_bridge"
	InsightTemporalResonance = "temporal_resonance"
	InsightStructuralHub     = "structural_hub"
	InsightConflict          = "conflict_double_bind"
)

// AllInvestigativePredicates lists the closed 18-predicate relational ontology.
var AllInvestigativePredicates = []string{
	"belongs_to", "part_of", "located_in",
	"works_at", "represents", "manages", "teaches", "collaborates_with", "knows",
	"works_on", "uses", "depends_on", "funds_or_grants", "produces", "applies_to",
	"causes", "blocks", "related_to",
}

var predicateSet = func() map[string]bool {
	m := make(map[string]bool, len(AllInvestigativePredicates))
	for _, p := range AllInvestigativePredicates {
		m[p] = true
	}
	return m
}()

// ValidPredicate checks whether rel belongs to the 18-predicate closed ontology.
func ValidPredicate(rel string) bool {
	return predicateSet[strings.TrimSpace(strings.ToLower(rel))]
}

// NormalizePredicate cleans and maps common aliases into the closed ontology.
func NormalizePredicate(raw string) (string, bool) {
	s := strings.TrimSpace(strings.ToLower(raw))
	s = strings.ReplaceAll(s, "-", "_")
	s = strings.ReplaceAll(s, " ", "_")
	if predicateSet[s] {
		return s, true
	}
	switch s {
	case "employed_by", "member_of", "staff_at", "works_for":
		return "works_at", true
	case "contact_for", "representative_of", "account_manager_for":
		return "represents", true
	case "leads", "owns", "runs", "directs":
		return "manages", true
	case "funds", "grants", "sponsors", "credits", "provides_credits", "invests_in":
		return "funds_or_grants", true
	case "builds", "creates", "develops", "publishes":
		return "produces", true
	case "applied_to", "enrolled_in", "participates_in":
		return "applies_to", true
	case "requires", "relies_on", "powered_by":
		return "depends_on", true
	case "integrates", "utilizes":
		return "uses", true
	case "partner_with", "works_with", "cooperates_with":
		return "collaborates_with", true
	case "subproject_of", "child_of", "under":
		return "belongs_to", true
	case "in", "at", "based_in":
		return "located_in", true
	case "triggers", "leads_to":
		return "causes", true
	case "hinders", "delays", "conflicts_with":
		return "blocks", true
	default:
		return "", false
	}
}

// IsHierarchyPredicate reports whether rel establishes a parent-child tree link.
func IsHierarchyPredicate(rel string) bool {
	return rel == "belongs_to" || rel == "part_of"
}

// DefaultPredicateLabel supplies a concise Chinese verb when no custom label was extracted.
func DefaultPredicateLabel(rel string) string {
	switch rel {
	case "belongs_to":
		return "归属于"
	case "part_of":
		return "组成部分"
	case "located_in":
		return "位于"
	case "works_at":
		return "任职于"
	case "represents":
		return "代表/对接"
	case "manages":
		return "负责管理"
	case "teaches":
		return "授课/指导"
	case "collaborates_with":
		return "协作"
	case "knows":
		return "认识"
	case "works_on":
		return "推进/参与"
	case "uses":
		return "使用"
	case "depends_on":
		return "依赖"
	case "funds_or_grants":
		return "资助/授额"
	case "produces":
		return "产出/打造"
	case "applies_to":
		return "申请/加入"
	case "causes":
		return "引发"
	case "blocks":
		return "阻塞/受限"
	case "related_to":
		return "关联"
	default:
		return "关联"
	}
}

// ValidGraphEntityKind reports whether kind is a first-class graph entity type.
func ValidGraphEntityKind(kind string) bool {
	switch strings.TrimSpace(strings.ToLower(kind)) {
	case "area", "project", "organization", "person", "place", "topic":
		return true
	default:
		return false
	}
}

// StoredRelation is one active row from entity_relations.
type StoredRelation struct {
	FromEntityID      string
	ToEntityID        string
	RelationType      string
	EpistemicTier     string
	Label             string
	Confidence        float64
	Origin            string
	EvidenceNote      string
	ValidFrom         *time.Time
	ValidTo           *time.Time
	EvidenceClaimIDs  []string
	EvidenceSourceIDs []string
	Properties        map[string]any
	UpdatedAt         time.Time
}

// SelectorRecord is one deterministic hard identifier tied to an entity.
type SelectorRecord struct {
	EntityID      string  `json:"entityId"`
	SelectorKind  string  `json:"selectorKind"`
	SelectorValue string  `json:"selectorValue"`
	SourceID      string  `json:"sourceId,omitempty"`
	Confidence    float64 `json:"confidence"`
}

// Insight is one criminological or behavioral detective discovery backed by evidence.
type Insight struct {
	ID                  string          `json:"id"`
	Kind                string          `json:"kind"`
	KindLabel           string          `json:"kindLabel"`
	Title               string          `json:"title"`
	Summary             string          `json:"summary"`
	ActionHint          string          `json:"actionHint,omitempty"`
	EntityID            string          `json:"entityId,omitempty"`
	EntityKey           string          `json:"entityKey,omitempty"`
	EntityName          string          `json:"entityName,omitempty"`
	EntityKind          string          `json:"entityKind,omitempty"`
	SecondaryEntityID   string          `json:"secondaryEntityId,omitempty"`
	SecondaryEntityKey  string          `json:"secondaryEntityKey,omitempty"`
	SecondaryEntityName string          `json:"secondaryEntityName,omitempty"`
	SecondaryEntityKind string          `json:"secondaryEntityKind,omitempty"`
	SampleCount         int             `json:"sampleCount"`
	CounterexampleCount int             `json:"counterexampleCount"`
	WindowDays          int             `json:"windowDays"`
	Confidence          float64         `json:"confidence"`
	State               string          `json:"state"` // active, confirmed, dismissed
	DedupeKey           string          `json:"dedupeKey,omitempty"`
	Metrics             map[string]any  `json:"metrics,omitempty"`
	Evidence            []InsightSource `json:"evidence"`
	CreatedAt           string          `json:"createdAt,omitempty"`
	UpdatedAt           string          `json:"updatedAt,omitempty"`
}

// InsightSource is one clickable original source / claim excerpt supporting a detective insight.
type InsightSource struct {
	SourceID  string `json:"sourceId,omitempty"`
	ClaimID   string `json:"claimId,omitempty"`
	Title     string `json:"title,omitempty"`
	Excerpt   string `json:"excerpt,omitempty"`
	Connector string `json:"connector,omitempty"`
	At        string `json:"at,omitempty"`
}

// InsightKindLabel returns a plain-language Chinese label for an insight kind.
func InsightKindLabel(kind string) string {
	switch kind {
	case InsightSayDoGap:
		return "言行背离 / 精力暗流"
	case InsightSilenceCliff:
		return "沉默断崖 / 临期预警"
	case InsightSemanticBridge:
		return "跨圈语义暗桥"
	case InsightTemporalResonance:
		return "前后脚时间共振"
	case InsightStructuralHub:
		return "关键隐藏枢纽"
	case InsightConflict:
		return "承诺 / 规则冲突"
	case "routine":
		return "固定节律"
	case "preference_freq":
		return "稳定偏好"
	case "place_habit":
		return "地点习惯"
	case "spending":
		return "消费模式"
	default:
		return "隐性模式"
	}
}
