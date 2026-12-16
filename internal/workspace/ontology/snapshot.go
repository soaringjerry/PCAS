// Package ontology discovers reversible graph edits from a snapshot of active evidence.
package ontology

import (
	"sort"
	"strings"

	"github.com/soaringjerry/PCAS/internal/workspace"
)

// Snapshot indexes live claims, their sources and the first active parent per entity.
type Snapshot struct {
	entities     map[string]*Entity
	claims       map[string]*claim
	convEntities map[string]map[string]int
	parents      map[string]string
}

// Entity carries current names and identity evidence. Add entities before linking claims.
type Entity struct {
	ID, Kind, Name      string
	HasWorkItem, Hidden bool
	Aliases, Selectors  []string
	roles               []string
	lowName             string
	claims, convs       map[string]bool
}

type claim struct {
	text      string
	convKey   string
	srcTitle  string
	entityIDs []string
	entitySet map[string]bool
}

func NewSnapshot() *Snapshot {
	return &Snapshot{
		entities:     map[string]*Entity{},
		claims:       map[string]*claim{},
		convEntities: map[string]map[string]int{},
		parents:      map[string]string{},
	}
}

func (s *Snapshot) AddEntity(e Entity) {
	e.lowName = strings.ToLower(strings.TrimSpace(e.Name))
	e.claims = map[string]bool{}
	e.convs = map[string]bool{}

	s.entities[e.ID] = &e
}

func (s *Snapshot) AddParent(fromID, toID string) {
	if _, ok := s.parents[fromID]; !ok {
		s.parents[fromID] = toID
	}
}

// LinkClaim counts a claim once per entity even if both its subject and a mention match.
func (s *Snapshot) LinkClaim(cid, text, eid, convKey, srcTitle, role string) {
	e := s.entities[eid]
	if e == nil {
		return
	}
	cl := s.claims[cid]
	if cl == nil {
		cl = &claim{
			text:      text,
			convKey:   convKey,
			srcTitle:  srcTitle,
			entitySet: map[string]bool{},
		}
		s.claims[cid] = cl
	}
	if e.Kind == "unknown" && role != "" {
		e.roles = append(e.roles, role)
	}
	if cl.entitySet[eid] {
		return
	}

	cl.entitySet[eid] = true
	cl.entityIDs = append(cl.entityIDs, eid)
	e.claims[cid] = true
	if convKey != "" {
		e.convs[convKey] = true
		if s.convEntities[convKey] == nil {
			s.convEntities[convKey] = map[string]int{}
		}
		s.convEntities[convKey][eid]++
	}
}

func (s *Snapshot) ClaimCount(id string) int {
	if e := s.entities[id]; e != nil {
		return len(e.claims)
	}
	return 0
}

func (s *Snapshot) degrees() map[string]int {
	entities, claims, existingParent := s.entities, s.claims, s.parents
	neighbors := map[string]map[string]bool{}
	addNeighbor := func(a, b string) {
		if a == b {
			return
		}
		if neighbors[a] == nil {
			neighbors[a] = map[string]bool{}
		}
		neighbors[a][b] = true
	}
	for _, cl := range claims {
		if len(cl.entityIDs) < 2 {
			continue
		}
		for i := 0; i < len(cl.entityIDs); i++ {
			for j := i + 1; j < len(cl.entityIDs); j++ {
				addNeighbor(cl.entityIDs[i], cl.entityIDs[j])
				addNeighbor(cl.entityIDs[j], cl.entityIDs[i])
			}
		}
	}
	for fromID, toID := range existingParent {
		if entities[fromID] != nil && entities[toID] != nil {
			addNeighbor(fromID, toID)
			addNeighbor(toID, fromID)
		}
	}

	degrees := make(map[string]int, len(neighbors))
	for id, adjacent := range neighbors {
		degrees[id] = len(adjacent)
	}
	return degrees
}

func computeOntologyMetrics(entities map[string]*Entity, existingParent map[string]string, degrees map[string]int) workspace.OntologyHealthMetrics {
	nodes := make(map[string]workspace.OntologyMetricNode, len(entities))
	for id, e := range entities {
		nodes[id] = workspace.OntologyMetricNode{
			ID:         e.ID,
			Kind:       e.Kind,
			Name:       e.Name,
			LowName:    e.lowName,
			Hidden:     e.Hidden,
			ClaimCount: len(e.claims),
			Degree:     degrees[id],
		}
	}
	return workspace.ComputeOntologyMetrics(nodes, existingParent)
}

func ontologyIdentities(entities map[string]*Entity) []workspace.OntologyIdentity {
	identities := make([]workspace.OntologyIdentity, 0, len(entities))
	for _, e := range entities {
		if !e.Hidden {
			identities = append(identities, workspace.OntologyIdentity{
				ID: e.ID, Name: e.Name, Kind: e.Kind, Claims: len(e.claims),
				Aliases: e.Aliases, Selectors: e.Selectors, Roles: e.roles,
			})
		}
	}
	return identities
}

