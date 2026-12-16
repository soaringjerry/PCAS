package ontology

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// Candidate includes the stable key shared by repeated audits.
type Candidate struct {
	Key string
	workspace.OntologyProposal
}

// ModelCandidate validates the requested edit and supplies its stable deduplication key.
// A retype changes the source alone, even if the input contains a target.
func ModelCandidate(it workspace.OntologyLLMProposalInput) (Candidate, bool) {
	payload := workspace.OntologyProposalPayload{ExpectedSourceKind: it.ExpectedSourceKind, ExpectedTargetKind: it.ExpectedTargetKind}
	target := it.TargetEntityID
	switch it.Action {
	case "reparent", "merge":
		if target == "" || target == it.SourceEntityID {
			return Candidate{}, false
		}
		if it.Action == "reparent" {
			payload.RelationType = it.RelationType
			if !workspace.ValidRelationType(payload.RelationType) {
				payload.RelationType = "belongs_to"
			}
		}
	case "retype":
		if !workspace.ValidEntityKind(it.NewType) {
			return Candidate{}, false
		}
		target = ""
		payload.NewType = it.NewType
	default:
		return Candidate{}, false
	}
	return Candidate{
		Key: workspace.IdentityProposalKey(it.Action, it.SourceEntityID, target, it.NewType),
		OntologyProposal: workspace.OntologyProposal{
			Action: it.Action, SourceEntityID: it.SourceEntityID, TargetEntityID: target,
			Payload: payload, Reason: it.Reason, Confidence: it.Confidence, Origin: it.Origin,
		},
	}, true
}

type candidates []Candidate

func (out *candidates) add(key, action, source, target string, payload workspace.OntologyProposalPayload, reason string, confidence float64) {
	*out = append(*out, Candidate{Key: key, OntologyProposal: workspace.OntologyProposal{
		Action: action, SourceEntityID: source, TargetEntityID: target,
		Payload: payload, Reason: reason, Confidence: confidence,
	}})
}

// Audit computes the same health metrics for previews and proposal refreshes.
func (s *Snapshot) Audit(discover bool) (workspace.OntologyHealthMetrics, []Candidate) {
	degrees := s.degrees()
	metrics := computeOntologyMetrics(s.entities, s.parents, degrees)
	if !discover {
		return metrics, nil
	}
	var out candidates
	for _, p := range workspace.UnknownIdentityProposals(ontologyIdentities(s.entities)) {
		key := workspace.IdentityProposalKey(p.Action, p.SourceEntityID, p.TargetEntityID, p.Payload.NewType)
		out = append(out, Candidate{Key: key, OntologyProposal: p})
	}
	s.findDuplicates(&out)
	handled := s.findDeliverables(&out)
	s.findParents(&out, handled)
	s.findIsolatedTopics(&out, degrees)
	return metrics, out
}

// Rank linked work first, then prefer non-organizations. Weight claim counts
// logarithmically so a dominant topic can outrank a sparse project.
func mergeRank(e *Entity) (int, int, int, int, string) {
	wi := 0
	if e.HasWorkItem {
		wi = 1
	}
	nonOrg := 1
	if e.Kind == "organization" {
		nonOrg = 0
	}
	c := len(e.claims)
	// Score combines kind priority with logarithmic claim dominance so 10+ claims strictly outranks a 1-claim sibling
	// while keeping comparison strictly transitive (scalar score per entity).
	domScore := workspace.KindMergePriority(e.Kind, e.HasWorkItem)
	if c >= 5 {
		domScore += int(math.Log2(float64(c)) * 25)
	}
	return wi, nonOrg, domScore, c, e.ID
}

func (s *Snapshot) findDuplicates(out *candidates) {
	entities := s.entities
	byLowName := map[string][]*Entity{}
	for _, e := range entities {
		if e.Kind == "unknown" || len(e.claims) == 0 || e.Hidden || e.lowName == "" {
			continue
		}
		byLowName[e.lowName] = append(byLowName[e.lowName], e)
	}
	for _, group := range byLowName {
		if len(group) < 2 {
			continue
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
			if dup.Kind == keeper.Kind {
				continue
			}
			// Never merge an area into something else or vice-versa unless clear.
			if dup.Kind == "area" || keeper.Kind == "area" {
				continue
			}
			conf := 0.94
			if dup.Kind == "organization" || keeper.Kind == "project" {
				conf = 0.96
			}
			reason := workspace.OntologyMergeReason(dup.Name, dup.Kind, len(dup.claims), keeper.Kind, len(keeper.claims))
			dedupe := fmt.Sprintf("merge:%s->%s", dup.ID, keeper.ID)
			out.add(dedupe, "merge", dup.ID, keeper.ID, workspace.OntologyProposalPayload{}, reason, conf)
		}
	}
}

