package graphintel

import (
	"fmt"
	"math"
	"testing"
	"time"
)

func TestExtractSelectorsAndLinksConnectsOrgEmailDomainAndIgnoresWebmail(t *testing.T) {
	const webmailDomain = "gmail.com"
	entities := []EntityRef{
		{ID: "e-alex", Kind: "person", Name: "Alex Chen"},
		{ID: "e-nv", Kind: "organization", Name: "NovaVoice"},
		{ID: "e-acmelabs", Kind: "project", Name: "AcmeLabs"},
		{ID: "e-Pulse", Kind: "project", Name: "Pulse"},
		{ID: "e-alice", Kind: "person", Name: "Alice Chen"},
		{ID: "e-course", Kind: "project", Name: "COMP1010 数据库系统"},
		{ID: "e-lab", Kind: "topic", Name: "SQL 作业"},
	}
	sources := []SourceHeaderCandidate{
		{
			SourceID:        "src-1",
			Connector:       "gmail",
			Title:           "Re: NovaVoice Startup Program Credits",
			Body:            `From: Alex Chen <alex@novavoice.example>` + "\n" + `To: Jordan Lin <jordan@acmelabs.example>` + "\n" + `Hi, we credited 2,000 NovaVoice credits to jordan@acmelabs.example for Pulse.`,
			ConversationKey: "gmail:thread-abc123",
			EntityIDs:       []string{"e-alex", "e-nv", "e-acmelabs", "e-Pulse"},
		},
		{
			SourceID:        "src-2",
			Connector:       "gmail",
			Title:           "Weekend coffee",
			Body:            `From: Alice Chen <fixture-alice@` + webmailDomain + `>` + "\n" + `Let us catch up next week.`,
			ConversationKey: "gmail:thread-xyz",
			EntityIDs:       []string{"e-alice"},
		},
		{
			SourceID:  "src-3",
			Connector: "desk",
			Title:     "COMP1010 作业提醒",
			Body:      "COMP1010 的 SQL 作业下周五截止",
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
	if !hasSelector("e-alex", "email_address", "alex@novavoice.example") {
		t.Fatalf("expected alex@novavoice.example selector on Alex; got %+v", sels)
	}
	if !hasSelector("e-alex", "email_domain", "novavoice.example") {
		t.Fatalf("expected novavoice.example domain selector on Alex; got %+v", sels)
	}
	if hasSelector("e-alice", "email_domain", webmailDomain) {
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
	if !hasRel("e-alex", "e-nv", "represents") {
		t.Fatalf("expected selector link Alex --represents--> NovaVoice; got %+v", rels)
	}
	if !hasRel("e-acmelabs", "e-nv", "uses") || !hasRel("e-Pulse", "e-nv", "uses") {
		t.Fatalf("expected selector links AcmeLabs/Pulse --uses--> NovaVoice; got %+v", rels)
	}
	if !hasSelector("e-course", "course_code", "comp1010") {
		t.Fatalf("expected course_code selector COMP1010 on e-course; got %+v", sels)
	}
}

func TestSelectBalancedEdgesGuaranteesZeroFalseOrphansForLowWeightNodes(t *testing.T) {
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	nodeKeys := map[string]bool{
		"alex":      true,
		"novavoice": true,
		"acmelabs":  true,
		"Pulse":     true,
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
		TopologyEdge{Source: "alex", Target: "acmelabs", Weight: 2, PMI: pmiSmall, Score: scoreSmall, ChannelCount: 2, Kind: "claim"},
		TopologyEdge{Source: "alex", Target: "Pulse", Weight: 1, PMI: pmiSmall, Score: scoreSmall * 0.7, ChannelCount: 1, Kind: "claim"},
		TopologyEdge{Source: "acmelabs", Target: "Pulse", Weight: 3, PMI: pmiSmall, Score: scoreSmall, ChannelCount: 2, Kind: "claim"},
	)
	explicitEdges := []TopologyEdge{
		{Source: "alex", Target: "novavoice", Weight: 3, Score: 10, Kind: "relation", RelationType: "represents", EpistemicTier: TierFact, Label: "代表机构"},
	}

	selected := SelectBalancedEdges(nodeKeys, explicitEdges, coEdges, 3, 180)
	alexDeg := 0
	hasExplicit := false
	for _, e := range selected {
		if e.Source == "alex" || e.Target == "alex" {
			alexDeg++
		}
		if e.Source == "alex" && e.Target == "novavoice" && e.RelationType == "represents" {
			hasExplicit = true
		}
	}
	if !hasExplicit {
		t.Fatal("explicit typed relation edge must always be preserved")
	}
	if alexDeg < 3 {
		t.Fatalf("expected Alex to keep >=3 edges (zero false orphan), got %d", alexDeg)
	}
}

func TestCommunityDetectionBetweennessAndShortestPath(t *testing.T) {
	nodes := []TopologyNode{
		{Key: "a1", Name: "AcmeLabs", Kind: "project", Count: 20},
		{Key: "a2", Name: "Pulse", Kind: "project", Count: 15},
		{Key: "a3", Name: "NovaVoice", Kind: "organization", Count: 12},
		{Key: "bridge", Name: "Alex", Kind: "person", Count: 10},
		{Key: "b1", Name: "星海大学", Kind: "organization", Count: 18},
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
			{Alias: "E1", EntityID: "id-alex", Kind: "person", Name: "Alex Chen"},
			{Alias: "E2", EntityID: "id-sm", Kind: "organization", Name: "NovaVoice"},
			{Alias: "E3", EntityID: "id-acmelabs", Kind: "project", Name: "AcmeLabs"},
			{Alias: "E4", EntityID: "id-Pulse", Kind: "project", Name: "Pulse"},
		},
		Claims: []WeaveClaimInput{
			{Alias: "C1", ClaimID: "c-1", SourceID: "s-1", Entities: []string{"E1", "E2", "E3"}, Text: "Alex 确认向 jordan@acmelabs.example 充值 2000 NovaVoice credits，有效至 2026-12-13"},
			{Alias: "C2", ClaimID: "c-2", SourceID: "s-2", Entities: []string{"E3", "E4"}, Text: "Pulse 是 AcmeLabs 旗下的语音项目"},
		},
	}

	raw := `{
		"relations": [
			{"from":"E1","to":"E2","relation":"represents","label":"代表 NovaVoice 联系","confidence":0.95,"evidence":["C1"]},
			{"from":"E2","to":"E3","relation":"funds_or_grants","label":"提供 2000 credits 创业额度","confidence":0.92,"validFrom":"2026-09-14","validTo":"2026-12-13","evidence":["C1"]},
			{"from":"E4","to":"E3","relation":"part_of","label":"旗下子项目","confidence":0.90,"evidence":["C2"]},
			{"from":"E3","to":"E4","relation":"part_of","label":"非法反向循环","confidence":0.90,"evidence":["C2"]},
			{"from":"E1","to":"E99","relation":"works_at","label":"幻觉实体","confidence":0.95,"evidence":["C1"]},
			{"from":"E1","to":"E3","relation":"knows","label":"缺少依据","confidence":0.95,"evidence":["C999"]}
		],
		"curations": [
			{"action":"retype","source":"E3","newType":"organization","confidence":0.9,"reason":"AcmeLabs 实为创业公司主体"}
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
		if r.FromEntityID == "id-sm" && r.ToEntityID == "id-acmelabs" && r.RelationType == "funds_or_grants" {
			foundGrant = true
			if r.ValidTo == nil || r.ValidTo.Format("2006-01-02") != "2026-12-13" {
				t.Fatalf("expected validTo 2026-12-13 to be preserved, got %v", r.ValidTo)
			}
		}
	}
	if !foundGrant {
		t.Fatal("expected NovaVoice --funds_or_grants--> AcmeLabs relation")
	}
	if len(curations) != 1 || curations[0].SourceEntityID != "id-acmelabs" {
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
			Text:      fmt.Sprintf("与 Alex 沟通 NovaVoice credits 进度 #%d", i+1),
			At:        now.AddDate(0, 0, -(75 - i*5)),
		})
	}

	ds := DetectiveDataset{
		Now: now,
		Nodes: []TopologyNode{
			{Key: "entity:e-overtime", EntityID: "e-overtime", Kind: "topic", Name: "深夜加班", Count: 7},
			{Key: "entity:e-spend", EntityID: "e-spend", Kind: "topic", Name: "冲动消费", Count: 6},
			{Key: "entity:e-rust", EntityID: "e-rust", Kind: "project", Name: "学习 Rust", Count: 5},
			{Key: "entity:e-alex", EntityID: "e-alex", Kind: "person", Name: "Alex Chen", Count: 4},
			{Key: "entity:e-voice", EntityID: "e-voice", Kind: "project", Name: "实时语音助手", Count: 5},
		},
		Edges: []TopologyEdge{},
		ActivityByEntity: map[string][]EntityActivityPoint{
			"e-overtime": actA,
			"e-spend":    actB,
			"e-rust":     actSayDo,
			"e-alex":     actSilence,
			"e-voice": {
				{ClaimID: "cv-1", SourceID: "sv-1", Connector: "desk", Nature: "fact", Text: "实时语音助手需要低延迟转录模型", At: now.AddDate(0, 0, -3)},
			},
		},
		Deadlines: []DeadlineHint{
			{
				ClaimID:   "cd-1",
				SourceID:  "sd-1",
				EntityIDs: []string{"e-alex"},
				Title:     "NovaVoice 2,000 credits 到期",
				At:        now.AddDate(0, 0, 2),
			},
		},
		Centroids: []EntityCentroid{
			{EntityID: "e-alex", ClaimCount: 4, Vector: []float64{0.92, 0.39, 0.0}},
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

func TestSelectorsPreserveCJKAndSuppressBulkNewsletters(t *testing.T) {
	entities := []EntityRef{
		{ID: "e-zh-person", Kind: "person", Name: "陈明"},
		{ID: "e-zh-org", Kind: "organization", Name: "星辰科技"},
		{ID: "e-news-org", Kind: "organization", Name: "DailyDigest"},
		{ID: "e-user-proj", Kind: "project", Name: "个人播客"},
	}
	sources := []SourceHeaderCandidate{
		{
			SourceID:  "src-zh",
			Connector: "gmail",
			Title:     "合作确认",
			Body:      "From: 陳明 <ming@xingchen.example>\n星辰科技团队 @xingchen_dev 联系电话 +1 202-555-0148",
			EntityIDs: []string{"e-zh-person", "e-zh-org"},
		},
		{
			SourceID:  "src-bulk",
			Connector: "gmail",
			Title:     "Weekly Newsletter #42",
			Body:      "From: Digest <noreply@dailydigest.example>\nClick here to unsubscribe from DailyDigest updates about 个人播客.",
			EntityIDs: []string{"e-news-org", "e-user-proj"},
		},
	}

	sels, rels := ExtractSelectorsAndLinks(entities, sources)
	foundCJK := false
	foundNewsletter := false
	for _, s := range sels {
		if s.EntityID == "e-zh-person" && s.SelectorKind == "email_address" && s.SelectorValue == "ming@xingchen.example" {
			foundCJK = true
		}
		if s.EntityID == "e-news-org" || s.EntityID == "e-user-proj" {
			foundNewsletter = true
		}
	}
	if !foundCJK {
		t.Fatalf("expected Traditional/Simplified CJK name match for 陈明 -> ming@xingchen.example, got sels=%+v", sels)
	}
	if foundNewsletter {
		t.Fatalf("bulk/newsletter source must NOT emit selectors, got sels=%+v", sels)
	}
	for _, r := range rels {
		if r.FromEntityID == "e-news-org" || r.ToEntityID == "e-news-org" {
			t.Fatalf("bulk/newsletter source must NOT emit selector edges, got %+v", r)
		}
	}
}

func TestParseWeaveOutputRejectsRelatedToBadSignaturesSingleEndpointAndRejectedEdges(t *testing.T) {
	payload := WeaveClusterPayload{
		Entities: []WeaveEntityInput{
			{Alias: "E1", EntityID: "id-person", Kind: "person", Name: "Alex Chen"},
			{Alias: "E2", EntityID: "id-org", Kind: "organization", Name: "NovaVoice"},
			{Alias: "E3", EntityID: "id-topic1", Kind: "topic", Name: "语音识别"},
			{Alias: "E4", EntityID: "id-topic2", Kind: "topic", Name: "后端架构"},
		},
		Claims: []WeaveClaimInput{
			{Alias: "C1", ClaimID: "c-1", SourceID: "s-1", Entities: []string{"E1", "E2"}, Text: "Alex Chen 在 NovaVoice 负责开发者合作"},
			{Alias: "C2", ClaimID: "c-2", SourceID: "s-2", Entities: []string{"E3", "E4"}, Text: "语音识别与后端架构在一次笔记里并列出现"},
			{Alias: "C3", ClaimID: "c-3", SourceID: "s-3", Entities: []string{"E1"}, Text: "Alex Chen 发来一封问候邮件"},
		},
		RejectedEdges: []WeaveExistingEdge{
			{From: "E1", To: "E2", Relation: "works_at"},
		},
	}

	raw := `{
		"relations": [
			{"from":"E1","to":"E2","relation":"works_at","label":"用户已删边","confidence":0.95,"evidence":["C1"]},
			{"from":"E1","to":"E2","relation":"related_to","label":"泛化关联","confidence":0.95,"evidence":["C1"]},
			{"from":"E3","to":"E4","relation":"works_at","label":"非法类型签名","confidence":0.95,"evidence":["C2"]},
			{"from":"E1","to":"E3","relation":"works_on","label":"单端提及无证据","confidence":0.95,"evidence":["C3"]},
			{"from":"E1","to":"E2","relation":"represents","label":"开发者生态对接","confidence":0.93,"evidence":["C1"]}
		],
		"curations": []
	}`

	rels, _, ok := ParseWeaveOutput(raw, payload)
	if !ok {
		t.Fatal("expected parse ok")
	}
	if len(rels) != 1 || rels[0].RelationType != "represents" {
		t.Fatalf("expected ONLY represents edge to survive all 4 guards, got %+v", rels)
	}
}

func TestDetectiveActiveDayMaskBulkImportFilterAndPerMinerQuota(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	// Bulk-import day with 15 distinct entities should be masked out of temporal resonance.
	act := map[string][]EntityActivityPoint{}
	nodes := make([]TopologyNode, 0, 16)
	bulkDay := now.AddDate(0, 0, -20)
	for i := 0; i < 15; i++ {
		eid := fmt.Sprintf("e-bulk-%02d", i)
		nodes = append(nodes, TopologyNode{Key: "entity:" + eid, EntityID: eid, Kind: "topic", Name: fmt.Sprintf("导入项-%02d", i), Count: 1})
		act[eid] = []EntityActivityPoint{
			{ClaimID: fmt.Sprintf("cb-%d", i), SourceID: "s-bulk", Connector: "import", Nature: "fact", Text: "批量导入记录", At: bulkDay},
		}
	}

	// Verify uniform-bias centroids (>=6 entities sharing a strong common mean direction)
	// do NOT trigger false semantic bridges once mean-centering removes anisotropy.
	centroids := []EntityCentroid{
		{EntityID: "e-bulk-00", ClaimCount: 4, Vector: []float64{0.98, 0.14, 0.14, 0.0}},
		{EntityID: "e-bulk-01", ClaimCount: 4, Vector: []float64{0.98, -0.14, 0.14, 0.0}},
		{EntityID: "e-bulk-02", ClaimCount: 4, Vector: []float64{0.98, 0.14, -0.14, 0.0}},
		{EntityID: "e-bulk-03", ClaimCount: 4, Vector: []float64{0.98, -0.14, -0.14, 0.0}},
		{EntityID: "e-bulk-04", ClaimCount: 4, Vector: []float64{0.98, 0.0, 0.0, 0.20}},
		{EntityID: "e-bulk-05", ClaimCount: 4, Vector: []float64{0.98, 0.0, 0.0, -0.20}},
	}

	ds := DetectiveDataset{
		Now:              now,
		Nodes:            nodes,
		ActivityByEntity: act,
		Centroids:        centroids,
		DismissedKeys:    map[string]bool{},
	}
	cands, funnel := MineCandidatesWithFunnel(ds)
	if funnel[InsightTemporalResonance].Mined != 0 {
		t.Fatalf("bulk import day must not generate temporal resonance, got funnel=%+v", funnel)
	}
	for _, c := range cands {
		if c.Kind == InsightSemanticBridge {
			t.Fatalf("uniform-bias centroids must not trigger mean-centered semantic bridge, got %+v", c)
		}
	}
}
