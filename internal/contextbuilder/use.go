package contextbuilder

import (
	"cmp"
	"context"
	"slices"
	"sort"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// globalRequirementRunes is the room of the requirements that apply
// everywhere: about 3,000 Chinese tokens. Each one beyond it is counted.
const globalRequirementRunes = 6000

// Two-level directory bounds: small libraries stay flat in L2; larger libraries
// keep top-level resident groups (self/area/project) in L2 and disclose only
// recall-matched fine-grained candidates in L4.
const (
	flatDirectoryThreshold    = 30
	maxDynamicDirectoryGroups = 12
)

// unrestrictedScope is the scope that the model reads for a requirement that
// applies everywhere.
const unrestrictedScope = "不限范围：每轮落实"

// UseUnit is the storage of the memory that one turn or run is given, in its
// transaction. Each method reads or writes; none decides.
type UseUnit interface {
	// VisibleGroups are the groups of memory that the agent may read for the
	// item, with their member counts.
	VisibleGroups(ctx context.Context, agent workspace.Agent, thing *string) ([]workspace.StatusCardRef, error)
	// Studio is true when the project handovers are installed.
	Studio(ctx context.Context) (bool, error)
	Item(ctx context.Context, id string) (workspace.Item, error)
	ProjectHandover(ctx context.Context, project string) (workspace.ProjectHandover, error)
	// ProjectGroups are the group keys of the entities of a project.
	ProjectGroups(ctx context.Context, project string) ([]string, error)
	Requirements(ctx context.Context) (workspace.AssistantRequirementList, error)
	Deadlines(ctx context.Context) (workspace.DeadlineList, error)
	// Memories are the current memories with the IDs that the agent may use
	// for the item.
	Memories(ctx context.Context, agent workspace.Agent, thing *string, ids []string) ([]workspace.Memory, error)
	// Repeated are the memories said in two conversations or sources at least.
	Repeated(ctx context.Context, ids []string) ([]string, error)
	// Overflow records the count of what did not fit, by reason.
	Overflow(ctx context.Context, reason string, count int) error
}

// FinishUse completes the memory that a turn or a run is given: the groups
// the agent may read, the project's handover and group, the requirements
// that apply everywhere within their room (confirmed first, then repeated,
// then the latest), the remembered dates, and the recalled memories in
// their order. A requirement with a scope reaches the input only when recall
// finds it. Each memory given is a dependency of the input.
func FinishUse(ctx context.Context, u UseUnit, agent workspace.Agent, thing *string, ranked []workspace.Memory, use *UseContext) error {
	g := memory.GatewayFrom(ctx)
	// Recheck the drawer on the actual version selected for the input. A
	// requirement and a recalled claim may be two routes to the same ref.
	stable := func(m workspace.Memory, note string) bool {
		return g.Admit(memory.ContextEvent{Ref: claimRef(m), Source: "summary_anchor", Layer: "BP2", Drawer: m.PrivacyDrawer, Note: note})
	}
	dynamic := func(m workspace.Memory) bool {
		return g.Admit(memory.ContextEvent{Ref: claimRef(m), Source: "retrieval", Layer: "L4a", Drawer: m.PrivacyDrawer})
	}
	if !use.Installed {
		if g != nil {
			ranked = slices.DeleteFunc(slices.Clone(ranked), func(m workspace.Memory) bool { return !dynamic(m) })
		}
		use.Supplemental = ranked
		for _, m := range ranked {
			use.Dependencies = append(use.Dependencies, claimRef(m))
		}
		return nil
	}
	visible, err := u.VisibleGroups(ctx, agent, thing)
	if err != nil {
		return err
	}
	use.Index = visible
	if thing != nil {
		if err := projectContext(ctx, u, *thing, use); err != nil {
			return err
		}
	}
	requirements, err := u.Requirements(ctx)
	if err != nil {
		return err
	}
	deadlines, err := u.Deadlines(ctx)
	if err != nil {
		return err
	}
	var unrestrictedReqIDs, scopedReqIDs []string
	ids := []string{}
	for _, r := range requirements.Items {
		if r.Unrestricted {
			unrestrictedReqIDs = append(unrestrictedReqIDs, r.MemoryID)
			ids = append(ids, r.MemoryID)
		} else {
			scopedReqIDs = append(scopedReqIDs, r.MemoryID)
		}
	}
	for _, d := range deadlines.Items {
		ids = append(ids, d.MemoryID)
	}
	for _, m := range ranked {
		ids = append(ids, m.ID)
	}
	scopedCounter, hasScopedCounter := u.(interface {
		CountVisibleMemories(ctx context.Context, agent workspace.Agent, thing *string, ids []string) (int, error)
	})
	if !hasScopedCounter {
		ids = append(ids, scopedReqIDs...)
	}
	ms, err := u.Memories(ctx, agent, thing, ids)
	if err != nil {
		return err
	}
	byID := map[string]workspace.Memory{}
	for _, m := range ms {
		byID[m.ID] = m
	}
	repeated := map[string]bool{}
	if len(unrestrictedReqIDs) > 1 {
		repeatedIDs, err := u.Repeated(ctx, unrestrictedReqIDs)
		if err != nil {
			return err
		}
		for _, id := range repeatedIDs {
			repeated[id] = true
		}
	}
	sort.SliceStable(requirements.Items, func(i, j int) bool {
		a, b := byID[requirements.Items[i].MemoryID], byID[requirements.Items[j].MemoryID]
		if (a.Confirmation == "confirmed") != (b.Confirmation == "confirmed") {
			return a.Confirmation == "confirmed"
		}
		if repeated[a.ID] != repeated[b.ID] {
			return repeated[a.ID]
		}
		if a.ExpressedAt != b.ExpressedAt {
			return a.ExpressedAt > b.ExpressedAt
		}
		return a.ID < b.ID
	})
	use.RequirementScopes = map[string]string{}
	seen := map[string]bool{}
	accept := func(m workspace.Memory) {
		use.Dependencies = append(use.Dependencies, claimRef(m))
		seen[m.ID] = true
	}
	used, omitted, scoped := 0, 0, 0
	if hasScopedCounter && len(scopedReqIDs) > 0 {
		scoped, err = scopedCounter.CountVisibleMemories(ctx, agent, thing, scopedReqIDs)
		if err != nil {
			return err
		}
	}
	for _, r := range requirements.Items {
		if !r.Unrestricted {
			if !hasScopedCounter {
				if _, ok := byID[r.MemoryID]; ok {
					scoped++
				}
			}
			continue
		}
		m, ok := byID[r.MemoryID]
		if !ok {
			continue
		}
		if !stable(m, "常驻要求") {
			continue
		}
		n := len([]rune(m.Text))
		if used+n > globalRequirementRunes {
			g.Evict(memory.ContextEvent{Ref: claimRef(m), Layer: "BP2", Actor: "budget_trim", Reason: "over_budget", Note: "常驻要求字数上限"})
			omitted++
			continue
		}
		used += n
		use.RequirementScopes[m.ID] = unrestrictedScope
		use.Rules = append(use.Rules, m)
		accept(m)
	}
	for _, overflow := range []struct {
		reason string
		count  int
	}{{"scoped_requirement_left_to_recall", scoped}, {"global_requirement_char_budget", omitted}} {
		if overflow.count > 0 {
			if err := u.Overflow(ctx, overflow.reason, overflow.count); err != nil {
				return err
			}
		}
	}
	use.DeadlineMemories = map[string]workspace.Memory{}
	use.DeadlineStates = map[string]string{}
	for _, d := range deadlines.Items {
		if m, ok := byID[d.MemoryID]; ok && stable(m, "固定安排") {
			use.Deadlines = append(use.Deadlines, d.Deadline)
			use.DeadlineStates[d.ID] = d.DateStatus
			use.DeadlineMemories[m.ID] = m
			accept(m)
		}
	}
	// Requirements and fixed arrangements never compete with recall slots.
	for _, m := range ranked {
		v, ok := byID[m.ID]
		switch {
		case !ok:
			g.Block(memory.ContextEvent{Ref: claimRef(m), Actor: "privacy_guard", Reason: "source_unavailable", Note: "当前范围未取得可用记忆"})
		case seen[m.ID]:
			g.Evict(memory.ContextEvent{Ref: claimRef(v), Actor: "budget_trim", Reason: "duplicate", Note: "当前上下文已收录"})
		case dynamic(v):
			use.Supplemental = append(use.Supplemental, v)
			accept(v)
		}
	}
	if g != nil {
		ranked = slices.DeleteFunc(slices.Clone(ranked), func(m workspace.Memory) bool { return !g.Active(claimRef(m)) })
	}
	use.Groups = ChooseGroups(use.Index, ranked, len(use.Index))
	if use.ProjectGroup != "" {
		use.Groups = append([]string{use.ProjectGroup}, use.Groups...)
	}
	use.Index, use.ResidentIndexCount = PartitionDirectory(use.Index, use.Groups, use.ProjectGroup)
	use.Dependencies = uniqueRefs(use.Dependencies)
	return nil
}

// Keep G aliases in the same order for the renderer, readers and tools.
func orderedResidents(groups []workspace.StatusCardRef) []workspace.StatusCardRef {
	compare := func(a, b workspace.StatusCardRef) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Key, b.Key))
	}
	if slices.IsSortedFunc(groups, compare) {
		return groups
	}
	out := slices.Clone(groups)
	slices.SortFunc(out, compare)
	return out
}

