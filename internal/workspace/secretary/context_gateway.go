package secretary

import (
	"slices"
	"strings"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
)

func trimRef(g *memory.ContextGateway, ref memory.Ref, alias, reason, note string) {
	g.Evict(memory.ContextEvent{Ref: ref, Alias: alias, Layer: "L4a", Actor: "budget_trim", Reason: reason, Note: note})
}

func denyMemory(g *memory.ContextGateway, ref memory.Ref) {
	g.Block(memory.ContextEvent{Ref: ref, Actor: "privacy_guard", Reason: "mcp_denied", Note: "当前范围未取得可用记忆"})
}

// The store normally admits hits during retrieval. Adapters returning a
// RecallResult instead must obey the same guards, including the parent of a
// graph hit. A missing link says nothing about vector similarity.
func routeRecall(g *memory.ContextGateway, r *memory.RecallResult, ms []workspace.Memory) {
	if g == nil {
		return
	}
	drawers := map[memory.Ref]string{}
	for _, m := range ms {
		ref := claim("", m).Ref
		drawers[ref] = m.PrivacyDrawer
		// Establish leaf and vault restrictions before inspecting any children.
		if m.PrivacyDrawer == "system_self" || m.PrivacyDrawer == "vault" {
			e := memory.ContextEvent{Ref: ref, Source: "retrieval", Layer: "L4a", Drawer: m.PrivacyDrawer}
			if m.PrivacyDrawer == "system_self" {
				e.Source = "self_leaf"
			}
			g.Admit(e)
		}
	}
	accept := func(ref memory.Ref) bool {
		event := memory.ContextEvent{Ref: ref, Source: "retrieval", Layer: "L4a", Drawer: drawers[ref]}
		if ref.Kind == memory.SourceKind {
			event.Layer = "L4b"
		}
		linked, accepted := false, false
		for _, link := range r.Links {
			if link.To != ref {
				continue
			}
			e := event
			switch link.Via {
			case "vector":
				e.Source = "vector_seed"
			case "hop":
				if link.From.ID == "" || link.From.Kind == "" || link.From.Version < 1 {
					continue
				}
				e.Source, e.ParentRef = "graph_hop", link.From
			default:
				continue
			}
			linked = true
			if g.Admit(e) {
				accepted = true
			}
		}
		if linked {
			return accepted
		}
		return g.Active(ref) || g.Admit(event)
	}
	// Team sources and claims can occur in both lists. Check each route
	// once and share its decision, even when the path was denied.
	decisions := map[memory.Ref]bool{}
	reject := func(ref memory.Ref) bool {
		if _, known := decisions[ref]; !known {
			decisions[ref] = accept(ref)
		}
		return !decisions[ref]
	}
	r.Memories = slices.DeleteFunc(slices.Clone(r.Memories), reject)
	r.Excerpts = slices.DeleteFunc(slices.Clone(r.Excerpts), func(e memory.RecallExcerpt) bool { return reject(e.Ref) })
}

func routeRanked(g *memory.ContextGateway, c *Context, refs []memory.Ref, ms []workspace.Memory) []workspace.Memory {
	seen := map[string]bool{}
	for _, m := range ms {
		ref := claim("", m).Ref
		switch {
		case m.Retired != "":
			trimRef(g, ref, "", "outdated", "当前记忆已退役")
		case !contextbuilder.MemoryAllowed(m, c.Agent):
			denyMemory(g, ref)
		default:
			c.Memories[m.ID] = m
		}
		seen[m.ID] = true
	}
	ranked := []workspace.Memory{}
	for _, ref := range refs {
		if g != nil && ref.Kind != memory.ClaimKind {
			continue
		}
		m, ok := c.Memories[string(ref.ID)]
		if !ok {
			if !seen[string(ref.ID)] {
				g.Block(memory.ContextEvent{Ref: ref, Actor: "privacy_guard", Reason: "source_unavailable", Note: "未取得当前版本"})
			}
			continue
		}
		current := claim("", m).Ref
		if current != ref {
			trimRef(g, ref, "", "outdated", "改用可读现行版本")
		}
		if g.Active(current) || g.Admit(memory.ContextEvent{Ref: current, Source: "retrieval", Layer: "L4a", Drawer: m.PrivacyDrawer}) {
			ranked = append(ranked, m)
		}
	}
	return ranked
}

// These are version checks, not evidence that the referenced records were
// rendered or that they were candidates for the reader.
func routeDependencies(g *memory.ContextGateway, note string, refs []memory.Ref) {
	if g == nil {
		return
	}
	for _, ref := range refs {
		g.Admit(memory.ContextEvent{Ref: ref, Source: "context_dependency", Note: note})
	}
}

