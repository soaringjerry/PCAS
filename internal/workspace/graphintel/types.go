// Package graphintel owns PCAS's investigative relational-graph domain:
// property-graph predicates, deterministic hard-selector linking, ego-debiased
// PMI topology, Louvain community detection, Brandes betweenness centrality,
// autonomous AI graph weaving, and criminological/behavioral detective mining.
// It contains zero SQL or database driver imports.
package graphintel

import (
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

const (
	// WeaveStage is the background queue stage for incremental AI graph weaving.
	WeaveStage = "memory.graph_weave"
	// WeaveHourlyCalls bounds autonomous background graph-weaving calls per hour.
	WeaveHourlyCalls = 20
	// WeaveRuleVersion bumps when weaver prompt/output contracts change materially.
	WeaveRuleVersion = 2

	// DetectiveStage is the background queue stage for criminological/behavioral insight discovery.
	DetectiveStage = "memory.graph_detective"
	// DetectiveHourlyCalls bounds autonomous detective verification calls per hour.
	DetectiveHourlyCalls = 4
)

// Epistemic tiers strictly isolate verified facts, AI-inferred edges, hard selectors, and statistical hypotheses.
const (
	TierFact       = "fact"
	TierInferred   = "inferred"
	TierSelector   = "selector"
	TierHypothesis = "hypothesis"
)

// PredicateHypothesized is the dedicated relation_type for detective hypothesis edges
// so hypotheses never collide with fact/inferred/selector rows on the composite key.
const PredicateHypothesized = "hypothesized_link"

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
	case PredicateHypothesized:
		return "侦探假设"
	default:
		return "关联"
	}
}

// ValidPredicateSignature checks domain/range entity-kind constraints for investigative predicates
// so nonsensical triples (e.g. topic works_at topic, place teaches person) are deterministically rejected.
func ValidPredicateSignature(fromKind, toKind, pred string) bool {
	fk := strings.TrimSpace(strings.ToLower(fromKind))
	tk := strings.TrimSpace(strings.ToLower(toKind))
	if !ValidGraphEntityKind(fk) || !ValidGraphEntityKind(tk) {
		return false
	}
	in := func(k string, allowed ...string) bool {
		for _, a := range allowed {
			if k == a {
				return true
			}
		}
		return false
	}
	switch pred {
	case "works_at":
		return fk == "person" && in(tk, "organization", "project")
	case "represents":
		return in(fk, "person", "organization") && in(tk, "organization", "project", "topic")
	case "manages":
		return in(fk, "person", "organization") && in(tk, "organization", "project", "area", "topic", "place")
	case "teaches":
		return in(fk, "person", "organization") && in(tk, "person", "topic", "project", "organization")
	case "collaborates_with":
		return in(fk, "person", "organization", "project") && in(tk, "person", "organization", "project")
	case "knows":
		return fk == "person" && tk == "person"
	case "works_on":
		return in(fk, "person", "organization") && in(tk, "project", "topic", "area")
	case "uses":
		return in(fk, "person", "organization", "project", "area") && in(tk, "project", "organization", "topic", "place")
	case "depends_on":
		return in(fk, "project", "organization", "topic", "area") && in(tk, "project", "organization", "topic", "person", "place")
	case "funds_or_grants":
		return in(fk, "person", "organization", "area", "project") && in(tk, "person", "organization", "project", "topic")
	case "produces":
		return in(fk, "person", "organization", "project") && in(tk, "project", "topic", "organization")
	case "applies_to":
		return in(fk, "person", "organization", "project") && in(tk, "organization", "project", "topic", "area")
	case "located_in":
		return in(tk, "place", "organization")
	case "belongs_to", "part_of":
		return fk != "area" || tk == "area"
	case "causes", "blocks":
		return true
	case "related_to", PredicateHypothesized:
		return true
	default:
		return false
	}
}

// WeaveAllowedPredicate returns true only for the 17 specific directional predicates allowed in AI weaving
// (generic related_to is excluded because PMI co-occurrence already captures undirected co-mentions).
func WeaveAllowedPredicate(pred string) bool {
	return pred != "" && pred != "related_to" && pred != PredicateHypothesized && ValidPredicate(pred)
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
	ID                string
	FromEntityID      string
	ToEntityID        string
	RelationType      string
	EpistemicTier     string
	Label             string
	Confidence        float64
	Origin            string
	EvidenceNote      string
	EvidenceQuote     string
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
	EvidenceRefs        []memory.Ref    `json:"-"`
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
	State               string          `json:"state"` // active, confirmed, dismissed, resolved, expired
	ResolvedAt          string          `json:"resolvedAt,omitempty"`
	ResolvedReason      string          `json:"resolvedReason,omitempty"`
	ActionItemID        string          `json:"actionItemId,omitempty"`
	DedupeKey           string          `json:"dedupeKey,omitempty"`
	Metrics             map[string]any  `json:"metrics,omitempty"`
	Evidence            []InsightSource `json:"evidence"`
	CreatedAt           string          `json:"createdAt,omitempty"`
	UpdatedAt           string          `json:"updatedAt,omitempty"`
}

// InsightSource is one clickable original source / claim excerpt supporting a detective insight.
type InsightSource struct {
	SourceID     string `json:"sourceId,omitempty"`
	ClaimID      string `json:"claimId,omitempty"`
	ClaimVersion int    `json:"-"`
	Title        string `json:"title,omitempty"`
	Excerpt      string `json:"excerpt,omitempty"`
	Connector    string `json:"connector,omitempty"`
	At           string `json:"at,omitempty"`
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

// FormatInsightFeedbackAction returns the owner-facing audit summary for insight feedback.
func FormatInsightFeedbackAction(title, targetState string) string {
	return "情报反馈：" + strings.TrimSpace(title) + " -> " + strings.TrimSpace(targetState)
}

// FormatInsightTaskAction returns the owner-facing audit summary for promoting an insight to a task.
func FormatInsightTaskAction(taskTitle string) string {
	return "情报转待办：" + strings.TrimSpace(taskTitle)
}

// FormatRelationCorrectionAction returns the owner-facing audit summary for relation correction.
func FormatRelationCorrectionAction(action string) string {
	return "图谱关系纠错：" + strings.TrimSpace(action)
}

// FormatReversedHierarchyLabel flips child->parent labels when displaying a parent->child hierarchy edge.
func FormatReversedHierarchyLabel(label string) string {
	if label == "" || label == "归属于" || label == "组成部分" {
		return "包含"
	}
	return label
}

// FormatDetectiveSituationCue formats a high-confidence detective lead for Secretary situational grounding.
func FormatDetectiveSituationCue(title, actionHint string) string {
	cue := "[图谱线索] " + strings.TrimSpace(title)
	if h := strings.TrimSpace(actionHint); h != "" {
		cue += "（建议：" + h + "）"
	}
	return cue
}
