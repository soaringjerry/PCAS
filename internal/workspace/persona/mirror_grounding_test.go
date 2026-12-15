package persona

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func groundedMirror() PersonaMirror {
	return PersonaMirror{
		Headline:             "以稳定的节奏推进创作",
		CoreMotifs:           []MirrorInsight{{"创作", "持续练习", []string{"E1", "E1", "E99"}}},
		PersonaVsCore:        DualFacetInsight{"交付", "练习", "区分时间", []string{"E2"}},
		StatedVsRevealed:     []ContrastInsight{{"implicit_love", "摄影", "偶尔尝试", "每日练习", "持续投入", []string{"E3"}}},
		RelationalGravity:    RelationalInsight{"守时", "自律", "准时到场", "一起练习", []string{"E1"}},
		RecentArc:            RecentArcInsight{[]string{"摄影"}, []string{}, "精力集中", []string{"E2"}},
		WorkingAdviceForTeam: []string{"留出练习时间", "先说明截止日期", "从五分钟开始"},
	}
}

func mirrorJSON(t *testing.T, m PersonaMirror) string {
	t.Helper()
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestMirrorStripsUnknownAliasesAndDeduplicatesVersions(t *testing.T) {
	a, b := ref(0), ref(0)
	a.Kind = memory.ClaimKind
	b.Kind = memory.ClaimKind
	b.Version = 2
	m, used, ok := ParseMirrorOutput(mirrorJSON(t, groundedMirror()), map[string]memory.Ref{"E1": a, "E2": b, "E3": a})
	if !ok || !slices.Equal(used, []memory.Ref{a, b}) || !slices.Equal(m.CoreMotifs[0].Evidence, []string{"E1"}) {
		t.Fatal(m, used, ok)
	}
}

func TestMirrorRejectsEachUngroundedSectionAndAmbiguousJSON(t *testing.T) {
	aliases := map[string]memory.Ref{"E1": ref(1), "E2": ref(2), "E3": ref(3), "E4": {ID: "unversioned", Kind: memory.SourceKind}}
	reject := func(raw string) {
		t.Helper()
		if m, used, ok := ParseMirrorOutput(raw, aliases); ok || used != nil || m.Headline != "" {
			t.Errorf("accepted invalid output %s", raw)
		}
	}
	for _, edit := range []func(*PersonaMirror){
		func(m *PersonaMirror) {
			m.CoreMotifs = append(m.CoreMotifs, MirrorInsight{"unsupported", "extra", []string{"E4"}})
		},
		func(m *PersonaMirror) { m.PersonaVsCore.Evidence = []string{"E888"} },
		func(m *PersonaMirror) { m.StatedVsRevealed[0].Evidence = []string{} },
		func(m *PersonaMirror) { m.StatedVsRevealed[0].Kind = "unknown" },
		func(m *PersonaMirror) { m.RelationalGravity.Evidence = nil },
		func(m *PersonaMirror) { m.RecentArc.Evidence = []string{"other"} },
		func(m *PersonaMirror) { m.Headline = strings.Repeat("雪", 241) },
		func(m *PersonaMirror) { m.WorkingAdviceForTeam = m.WorkingAdviceForTeam[:2] },
	} {
		m := groundedMirror()
		edit(&m)
		reject(mirrorJSON(t, m))
	}
	raw := mirrorJSON(t, groundedMirror())
	for _, s := range []string{raw + " {}", raw[:len(raw)-1], "{\"headline\":\"conflict\"," + raw[1:], "{\"other\":1," + raw[1:], "null"} {
		reject(s)
	}
}

func TestBriefIsReadOnlyDeterministicAndRuneBounded(t *testing.T) {
	m := groundedMirror()
	m.Headline = strings.Repeat("摄影📷", 400)
	for _, limit := range []int{0, 10, 65, 200, 650} {
		got := FormatL2Brief(m, limit)
		if got != FormatL2Brief(m, limit) || !utf8.ValidString(got) || utf8.RuneCountInString(got) > 650 || limit > 0 && utf8.RuneCountInString(got) > limit {
			t.Fatal(got)
		}
		if limit != 10 && (!strings.Contains(got, "只读") || !strings.Contains(got, "用户明确指令") || !strings.Contains(got, "事实记录")) {
			t.Fatal(got)
		}
	}
	if !strings.Contains(FormatL2Brief(m, 0), m.WorkingAdviceForTeam[2]) {
		t.Fatal("advice crowded out")
	}
}