// Only a formatted persona brief belongs to the stable prefix. Live cues
// are appended separately and do not identify a particular L4 sublayer.
// Untyped legacy references provide no evidence of placement.
func routeAnchor(g *memory.ContextGateway, a roles.ContextAnchor) bool {
	if g == nil {
		return true
	}
	for _, ref := range uniqueRefs(a.Refs) {
		static := strings.TrimSpace(a.PersonaBrief) != "" && slices.Contains(a.PersonaRefs, ref)
		dynamic := slices.Contains(a.DynamicRefs, ref)
		if static && !g.Admit(memory.ContextEvent{Ref: ref, Source: "summary_anchor", Layer: "BP2", Note: "角色画像摘要依据"}) {
			return false
		}
		if !static || dynamic {
			note := "角色锚点依据"
			if dynamic {
				note = "动态锚点依据"
			}
			if !g.Admit(memory.ContextEvent{Ref: ref, Source: "context_dependency", Note: note}) {
				return false
			}
		}
	}
	for _, leaf := range a.SelfLeaves {
		if !leaf.Ref.ID.Valid() || leaf.Ref.Version < 1 {
			continue
		}
		// 1-hop system_self leaves are terminal: record them explicitly in the
		// working-memory ledger so the 1-hop barrier and Observe v4 replay see them.
		g.Admit(memory.ContextEvent{
			Ref:       leaf.Ref,
			ParentRef: leaf.ParentRef,
			Source:    "self_leaf",
			Drawer:    "system_self",
			Note:      "自我记忆一跳叶子",
		})
	}
	return true
}

// A candidate outside the combined limit did not reach JEV. In particular
// it must not be treated as a negative judgment or given a guessed reason.
func routeCandidates(g *memory.ContextGateway, trace *contextbuilder.JEVTrace, claims []contextbuilder.Claim, excerpts []memory.RecallExcerpt) {
	if g == nil {
		return
	}
	in := map[string]bool{}
	refs := map[memory.Ref]bool{}
	trace.Candidates = slices.DeleteFunc(trace.Candidates, func(c contextbuilder.JEVCandidate) bool {
		in[c.ID] = true
		refs[c.Ref] = true
		if c.Clipped {
			trimRef(g, c.Ref, c.ID, "over_budget", "候选仅保留摘要片段")
		}
		return !g.Admit(memory.ContextEvent{Ref: c.Ref, Alias: c.ID, Source: "retrieval", Layer: "L4a", Note: "候选摘要"})
	})
	check := func(ref memory.Ref, alias string) {
		if !in[alias] && !refs[ref] {
			trimRef(g, ref, alias, "over_budget", "快筛候选数量上限")
		}
	}
	for _, c := range claims {
		check(c.Ref, c.Label)
	}
	for i, e := range excerpts {
		check(e.Ref, contextbuilder.ExcerptAlias(e, i))
	}
}

func reviewDecisions(g *memory.ContextGateway, trace contextbuilder.JEVTrace) map[string]bool {
	visible := map[string]bool{}
	for _, candidate := range trace.Candidates {
		if trace.Fallback == "" && !slices.Contains(trace.Keep, candidate.ID) {
			reason, note := trace.DropReason(candidate.ID)
			if reason == "" {
				reason = "jev_filtered"
			}
			if note == "" {
				switch reason {
				case "outdated":
					note = "记忆已过时"
				case "duplicate":
					note = "重复内容"
				case "low_relevance":
					note = "与本轮问题相关性低"
				default:
					note = "快筛未选用"
				}
			}
			g.Evict(memory.ContextEvent{Ref: candidate.Ref, Alias: candidate.ID, Layer: "L4a", Role: "reader", Actor: "jev_sieve", Reason: reason, Note: note})
		}
	}
	for _, candidate := range trace.Candidates {
		e := memory.ContextEvent{Ref: candidate.Ref, Alias: candidate.ID, Role: "reader", Source: "retrieval", Layer: "L4a", Note: "快筛保留摘要"}
		switch trace.Fallback {
		case "":
			if !slices.Contains(trace.Keep, candidate.ID) {
				continue
			}
		case "skipped":
			e.Note, e.Role = "跳过快筛，保留摘要", "main"
		default:
			e.Note = "快筛回退，保留摘要"
		}
		visible[e.Alias] = g.Admit(e)
	}
	return visible
}

func openExcerpt(g *memory.ContextGateway, candidate contextbuilder.JEVCandidate, body []rune, remaining int) []rune {
	e := memory.ContextEvent{Ref: candidate.Ref, Alias: candidate.ID, Role: "reader", Source: "jev_open", Layer: "L4b", Note: "快筛翻原文"}
	if len(body) > remaining {
		g.Evict(memory.ContextEvent{Ref: e.Ref, Alias: e.Alias, Layer: "L4b", Actor: "budget_trim", Reason: "over_budget", Note: "原文字数上限"})
		body = body[:remaining]
	}
	if strings.TrimSpace(string(body)) == "" {
		g.Admit(memory.ContextEvent{Ref: e.Ref, Alias: e.Alias, Role: "reader", Source: "retrieval", Layer: "L4a", Note: "请求翻原文，未取得可用原话"})
	} else if !g.Upgrade(e) {
		return nil
	}
	return body
}

// AddAttachment keeps the input and its dependency together. A previously
// blocked version cannot return via an attachment.
func (c *Context) AddAttachment(g *memory.ContextGateway, ref memory.Ref, text string) {
	if text == "" || !g.Admit(memory.ContextEvent{Ref: ref, Source: "context_dependency", Note: "本轮附件依据"}) {
		return
	}
	c.AttachmentContext += text + "\n"
	c.Dependencies = append(c.Dependencies, ref)
}
