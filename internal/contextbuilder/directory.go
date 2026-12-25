package contextbuilder

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

var groupsLegendInstructions = prompts.Must("context-groups-legend").Text()

const (
	maxCoreTopicsPerArea = 4
	minCoreTopicCount    = 3
)

// DirectoryAlias returns the permanent typed pointer for a directory entry
// (AR*/PJ*/TP*/PE*/OR*/PL*/E* or SF:*), falling back to positional G<index+1>
// only for synthetic entries that carry neither a database short_id nor a
// canonical self:* key.
func DirectoryAlias(g workspace.StatusCardRef, index int) string {
	if code := strings.TrimSpace(g.ShortCode); code != "" {
		return code
	}
	if strings.HasPrefix(g.Key, "self:") {
		return memory.FormatSelfPointer(g.Key)
	}
	if g.ShortID > 0 {
		return memory.FormatEntityPointer(g.Kind, g.ShortID)
	}
	return fmt.Sprintf("G%d", index+1)
}

// MatchDirectoryAlias resolves a model-supplied directory reference (typed
// permanent pointer AR*/PJ*/TP*/PE*/OR*/PL*/E*, self pointer SF:*, legacy
// G<n>, or raw group key) against the visible directory index.
func MatchDirectoryAlias(raw string, index []workspace.StatusCardRef) (workspace.StatusCardRef, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return workspace.StatusCardRef{}, false
	}
	clean := strings.TrimSpace(strings.Trim(trimmed, "[]()"))
	upper := strings.ToUpper(clean)

	// 1. Exact permanent alias or raw key match.
	for i, g := range index {
		if strings.EqualFold(DirectoryAlias(g, i), clean) || trimmed == g.Key || clean == g.Key {
			return g, true
		}
	}
	// 2. Permanent self pointer (SF:identity -> self:identity).
	if selfKey, ok := memory.ParseSelfPointer(clean); ok {
		for _, g := range index {
			if g.Key == selfKey {
				return g, true
			}
		}
	}
	// 3. Any typed entity pointer resolves by immutable short_id so reclassifying
	//    an entity (e.g. E78 -> TP78) never breaks previously cited pointers.
	if kind, shortID, ok := memory.ParsePointer(clean); ok && kind == memory.EntityKind {
		for _, g := range index {
			if g.ShortID == shortID {
				return g, true
			}
		}
	}
	// 4. Backward-compatible positional G<n> alias.
	for i, g := range index {
		if upper == fmt.Sprintf("G%d", i+1) {
			return g, true
		}
	}
	return workspace.StatusCardRef{}, false
}

func directoryIsStructured(groups []workspace.StatusCardRef) bool {
	for _, g := range groups {
		if g.ShortID > 0 || g.ShortCode != "" || g.ParentKey != "" || len(g.Links) > 0 {
			return true
		}
	}
	return false
}

