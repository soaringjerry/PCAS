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

func TestMirrorAcceptsFencedJSONAndNormalizesAliasesBeforeDeduplication(t *testing.T) {
	m := groundedMirror()
	m.CoreMotifs[0].Evidence = []string{" [e1] ", "e1", "E1"}
	m.PersonaVsCore.Evidence = []string{"e2"}
	m.StatedVsRevealed[0].Evidence = []string{"[E3]"}
	raw := mirrorJSON(t, m)
	aliases := map[string]memory.Ref{"E1": ref(1), "E2": ref(2), "E3": ref(3)}
	for _, lang := range []string{"json", "JSON", ""} {
		got, used, ok := ParseMirrorOutput("  ```"+lang+"\r\n"+raw+"\n```  ", aliases)
		if !ok || !slices.Equal(used, []memory.Ref{ref(1), ref(2), ref(3)}) ||
			!slices.Equal(got.CoreMotifs[0].Evidence, []string{"E1"}) || !slices.Equal(got.PersonaVsCore.Evidence, []string{"E2"}) ||
			!slices.Equal(got.StatedVsRevealed[0].Evidence, []string{"E3"}) {
			t.Fatal(got, used, ok)
		}
	}
}

func TestSparseMirrorKeepsOnlyGroundedItems(t *testing.T) {
	m := groundedMirror()
	m.PersonaVsCore = DualFacetInsight{Evidence: []string{}}
	m.RelationalGravity = RelationalInsight{Evidence: []string{}}
	m.RecentArc = RecentArcInsight{Rising: []string{}, Cooling: []string{}, Evidence: []string{}}
	m.CoreMotifs = append([]MirrorInsight{{"unsupported", "extra", []string{"E4"}}}, m.CoreMotifs...)
	m.WorkingAdviceForTeam = m.WorkingAdviceForTeam[:1]
	aliases := map[string]memory.Ref{"E1": ref(1), "E4": {ID: "unversioned", Kind: memory.SourceKind}}
	for _, contrasts := range [][]ContrastInsight{m.StatedVsRevealed, {}} {
		m.StatedVsRevealed = contrasts
		got, used, ok := ParseMirrorOutput(mirrorJSON(t, m), aliases)
		if !ok || len(got.CoreMotifs) != 1 || got.CoreMotifs[0].Title != "创作" || len(got.StatedVsRevealed) != 0 ||
			!slices.Equal(used, []memory.Ref{ref(1)}) {
			t.Fatal(got, used, ok)
		}
	}
}

func TestMirrorLimitsApplyToSurvivingContrastsAndAdvice(t *testing.T) {
	m := groundedMirror()
	m.WorkingAdviceForTeam = append(m.WorkingAdviceForTeam, "four", "five", "six")
	m.StatedVsRevealed = append([]ContrastInsight{{Evidence: []string{}}}, slices.Repeat(m.StatedVsRevealed, 10)...)
	aliases := map[string]memory.Ref{"E1": ref(1), "E2": ref(2), "E3": ref(3)}
	got, _, ok := ParseMirrorOutput(mirrorJSON(t, m), aliases)
	if !ok || len(got.StatedVsRevealed) != 10 || len(got.WorkingAdviceForTeam) != 6 {
		t.Fatal(got, ok)
	}
	m.StatedVsRevealed[0] = m.StatedVsRevealed[1]
	if _, _, ok := ParseMirrorOutput(mirrorJSON(t, m), aliases); ok {
		t.Fatal("accepted eleven grounded contrasts")
	}
}