// PartitionDirectory splits the visible group directory into a stable L2
// resident prefix (areas, self dimensions, active workspace projects, plus up
// to 4 core child topics per area) and a bounded L4 dynamic tail of
// recall-matched fine-grained groups (topics, people, inactive historical
// projects, places, organizations). Libraries at or below
// flatDirectoryThreshold stay fully resident so small workspaces keep every
// group visible.
func PartitionDirectory(index []workspace.StatusCardRef, proposed []string, projectGroup string) ([]workspace.StatusCardRef, int) {
	if len(index) <= flatDirectoryThreshold {
		return orderedResidents(index), len(index)
	}
	hasActiveProjects := slices.ContainsFunc(index, func(g workspace.StatusCardRef) bool {
		return g.Kind == "project" && g.Active
	})
	resident := make([]workspace.StatusCardRef, 0, len(index))
	byKey := make(map[string]workspace.StatusCardRef, len(index))
	inResident := make(map[string]bool, len(index))
	residentAreas := make(map[string]bool)
	for _, g := range index {
		byKey[g.Key] = g
		isResidentProject := g.Kind == "project" && (!hasActiveProjects || g.Active)
		if oneOf(g.Kind, "self", "area") || isResidentProject || (projectGroup != "" && g.Key == projectGroup) {
			resident = append(resident, g)
			inResident[g.Key] = true
			if g.Kind == "area" {
				residentAreas[g.Key] = true
			}
		}
	}
	// Promote up to maxCoreTopicsPerArea high-signal child topics under each
	// resident area so L2b gives a concise 2-level overview of core themes.
	if len(residentAreas) > 0 {
		topicsByArea := map[string][]workspace.StatusCardRef{}
		for _, g := range index {
			if g.Kind == "topic" && !inResident[g.Key] && g.Count >= minCoreTopicCount && residentAreas[g.ParentKey] {
				topicsByArea[g.ParentKey] = append(topicsByArea[g.ParentKey], g)
			}
		}
		for _, list := range topicsByArea {
			slices.SortFunc(list, func(a, b workspace.StatusCardRef) int {
				return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Key, b.Key))
			})
			for i := 0; i < len(list) && i < maxCoreTopicsPerArea; i++ {
				resident = append(resident, list[i])
				inResident[list[i].Key] = true
			}
		}
	}
	dynamic := make([]workspace.StatusCardRef, 0, maxDynamicDirectoryGroups)
	inDynamic := make(map[string]bool, maxDynamicDirectoryGroups)
	for _, key := range proposed {
		if inResident[key] || inDynamic[key] {
			continue
		}
		if g, ok := byKey[key]; ok {
			dynamic = append(dynamic, g)
			inDynamic[key] = true
			if len(dynamic) >= maxDynamicDirectoryGroups {
				break
			}
		}
	}
	combined := make([]workspace.StatusCardRef, 0, len(resident)+len(dynamic))
	combined = append(combined, orderedResidents(resident)...)
	combined = append(combined, dynamic...)
	return combined, len(resident)
}

