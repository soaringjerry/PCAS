package graphintel

import (
	"fmt"
	"math"
	"testing"
	"time"
)

func TestExtractSelectorsAndLinksConnectsOrgEmailDomainAndIgnoresWebmail(t *testing.T) {
	entities := []EntityRef{
		{ID: "e-kayee", Kind: "person", Name: "Ka Yee Lafee Lo"},
		{ID: "e-sm", Kind: "organization", Name: "Speechmatics"},
		{ID: "e-coyume", Kind: "project", Name: "COYUME"},
		{ID: "e-yufolo", Kind: "project", Name: "yufolo"},
		{ID: "e-alice", Kind: "person", Name: "Alice Chen"},
		{ID: "e-course", Kind: "project", Name: "INFO90002 数据库系统"},
		{ID: "e-lab", Kind: "topic", Name: "SQL 作业"},
	}
	sources := []SourceHeaderCandidate{
		{
			SourceID:        "src-1",
			Connector:       "gmail",
			Title:           "Re: Speechmatics Startup Program Credits",
			Body:            `From: Ka Yee Lafee Lo <kayee@speechmatics.com>` + "\n" + `To: Yifan Wu <yifan@coyume.com>` + "\n" + `Hi, we credited 2,000 Speechmatics credits to yifan@coyume.com for yufolo.`,
			ConversationKey: "gmail:thread-abc123",
			EntityIDs:       []string{"e-kayee", "e-sm", "e-coyume", "e-yufolo"},
		},
		{
			SourceID:        "src-2",
			Connector:       "gmail",
			Title:           "Weekend coffee",
			Body:            `From: Alice Chen <alice.chen@gmail.com>` + "\n" + `Let us catch up next week.`,
			ConversationKey: "gmail:thread-xyz",
			EntityIDs:       []string{"e-alice"},
		},
		{
			SourceID:  "src-3",
			Connector: "desk",
			Title:     "INFO90002 作业提醒",
			Body:      "INFO90002 的 SQL 作业下周五截止",
			EntityIDs: []string{"e-course", "e-lab"},
		},
	}

	sels, rels := ExtractSelectorsAndLinks(entities, sources)
	if len(sels) == 0 {
		t.Fatal("expected deterministic selectors to be extracted")
	}

	hasSelector := func(entityID, kind, val string) bool {
		for _, s := range sels {
			if s.EntityID == entityID && s.SelectorKind == kind && s.SelectorValue == val {
				return true
			}
		}
		return false
	}
	if !hasSelector("e-kayee", "email_address", "kayee@speechmatics.com") {
		t.Fatalf("expected kayee@speechmatics.com selector on Ka Yee; got %+v", sels)
	}
	if !hasSelector("e-kayee", "email_domain", "speechmatics.com") {
		t.Fatalf("expected speechmatics.com domain selector on Ka Yee; got %+v", sels)
	}
	if hasSelector("e-alice", "email_domain", "gmail.com") {
		t.Fatalf("webmail domain gmail.com must NEVER be stored as an org selector")
	}

	hasRel := func(from, to, pred string) bool {
		for _, r := range rels {
			if r.FromEntityID == from && r.ToEntityID == to && r.RelationType == pred {
				return true
			}
		}
		return false
	}
	if !hasRel("e-kayee", "e-sm", "represents") {
		t.Fatalf("expected selector link Ka Yee --represents--> Speechmatics; got %+v", rels)
	}
	if !hasRel("e-coyume", "e-sm", "uses") || !hasRel("e-yufolo", "e-sm", "uses") {
		t.Fatalf("expected selector links COYUME/yufolo --uses--> Speechmatics; got %+v", rels)
	}
	if !hasSelector("e-course", "course_code", "info90002") {
		t.Fatalf("expected course_code selector INFO90002 on e-course; got %+v", sels)
	}
}

