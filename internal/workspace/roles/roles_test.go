package roles

import (
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/skins"
)

func TestBuildRosterIncludesLiveEmbeddedPromptsAndAppliesOverrides(t *testing.T) {
	shopID := string(memory.NewID())
	areaID := string(memory.NewID())
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

	overrides := map[string]StoredOverride{
		"secretary": {
			RoleKey:       "secretary",
			CustomName:    "自定义伴侣",
			CustomTitle:   "自定义称呼",
			BadgeColor:    "#0f172a",
			StandingRules: []string{"回复先给结论再给细节", "时间全部用24小时制"},
			PreferredTier: "balanced",
			UpdatedAt:     now,
		},
		"shop:" + shopID: {
			RoleKey:       "shop:" + shopID,
			CustomName:    "CS101 自定义",
			StandingRules: []string{"作业优先拆成可验收小步"},
			UpdatedAt:     now,
		},
	}

	roster := BuildRoster(
		overrides,
		[]ShopRef{{ID: shopID, Name: "CS101", Status: "active", OpenTasks: 3, AreaName: "学业"}},
		[]AreaRef{{ID: areaID, Name: "学业", ProjectCount: 1}},
		[]PurposeStats{
			{Purpose: "secretary", Calls: 10, InputTokens: 100000, CachedInputTokens: 80000, OutputTokens: 5000, Cost: 0.40, CacheSavings: 0.60},
			{Purpose: "secretary_selfcheck", Calls: 4, InputTokens: 20000, CachedInputTokens: 18000, OutputTokens: 1000, Cost: 0.05, CacheSavings: 0.12},
		},
	)

	if roster.FrontDoor.Key != "secretary" || !roster.FrontDoor.IsFrontDoor {
		t.Fatalf("front door must be secretary, got %+v", roster.FrontDoor)
	}
	if roster.FrontDoor.Name != "自定义伴侣" || roster.FrontDoor.Title != "自定义称呼" || roster.FrontDoor.BadgeColor != "#0f172a" {
		t.Fatalf("override not applied: %+v", roster.FrontDoor)
	}
	if len(roster.FrontDoor.Prompts) == 0 || roster.FrontDoor.Prompts[0].Hash == "" || len(roster.FrontDoor.Prompts[0].Text) < 100 {
		t.Fatalf("embedded prompt missing on secretary: %+v", roster.FrontDoor.Prompts)
	}
	if roster.FrontDoor.Stats7d.Calls != 10 || roster.FrontDoor.Stats7d.CacheHitRatePct != 80 {
		t.Fatalf("unexpected secretary stats: %+v", roster.FrontDoor.Stats7d)
	}
	if len(roster.Core) != 6 {
		t.Fatalf("expected 6 core roles, got %d", len(roster.Core))
	}
	for _, r := range roster.Core {
		if len(r.Prompts) == 0 {
			t.Errorf("core role %s missing embedded prompts", r.Key)
		}
		if r.Key == "auditor" && r.Stats7d.CacheHitRatePct != 90 {
			t.Errorf("auditor cache hit rate expected 90%%, got %.2f%%", r.Stats7d.CacheHitRatePct)
		}
	}
	if len(roster.Shopkeepers) != 1 || roster.Shopkeepers[0].Name != "CS101 自定义" {
		t.Fatalf("unexpected shopkeepers: %+v", roster.Shopkeepers)
	}
	if len(roster.Areas) != 1 || roster.Areas[0].Name != "学业 态势聚合" {
		t.Fatalf("unexpected areas: %+v", roster.Areas)
	}
}