// writeResidentDirectory renders the BP2-cached L2b directory. When groups carry
// real database short_ids or entity_relations hierarchy, it renders a compact
// 2-level Area -> Project/Core-Topic tree with permanent typed pointers and
// concise cross-chapter graph links; synthetic legacy fixtures stay flat.
func writeResidentDirectory(b *strings.Builder, resident []workspace.StatusCardRef) {
	ordered := orderedResidents(resident)
	if len(ordered) == 0 {
		return
	}
	if !directoryIsStructured(ordered) {
		for i, g := range ordered {
			fmt.Fprintf(b, "%s：%s（%s）\n", DirectoryAlias(g, i), g.Name, g.Kind)
		}
		return
	}

	fmt.Fprintln(b, groupsLegendInstructions)

	byKey := make(map[string]workspace.StatusCardRef, len(ordered))
	aliasByKey := make(map[string]string, len(ordered))
	for i, g := range ordered {
		byKey[g.Key] = g
		aliasByKey[g.Key] = DirectoryAlias(g, i)
	}

	var areas, projects, topics, selfs, others []workspace.StatusCardRef
	for _, g := range ordered {
		switch g.Kind {
		case "area":
			areas = append(areas, g)
		case "project":
			projects = append(projects, g)
		case "topic":
			topics = append(topics, g)
		case "self":
			selfs = append(selfs, g)
		default:
			others = append(others, g)
		}
	}

	// Nest resident projects and topics under their resident parent (area or parent project).
	childProjects := map[string][]workspace.StatusCardRef{}
	childTopics := map[string][]workspace.StatusCardRef{}
	nestedProject := map[string]bool{}
	nestedTopic := map[string]bool{}

	for _, p := range projects {
		if parent, ok := byKey[p.ParentKey]; ok && p.ParentKey != p.Key && (parent.Kind == "area" || parent.Kind == "project") {
			childProjects[parent.Key] = append(childProjects[parent.Key], p)
			nestedProject[p.Key] = true
		}
	}
	for _, tp := range topics {
		if parent, ok := byKey[tp.ParentKey]; ok && tp.ParentKey != tp.Key && (parent.Kind == "area" || parent.Kind == "project") {
			childTopics[parent.Key] = append(childTopics[parent.Key], tp)
			nestedTopic[tp.Key] = true
		}
	}
	// Keep BP2 child topic ordering independent of live memory counts so
	// background extraction increments never invalidate the static cache prefix.
	sortStableTopics := func(list []workspace.StatusCardRef) {
		slices.SortFunc(list, func(a, b workspace.StatusCardRef) int {
			return cmp.Or(cmp.Compare(a.ShortID, b.ShortID), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Key, b.Key))
		})
	}
	for _, list := range childTopics {
		sortStableTopics(list)
	}

	formatLinks := func(links []string) string {
		if len(links) == 0 {
			return ""
		}
		return " → " + strings.Join(links, ", ")
	}
	// Omit live member counts from the BP2 resident directory; exact counts
	// stay in L4 dynamic candidate groups so new claims never bust BP2/BP3.
	formatKind := func(g workspace.StatusCardRef) string {
		if g.ShortID > 0 || g.ShortCode != "" {
			return ""
		}
		return fmt.Sprintf("（%s）", g.Kind)
	}

	renderedProject := map[string]bool{}
	var writeProjectBranch func(p workspace.StatusCardRef, indent string, isLast bool, seen map[string]bool)
	writeProjectBranch = func(p workspace.StatusCardRef, indent string, isLast bool, seen map[string]bool) {
		if seen[p.Key] {
			return
		}
		seen[p.Key] = true
		renderedProject[p.Key] = true
		branch := "├─ "
		childIndent := indent + "│  "
		if isLast {
			branch = "└─ "
			childIndent = indent + "   "
		}
		fmt.Fprintf(b, "%s%s%s：%s%s%s\n", indent, branch, aliasByKey[p.Key], p.Name, formatKind(p), formatLinks(p.Links))
		subProjs := childProjects[p.Key]
		subTopics := childTopics[p.Key]
		for idx, sp := range subProjs {
			writeProjectBranch(sp, childIndent, idx == len(subProjs)-1 && len(subTopics) == 0, seen)
		}
		if len(subTopics) > 0 {
			parts := make([]string, 0, len(subTopics))
			for _, tp := range subTopics {
				parts = append(parts, fmt.Sprintf("%s(%s)", aliasByKey[tp.Key], tp.Name))
			}
			fmt.Fprintf(b, "%s└─ 关联专题：%s\n", childIndent, strings.Join(parts, "、"))
		}
	}

	// 1. Area chapters with nested active projects & core topics.
	for _, a := range areas {
		fmt.Fprintf(b, "%s：%s%s%s\n", aliasByKey[a.Key], a.Name, formatKind(a), formatLinks(a.Links))
		aProjs := childProjects[a.Key]
		aTopics := childTopics[a.Key]
		seen := map[string]bool{a.Key: true}
		for idx, p := range aProjs {
			writeProjectBranch(p, "  ", idx == len(aProjs)-1 && len(aTopics) == 0, seen)
		}
		if len(aTopics) > 0 {
			parts := make([]string, 0, len(aTopics))
			for _, tp := range aTopics {
				parts = append(parts, fmt.Sprintf("%s(%s)", aliasByKey[tp.Key], tp.Name))
			}
			fmt.Fprintf(b, "  └─ 核心专题：%s\n", strings.Join(parts, "、"))
		}
	}

	// 2. Unparented resident projects (plus any cyclic fallback so no resident
	//    project can ever be silently dropped).
	var topProjects []workspace.StatusCardRef
	for _, p := range projects {
		if !nestedProject[p.Key] {
			topProjects = append(topProjects, p)
		}
	}
	renderTopProject := func(p workspace.StatusCardRef) {
		if renderedProject[p.Key] {
			return
		}
		renderedProject[p.Key] = true
		prefix := ""
		if len(areas) > 0 {
			prefix = "  "
		}
		fmt.Fprintf(b, "%s%s：%s%s%s\n", prefix, aliasByKey[p.Key], p.Name, formatKind(p), formatLinks(p.Links))
		seen := map[string]bool{p.Key: true}
		subProjs := childProjects[p.Key]
		subTopics := childTopics[p.Key]
		for idx, sp := range subProjs {
			writeProjectBranch(sp, prefix+"  ", idx == len(subProjs)-1 && len(subTopics) == 0, seen)
		}
		if len(subTopics) > 0 {
			parts := make([]string, 0, len(subTopics))
			for _, tp := range subTopics {
				parts = append(parts, fmt.Sprintf("%s(%s)", aliasByKey[tp.Key], tp.Name))
			}
			fmt.Fprintf(b, "%s  └─ 关联专题：%s\n", prefix, strings.Join(parts, "、"))
		}
	}
	hasStandaloneHeading := false
	ensureStandaloneHeading := func() {
		if !hasStandaloneHeading && len(areas) > 0 {
			b.WriteString("独立项目：\n")
			hasStandaloneHeading = true
		}
	}
	for _, p := range topProjects {
		ensureStandaloneHeading()
		renderTopProject(p)
	}
	for _, p := range projects {
		if !renderedProject[p.Key] {
			ensureStandaloneHeading()
			renderTopProject(p)
		}
	}

	// 3. Unparented resident topics & other entities (primarily in small flat libraries <= 30 groups).
	var loose []workspace.StatusCardRef
	for _, tp := range topics {
		if !nestedTopic[tp.Key] {
			loose = append(loose, tp)
		}
	}
	loose = append(loose, others...)
	if len(loose) > 0 {
		if len(areas) > 0 || len(topProjects) > 0 {
			b.WriteString("其他分组：\n")
		}
		for _, g := range loose {
			prefix := ""
			if len(areas) > 0 || len(topProjects) > 0 {
				prefix = "  "
			}
			fmt.Fprintf(b, "%s%s：%s%s%s\n", prefix, aliasByKey[g.Key], g.Name, formatKind(g), formatLinks(g.Links))
		}
	}

	// 4. Fixed self dimensions on one compact line (SF:identity / SF:taste / SF:goal / SF:rule).
	if len(selfs) > 0 {
		parts := make([]string, 0, len(selfs))
		for _, s := range selfs {
			parts = append(parts, fmt.Sprintf("%s：%s（self）", aliasByKey[s.Key], s.Name))
		}
		fmt.Fprintf(b, "自我维度：%s\n", strings.Join(parts, " · "))
	}
}

