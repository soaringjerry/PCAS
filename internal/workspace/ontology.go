package workspace

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// OntologyManager owns structured memory taxonomy health audits, automatic
// curation proposals (split-by-source, parent-child reparent, cross-type merge,
// retype, hide), and reversible manual entity governance actions.
type OntologyManager interface {
	AuditOntology(ctx context.Context, scope memory.Scope, refresh bool) (OntologyAuditReport, error)
	ApplyOntologyProposal(ctx context.Context, scope memory.Scope, proposalID string) (OntologyProposal, error)
	ApplyOntologyProposalsBatch(ctx context.Context, scope memory.Scope, req OntologyBatchApplyRequest) (OntologyBatchApplyResult, error)
	DismissOntologyProposal(ctx context.Context, scope memory.Scope, proposalID string) (OntologyProposal, error)
	UndoOntologyProposal(ctx context.Context, scope memory.Scope, proposalID string) (OntologyProposal, error)
	ReparentEntity(ctx context.Context, scope memory.Scope, entityID string, req EntityReparentRequest) error
	MergeEntityGovernance(ctx context.Context, scope memory.Scope, sourceEntityID string, req EntityMergeRequest) (OntologyProposal, error)
	RetypeEntity(ctx context.Context, scope memory.Scope, entityID string, req EntityRetypeRequest) (OntologyProposal, error)
	SetEntityVisibility(ctx context.Context, scope memory.Scope, entityID string, hidden bool) error
	SplitEntityBySource(ctx context.Context, scope memory.Scope, entityID string) (OntologyProposal, error)
}

type OntologyHealthMetrics struct {
	Score               int `json:"score"` // 0..100
	TotalEntities       int `json:"totalEntities"`
	ConnectedEntities   int `json:"connectedEntities"`
	OrphanEntities      int `json:"orphanEntities"`
	HierarchyLinks      int `json:"hierarchyLinks"`
	CrossTypeDuplicates int `json:"crossTypeDuplicates"`
	GenericLabels       int `json:"genericLabels"`
	UnknownEntities     int `json:"unknownEntities"`
	HiddenEntities      int `json:"hiddenEntities"`
}

type SplitTargetPreview struct {
	TargetEntityID     string   `json:"targetEntityId"`
	TargetName         string   `json:"targetName"`
	TargetKind         string   `json:"targetKind"`
	ClaimCount         int      `json:"claimCount"`
	ClaimIDs           []string `json:"claimIds,omitempty"`
	ConversationTitles []string `json:"conversationTitles,omitempty"`
}

type OntologyProposalPayload struct {
	ExpectedSourceKind string               `json:"expectedSourceKind,omitempty"`
	ExpectedTargetKind string               `json:"expectedTargetKind,omitempty"`
	RelationType       string               `json:"relationType,omitempty"`
	NewType            string               `json:"newType,omitempty"`
	Hidden             *bool                `json:"hidden,omitempty"`
	SplitTargets       []SplitTargetPreview `json:"splitTargets,omitempty"`
	UnmatchedCount     int                  `json:"unmatchedCount,omitempty"`
	SharedConvs        int                  `json:"sharedConvs,omitempty"`
	TotalConvs         int                  `json:"totalConvs,omitempty"`
}

type OntologyProposal struct {
	ID             string                  `json:"id"`
	Action         string                  `json:"action"` // merge, reparent, split_by_source, retype, hide
	SourceEntityID string                  `json:"sourceEntityId"`
	SourceName     string                  `json:"sourceName"`
	SourceKind     string                  `json:"sourceKind"`
	SourceCount    int                     `json:"sourceCount"`
	TargetEntityID string                  `json:"targetEntityId,omitempty"`
	TargetName     string                  `json:"targetName,omitempty"`
	TargetKind     string                  `json:"targetKind,omitempty"`
	TargetCount    int                     `json:"targetCount,omitempty"`
	Payload        OntologyProposalPayload `json:"payload"`
	Reason         string                  `json:"reason"`
	Confidence     float64                 `json:"confidence"`
	Origin         string                  `json:"origin"`
	State          string                  `json:"state"` // pending, applied, dismissed, undone
	CreatedAt      string                  `json:"createdAt"`
	AppliedAt      string                  `json:"appliedAt,omitempty"`
	UndoneAt       string                  `json:"undoneAt,omitempty"`
}

type OntologyAuditReport struct {
	Metrics   OntologyHealthMetrics `json:"metrics"`
	Pending   []OntologyProposal    `json:"pending"`
	Applied   []OntologyProposal    `json:"applied"`
	Dismissed int                   `json:"dismissed"`
}

type OntologyBatchApplyRequest struct {
	ProposalIDs   []string `json:"proposalIds,omitempty"`
	MinConfidence float64  `json:"minConfidence,omitempty"`
	Actions       []string `json:"actions,omitempty"`
}

type OntologyBatchApplyResult struct {
	Applied int                `json:"applied"`
	Skipped int                `json:"skipped"`
	Items   []OntologyProposal `json:"items"`
}

type EntityReparentRequest struct {
	ParentEntityID string `json:"parentEntityId"` // empty clears parent
	RelationType   string `json:"relationType,omitempty"`
	Note           string `json:"note,omitempty"`
}

