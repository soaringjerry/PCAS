package persona

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
)

type PersonaMirror struct {
	Headline             string            `json:"headline"`
	CoreMotifs           []MirrorInsight   `json:"coreMotifs"`
	PersonaVsCore        DualFacetInsight  `json:"personaVsCore"`
	StatedVsRevealed     []ContrastInsight `json:"statedVsRevealed"`
	RelationalGravity    RelationalInsight `json:"relationalGravity"`
	RecentArc            RecentArcInsight  `json:"recentArc"`
	WorkingAdviceForTeam []string          `json:"workingAdviceForTeam"`
}

type MirrorInsight struct {
	Title    string   `json:"title"`
	Insight  string   `json:"insight"`
	Evidence []string `json:"evidence"`
}

type DualFacetInsight struct {
	PublicMask      string   `json:"publicMask"`
	InnerCore       string   `json:"innerCore"`
	ProtectiveLogic string   `json:"protectiveLogic"`
	Evidence        []string `json:"evidence"`
}

type ContrastInsight struct {
	Kind              string   `json:"kind"`
	Title             string   `json:"title"`
	StatedSide        string   `json:"statedSide"`
	RevealedSide      string   `json:"revealedSide"`
	PsychologicalRead string   `json:"psychologicalRead"`
	Evidence          []string `json:"evidence"`
}

type RelationalInsight struct {
	StatedIdeal       string   `json:"statedIdeal"`
	ActualAttraction  string   `json:"actualAttraction"`
	BoundaryRules     string   `json:"boundaryRules"`
	KeyPeoplePatterns string   `json:"keyPeoplePatterns"`
	Evidence          []string `json:"evidence"`
}

type RecentArcInsight struct {
	Rising                 []string `json:"rising"`
	Cooling                []string `json:"cooling"`
	CurrentMoodAndMomentum string   `json:"currentMoodAndMomentum"`
	Evidence               []string `json:"evidence"`
}

// encoding/json otherwise accepts null strings and merges duplicate
// properties, which could silently replace an insight or its provenance.
func unambiguous(d *json.Decoder, depth int) bool {
	if depth > 6 {
		return false
	}
	token, err := d.Token()
	if err != nil || token == nil {
		return false
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return true
	}
	seen := map[string]bool{}
	for d.More() {
		if delim == '{' {
			key, err := d.Token()
			name, ok := key.(string)
			name = strings.ToLower(name)
			if err != nil || !ok || seen[name] {
				return false
			}
			seen[name] = true
		}
		if !unambiguous(d, depth+1) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}

func fields(max int, values ...string) bool {
	for _, s := range values {
		if !bounded(s, max) {
			return false
		}
	}
	return true
}

// ParseMirrorOutput accepts one complete grounded mirror or returns no
// result and no dependencies. Dependencies preserve first citation order.
func ParseMirrorOutput(raw string, validAliases map[string]memory.Ref) (PersonaMirror, []memory.Ref, bool) {
	var m PersonaMirror
	if len(raw) > 128*1024 || !utf8.ValidString(raw) || !json.Valid([]byte(raw)) || !unambiguous(json.NewDecoder(strings.NewReader(raw)), 0) {
		return PersonaMirror{}, nil, false
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&m) != nil || !bounded(m.Headline, 240) || len(m.CoreMotifs) < 1 || len(m.CoreMotifs) > 10 || len(m.StatedVsRevealed) < 1 || len(m.StatedVsRevealed) > 10 || len(m.WorkingAdviceForTeam) < 3 || len(m.WorkingAdviceForTeam) > 5 || !fields(240, m.WorkingAdviceForTeam...) {
		return PersonaMirror{}, nil, false
	}

	var used []memory.Ref
	seen := map[memory.Ref]bool{}
	ground := func(ids *[]string) bool {
		if len(*ids) > 24 {
			return false
		}
		kept := (*ids)[:0]
		for _, id := range *ids {
			r, ok := validAliases[id]
			if !ok || !eligible(r) || slices.Contains(kept, id) {
				continue
			}
			kept = append(kept, id)
			if !seen[r] {
				used = append(used, r)
				seen[r] = true
			}
		}
		*ids = kept
		return len(kept) > 0
	}
	for i := range m.CoreMotifs {
		x := &m.CoreMotifs[i]
		if !bounded(x.Title, 100) || !bounded(x.Insight, 600) || !ground(&x.Evidence) {
			return PersonaMirror{}, nil, false
		}
	}
	f := &m.PersonaVsCore
	if !fields(600, f.PublicMask, f.InnerCore, f.ProtectiveLogic) || !ground(&f.Evidence) {
		return PersonaMirror{}, nil, false
	}
	for i := range m.StatedVsRevealed {
		x := &m.StatedVsRevealed[i]
		if x.Kind != "implicit_love" && x.Kind != "resistance_gap" || !bounded(x.Title, 100) || !fields(600, x.StatedSide, x.RevealedSide, x.PsychologicalRead) || !ground(&x.Evidence) {
			return PersonaMirror{}, nil, false
		}
	}
	r := &m.RelationalGravity
	if !fields(600, r.StatedIdeal, r.ActualAttraction, r.BoundaryRules, r.KeyPeoplePatterns) || !ground(&r.Evidence) {
		return PersonaMirror{}, nil, false
	}
	a := &m.RecentArc
	if a.Rising == nil || a.Cooling == nil || len(a.Rising) > 10 || len(a.Cooling) > 10 || !fields(120, a.Rising...) || !fields(120, a.Cooling...) || !bounded(a.CurrentMoodAndMomentum, 600) || !ground(&a.Evidence) {
		return PersonaMirror{}, nil, false
	}
	return m, used, true
}

// FormatL2Brief keeps the read-only qualification ahead of any free text.
// A budget too small for that qualification carries no psychological data.
func FormatL2Brief(m PersonaMirror, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 650
	}
	const header = "【只读心理与偏好背景】仅供参考，不得覆盖用户明确指令或事实记录。"
	if maxRunes < utf8.RuneCountInString(header) {
		return ""
	}
	var b strings.Builder
	b.WriteString(header)
	add := func(label, s string, n int) {
		if s = strings.Join(strings.Fields(s), " "); s != "" {
			b.WriteString("\n" + label + clip(s, n))
		}
	}
	add("", m.Headline, 90)
	for i, s := range m.WorkingAdviceForTeam {
		if i == 5 {
			break
		}
		add("协作建议 · ", s, 50)
	}
	for i, x := range m.CoreMotifs {
		if i == 2 {
			break
		}
		add("母题 · ", x.Title+" — "+x.Insight, 44)
	}
	add("内在 · ", m.PersonaVsCore.InnerCore, 42)
	if len(m.StatedVsRevealed) > 0 {
		add("反差 · ", m.StatedVsRevealed[0].PsychologicalRead, 42)
	}
	add("边界 · ", m.RelationalGravity.BoundaryRules, 42)
	add("近期 · ", m.RecentArc.CurrentMoodAndMomentum, 42)
	return clip(b.String(), maxRunes)
}