func TestSelectBalancedEdgesGuaranteesZeroFalseOrphansForLowWeightNodes(t *testing.T) {
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	nodeKeys := map[string]bool{
		"kayee":        true,
		"speechmatics": true,
		"coyume":       true,
		"yufolo":       true,
	}
	for i := 0; i < 60; i++ {
		nodeKeys[fmt.Sprintf("hub-%02d", i)] = true
	}

	var coEdges []TopologyEdge
	// 60 dense hubs with weight 50 (would previously crowd out all weight 1-3 edges!)
	for i := 0; i < 60; i++ {
		for j := i + 1; j < min(i+8, 60); j++ {
			pmi, score := ComputePMI(50, 120, 120, 4000, 1, now, now)
			coEdges = append(coEdges, TopologyEdge{
				Source: fmt.Sprintf("hub-%02d", i),
				Target: fmt.Sprintf("hub-%02d", j),
				Weight: 50,
				PMI:    pmi,
				Score:  score,
				Kind:   "claim",
			})
		}
	}
	// Small 4-memory contact cluster with raw weight 2-3 but high specificity PMI!
	pmiSmall, scoreSmall := ComputePMI(3, 4, 5, 4000, 2, now, now)
	coEdges = append(coEdges,
		TopologyEdge{Source: "kayee", Target: "coyume", Weight: 2, PMI: pmiSmall, Score: scoreSmall, ChannelCount: 2, Kind: "claim"},
		TopologyEdge{Source: "kayee", Target: "yufolo", Weight: 1, PMI: pmiSmall, Score: scoreSmall * 0.7, ChannelCount: 1, Kind: "claim"},
		TopologyEdge{Source: "coyume", Target: "yufolo", Weight: 3, PMI: pmiSmall, Score: scoreSmall, ChannelCount: 2, Kind: "claim"},
	)
	explicitEdges := []TopologyEdge{
		{Source: "kayee", Target: "speechmatics", Weight: 3, Score: 10, Kind: "relation", RelationType: "represents", EpistemicTier: TierFact, Label: "代表机构"},
	}

	selected := SelectBalancedEdges(nodeKeys, explicitEdges, coEdges, 3, 180)
	kayeeDeg := 0
	hasExplicit := false
	for _, e := range selected {
		if e.Source == "kayee" || e.Target == "kayee" {
			kayeeDeg++
		}
		if e.Source == "kayee" && e.Target == "speechmatics" && e.RelationType == "represents" {
			hasExplicit = true
		}
	}
	if !hasExplicit {
		t.Fatal("explicit typed relation edge must always be preserved")
	}
	if kayeeDeg < 3 {
		t.Fatalf("expected Ka Yee to keep >=3 edges (zero false orphan), got %d", kayeeDeg)
	}
}