type EntityMergeRequest struct {
	TargetEntityID string `json:"targetEntityId"`
	Reason         string `json:"reason,omitempty"`
}

type EntityRetypeRequest struct {
	BaseVersion        int    `json:"baseVersion,omitempty"`
	ExpectedEntityType string `json:"expectedEntityType,omitempty"`
	EntityType         string `json:"entityType"` // area, project, person, place, topic
}

var (
	OntologyCourseCodeRe   = regexp.MustCompile(`(?i)\b([A-Z]{2,5}\s?\d{3,4}[A-Z]?)\b`)
	ontologyGenericShortRe = regexp.MustCompile(`(?i)^(a\d+|ass?(ignment)?\s*\d*|lab\s*\d*|quiz\s*\d*|hw\s*\d*|task\s*\d*|week\s*\d+|part\s*\d+|essay\s*\d*|report\s*\d*|assessment\s*\d*|exam\s*\d*|midterm|final|pre|ppt|slides?|notes?|draft)$`)
)

var ontologyGenericWords = map[string]bool{
	"作业": true, "报告": true, "论文": true, "期中": true, "期末": true,
	"考试": true, "展示": true, "演讲": true, "实验": true, "笔记": true,
	"草稿": true, "汇报": true, "答辩": true, "复习": true, "预习": true,
	"总结": true, "提纲": true, "大纲": true, "作业1": true, "作业2": true,
	"作业3": true, "任务1": true, "任务2": true, "第一周": true, "第二周": true,
}

var ontologyGenericSuffixes = []string{"作业", "信息图", "评估", "报告", "论文", "实验", "答辩", "汇报", "复核"}

func IsCourseCodeName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if len(trimmed) < 5 || len(trimmed) > 12 {
		return false
	}
	loc := OntologyCourseCodeRe.FindString(trimmed)
	return strings.EqualFold(strings.ReplaceAll(loc, " ", ""), strings.ReplaceAll(trimmed, " ", ""))
}

func IsGenericDeliverableName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return false
	}
	low := strings.ToLower(trimmed)
	if ontologyGenericShortRe.MatchString(low) || ontologyGenericWords[low] {
		return true
	}
	for _, suffix := range ontologyGenericSuffixes {
		if strings.HasSuffix(trimmed, suffix) && len([]rune(trimmed)) <= 10 {
			return true
		}
	}
	return false
}

func OntologyKindLabel(k string) string {
	switch k {
	case "area":
		return "领域"
	case "project":
		return "工作室"
	case "person":
		return "人物"
	case "place":
		return "地点"
	case "topic":
		return "话题"
	case "unknown":
		return "待定型"
	case "organization":
		return "机构"
	default:
		return k
	}
}

func OntologyMergeReason(name, dupKind string, dupCount int, keeperKind string, keeperCount int) string {
	return fmt.Sprintf("「%s」同时存在「%s」(%d条) 与「%s」(%d条) 两个同名实体，建议合并至「%s」以消除重复分裂节点",
		name, OntologyKindLabel(dupKind), dupCount, OntologyKindLabel(keeperKind), keeperCount, OntologyKindLabel(keeperKind))
}

func OntologySplitReason(name string, matched, total int, targets []SplitTargetPreview) string {
	var parts []string
	for i, t := range targets {
		if i >= 4 {
			break
		}
		parts = append(parts, fmt.Sprintf("%s(%d条)", t.TargetName, t.ClaimCount))
	}
	return fmt.Sprintf("「%s」是泛化作业/子任务标签，其 %d/%d 条记忆按原始对话标题与上下文归属多个课程/项目：%s，建议一键精准拆分归位",
		name, matched, total, strings.Join(parts, "、"))
}

func OntologyDeliverableReparentReason(name string, matched, total int, targetName string) string {
	return fmt.Sprintf("「%s」属于具体子任务/交付物，按对话上下文 %d/%d 条记忆均指向「%s」，建议作为子项挂载到其名下",
		name, matched, total, targetName)
}

func OntologyConvReparentReason(name string, shared, total int, parentName string) string {
	return fmt.Sprintf("「%s」在 %d/%d 场对话中都聚焦于「%s」，建议建立父子归属关系让图谱成簇更清晰",
		name, shared, total, parentName)
}

func OntologyAreaReparentReason(name string, dom float64, areaName string) string {
	return fmt.Sprintf("工作室/课程「%s」有 %d%% 的记忆归属「%s」领域，建议挂载为其下属主干项目",
		name, int(math.Round(dom*100)), areaName)
}

func OntologyHideReason(name string) string {
	return fmt.Sprintf("孤立长尾话题「%s」仅关联 1 条记忆且无其他连线，建议从图谱主视野折叠（原记忆 100%% 保留可搜索）", name)
}

func OntologyActionSummary(action string) string {
	return "图谱结构整理：" + action
}

func OntologyManualMergeReason() string {
	return "手动合并实体（支持一键撤销）"
}

func OntologyManualRetypeReason(newType string) string {
	return "手动更改实体类型为「" + OntologyKindLabel(newType) + "」"
}

func OntologyManualSplitReason() string {
	return "按对话来源拆分记忆至对应课程/项目"
}
