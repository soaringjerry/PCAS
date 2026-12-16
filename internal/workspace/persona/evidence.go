package persona

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
)

type evidence struct {
	Alias   string `json:"alias"`
	Date    string `json:"date,omitempty"`
	Channel string `json:"channel"`
	Bucket  string `json:"bucket"`
	Role    string `json:"role,omitempty"`
	Tier    string `json:"tier,omitempty"`
	Excerpt string `json:"excerpt"`
}

func eligible(r memory.Ref) bool {
	return (r.Kind == memory.ClaimKind || r.Kind == memory.SourceKind) && strings.TrimSpace(string(r.ID)) != "" && r.Version > 0
}

func take[T any](rows []T, n int, omitted *int) []T {
	n = min(n, len(rows))
	*omitted += len(rows) - n
	return rows[:n]
}

// Limit all rankings together so a verbose channel cannot crowd out the
// other operators. Always measure escaped JSON, never truncate encoded data.
func (d *ConceptualizationDossier) pack(rs []ObservationRecord, fs []features, loc *time.Location, facets map[string][]int) {
	for _, budget := range []struct{ depth, quotes, width int }{{8, 3, 190}, {6, 2, 160}, {5, 2, 108}, {3, 2, 80}, {2, 1, 60}, {1, 1, 32}, {0, 0, 0}} {
		v := *d
		n := budget.depth
		v.CoreMotifs = take(v.CoreMotifs, n, &v.Omitted)
		v.StatedVsRevealed = take(v.StatedVsRevealed, n, &v.Omitted)
		v.RecentDrift = take(v.RecentDrift, n, &v.Omitted)
		v.LocationStays = take(v.LocationStays, n, &v.Omitted)
		rel := &v.RelationalGravity
		rel.People = take(rel.People, n, &v.Omitted)
		rel.Creators = take(rel.Creators, n, &v.Omitted)
		rel.Standards = take(rel.Standards, n, &v.Omitted)
		rhythm := &v.PersonaVsCore
		rhythm.Daytime = take(rhythm.Daytime, n, &v.Omitted)
		rhythm.LateNight = take(rhythm.LateNight, n, &v.Omitted)

		table := []evidence{}
		v.EvidenceMap = map[string]memory.Ref{}
		aliases := map[memory.Ref]string{}
		quotes := map[string]string{}
		bindSamples := func(g *Grounding, limit int) {
			g.Evidence = []string{}
			for _, i := range g.samples {
				if len(g.Evidence) >= limit {
					break
				}
				r := &rs[i]
				if !eligible(r.Ref) {
					continue
				}
				quote := excerpt(r, budget.width)
				// Ignore formatting and terminal punctuation, but preserve
				// meaningful differences such as 1.5 vs 15 or @a_b vs @ab.
				key := strings.ToLower(strings.Join(strings.Fields(quote), " "))
				key = strings.TrimRight(key, " .!?。！？…")
				if key == "" {
					continue
				}
				id := aliases[r.Ref]
				if id == "" {
					id = quotes[key]
				}
				if id == "" {
					id = "E" + strconv.Itoa(len(table)+1)
					quotes[key], v.EvidenceMap[id] = id, r.Ref
					date := ""
					if !r.At.IsZero() {
						date = r.At.In(loc).Format(time.DateOnly)
					}
					tag := clip(r.SubKind, 24) + "/" + clip(modality(r.Modality), 16) + "/" + string(fs[i].polarity)
					table = append(table, evidence{id, date, clip(r.Connector, 32), tag, clip(r.SpeakerRole, 24), clip(r.SignalTier, 24), quote})
				}
				aliases[r.Ref] = id
				if !slices.Contains(g.Evidence, id) {
					g.Evidence = append(g.Evidence, id)
				}
			}
		}
		v.LifeFacets = make(map[string][]string, len(facetNames))
		for _, name := range facetNames {
			g := Grounding{samples: facets[name]}
			bindSamples(&g, min(n, 5))
			v.LifeFacets[name] = g.Evidence
		}
		bind := func(g *Grounding) { bindSamples(g, budget.quotes) }
		for _, list := range [][]TopicSignal{v.CoreMotifs, rhythm.Daytime, rhythm.LateNight, rel.Standards} {
			for j := range list {
				bind(&list[j].Grounding)
			}
		}
		for i := range v.StatedVsRevealed {
			bind(&v.StatedVsRevealed[i].Grounding)
		}
		for _, list := range [][]GravityRank{rel.People, rel.Creators} {
			for j := range list {
				bind(&list[j].Grounding)
			}
		}
		for i := range v.RecentDrift {
			bind(&v.RecentDrift[i].Grounding)
		}
		data, err := json.Marshal(struct {
			ConceptualizationDossier
			Evidence []evidence `json:"evidence"`
		}{v, table})
		if err == nil && utf8.RuneCount(data) <= 26000 {
			v.PromptJSON = string(data)
			*d = v
			return
		}
	}
}