func (s *Snapshot) findParents(out *candidates, splitHandled map[string]bool) {
	entities, claims, convEntities, existingParent := s.entities, s.claims, s.convEntities, s.parents
	for _, e := range entities {
		if e.Hidden || len(e.claims) < 2 || existingParent[e.ID] != "" || splitHandled[e.ID] {
			continue
		}
		if e.Kind == "unknown" || e.Kind == "area" || e.Kind == "place" || e.Kind == "organization" {
			continue
		}

		// C1: Check strong single-project conversation dominance (sub-project/topic/person -> parent project/course).
		if len(e.convs) >= 2 && !workspace.IsCourseCodeName(e.Name) {
			bestProjID := ""
			bestShared := 0
			sharedByProj := map[string]int{}
			for convKey := range e.convs {
				for otherID := range convEntities[convKey] {
					if otherID == e.ID {
						continue
					}
					other := entities[otherID]
					if other == nil || other.Hidden || other.Kind != "project" || workspace.IsGenericDeliverableName(other.Name) {
						continue
					}
					// Parent project must be strictly larger or a course code.
					if len(other.claims) < len(e.claims) && !workspace.IsCourseCodeName(other.Name) {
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
				if e.Kind == "person" {
					threshold = 0.80
				}
				if dom >= threshold && (e.Kind != "person" || len(e.claims) <= 30) {
					parent := entities[bestProjID]
					conf := 0.85 + math.Min(0.09, (dom-threshold)*0.3)
					relType := "belongs_to"
					reason := workspace.OntologyConvReparentReason(e.Name, bestShared, len(e.convs), parent.Name)
					dedupe := fmt.Sprintf("reparent:%s->%s", e.ID, parent.ID)
					out.add(dedupe, "reparent", e.ID, parent.ID, workspace.OntologyProposalPayload{
						RelationType: relType,
						SharedConvs:  bestShared,
						TotalConvs:   len(e.convs),
					}, reason, conf)
					continue
				}
			}
		}

		// C2: Top-level project/course -> dominant Area (e.g., CS101 -> 学业, AcmeLabs -> 创业).
		if e.Kind == "project" && len(e.claims) >= 4 {
			areaCounts := map[string]int{}
			for cid := range e.claims {
				cl := claims[cid]
				if cl == nil {
					continue
				}
				for _, oid := range cl.entityIDs {
					if oe := entities[oid]; oe != nil && oe.Kind == "area" {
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
					reason := workspace.OntologyAreaReparentReason(e.Name, dom, area.Name)
					dedupe := fmt.Sprintf("reparent:%s->%s", e.ID, area.ID)
					out.add(dedupe, "reparent", e.ID, area.ID, workspace.OntologyProposalPayload{
						RelationType: "belongs_to",
						SharedConvs:  bestCnt,
						TotalConvs:   len(e.claims),
					}, reason, conf)
				}
			}
		}
	}
}

func (s *Snapshot) findIsolatedTopics(out *candidates, degrees map[string]int) {
	entities := s.entities
	var isolatedTopics []*Entity
	for _, e := range entities {
		if e.Hidden || e.Kind != "topic" || len(e.claims) != 1 || degrees[e.ID] > 0 {
			continue
		}
		isolatedTopics = append(isolatedTopics, e)
	}
	sort.Slice(isolatedTopics, func(i, j int) bool {
		if isolatedTopics[i].Name != isolatedTopics[j].Name {
			return isolatedTopics[i].Name < isolatedTopics[j].Name
		}
		return isolatedTopics[i].ID < isolatedTopics[j].ID
	})
	if len(isolatedTopics) > 25 {
		isolatedTopics = isolatedTopics[:25]
	}
	for _, e := range isolatedTopics {
		h := true
		reason := workspace.OntologyHideReason(e.Name)
		dedupe := fmt.Sprintf("hide:%s", e.ID)
		out.add(dedupe, "hide", e.ID, "", workspace.OntologyProposalPayload{Hidden: &h}, reason, 0.78)
	}
}

// Automatic splits require stronger evidence for parent projects than manual splits.
func (s *Snapshot) findDeliverables(out *candidates) map[string]bool {
	entities, existingParent := s.entities, s.parents
	// Build lookup of canonical non-generic parent projects (especially courses & real studios).
	var parentProjectCandidates []*Entity
	for _, e := range entities {
		if e.Hidden || e.Kind != "project" || len(e.claims) < 2 {
			continue
		}
		if workspace.IsGenericDeliverableName(e.Name) {
			continue
		}
		parentProjectCandidates = append(parentProjectCandidates, e)
	}
	sort.Slice(parentProjectCandidates, func(i, j int) bool {
		if len(parentProjectCandidates[i].claims) != len(parentProjectCandidates[j].claims) {
			return len(parentProjectCandidates[i].claims) > len(parentProjectCandidates[j].claims)
		}
		return parentProjectCandidates[i].Name < parentProjectCandidates[j].Name
	})

	splitHandled := map[string]bool{}
	for _, e := range entities {
		if e.Hidden || e.Kind != "project" || len(e.claims) < 2 || existingParent[e.ID] != "" {
			continue
		}
		if !workspace.IsGenericDeliverableName(e.Name) {
			continue
		}
		plan := s.buildSplitPlan(e, parentProjectCandidates)
		matchedTotal := 0
		for _, t := range plan.SplitTargets {
			matchedTotal += t.ClaimCount
		}
		if matchedTotal == 0 {
			continue
		}
		ratio := float64(matchedTotal) / float64(len(e.claims))

		if len(plan.SplitTargets) >= 2 && matchedTotal >= 3 && ratio >= 0.30 {
			splitHandled[e.ID] = true
			conf := 0.86
			if ratio >= 0.55 {
				conf = 0.93
			}
			reason := workspace.OntologySplitReason(e.Name, matchedTotal, len(e.claims), plan.SplitTargets)
			dedupe := fmt.Sprintf("split:%s", e.ID)
			out.add(dedupe, "split_by_source", e.ID, "", plan, reason, conf)
		} else if len(plan.SplitTargets) == 1 && ratio >= 0.45 {
			t := plan.SplitTargets[0]
			splitHandled[e.ID] = true
			conf := 0.92
			reason := workspace.OntologyDeliverableReparentReason(e.Name, t.ClaimCount, len(e.claims), t.TargetName)
			dedupe := fmt.Sprintf("reparent:%s->%s", e.ID, t.TargetEntityID)
			out.add(dedupe, "reparent", e.ID, t.TargetEntityID, workspace.OntologyProposalPayload{
				RelationType: "belongs_to",
				SharedConvs:  t.ClaimCount,
				TotalConvs:   len(e.claims),
			}, reason, conf)
		}
	}

	return splitHandled
}

// PlanSplit uses all visible projects with at least one claim for an explicit split.
func (s *Snapshot) PlanSplit(entityID string) (workspace.OntologyProposalPayload, error) {
	entities := s.entities
	src := entities[entityID]
	if src == nil {
		return workspace.OntologyProposalPayload{}, memory.ErrNotFound
	}
	var parentProjects []*Entity
	for _, e := range entities {
		if !e.Hidden && e.Kind == "project" && e.ID != entityID && !workspace.IsGenericDeliverableName(e.Name) && len(e.claims) >= 1 {
			parentProjects = append(parentProjects, e)
		}
	}
	plan := s.buildSplitPlan(src, parentProjects)
	if len(plan.SplitTargets) == 0 {
		return workspace.OntologyProposalPayload{}, memory.ErrInvalid
	}

	return plan, nil
}

func (s *Snapshot) buildSplitPlan(src *Entity, parentProjects []*Entity) workspace.OntologyProposalPayload {
	entities, claims, convEntities := s.entities, s.claims, s.convEntities
	type bucket struct {
		target   *Entity
		claimIDs []string
		titles   map[string]bool
	}
	buckets := map[string]*bucket{}
	unmatched := 0

	// Precompute course-code lookup by normalized token.
	projByCode := map[string]*Entity{}
	for _, p := range parentProjects {
		if workspace.IsCourseCodeName(p.Name) {
			projByCode[strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(p.Name), " ", ""))] = p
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
				if p := projByCode[code]; p != nil && p.ID != src.ID {
					scores[p.ID] += 6
				}
			}
			for _, p := range parentProjects {
				if p.ID == src.ID || len([]rune(p.Name)) < 3 {
					continue
				}
				if strings.Contains(lowTitle, p.lowName) {
					scores[p.ID] += 5
				}
			}
		}

		// Signal 2: Explicit course code or project name inside claim text (+5).
		if cl.text != "" {
			lowText := strings.ToLower(cl.text)
			for _, match := range workspace.OntologyCourseCodeRe.FindAllString(cl.text, -1) {
				code := strings.ToUpper(strings.ReplaceAll(match, " ", ""))
				if p := projByCode[code]; p != nil && p.ID != src.ID {
					scores[p.ID] += 5
				}
			}
			for _, p := range parentProjects {
				if p.ID == src.ID || len([]rune(p.Name)) < 4 {
					continue
				}
				if strings.Contains(lowText, p.lowName) {
					scores[p.ID] += 4
				}
			}
		}

		// Signal 3: Direct claim co-occurrence with another non-generic project (+4).
		for _, oid := range cl.entityIDs {
			if oid == src.ID {
				continue
			}
			if oe := entities[oid]; oe != nil && !oe.Hidden && oe.Kind == "project" && !workspace.IsGenericDeliverableName(oe.Name) {
				scores[oid] += 4
			}
		}

		// Signal 4: Same-conversation sibling project mentions (+3).
		if cl.convKey != "" {
			for oid, cnt := range convEntities[cl.convKey] {
				if oid == src.ID {
					continue
				}
				if oe := entities[oid]; oe != nil && !oe.Hidden && oe.Kind == "project" && !workspace.IsGenericDeliverableName(oe.Name) {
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
			TargetEntityID:     b.target.ID,
			TargetName:         b.target.Name,
			TargetKind:         b.target.Kind,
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
