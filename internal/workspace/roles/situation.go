package roles

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/skins"
)

// SelfLeaf records a 1-hop terminal system_self memory and its anchor entity.
type SelfLeaf struct {
	Ref       memory.Ref
	ParentRef memory.Ref
}

// ContextAnchor carries the versioned evidence separately from display cards.
type ContextAnchor struct {
	Worldline               *skins.ResolvedWorldline
	Pin                     SituationPin
	LatestPlace, CustomName string
	Rules                   []string // Standing rules for the role and active project.
	PersonaBrief            string
	DynamicCues             []string
	SelfMoodTail            string
	Refs                    []memory.Ref
	// Subsets of Refs with a known origin. These are preparation metadata,
	// not part of either formatted prompt or the serialized anchor.
	PersonaRefs []memory.Ref `json:"-"`
	DynamicRefs []memory.Ref `json:"-"`
	SelfLeaves  []SelfLeaf   `json:"-"`
}

// SituationPin holds the owner's explicit overrides for "我是谁 / 我在哪 / 我在干什么".
type SituationPin struct {
	IdentitySummary string     `json:"identitySummary"`
	LocationPin     string     `json:"locationPin"`
	FocusPin        string     `json:"focusPin"`
	UpdatedAt       *time.Time `json:"updatedAt,omitempty"`
}

// ValidateSituationPin trims and validates owner situational anchor overrides.
func ValidateSituationPin(in SituationPin) (SituationPin, error) {
	id := strings.TrimSpace(in.IdentitySummary)
	loc := strings.TrimSpace(in.LocationPin)
	focus := strings.TrimSpace(in.FocusPin)
	if utf8.RuneCountInString(id) > 600 || utf8.RuneCountInString(loc) > 160 || utf8.RuneCountInString(focus) > 240 {
		return SituationPin{}, memory.ErrInvalid
	}
	return SituationPin{IdentitySummary: id, LocationPin: loc, FocusPin: focus}, nil
}

// RawSituation collects authoritative read-only facts from storage before domain synthesis.
type RawSituation struct {
	Timezone          string
	Pin               SituationPin
	IdentityClaims    []string
	GlobalRules       []string
	LatestPlace       string
	LatestPlaceAt     *time.Time
	LatestSignalKind  string
	GlobalHandover    string
	HandoverBuiltAt   string
	ActiveFocusItems  []string
	ImminentDeadlines []string
	ActiveProjectName string
	RoleStandingRules []string
	AreaBrief         string
	ProjectHandover   string
}

// SituationPillar explains one of the three core awareness questions ("我是谁 / 我在哪 / 我在干什么").
type SituationPillar struct {
	Summary string   `json:"summary"`
	Details []string `json:"details"`
	Pinned  bool     `json:"pinned"`
	Source  string   `json:"source"`
}

// CacheLayer describes one deterministic prompt-cache tier (L1 / L2 / L3).
type CacheLayer struct {
	Tier         string `json:"tier"`
	Label        string `json:"label"`
	Stability    string `json:"stability"`
	Hash         string `json:"hash"`
	Bytes        int    `json:"bytes"`
	ApproxTokens int    `json:"approxTokens"`
	Preview      string `json:"preview"`
}

// CacheLayout exposes the 3-layer cache-friendly context composition.
type CacheLayout struct {
	L1                CacheLayer `json:"l1"`
	L2                CacheLayer `json:"l2"`
	L3                CacheLayer `json:"l3"`
	StablePrefixRatio float64    `json:"stablePrefixRatio"`
}

// Situation is the unified live awareness view shared by every AI and displayed to the owner.
type Situation struct {
	Timezone  string          `json:"timezone"`
	LocalTime string          `json:"localTime"`
	Who       SituationPillar `json:"who"`
	Where     SituationPillar `json:"where"`
	What      SituationPillar `json:"what"`
	Pin       SituationPin    `json:"pin"`
	Cache     CacheLayout     `json:"cache"`
}