func TestCommunityDetectionBetweennessAndShortestPath(t *testing.T) {
	nodes := []TopologyNode{
		{Key: "a1", Name: "COYUME", Kind: "project", Count: 20},
		{Key: "a2", Name: "yufolo", Kind: "project", Count: 15},
		{Key: "a3", Name: "Speechmatics", Kind: "organization", Count: 12},
		{Key: "bridge", Name: "Ka Yee", Kind: "person", Count: 10},
		{Key: "b1", Name: "墨尔本大学", Kind: "organization", Count: 18},
		{Key: "b2", Name: "计算机硕士", Kind: "area", Count: 16},
		{Key: "b3", Name: "语音试点", Kind: "topic", Count: 14},
	}
	edges := []TopologyEdge{
		{Source: "a1", Target: "a2", Weight: 8, Score: 8, Kind: "relation", EpistemicTier: TierFact},
		{Source: "a2", Target: "a3", Weight: 6, Score: 6, Kind: "relation", EpistemicTier: TierFact},
		{Source: "a1", Target: "a3", Weight: 5, Score: 5, Kind: "claim"},
		{Source: "a3", Target: "bridge", Weight: 4, Score: 4, Kind: "relation", EpistemicTier: TierFact},
		{Source: "bridge", Target: "b3", Weight: 4, Score: 4, Kind: "relation", EpistemicTier: TierFact},
		{Source: "b1", Target: "b2", Weight: 9, Score: 9, Kind: "hierarchy", EpistemicTier: TierFact},
		{Source: "b2", Target: "b3", Weight: 7, Score: 7, Kind: "claim"},
		{Source: "b1", Target: "b3", Weight: 6, Score: 6, Kind: "claim"},
	}

	commByKey, _ := DetectCommunities(nodes, edges)
	if commByKey["a1"] != commByKey["a2"] || commByKey["b1"] != commByKey["b2"] {
		t.Fatalf("expected intra-cluster nodes to share community: %+v", commByKey)
	}
	if commByKey["a1"] == commByKey["b1"] {
		t.Fatalf("expected two dense clusters separated by bridge to form distinct communities: %+v", commByKey)
	}

	bc := ComputeBetweenness(nodes, edges)
	if bc["bridge"] < 0.85 {
		t.Fatalf("expected bridge node to hold peak betweenness centrality, got %+v", bc)
	}

	pathNodes, pathEdges, found := FindShortestPath(edges, "a1", "b1", 5)
	if !found || len(pathNodes) < 4 || len(pathEdges) != len(pathNodes)-1 {
		t.Fatalf("expected shortest path a1->...->b1, got found=%v nodes=%v", found, pathNodes)
	}

	nodesByKey := make(map[string]TopologyNode, len(nodes))
	for _, n := range nodes {
		nodesByKey[n.Key] = n
	}
	subKeys, subEdges := ExtractSubgraph(nodesByKey, edges, "bridge", 1, 20)
	if len(subKeys) != 3 || len(subEdges) != 2 {
		t.Fatalf("expected 1-hop subgraph around bridge to have 3 nodes and 2 edges, got %d nodes, %d edges", len(subKeys), len(subEdges))
	}
}

func TestParseWeaveOutputEnforcesGroundingAndRejectsHierarchyCycles(t *testing.T) {
	payload := WeaveClusterPayload{
		Entities: []WeaveEntityInput{
			{Alias: "E1", EntityID: "id-kayee", Kind: "person", Name: "Ka Yee Lafee Lo"},
			{Alias: "E2", EntityID: "id-sm", Kind: "organization", Name: "Speechmatics"},
			{Alias: "E3", EntityID: "id-coyume", Kind: "project", Name: "COYUME"},
			{Alias: "E4", EntityID: "id-yufolo", Kind: "project", Name: "yufolo"},
		},
		Claims: []WeaveClaimInput{
			{Alias: "C1", ClaimID: "c-1", SourceID: "s-1", Entities: []string{"E1", "E2", "E3"}, Text: "Ka Yee 确认向 yifan@coyume.com 充值 2000 Speechmatics credits，有效至 2026-12-13"},
			{Alias: "C2", ClaimID: "c-2", SourceID: "s-2", Entities: []string{"E3", "E4"}, Text: "yufolo 是 COYUME 旗下的语音项目"},
		},
	}

	raw := `{
		"relations": [
			{"from":"E1","to":"E2","relation":"represents","label":"代表 Speechmatics 联系","confidence":0.95,"evidence":["C1"]},
			{"from":"E2","to":"E3","relation":"funds_or_grants","label":"提供 2000 credits 创业额度","confidence":0.92,"validFrom":"2026-09-14","validTo":"2026-12-13","evidence":["C1"]},
			{"from":"E4","to":"E3","relation":"part_of","label":"旗下子项目","confidence":0.90,"evidence":["C2"]},
			{"from":"E3","to":"E4","relation":"part_of","label":"非法反向循环","confidence":0.90,"evidence":["C2"]},
			{"from":"E1","to":"E99","relation":"works_at","label":"幻觉实体","confidence":0.95,"evidence":["C1"]},
			{"from":"E1","to":"E3","relation":"knows","label":"缺少依据","confidence":0.95,"evidence":["C999"]}
		],
		"curations": [
			{"action":"retype","source":"E3","newType":"organization","confidence":0.9,"reason":"COYUME 实为创业公司主体"}
		]
	}`

	rels, curations, ok := ParseWeaveOutput(raw, payload)
	if !ok {
		t.Fatal("expected valid weave JSON to parse")
	}
	if len(rels) != 3 {
		t.Fatalf("expected 3 valid non-cyclic grounded relations (dropping cycle, E99, C999), got %d: %+v", len(rels), rels)
	}
	foundGrant := false
	for _, r := range rels {
		if r.FromEntityID == "id-sm" && r.ToEntityID == "id-coyume" && r.RelationType == "funds_or_grants" {
			foundGrant = true
			if r.ValidTo == nil || r.ValidTo.Format("2006-01-02") != "2026-12-13" {
				t.Fatalf("expected validTo 2026-12-13 to be preserved, got %v", r.ValidTo)
			}
		}
	}
	if !foundGrant {
		t.Fatal("expected Speechmatics --funds_or_grants--> COYUME relation")
	}
	if len(curations) != 1 || curations[0].SourceEntityID != "id-coyume" {
		t.Fatalf("expected 1 valid curation proposal, got %+v", curations)
	}
}