func TestMirrorRejectsUngroundedProseAndAmbiguousJSON(t *testing.T) {
	aliases := map[string]memory.Ref{"E1": ref(1), "E2": ref(2), "E3": ref(3), "E4": {ID: "unversioned", Kind: memory.SourceKind}}
	reject := func(raw string) {
		t.Helper()
		if m, used, ok := ParseMirrorOutput(raw, aliases); ok || used != nil || m.Headline != "" {
			t.Errorf("accepted invalid output %s", raw)
		}
	}
	for _, edit := range []func(*PersonaMirror){
		func(m *PersonaMirror) { m.CoreMotifs[0].Evidence = []string{"E4"} },
		func(m *PersonaMirror) { m.PersonaVsCore.Evidence = []string{"E888"} },
		func(m *PersonaMirror) {
			m.PersonaVsCore = DualFacetInsight{InnerCore: "unsupported", Evidence: []string{}}
		},
		func(m *PersonaMirror) { m.StatedVsRevealed[0].Kind = "unknown" },
		func(m *PersonaMirror) { m.RelationalGravity.Evidence = nil },
		func(m *PersonaMirror) {
			m.RelationalGravity = RelationalInsight{BoundaryRules: "unsupported", Evidence: []string{}}
		},
		func(m *PersonaMirror) { m.RecentArc.Evidence = []string{"other"} },
		func(m *PersonaMirror) {
			m.RecentArc = RecentArcInsight{[]string{"unsupported"}, []string{}, "", []string{}}
		},
		func(m *PersonaMirror) {
			m.RecentArc = RecentArcInsight{[]string{}, []string{"unsupported"}, "", []string{}}
		},
		func(m *PersonaMirror) {
			m.RecentArc = RecentArcInsight{[]string{}, []string{}, "unsupported", []string{}}
		},
		func(m *PersonaMirror) { m.Headline = strings.Repeat("雪", 241) },
		func(m *PersonaMirror) { m.Headline = " " },
		func(m *PersonaMirror) { m.WorkingAdviceForTeam = []string{} },
		func(m *PersonaMirror) { m.WorkingAdviceForTeam = append(m.WorkingAdviceForTeam, "4", "5", "6", "7") },
	} {
		m := groundedMirror()
		edit(&m)
		reject(mirrorJSON(t, m))
	}
	raw := mirrorJSON(t, groundedMirror())
	reject("```json\n" + raw)
	reject("```json\n" + raw + " {}\n```")
	reject("```json\n" + raw + "\n``` extra")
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

func TestMirrorTracksInlineEvidenceInProse(t *testing.T) {
	aliases := map[string]memory.Ref{"E1": ref(1), "E2": ref(2), "E3": ref(1), "E4": ref(4), "E5": ref(5), "E6": {}}
	m := groundedMirror()
	m.Headline += " [e4]"
	m.WorkingAdviceForTeam[0] += " [E5] [E4] [e3]"
	got, used, ok := ParseMirrorOutput(mirrorJSON(t, m), aliases)
	if !ok || !slices.Equal(used, []memory.Ref{ref(1), ref(2), ref(4), ref(5)}) || !slices.Equal(got.EvidenceAliases(), []string{"E1", "E2", "E4", "E5"}) {
		t.Fatal(ok, used, got.EvidenceAliases())
	}
	for i := range m.prose() {
		for _, bad := range []string{" [E999]", " [e6]"} {
			invalid := groundedMirror()
			*invalid.prose()[i] += bad
			if _, _, ok := ParseMirrorOutput(mirrorJSON(t, invalid), aliases); ok {
				t.Fatalf("accepted invalid inline citation %s in field %d", bad, i)
			}
		}
	}
}

func TestMirrorCoercesStringRecentArcListsWhileKeepingValidationStrict(t *testing.T) {
	aliases := map[string]memory.Ref{"E1": ref(1), "E2": ref(2), "E3": ref(3)}
	raw := mirrorJSON(t, groundedMirror())
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatal(err)
	}
	arc := payload["recentArc"].(map[string]any)
	arc["rising"] = "胶片摄影；深夜写作 [e3]"
	arc["cooling"] = "- 短视频浏览\n- 无关社交"
	coercedBytes, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	got, used, ok := ParseMirrorOutput(string(coercedBytes), aliases)
	if !ok {
		t.Fatalf("expected string rising/cooling fallback to parse cleanly: %s", string(coercedBytes))
	}
	if !slices.Equal(got.RecentArc.Rising, []string{"胶片摄影", "深夜写作 [E3]"}) ||
		!slices.Equal(got.RecentArc.Cooling, []string{"短视频浏览", "无关社交"}) ||
		!slices.Equal(used, []memory.Ref{ref(1), ref(2), ref(3)}) {
		t.Fatalf("unexpected coerced recentArc: %+v used=%v", got.RecentArc, used)
	}

	// Non-string / overlong / ungrounded / invalid-citation cases must still be rejected.
	for _, mutate := range []func(map[string]any){
		func(a map[string]any) { a["rising"] = 123 },
		func(a map[string]any) { a["rising"] = strings.Repeat("字", 121) },
		func(a map[string]any) { a["rising"] = "胶片摄影 [E999]" },
		func(a map[string]any) {
			a["rising"] = "无依据话题"
			a["cooling"] = ""
			a["currentMoodAndMomentum"] = ""
			a["evidence"] = []string{}
		},
	} {
		var bad map[string]any
		_ = json.Unmarshal([]byte(raw), &bad)
		mutate(bad["recentArc"].(map[string]any))
		b, _ := json.Marshal(bad)
		if _, _, ok := ParseMirrorOutput(string(b), aliases); ok {
			t.Fatalf("accepted invalid coerced recentArc: %s", string(b))
		}
	}
}
