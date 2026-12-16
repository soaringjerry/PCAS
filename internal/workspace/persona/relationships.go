package persona

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Relationships struct {
	Standards []TopicSignal `json:"standards"`
	People    []GravityRank `json:"people"`
	Creators  []GravityRank `json:"creators"`
}

type GravityRank struct {
	Name           string   `json:"name"`
	Count          int      `json:"count"`
	DistinctDays   int      `json:"days"`
	SpanDays       int      `json:"spanDays"`
	LateNightRatio float64  `json:"lateNightRatio"`
	Keywords       []string `json:"keywords"`
	Grounding
}

func social(r *ObservationRecord) bool {
	switch r.Category {
	case "other_person", "relationship", "social", "social_rule":
		return true
	case "rule", "opinion", "taste", "identity":
	default:
		if r.Nature != "preference" {
			return false
		}
	}
	for _, e := range r.Entities {
		if e.Kind == "person" {
			return true
		}
	}
	text := strings.ToLower(r.Title + " " + r.Text)
	return containsAny(text, "对方", "朋友", "别人", "同事", "伴侣", "恋人", "对象", "合作", "关系", "交往", "沟通", "交流", "边界", "人品", "性格",
		"friend", "partner", "people", "colleague", "relationship", "boundary") ||
		strings.Contains(text, "喜欢") && strings.Contains(text, "的人")
}

type gravity struct {
	GravityRank
	days                    map[int]bool
	first, last             time.Time
	night, timed, lastIndex int
}

type ranking map[string]*gravity

func newRanking() ranking { return make(ranking) }

func (r ranking) add(key, name string, i int, t time.Time, words []string) {
	g := r[key]
	if g == nil {
		g = &gravity{GravityRank: GravityRank{Name: clip(name, 60), Keywords: words}, days: map[int]bool{}, lastIndex: -1}
		r[key] = g
	}
	if g.lastIndex == i {
		return
	}
	g.lastIndex = i
	g.Count++
	if len(g.samples) < 2 {
		g.samples = append(g.samples, i)
	}
	if t.IsZero() {
		return
	}
	g.timed++
	if late(t) {
		g.night++
	}
	g.days[day(t)] = true
	y, m, d := t.Date()
	date := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	if g.first.IsZero() || date.Before(g.first) {
		g.first = date
	}
	if date.After(g.last) {
		g.last = date
	}
}

func (r ranking) sorted() []GravityRank {
	out := make([]GravityRank, 0, len(r))
	for _, g := range r {
		g.DistinctDays = len(g.days)
		if g.timed > 0 {
			g.SpanDays = int(g.last.Sub(g.first)/(24*time.Hour)) + 1
		}
		g.LateNightRatio = ratio(g.night, g.timed)
		out = append(out, g.GravityRank)
	}
	slices.SortFunc(out, func(a, b GravityRank) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(b.DistinctDays, a.DistinctDays), cmp.Compare(a.Name, b.Name), cmp.Compare(a.samples[0], b.samples[0]))
	})
	return out
}

// Only explicit introductions supply names. Other people mentioned in an
// identity statement may be colleagues, teachers or family.
var introduction = regexp.MustCompile(`(?i)(?:我叫|我是|我的名字是|(?:^|[，。；,;]|我的?)(?:英文名|中文名|本名|姓名)(?:叫|是|为)?|大家叫我|叫我|\bmy name is |\bcall me |\bi am )\s*[:：]?\s*([a-z][a-z'-]*(?:[ ]+[a-z][a-z'-]*){0,2}|[\p{Han}]{2,4})`)

func aliasKey(name string) string {
	return strings.ToLower(strings.TrimPrefix(strings.Join(strings.Fields(name), " "), "@"))
}

func ownerAliases(rs []ObservationRecord) (names, accounts map[string]bool) {
	accounts = map[string]bool{}
	names = map[string]bool{"我": true, "本人": true, "用户": true, "用户本人": true, "owner": true, "self": true}
	add := func(name string) {
		name = aliasKey(name)
		if name == "" {
			return
		}
		names[name] = true
		parts := strings.FieldsFunc(name, func(c rune) bool { return c == ' ' || c == '.' || c == '_' || c == '-' })
		if len(parts) > 0 {
			names[strings.Join(parts, " ")] = true
			names[strings.Join(parts, "")] = true
			names[parts[0]] = true
			if stem := strings.TrimRight(parts[0], "0123456789"); len(stem) >= 3 {
				names[stem] = true
			}
			if len(parts) > 1 {
				names[parts[0]+" "+parts[1]] = true
			}
		}
	}
	for i := range rs {
		r := &rs[i]
		if r.SpeakerRole == "assistant" {
			continue
		}
		if r.Connector == "x" {
			accounts[aliasKey(r.ownerAccount)] = true
			add(r.ownerAccount)
			if r.SpeakerRole == "owner" {
				accounts[aliasKey(r.AuthorOrPeer)] = true
				add(r.AuthorOrPeer)
			}
		}
		if channel(r) == "mail" {
			if local, _, ok := strings.Cut(r.AuthorOrPeer, "@"); ok {
				local, _, _ = strings.Cut(local, "+")
				add(local)
			}
		}
		for _, e := range r.Entities {
			if e.Kind == "self" {
				add(e.Name)
			}
		}
		if r.Category == "identity" && direct(r) {
			for _, m := range introduction.FindAllStringSubmatchIndex(r.Text, -1) {
				// “我是 Allie 的同事” identifies a colleague, not the owner.
				if !strings.HasPrefix(strings.TrimSpace(r.Text[m[1]:]), "的") {
					add(r.Text[m[2]:m[3]])
				}
			}
		}
	}
	return names, accounts
}