func cleanUniqueSorted(items []string, limit int) []string {
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func cleanUniqueOrdered(items []string, limit int) []string {
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func approxTokens(s string) int {
	if s == "" {
		return 0
	}
	// Mix of CJK (~1.5 chars/token) and ASCII (~4 chars/token) bounded conservatively.
	runes := utf8.RuneCountInString(s)
	return max(1, (runes*2+2)/3)
}

func hashText(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}

func clipRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:maxRunes]) + "…"
}

// BuildCacheLayers constructs byte-stable L1/L2 prefixes and a short L3 live tail.
// L1 and L2 are strictly invariant to wall-clock time and input slice ordering so
// consecutive turns and sibling subagent steps achieve maximum prompt-cache hit rates.
func BuildCacheLayers(raw RawSituation, who, where, what SituationPillar, localTime string) CacheLayout {
	// L1: Global Stable Prefix (Who + Global Rules) — sorted deterministically.
	var l1 strings.Builder
	l1.WriteString("[L1_GLOBAL_IDENTITY]\n")
	if raw.Pin.IdentitySummary != "" {
		l1.WriteString("owner_identity_pin: " + strings.TrimSpace(raw.Pin.IdentitySummary) + "\n")
	}
	for _, c := range cleanUniqueSorted(raw.IdentityClaims, 8) {
		l1.WriteString("identity: " + c + "\n")
	}
	for _, r := range cleanUniqueSorted(raw.GlobalRules, 12) {
		l1.WriteString("global_rule: " + r + "\n")
	}
	l1Text := l1.String()

	// L2: Role / Shop Frozen Snapshot (Area Brief + Handover + Role Standing Rules).
	var l2 strings.Builder
	l2.WriteString("[L2_ROLE_SHOP_SNAPSHOT]\n")
	if raw.AreaBrief != "" {
		l2.WriteString("area_brief: " + strings.TrimSpace(raw.AreaBrief) + "\n")
	}
	if raw.ProjectHandover != "" {
		l2.WriteString("shop_handover: " + strings.TrimSpace(raw.ProjectHandover) + "\n")
	} else if raw.GlobalHandover != "" {
		l2.WriteString("global_handover: " + strings.TrimSpace(raw.GlobalHandover) + "\n")
	}
	for _, r := range cleanUniqueSorted(raw.RoleStandingRules, 20) {
		l2.WriteString("role_rule: " + r + "\n")
	}
	l2Text := l2.String()

	// L3: Short Dynamic Tail (Current Time + Live Where + Live Focus).
	var l3 strings.Builder
	l3.WriteString("[L3_LIVE_TAIL]\n")
	l3.WriteString("now: " + localTime + " (" + raw.Timezone + ")\n")
	l3.WriteString("where: " + where.Summary + "\n")
	l3.WriteString("what: " + what.Summary + "\n")
	l3Text := l3.String()

	l1Tok := approxTokens(l1Text)
	l2Tok := approxTokens(l2Text)
	l3Tok := approxTokens(l3Text)
	total := l1Tok + l2Tok + l3Tok
	stableRatio := 0.0
	if total > 0 {
		stableRatio = float64(l1Tok+l2Tok) * 100.0 / float64(total)
	}

	return CacheLayout{
		L1: CacheLayer{
			Tier:         "L1",
			Label:        "全局稳定前缀（我是谁 + 全局守则）",
			Stability:    "跨全站长期稳定 · 最高缓存命中",
			Hash:         hashText(l1Text),
			Bytes:        len(l1Text),
			ApproxTokens: l1Tok,
			Preview:      clipRunes(who.Summary, 100),
		},
		L2: CacheLayer{
			Tier:         "L2",
			Label:        "门店/角色冻结快照（交接单 + 便签）",
			Stability:    "按版本冻结 · 同店连续协作命中",
			Hash:         hashText(l2Text),
			Bytes:        len(l2Text),
			ApproxTokens: l2Tok,
			Preview:      clipRunes(l2Text, 100),
		},
		L3: CacheLayer{
			Tier:         "L3",
			Label:        "此刻动态尾部（我在哪 + 此刻在干什么）",
			Stability:    "仅尾部短增量 · 不击穿 L1+L2 缓存",
			Hash:         hashText(l3Text),
			Bytes:        len(l3Text),
			ApproxTokens: l3Tok,
			Preview:      clipRunes(where.Summary+" · "+what.Summary, 100),
		},
		StablePrefixRatio: stableRatio,
	}
}