func trimRunes(s string, maxLen int) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\r", " "))
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen]) + "…"
}

// Digest selects representative entities and source excerpts for a semantic audit.
func (s *Snapshot) Digest(maxEntities int) workspace.OntologyDigest {
	entities, claims, existingParent := s.entities, s.claims, s.parents
	out := workspace.OntologyDigest{Entities: []workspace.OntologyDigestEntity{}}
	if maxEntities <= 0 || maxEntities > 120 {
		maxEntities = 85
	}
	byKind := map[string][]*Entity{}
	frequency := map[string]int{}
	for _, e := range entities {
		if !e.Hidden {
			frequency[workspace.OntologyNameKey(e.Name)]++
		}
	}
	for _, e := range entities {
		if e.Hidden {
			continue
		}
		if e.Kind == "unknown" {
			key := workspace.OntologyNameKey(e.Name)
			if key == "" || len(e.claims) < 2 && frequency[key] < 2 {
				continue
			}
		} else if len(e.claims) == 0 {
			continue
		}
		byKind[e.Kind] = append(byKind[e.Kind], e)
	}
	for k := range byKind {
		sort.Slice(byKind[k], func(i, j int) bool {
			if len(byKind[k][i].claims) != len(byKind[k][j].claims) {
				return len(byKind[k][i].claims) > len(byKind[k][j].claims)
			}
			if byKind[k][i].Name == byKind[k][j].Name {
				return byKind[k][i].ID < byKind[k][j].ID
			}
			return byKind[k][i].Name < byKind[k][j].Name
		})
	}

	picked := []*Entity{}
	pickedSet := map[string]bool{}
	take := func(kind string, quota int) {
		for i := 0; i < len(byKind[kind]) && i < quota && len(picked) < maxEntities; i++ {
			e := byKind[kind][i]
			if !pickedSet[e.ID] {
				pickedSet[e.ID] = true
				picked = append(picked, e)
			}
		}
	}
	// Reserve room for repeated unknowns and typed organization targets
	// even when projects fill their quota. Reuse spare slots below.
	take("unknown", min(20, max(2, maxEntities/4)))
	take("organization", min(8, max(1, maxEntities/10)))
	take("area", 12)
	take("project", 45)
	take("person", 14)
	take("place", 8)
	take("topic", maxEntities-len(picked))
	take("unknown", maxEntities)
	take("organization", maxEntities)

	for i, e := range picked {
		out.Entities = append(out.Entities, ontologyDigestEntity(i+1, e, entities, claims, existingParent))
	}

	return out
}

// UnknownDigest selects unresolved identities for the targeted sweep.
func (s *Snapshot) UnknownDigest(limit int) workspace.OntologyDigest {
	var out workspace.OntologyDigest
	entities, claims, parents := s.entities, s.claims, s.parents
	for i, node := range workspace.SelectUnknownOntologyEntities(ontologyIdentities(entities), limit) {
		out.Entities = append(out.Entities, ontologyDigestEntity(i+1, entities[node.ID], entities, claims, parents))
	}
	return out
}

func ontologyDigestEntity(n int, e *Entity, entities map[string]*Entity, claims map[string]*claim, existingParent map[string]string) workspace.OntologyDigestEntity {
	item := workspace.OntologyDigestEntity{
		N:         n,
		EntityID:  e.ID,
		Kind:      e.Kind,
		Name:      e.Name,
		Count:     len(e.claims),
		Aliases:   e.Aliases,
		Selectors: e.Selectors,
		Roles:     e.roles,
	}
	if pid := existingParent[e.ID]; pid != "" {
		if p := entities[pid]; p != nil {
			item.CurrentParent = p.Name
		}
	}
	// Collect up to 3 concise sample memory texts and 2 distinct conversation titles.
	cids := make([]string, 0, len(e.claims))
	for cid := range e.claims {
		cids = append(cids, cid)
	}
	sort.Strings(cids)
	titleSeen := map[string]bool{}
	for _, cid := range cids {
		cl := claims[cid]
		if cl == nil {
			continue
		}
		if len(item.Samples) < 3 && strings.TrimSpace(cl.text) != "" {
			item.Samples = append(item.Samples, trimRunes(cl.text, 85))
		}
		if len(item.Titles) < 2 && strings.TrimSpace(cl.srcTitle) != "" {
			t := trimRunes(cl.srcTitle, 48)
			if !titleSeen[t] {
				titleSeen[t] = true
				item.Titles = append(item.Titles, t)
			}
		}
		if len(item.Samples) >= 3 && len(item.Titles) >= 2 {
			break
		}
	}
	return item
}