// projectContext gives the use the handover and the group of the item's
// project.
func projectContext(ctx context.Context, u UseUnit, thing string, use *UseContext) error {
	installed, err := u.Studio(ctx)
	if err != nil || !installed {
		return err
	}
	item, err := u.Item(ctx, thing)
	if err != nil {
		return err
	}
	project := item.ProjectID
	if item.Kind == "project" {
		project = item.ID
	}
	if project == "" {
		return nil
	}
	h, err := u.ProjectHandover(ctx, project)
	if err != nil {
		return err
	}
	use.ProjectHandover = &h
	use.Ready = use.Ready || h.WrittenAt != nil
	keys, err := u.ProjectGroups(ctx, project)
	if err != nil {
		return err
	}
	for _, key := range keys {
		for _, g := range use.Index {
			if g.Key == key {
				use.ProjectGroup = key
				break
			}
		}
	}
	return nil
}

// ChooseGroups proposes at most limit groups by the recalled memories that
// belong to them, by reciprocal rank. The rule group is never proposed: its
// requirements have their own place. Named groups and depth are chosen by
// the model.
func ChooseGroups(index []workspace.StatusCardRef, ranked []workspace.Memory, limit int) []string {
	scores := map[string]float64{}
	for i, m := range ranked {
		seen := map[string]bool{}
		add := func(k string) {
			if !seen[k] {
				scores[k] += 1 / float64(61+i)
				seen[k] = true
			}
		}
		for _, g := range m.Groups {
			add("entity:" + g.EntityID)
		}
		for _, g := range m.Mentions {
			add("entity:" + g.EntityID)
		}
		if oneOf(m.Category, "identity", "taste", "rule", "goal") {
			add("self:" + m.Category)
		}
	}
	candidates := append([]workspace.StatusCardRef{}, index...)
	sort.SliceStable(candidates, func(i, j int) bool {
		if scores[candidates[i].Key] == scores[candidates[j].Key] {
			return candidates[i].Key < candidates[j].Key
		}
		return scores[candidates[i].Key] > scores[candidates[j].Key]
	})
	out := []string{}
	for _, g := range candidates {
		if g.Key != "self:rule" && scores[g.Key] > 0 && len(out) < limit {
			out = append(out, g.Key)
		}
	}
	return out
}

func claimRef(m workspace.Memory) memory.Ref {
	return memory.Ref{ID: memory.ID(m.ID), Version: m.Version, Kind: memory.ClaimKind}
}

func uniqueRefs(refs []memory.Ref) []memory.Ref {
	seen := make(map[memory.Ref]bool, len(refs))
	out := make([]memory.Ref, 0, len(refs))
	for _, ref := range refs {
		if !seen[ref] {
			seen[ref] = true
			out = append(out, ref)
		}
	}
	return out
}