func TestValidateUpdateRejectsMaliciousOrMalformedInputs(t *testing.T) {
	shopID := string(memory.NewID())
	badCases := []struct {
		name string
		key  string
		in   UpdateInput
	}{
		{"unknown role key", "hacker", UpdateInput{CustomName: "x"}},
		{"invalid shop uuid", "shop:not-a-uuid", UpdateInput{CustomName: "x"}},
		{"css injection in badgeColor", "secretary", UpdateInput{BadgeColor: "red;background:url(javascript:alert(1))"}},
		{"short hex color rejected", "secretary", UpdateInput{BadgeColor: "#fff"}},
		{"name too long", "secretary", UpdateInput{CustomName: strings.Repeat("名", 49)}},
		{"too many standing rules", "secretary", UpdateInput{StandingRules: make([]string, 21)}},
		{"rule too long", "secretary", UpdateInput{StandingRules: []string{strings.Repeat("规", 241)}}},
		{"invalid tier", "secretary", UpdateInput{PreferredTier: "godmode"}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ValidateUpdate(tc.key, tc.in); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	ok, err := ValidateUpdate("shop:"+shopID, UpdateInput{
		CustomName:    "  测试掌门  ",
		BadgeColor:    "#2563EB",
		StandingRules: []string{" 规则一 ", "", "规则一", "规则二"},
		PreferredTier: "reasoning",
	})
	if err != nil {
		t.Fatalf("expected valid update, got %v", err)
	}
	if ok.CustomName != "测试掌门" || ok.BadgeColor != "#2563eb" || len(ok.StandingRules) != 2 {
		t.Fatalf("sanitization failed: %+v", ok)
	}
}

// Property test: L1 and L2 prompt-cache hashes MUST remain 100% byte-identical
// across 100 randomized shuffles of input claims/rules AND shifting wall-clock
// timestamps, proving zero cache-busting drift.
func TestCachePrefixLayersStayByteStableAcrossShufflesAndTime(t *testing.T) {
	baseRaw := RawSituation{
		Timezone:          "Australia/Sydney",
		Pin:               SituationPin{IdentitySummary: "软件工程师，偏好简洁表格"},
		IdentityClaims:    []string{"住在悉尼", "喜欢深夜写代码", "偏好Go与PostgreSQL", "注重测试"},
		GlobalRules:       []string{"所有输出先给结论", "不要废话", "金额标明币种"},
		GlobalHandover:    "当前重点推进 PCAS 架构升级",
		RoleStandingRules: []string{"文档保留版本差异", "搜索词不带私事", "优先复用缓存前缀"},
		LatestPlace:       "图书馆",
		ActiveFocusItems:  []string{"完成任务案卷 UI"},
	}

	baseline := SynthesizeSituation(baseRaw, time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC))
	rng := rand.New(rand.NewSource(42))

	for i := 0; i < 100; i++ {
		raw := baseRaw
		raw.IdentityClaims = append([]string(nil), baseRaw.IdentityClaims...)
		raw.GlobalRules = append([]string(nil), baseRaw.GlobalRules...)
		raw.RoleStandingRules = append([]string(nil), baseRaw.RoleStandingRules...)
		rng.Shuffle(len(raw.IdentityClaims), func(a, b int) {
			raw.IdentityClaims[a], raw.IdentityClaims[b] = raw.IdentityClaims[b], raw.IdentityClaims[a]
		})
		rng.Shuffle(len(raw.GlobalRules), func(a, b int) { raw.GlobalRules[a], raw.GlobalRules[b] = raw.GlobalRules[b], raw.GlobalRules[a] })
		rng.Shuffle(len(raw.RoleStandingRules), func(a, b int) {
			raw.RoleStandingRules[a], raw.RoleStandingRules[b] = raw.RoleStandingRules[b], raw.RoleStandingRules[a]
		})
		// Vary dynamic live tail (time + live place + focus) on every iteration!
		raw.LatestPlace = "咖啡馆-" + string(rune('A'+(i%26)))
		raw.Pin.FocusPin = "任务-" + string(rune('0'+(i%10)))
		tNow := time.Date(2026, 12, 8, 10, i%60, i%60, 0, time.UTC).Add(time.Duration(i) * time.Minute)

		got := SynthesizeSituation(raw, tNow)
		if got.Cache.L1.Hash != baseline.Cache.L1.Hash {
			t.Fatalf("iter %d: L1 hash drifted! got %s want %s", i, got.Cache.L1.Hash, baseline.Cache.L1.Hash)
		}
		if got.Cache.L2.Hash != baseline.Cache.L2.Hash {
			t.Fatalf("iter %d: L2 hash drifted! got %s want %s", i, got.Cache.L2.Hash, baseline.Cache.L2.Hash)
		}
		if got.Cache.L3.Hash == baseline.Cache.L3.Hash && i > 0 {
			t.Fatalf("iter %d: L3 tail failed to reflect live time/place change", i)
		}
	}
}

func TestFormatContextAnchorStaysEmptyWhenNoOverridesExist(t *testing.T) {
	if got := FormatContextAnchor(SituationPin{}, "", "自定义伴侣", nil); got != "" {
		t.Fatalf("expected empty anchor when no pins or rules exist, got %q", got)
	}
	got := FormatContextAnchor(SituationPin{LocationPin: "悉尼图书馆", FocusPin: "写 CS101 报告"}, "", "自定义伴侣", []string{"回复控制在3行内"})
	if !strings.Contains(got, "悉尼图书馆") || !strings.Contains(got, "CS101 报告") || !strings.Contains(got, "回复控制在3行内") {
		t.Fatalf("missing expected anchor details: %q", got)
	}
}

func TestUsagePurposesBelongToTheirTeamRoles(t *testing.T) {
	// Cover every purpose accepted by model_usage_purpose_check, including
	// historical usage and the roster's stage-free specialist totals.
	for role, purposes := range map[string][]string{
		"secretary": {"secretary", "answer"},
		"deputy":    {"deputy", "project_handover", "effort"},
		"archivist": {"alias_scan", "alias_confirm", "selector", "reader", "specialist", "card", "organize", "compare", "entity_compare", "entity_candidates", "graph_weave", "graph_detective", "persona"},
		"scout":     {"extraction", "embedding", "vision", "query_embedding", "transcription"},
		"butler":    {"handover", "topic_project", "date_tidy", "butler"},
		"auditor":   {"selfcheck"},
	} {
		for _, purpose := range purposes {
			if got := FunctionToRoleKey(purpose, ""); got != role {
				t.Errorf("purpose %q belongs to %s, got %s", purpose, role, got)
			}
		}
	}
}

func TestStageIdentifiesTheRoleThatPerformedTheWork(t *testing.T) {
	for _, tc := range []struct{ function, stage, want string }{
		{"specialist", "specialist:scout", "scout"},
		{"specialist", "specialist:butler", "butler"},
		{"secretary", "reader:plan:catalog", "archivist"},
		{"deputy", "reader:prepare:group:mail:0", "archivist"},
		{"secretary", "selfcheck", "auditor"},
		{"secretary", "auditor_check", "auditor"},
		{"secretary_auditor_check", "", "auditor"},
	} {
		if got := FunctionToRoleKey(tc.function, tc.stage); got != tc.want {
			t.Errorf("%s/%s belongs to %s, got %s", tc.function, tc.stage, tc.want, got)
		}
	}
}

func TestRosterSharesCompanionAcrossWorldlinesAndKeepsThreadsSilent(t *testing.T) {
	pack := skins.Default()
	pack.ID = "synth-worldline-pack"
	pack.CompanionName = "测试伴侣"
	pack.Avatar = "hall.png"
	id := string(memory.NewID())
	r := BuildRosterWithSkin(pack, map[string]string{id: "engineering"}, map[string]StoredOverride{"shop:" + id: {CustomTitle: "自定义标题"}}, []ShopRef{{ID: id, Name: "测试项目"}}, []AreaRef{{ID: string(memory.NewID()), Name: "测试区域"}}, nil)
	if r.ActiveSkin == nil || r.ActiveSkin.ID != pack.ID || r.FrontDoor.WorldlineLabel != pack.Worldview.HallWorldlineLabel || r.FrontDoor.Title != pack.CompanionTitle {
		t.Fatal("missing hall defaults")
	}
	for _, p := range []Profile{r.FrontDoor, r.Shopkeepers[0]} {
		if p.ExecutionMode != "worldline" || p.Name != pack.CompanionName || p.SkinPackID != pack.ID || !strings.HasSuffix(p.AvatarURL, "/assets/hall.png") {
			t.Errorf("worldline %s lost skin identity", p.Key)
		}
	}
	project := r.Shopkeepers[0]
	if project.Key != "shop:"+id || project.Title != "自定义标题" || project.WorldlineLabel != "研发架构线" || project.BadgeColor != pack.WorldlinePresets[0].AccentColor || project.PersonaNote != pack.WorldlinePresets[0].PersonaNote {
		t.Fatal("project preset or owner override lost")
	}
	for _, p := range append(r.Core[1:], r.Areas...) {
		if p.ExecutionMode != "silent_subthread" || p.WorldlineLabel != "" || p.IsFrontDoor {
			t.Errorf("unexpected visible role %s", p.Key)
		}
	}
}

func TestSituationIdentityComesOnlyFromManualPin(t *testing.T) {
	raw := RawSituation{GlobalRules: []string{"Use short answers"}, ActiveFocusItems: []string{"old item"}}
	before := SynthesizeSituation(raw, time.Time{})
	raw.IdentityClaims = []string{"portal notification", "unrelated mail"}
	after := SynthesizeSituation(raw, time.Time{})
	if after.Who.Pinned || after.Who.Summary != "" || after.Cache.L1 != before.Cache.L1 || len(after.Who.Details) != 1 || after.Who.Details[0] != raw.GlobalRules[0] {
		t.Fatal(after.Who, after.Cache.L1)
	}
	a := ContextAnchor{Pin: after.Pin, Rules: after.Who.Details}
	if got := FormatContextAnchorStatic(a); !strings.Contains(got, raw.GlobalRules[0]) || strings.Contains(got, "portal") || strings.Contains(got, "unrelated") || strings.Contains(got, "old item") {
		t.Fatal(got)
	}
	if got := FormatContextAnchorDynamic(a); got != "" {
		t.Fatal(got)
	}
	raw.Pin.IdentitySummary = "owner introduction"
	pinned := SynthesizeSituation(raw, time.Time{})
	if !pinned.Who.Pinned || pinned.Who.Summary != raw.Pin.IdentitySummary || pinned.Cache.L1.Hash == before.Cache.L1.Hash {
		t.Fatal(pinned.Who, pinned.Cache.L1)
	}
}
