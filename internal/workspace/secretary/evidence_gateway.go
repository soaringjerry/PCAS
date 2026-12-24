package secretary

import (
	"slices"
	"strings"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
)

func expandableClaims(g *memory.ContextGateway, claims []contextbuilder.Claim, remaining int) []contextbuilder.Claim {
	if g == nil {
		return claims
	}
	return slices.DeleteFunc(claims, func(c contextbuilder.Claim) bool {
		if !g.Active(c.Ref) || !g.CanExpand(c.Ref) {
			return true
		}
		if remaining > 0 {
			return false
		}
		g.Evict(memory.ContextEvent{Ref: c.Ref, Alias: c.Label, Layer: "L4b", Actor: "budget_trim", Reason: "over_budget", Note: "原文预算已用尽"})
		g.Admit(memory.ContextEvent{Ref: c.Ref, Alias: c.Label, Source: "retrieval", Layer: "L4a", Note: "仅保留记忆摘要"})
		return true
	})
}

// Compare with the actual budgeted windows. Redaction and URL folding are
// part of the representation, not indicators of a budget cut.
func trimWindows(g *memory.ContextGateway, groups, budgeted []contextbuilder.EvidenceGroup, refs map[string]memory.Ref) {
	kept := map[string]map[memory.Ref]string{}
	for _, group := range budgeted {
		kept[group.Label] = map[memory.Ref]string{}
		for _, m := range group.Window.Messages {
			kept[group.Label][m.Ref] = m.Text
		}
	}
	for _, group := range groups {
		idx := slices.IndexFunc(group.Window.Messages, func(m memory.ConversationMessage) bool { return m.Anchor })
		if idx < 0 {
			continue
		}
		label, _, _ := strings.Cut(group.Label, ", ")
		anchor := group.Window.Messages[idx].Ref
		for _, m := range group.Window.Messages {
			text, ok := kept[group.Label][m.Ref]
			if !ok || text != contextbuilder.FoldLongURLs(HideIdentifiers(m.Text)) {
				parent := anchor
				if m.Ref == anchor {
					parent = refs[label]
				}
				contextbuilder.TrimEvidence(g, m.Ref, parent, "证据共享字数上限")
			}
		}
	}
}

// A one-rune budget can leave only the clipping marker.
func hasEvidenceText(text string) bool {
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), "…")) != ""
}

// Only a non-empty, retained anchor proves that a request to open a claim
// resulted in original evidence. Neighbors are context, not extra anchors.
func routeEvidence(g *memory.ContextGateway, groups []contextbuilder.EvidenceGroup, claims []contextbuilder.Claim, remaining int, reviewed bool) []contextbuilder.EvidenceGroup {
	budgeted := contextbuilder.BudgetEvidence(groups, remaining)
	if g == nil {
		return budgeted
	}
	refs := map[string]memory.Ref{}
	for _, claim := range claims {
		refs[claim.Label] = claim.Ref
	}
	trimWindows(g, groups, budgeted, refs)
	opened := map[memory.Ref]bool{}
	var out []contextbuilder.EvidenceGroup
	for _, group := range budgeted {
		ms := group.Window.Messages
		idx := slices.IndexFunc(ms, func(m memory.ConversationMessage) bool { return m.Anchor })
		if idx < 0 {
			continue
		}
		anchor := ms[idx]
		var labels []string
		for label := range strings.SplitSeq(group.Label, ", ") {
			parent, ok := refs[label]
			if !ok || !g.CanExpand(parent) {
				continue
			}
			e := memory.ContextEvent{Ref: anchor.Ref, ParentRef: parent, Source: "retrieval", Layer: "L4b", Note: "记忆的来源上下文"}
			if reviewed && hasEvidenceText(anchor.Text) {
				e.Role, e.Source, e.Note = "reader", "jev_open", "快筛翻原文"
				if !g.Upgrade(e) {
					continue
				}
				g.Upgrade(memory.ContextEvent{Ref: parent, Alias: label, Source: "jev_open", Layer: "L4b", Role: "reader", Note: "已取得记忆的原话"})
				opened[parent] = true
			} else if !g.Admit(e) {
				continue
			}
			labels = append(labels, label)
		}
		if len(labels) == 0 {
			continue
		}
		group.Label = strings.Join(labels, ", ")
		group.Window.Messages = slices.DeleteFunc(ms, func(m memory.ConversationMessage) bool {
			return m.Ref != anchor.Ref && !g.Admit(memory.ContextEvent{Ref: m.Ref, ParentRef: anchor.Ref, Source: "retrieval", Layer: "L4b", Note: "原话相邻消息"})
		})
		out = append(out, group)
	}
	if reviewed {
		for _, c := range claims {
			if !opened[c.Ref] && g.Active(c.Ref) {
				g.Admit(memory.ContextEvent{Ref: c.Ref, Alias: c.Label, Source: "retrieval", Layer: "L4a", Role: "reader", Note: "请求翻原文，未取得可用原话"})
			}
		}
	}
	return out
}