// SynthesizeSituation merges pins, memory claims, geofence signals, handover,
// and active work into the canonical "我是谁 / 我在哪 / 我在干什么" snapshot.
func SynthesizeSituation(raw RawSituation, now time.Time) Situation {
	tz := strings.TrimSpace(raw.Timezone)
	if tz == "" {
		tz = "UTC"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
		tz = "UTC"
	}
	raw.Timezone = tz
	localTime := now.In(loc).Format("2006-01-02 15:04")

	// 1. Who (我是谁)
	whoDetails := cleanUniqueSorted(raw.IdentityClaims, 5)
	whoRules := cleanUniqueSorted(raw.GlobalRules, 4)
	who := SituationPillar{
		Details: append(append([]string(nil), whoDetails...), whoRules...),
		Source:  "记忆画像与全局守则",
	}
	if raw.Pin.IdentitySummary != "" {
		who.Summary = strings.TrimSpace(raw.Pin.IdentitySummary)
		who.Pinned = true
		who.Source = "主人手动锚定"
	} else if len(whoDetails) > 0 {
		who.Summary = clipRunes(strings.Join(whoDetails[:min(2, len(whoDetails))], "；"), 110)
	} else if len(whoRules) > 0 {
		who.Summary = "已设定 " + fmt.Sprintf("%d", len(whoRules)) + " 条长期助手守则"
	} else {
		who.Summary = "主人（点击补充自我介绍或长期偏好）"
	}

	// 2. Where (我在哪)
	whereDetails := []string{"时区：" + tz}
	where := SituationPillar{Source: "工作区时区"}
	if raw.Pin.LocationPin != "" {
		where.Summary = strings.TrimSpace(raw.Pin.LocationPin)
		where.Pinned = true
		where.Source = "主人手动锚定"
		if raw.LatestPlace != "" {
			whereDetails = append(whereDetails, "最近围栏信号："+raw.LatestPlace)
		}
	} else if raw.LatestPlace != "" {
		where.Summary = raw.LatestPlace
		where.Source = "地理围栏 / 伴随信号"
		if raw.LatestPlaceAt != nil {
			whereDetails = append(whereDetails, "信号时间："+raw.LatestPlaceAt.In(loc).Format("01-02 15:04"))
		}
	} else {
		where.Summary = tz + "（未设置位置围栏）"
	}
	where.Details = whereDetails

	// 3. What (我在干什么)
	focusItems := cleanUniqueOrdered(raw.ActiveFocusItems, 4)
	deadlines := cleanUniqueOrdered(raw.ImminentDeadlines, 3)
	whatDetails := append([]string(nil), focusItems...)
	whatDetails = append(whatDetails, deadlines...)
	what := SituationPillar{
		Details: whatDetails,
		Source:  "活跃任务与日程",
	}
	if raw.Pin.FocusPin != "" {
		what.Summary = strings.TrimSpace(raw.Pin.FocusPin)
		what.Pinned = true
		what.Source = "主人手动锚定"
	} else if raw.ActiveProjectName != "" {
		what.Summary = "聚焦项目：" + raw.ActiveProjectName
		what.Source = "当前工作区"
	} else if len(focusItems) > 0 {
		what.Summary = clipRunes("正在推进："+strings.Join(focusItems[:min(2, len(focusItems))], "、"), 90)
	} else if len(deadlines) > 0 {
		what.Summary = clipRunes("近期安排："+deadlines[0], 90)
	} else if raw.GlobalHandover != "" {
		what.Summary = clipRunes(firstNonEmptyLine(raw.GlobalHandover), 90)
		what.Source = "全局交接单"
	} else {
		what.Summary = "暂无紧迫待办，可随时向前台交代新事项"
	}

	cache := BuildCacheLayers(raw, who, where, what, localTime)

	return Situation{
		Timezone:  tz,
		LocalTime: localTime,
		Who:       who,
		Where:     where,
		What:      what,
		Pin:       raw.Pin,
		Cache:     cache,
	}
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(strings.TrimLeft(line, "#-*• "))
		if t != "" {
			return t
		}
	}
	return ""
}