func TestDetectiveMinesSixInvestigativePatternsAndRespectsDismissed(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	// Build a controlled 90-day timeline where Entity A ("深夜加班") precedes Entity B ("冲动消费")
	// across 6 distinct ISO weeks with strong Fisher exact significance.
	var actA, actB []EntityActivityPoint
	for w := 0; w < 6; w++ {
		dayA := now.AddDate(0, 0, -(80 - w*12))
		dayB := dayA.Add(24 * time.Hour)
		actA = append(actA, EntityActivityPoint{
			ClaimID:   fmt.Sprintf("ca-%d", w),
			SourceID:  fmt.Sprintf("sa-%d", w),
			Connector: "desk",
			Nature:    "fact",
			Text:      fmt.Sprintf("周%d 深夜加班写代码到凌晨两点", w+1),
			At:        dayA,
		})
		actB = append(actB, EntityActivityPoint{
			ClaimID:   fmt.Sprintf("cb-%d", w),
			SourceID:  fmt.Sprintf("sb-%d", w),
			Connector: "gmail",
			Nature:    "fact",
			Text:      fmt.Sprintf("第%d次深夜加班次日下了外卖和网购冲动消费单", w+1),
			At:        dayB,
		})
	}
	// Add one counterexample (A occurred without B following).
	actA = append(actA, EntityActivityPoint{
		ClaimID:   "ca-counter",
		SourceID:  "sa-counter",
		Connector: "desk",
		Nature:    "fact",
		Text:      "这次熬夜加班后直接睡了没有消费",
		At:        now.AddDate(0, 0, -5),
	})

	// Say-do gap entity: 5 intention/plan claims over 45 days, 0 completed tasks.
	var actSayDo []EntityActivityPoint
	for i := 0; i < 5; i++ {
		actSayDo = append(actSayDo, EntityActivityPoint{
			ClaimID:   fmt.Sprintf("csd-%d", i),
			SourceID:  fmt.Sprintf("ssd-%d", i),
			Connector: "desk",
			Nature:    "intention",
			Text:      fmt.Sprintf("第%d次说打算本周开始系统学 Rust 并重写小工具", i+1),
			At:        now.AddDate(0, 0, -(45 - i*8)),
		})
	}

	// Silence cliff entity: high activity 60-90 days ago, silent for 45 days.
	var actSilence []EntityActivityPoint
	for i := 0; i < 4; i++ {
		actSilence = append(actSilence, EntityActivityPoint{
			ClaimID:   fmt.Sprintf("csil-%d", i),
			SourceID:  fmt.Sprintf("ssil-%d", i),
			Connector: "gmail",
			Nature:    "fact",
			Text:      fmt.Sprintf("与 Ka Yee 沟通 Speechmatics credits 进度 #%d", i+1),
			At:        now.AddDate(0, 0, -(75 - i*5)),
		})
	}

	ds := DetectiveDataset{
		Now: now,
		Nodes: []TopologyNode{
			{Key: "entity:e-overtime", EntityID: "e-overtime", Kind: "topic", Name: "深夜加班", Count: 7},
			{Key: "entity:e-spend", EntityID: "e-spend", Kind: "topic", Name: "冲动消费", Count: 6},
			{Key: "entity:e-rust", EntityID: "e-rust", Kind: "project", Name: "学习 Rust", Count: 5},
			{Key: "entity:e-kayee", EntityID: "e-kayee", Kind: "person", Name: "Ka Yee Lafee Lo", Count: 4},
			{Key: "entity:e-voice", EntityID: "e-voice", Kind: "project", Name: "实时语音助手", Count: 5},
		},
		Edges: []TopologyEdge{},
		ActivityByEntity: map[string][]EntityActivityPoint{
			"e-overtime": actA,
			"e-spend":    actB,
			"e-rust":     actSayDo,
			"e-kayee":    actSilence,
			"e-voice": {
				{ClaimID: "cv-1", SourceID: "sv-1", Connector: "desk", Nature: "fact", Text: "实时语音助手需要低延迟转录模型", At: now.AddDate(0, 0, -3)},
			},
		},
		Deadlines: []DeadlineHint{
			{
				ClaimID:   "cd-1",
				SourceID:  "sd-1",
				EntityIDs: []string{"e-kayee"},
				Title:     "Speechmatics 2,000 credits 到期",
				At:        now.AddDate(0, 0, 2),
			},
		},
		Centroids: []EntityCentroid{
			{EntityID: "e-kayee", ClaimCount: 4, Vector: []float64{0.92, 0.39, 0.0}},
			{EntityID: "e-voice", ClaimCount: 5, Vector: []float64{0.91, 0.41, 0.0}},
		},
		ConflictPairs: []ConflictPairInput{
			{
				ClaimAID:   "cc-1",
				SourceAID:  "sc-1",
				TextA:      "决定本季度停止一切新副业，专注主项目",
				DateA:      "2026-11-01",
				ClaimBID:   "cc-2",
				SourceBID:  "sc-2",
				TextB:      "决定下周启动一个新的播客剪辑副业",
				DateB:      "2026-12-08",
				EntityID:   "e-rust",
				Similarity: 0.86,
			},
		},
		DismissedKeys: map[string]bool{},
	}

	candidates := MineCandidates(ds)
	kinds := map[string]int{}
	for _, c := range candidates {
		kinds[c.Kind]++
	}
	for _, want := range []string{InsightSayDoGap, InsightSilenceCliff, InsightSemanticBridge, InsightTemporalResonance, InsightConflict} {
		if kinds[want] == 0 {
			t.Errorf("expected candidate of kind %s to be mined; got counts=%+v", want, kinds)
		}
	}

	// Verify dismissed dedupe keys are permanently suppressed.
	dismissed := map[string]bool{}
	for _, c := range candidates {
		dismissed[c.DedupeKey] = true
	}
	ds.DismissedKeys = dismissed
	if after := MineCandidates(ds); len(after) != 0 {
		t.Fatalf("expected all dismissed candidates to be suppressed, got %d", len(after))
	}

	// Verify FisherExactOneTailed gives low p-value for strong contingency table.
	p := FisherExactOneTailed(6, 1, 0, 80)
	if math.IsNaN(p) || p >= 0.001 {
		t.Fatalf("expected Fisher exact p < 0.001 for (6,1,0,80), got %v", p)
	}

	// Verify ParseDetectiveOutput rejects hallucinated candidate aliases and preserves grounded ones.
	raw := fmt.Sprintf(`{
		"insights": [
			{
				"candidate": "%s",
				"title": "验证通过的真实规律",
				"summary": "有多次跨周记录支撑的明确模式。",
				"actionHint": "建议设定 20 分钟启动任务或果断移入冻结区。",
				"linkEntities": true,
				"edgeLabel": "跨周伴随模式",
				"confidence": 0.88
			},
			{
				"candidate": "K999",
				"title": "幻觉捏造",
				"summary": "不存在的候选。",
				"confidence": 0.99
			}
		]
	}`, candidates[0].Alias)

	verified, ok := ParseDetectiveOutput(raw, candidates)
	if !ok || len(verified) != 1 {
		t.Fatalf("expected exactly 1 grounded detective insight, got ok=%v len=%d", ok, len(verified))
	}
}