// WriteUseDynamicMeta writes per-turn staleness and expired-date cues that are
// independent of JEV memory filtering.
func WriteUseDynamicMeta(b *strings.Builder, u UseContext) {
	if h := u.ProjectHandover; h != nil && h.WrittenAt != nil && h.Stale {
		fmt.Fprintln(b, "交接时效：项目交接说明过期=true")
	}
	if u.Handover.Body != "" && u.Handover.Stale {
		fmt.Fprintln(b, "交接时效：全局交接说明过期=true")
	}
	seen := make(map[string]bool)
	for _, d := range u.Deadlines {
		if state := u.DeadlineStates[d.ID]; state == "expired_unknown" {
			key := deadlineKey(d)
			if !seen[key] {
				fmt.Fprintf(b, "期限状态：%s %s %s\n", state, deadlineAt(d), d.Title)
				seen[key] = true
			}
		}
	}
}

// WriteUseDynamicGroups writes the per-turn L4 fine-grained candidate groups
// (using permanent typed pointers when available) and any skipped-group notice.
func WriteUseDynamicGroups(b *strings.Builder, u UseContext) {
	if u.Ready {
		residentCount := residentIndexCount(u)
		if residentCount < len(u.Index) {
			dynamic := u.Index[residentCount:]
			if directoryIsStructured(dynamic) {
				fmt.Fprintln(b, "\n本轮关联标签与实体（可用永久编号传入 memoryPlan.groups 或查档/图谱工具）：")
				for i := residentCount; i < len(u.Index); i++ {
					g := u.Index[i]
					alias := DirectoryAlias(g, i)
					linkSuffix := ""
					if len(g.Links) > 0 {
						linkSuffix = " → " + strings.Join(g.Links, ", ")
					}
					fmt.Fprintf(b, "%s：%s（%s，%d条）%s\n", alias, g.Name, g.Kind, g.Count, linkSuffix)
				}
			} else {
				fmt.Fprintln(b, "\n本轮候选细粒度分组（供 memoryPlan 按需选用）：")
				for i := residentCount; i < len(u.Index); i++ {
					g := u.Index[i]
					fmt.Fprintf(b, "%s：%s（%s，%d条）\n", DirectoryAlias(g, i), g.Name, g.Kind, g.Count)
				}
			}
		}
	}
	if u.Coverage != nil && len(u.Coverage.Skipped) > 0 {
		fmt.Fprintln(b, "\n这几组没来得及看："+strings.Join(u.Coverage.Skipped, "、"))
	}
}