// CombinedRules preserves the owner preview and single-block caller contract.
func (a ContextAnchor) CombinedRules() []string {
	rules := slices.Concat(a.Rules, a.DynamicCues)
	if a.PersonaBrief != "" {
		rules = append(rules, a.PersonaBrief)
	}
	return rules
}

// FormatContextAnchorStatic keeps the versioned persona separate from the
// standing rule limit so a full set of role notes cannot displace it.
func FormatContextAnchorStatic(a ContextAnchor) string {
	name := strings.TrimSpace(a.CustomName)
	rules := cleanUniqueSorted(a.Rules, 20)
	if name == "" && a.Pin.IdentitySummary == "" && len(rules) == 0 && a.PersonaBrief == "" && a.Worldline == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n身份与角色锚点：\n")
	if a.Worldline != nil {
		b.WriteString(skins.FormatWorldlineAnchor(*a.Worldline))
	}
	if a.Pin.IdentitySummary != "" {
		b.WriteString("- 我是谁：" + a.Pin.IdentitySummary + "\n")
	}
	if name != "" {
		b.WriteString("- 角色名称：" + name + "\n")
	}
	writeRoleRules(&b, "", rules)
	if a.PersonaBrief != "" {
		b.WriteString(a.PersonaBrief + "\n")
	}
	return b.String()
}

// FormatContextAnchorDynamic includes only the current location, focus and
// evidence-backed cues. An explicit location takes priority over a signal.
func FormatContextAnchorDynamic(a ContextAnchor) string {
	var body strings.Builder
	writeLivePins(&body, a.Pin, a.LatestPlace)
	for _, cue := range cleanUniqueSorted(a.DynamicCues, 0) {
		body.WriteString("- " + cue + "\n")
	}
	var out strings.Builder
	if body.Len() > 0 {
		out.WriteString(liveHeading)
		out.WriteString(body.String())
	}
	if tail := strings.TrimSpace(a.SelfMoodTail); tail != "" {
		out.WriteString("\n")
		out.WriteString(tail)
		out.WriteString("\n")
	}
	return out.String()
}

const liveHeading = "\n此刻现场锚点（主人主动设定与实时信号）：\n"

// FormatContextAnchor renders the original combined view for older callers.
func FormatContextAnchor(pin SituationPin, latestPlace string, roleName string, roleRules []string) string {
	hasPin := pin.IdentitySummary != "" || pin.LocationPin != "" || pin.FocusPin != ""
	hasPlace := strings.TrimSpace(latestPlace) != ""
	cleanRules := cleanUniqueSorted(roleRules, 20)
	if !hasPin && !hasPlace && len(cleanRules) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(liveHeading)
	if pin.IdentitySummary != "" {
		b.WriteString("- 我是谁：" + pin.IdentitySummary + "\n")
	}
	writeLivePins(&b, pin, latestPlace)
	writeRoleRules(&b, roleName, cleanRules)
	return b.String()
}

func writeLivePins(b *strings.Builder, pin SituationPin, latestPlace string) {
	if pin.LocationPin != "" {
		b.WriteString("- 我在哪：" + pin.LocationPin + "\n")
	} else if strings.TrimSpace(latestPlace) != "" {
		b.WriteString("- 我在哪（最近围栏）：" + strings.TrimSpace(latestPlace) + "\n")
	}
	if pin.FocusPin != "" {
		b.WriteString("- 我在干什么：" + pin.FocusPin + "\n")
	}
}

func writeRoleRules(b *strings.Builder, roleName string, cleanRules []string) {
	if len(cleanRules) > 0 {
		label := "本角色补充便签"
		if strings.TrimSpace(roleName) != "" {
			label = roleName + "补充便签"
		}
		b.WriteString(label + "：\n")
		for _, r := range cleanRules {
			b.WriteString("- " + r + "\n")
		}
	}
}
