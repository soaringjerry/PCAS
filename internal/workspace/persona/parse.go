package persona

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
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

// flexStringList decodes either a JSON string array or a single prose string
// (emitted occasionally when ModeFallback omits native output_schema) into a
// non-nil slice of trimmed phrases. Nulls are still rejected by unambiguous().
type flexStringList []string

func (l *flexStringList) UnmarshalJSON(data []byte) error {
	var list []string
	if err := json.Unmarshal(data, &list); err == nil {
		if list == nil {
			list = []string{}
		}
		*l = list
		return nil
	}
	var single string
	if err := json.Unmarshal(data, &single); err != nil {
		return err
	}
	parts := strings.FieldsFunc(single, func(r rune) bool {
		return r == '\n' || r == '；' || r == ';'
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(p), "-•·* "))
		if p != "" {
			out = append(out, p)
		}
	}
	*l = out
	return nil
}

type rawRecentArcInsight struct {
	Rising                 flexStringList `json:"rising"`
	Cooling                flexStringList `json:"cooling"`
	CurrentMoodAndMomentum string         `json:"currentMoodAndMomentum"`
	Evidence               []string       `json:"evidence"`
}

type rawPersonaMirror struct {
	Headline             string              `json:"headline"`
	CoreMotifs           []MirrorInsight     `json:"coreMotifs"`
	PersonaVsCore        DualFacetInsight    `json:"personaVsCore"`
	StatedVsRevealed     []ContrastInsight   `json:"statedVsRevealed"`
	RelationalGravity    RelationalInsight   `json:"relationalGravity"`
	RecentArc            rawRecentArcInsight `json:"recentArc"`
	WorkingAdviceForTeam []string            `json:"workingAdviceForTeam"`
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

// ParseMirrorOutput drops unsupported list items. A facet must be empty
// or grounded. Dependencies preserve first citation order.
func ParseMirrorOutput(raw string, validAliases map[string]memory.Ref) (PersonaMirror, []memory.Ref, bool) {
	var m PersonaMirror
	if len(raw) > 128*1024 || !utf8.ValidString(raw) {
		return PersonaMirror{}, nil, false
	}
	raw = strings.TrimSpace(raw)
	if body, ok := strings.CutPrefix(raw, "```"); ok {
		body, ok = strings.CutSuffix(body, "```")
		if !ok {
			return PersonaMirror{}, nil, false
		}
		raw = strings.TrimSpace(body)
		if len(raw) >= 4 && strings.EqualFold(raw[:4], "json") {
			raw = strings.TrimSpace(raw[4:])
		}
	}
	if !json.Valid([]byte(raw)) || !unambiguous(json.NewDecoder(strings.NewReader(raw)), 0) {
		return PersonaMirror{}, nil, false
	}
	var rawMirror rawPersonaMirror
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&rawMirror) != nil {
		return PersonaMirror{}, nil, false
	}
	m = PersonaMirror{
		Headline:          rawMirror.Headline,
		CoreMotifs:        rawMirror.CoreMotifs,
		PersonaVsCore:     rawMirror.PersonaVsCore,
		StatedVsRevealed:  rawMirror.StatedVsRevealed,
		RelationalGravity: rawMirror.RelationalGravity,
		RecentArc: RecentArcInsight{
			Rising:                 []string(rawMirror.RecentArc.Rising),
			Cooling:                []string(rawMirror.RecentArc.Cooling),
			CurrentMoodAndMomentum: rawMirror.RecentArc.CurrentMoodAndMomentum,
			Evidence:               rawMirror.RecentArc.Evidence,
		},
		WorkingAdviceForTeam: rawMirror.WorkingAdviceForTeam,
	}
	if !bounded(m.Headline, 240) ||
		len(m.WorkingAdviceForTeam) < 1 || len(m.WorkingAdviceForTeam) > 6 || !fields(240, m.WorkingAdviceForTeam...) {
		return PersonaMirror{}, nil, false
	}

	var used []memory.Ref
	seen := map[memory.Ref]string{}
	canonical := func(id string) string {
		r, ok := validAliases[id]
		if !ok || !eligible(r) {
			return ""
		}
		if prior := seen[r]; prior != "" {
			return prior
		}
		seen[r] = id
		used = append(used, r)
		return id
	}
	for _, field := range m.prose() {
		for _, match := range inlineCitation.FindAllStringSubmatch(*field, -1) {
			if !eligible(validAliases[strings.ToUpper(match[1])]) {
				return PersonaMirror{}, nil, false
			}
		}
	}
	ground := func(ids *[]string) bool {
		if len(*ids) > 24 {
			return false
		}
		kept := (*ids)[:0]
		for _, id := range *ids {
			id = strings.ToUpper(strings.Trim(strings.TrimSpace(id), "[]"))
			if id = canonical(id); id != "" && !slices.Contains(kept, id) {
				kept = append(kept, id)
			}
		}
		*ids = kept
		return len(kept) > 0
	}
	motifs := make([]MirrorInsight, 0, min(len(m.CoreMotifs), 10))
	for _, x := range m.CoreMotifs {
		if !ground(&x.Evidence) {
			continue
		}
		if !bounded(x.Title, 100) || !bounded(x.Insight, 600) {
			return PersonaMirror{}, nil, false
		}
		motifs = append(motifs, x)
	}
	m.CoreMotifs = motifs
	if len(motifs) < 1 || len(motifs) > 10 {
		return PersonaMirror{}, nil, false
	}
	validFacet := func(ids *[]string, prose ...string) bool {
		if len(*ids) == 0 {
			return cmp.Or(prose...) == ""
		}
		return fields(600, prose...) && ground(ids)
	}
	f := &m.PersonaVsCore
	if !validFacet(&f.Evidence, f.PublicMask, f.InnerCore, f.ProtectiveLogic) {
		return PersonaMirror{}, nil, false
	}
	contrasts := make([]ContrastInsight, 0, min(len(m.StatedVsRevealed), 10))
	for _, x := range m.StatedVsRevealed {
		if !ground(&x.Evidence) {
			continue
		}
		if x.Kind != "implicit_love" && x.Kind != "resistance_gap" ||
			!bounded(x.Title, 100) || !fields(600, x.StatedSide, x.RevealedSide, x.PsychologicalRead) {
			return PersonaMirror{}, nil, false
		}
		contrasts = append(contrasts, x)
	}
	m.StatedVsRevealed = contrasts
	if len(contrasts) > 10 {
		return PersonaMirror{}, nil, false
	}
	r := &m.RelationalGravity
	if !validFacet(&r.Evidence, r.StatedIdeal, r.ActualAttraction, r.BoundaryRules, r.KeyPeoplePatterns) {
		return PersonaMirror{}, nil, false
	}
	a := &m.RecentArc
	if len(a.Evidence) == 0 {
		if len(a.Rising) > 0 || len(a.Cooling) > 0 || a.CurrentMoodAndMomentum != "" {
			return PersonaMirror{}, nil, false
		}
	} else if a.Rising == nil || a.Cooling == nil || len(a.Rising) > 10 || len(a.Cooling) > 10 ||
		!fields(120, a.Rising...) || !fields(120, a.Cooling...) || !bounded(a.CurrentMoodAndMomentum, 600) || !ground(&a.Evidence) {
		return PersonaMirror{}, nil, false
	}
	// Keep explicit evidence first for compatibility with stored mirrors.
	// Repeated aliases for one record version must use the same spelling in prose.
	for _, field := range m.prose() {
		*field = inlineCitation.ReplaceAllStringFunc(*field, func(match string) string {
			return "[" + canonical(strings.ToUpper(match[1:len(match)-1])) + "]"
		})
	}
	return m, used, true
}