// RefineDynamicDirectory purifies the L4 dynamic tail of u.Index after JEV
// filtering so tags belonging exclusively to JEV-dropped noise memories never
// pollute the prompt. The BP2 resident prefix u.Index[:ResidentIndexCount] is
// never modified.
func RefineDynamicDirectory(u UseContext, kept, allDynamic []workspace.Memory) UseContext {
	if !u.Ready {
		return u
	}
	residentCount := residentIndexCount(u)
	if residentCount >= len(u.Index) {
		return u
	}
	dynamic := u.Index[residentCount:]
	// Synthetic unit fixtures may populate dynamic Index entries without
	// attaching Groups/Mentions to memories; leave them intact.
	hasGroupMetadata := false
	dynamicKeys := make(map[string]bool, len(dynamic))
	for _, g := range dynamic {
		if g.Key != "" {
			dynamicKeys[g.Key] = true
		}
	}
	for _, m := range allDynamic {
		for _, g := range m.Groups {
			if dynamicKeys["entity:"+g.EntityID] {
				hasGroupMetadata = true
				break
			}
		}
		if hasGroupMetadata {
			break
		}
		for _, mt := range m.Mentions {
			if dynamicKeys["entity:"+mt.EntityID] {
				hasGroupMetadata = true
				break
			}
		}
		if hasGroupMetadata {
			break
		}
		if oneOf(m.Category, "identity", "taste", "rule", "goal") && dynamicKeys["self:"+m.Category] {
			hasGroupMetadata = true
			break
		}
	}
	if !hasGroupMetadata {
		return u
	}
	out := u
	resident := slices.Clone(u.Index[:residentCount])
	if len(kept) == 0 {
		out.Index = resident
		return out
	}
	keptKeys := ChooseGroups(dynamic, kept, maxDynamicDirectoryGroups)
	byKey := make(map[string]workspace.StatusCardRef, len(dynamic))
	for _, g := range dynamic {
		byKey[g.Key] = g
	}
	filtered := make([]workspace.StatusCardRef, 0, len(keptKeys))
	for _, key := range keptKeys {
		if g, ok := byKey[key]; ok {
			filtered = append(filtered, g)
		}
	}
	out.Index = append(resident, filtered...)
	return out
}