// FormatL2Brief keeps the read-only qualification ahead of any free text.
// A budget too small for that qualification carries no psychological data.
func FormatL2Brief(m PersonaMirror, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 650
	}
	header := strings.TrimSpace(prompts.Must("context-persona").Text())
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

var inlineCitation = regexp.MustCompile(`\[([Ee][0-9]{1,4})\]`)

// prose enumerates the fields in a stable order for both parsing and reload.
func (m *PersonaMirror) prose() []*string {
	fields := []*string{&m.Headline}
	for i := range m.CoreMotifs {
		x := &m.CoreMotifs[i]
		fields = append(fields, &x.Title, &x.Insight)
	}
	f := &m.PersonaVsCore
	fields = append(fields, &f.PublicMask, &f.InnerCore, &f.ProtectiveLogic)
	for i := range m.StatedVsRevealed {
		x := &m.StatedVsRevealed[i]
		fields = append(fields, &x.Title, &x.StatedSide, &x.RevealedSide, &x.PsychologicalRead)
	}
	r := &m.RelationalGravity
	fields = append(fields, &r.StatedIdeal, &r.ActualAttraction, &r.BoundaryRules, &r.KeyPeoplePatterns)
	for _, list := range [][]string{m.RecentArc.Rising, m.RecentArc.Cooling, m.WorkingAdviceForTeam} {
		for i := range list {
			fields = append(fields, &list[i])
		}
	}
	return append(fields, &m.RecentArc.CurrentMoodAndMomentum)
}

// EvidenceAliases follows ParseMirrorOutput's first-citation order. E numbers
// refer to the original dossier and are not indexes into the used refs.
func (m PersonaMirror) EvidenceAliases() []string {
	seen := map[string]bool{}
	var ids []string
	add := func(list []string) {
		for _, id := range list {
			if !seen[id] {
				ids = append(ids, id)
				seen[id] = true
			}
		}
	}
	for _, x := range m.CoreMotifs {
		add(x.Evidence)
	}
	add(m.PersonaVsCore.Evidence)
	for _, x := range m.StatedVsRevealed {
		add(x.Evidence)
	}
	add(m.RelationalGravity.Evidence)
	add(m.RecentArc.Evidence)
	for _, field := range m.prose() {
		for _, match := range inlineCitation.FindAllStringSubmatch(*field, -1) {
			add([]string{strings.ToUpper(match[1])})
		}
	}
	return ids
}
