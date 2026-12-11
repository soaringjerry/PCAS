package graphintel_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/interpretation/extraction"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

// TestRealModelGraphPromptsSanity runs one compact synthetic sanity call per changed
// prompt (graph-weave, graph-detective, structured-extraction) against the configured
// model pool when PCAS_REAL_MODEL_CHECK=1 is explicitly set. It never touches any
// database or production user records.
func TestRealModelGraphPromptsSanity(t *testing.T) {
	if os.Getenv("PCAS_REAL_MODEL_CHECK") != "1" {
		t.Skip("set PCAS_REAL_MODEL_CHECK=1 to run live model sanity verification")
	}
	modelsFile := os.Getenv("PCAS_MODELS_FILE")
	if modelsFile == "" {
		modelsFile = "../../../config/models.json"
	}
	reg, err := ai.Load(modelsFile, nil, nil)
	if err != nil {
		t.Fatalf("ai.Load: %v", err)
	}
	dec := reg.SelectProvider(ai.SelectionRequest{Role: "background"})
	if dec.ProviderID == "" {
		t.Fatalf("no available background text provider in settings: %s", dec.Reason)
	}
	t.Logf("Selected provider=%s model=%s tier=%s reason=%s", dec.ProviderID, dec.Model, dec.Tier, dec.Reason)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	// 1. Real-model sanity check for graph-weave prompt + ParseWeaveOutput
	weavePayload := graphintel.WeaveClusterPayload{
		Entities: []graphintel.WeaveEntityInput{
			{Alias: "E1", EntityID: "id-alice", Kind: "person", Name: "Alice Tan", Selectors: []string{"email_domain:voicelab.example"}},
			{Alias: "E2", EntityID: "id-voicelab", Kind: "organization", Name: "VoiceLab", Selectors: []string{"email_domain:voicelab.example"}},
			{Alias: "E3", EntityID: "id-acme", Kind: "project", Name: "Acme Studio"},
			{Alias: "E4", EntityID: "id-echo", Kind: "project", Name: "EchoApp"},
		},
		Sources: []graphintel.WeaveSourceMeta{
			{Alias: "S1", Title: "VoiceLab Startup Credits", Connector: "gmail"},
			{Alias: "S2", Title: "EchoApp 技术栈", Connector: "desk"},
		},
		Claims: []graphintel.WeaveClaimInput{
			{
				Alias:       "C1",
				ClaimID:     "c-1",
				SourceID:    "s-1",
				Entities:    []string{"E1", "E2", "E3"},
				Date:        "2026-09-14",
				SourceAlias: "S1",
				Text:        "Alice Tan 代表 VoiceLab 确认已向 Acme Studio 发放 2,000 credits 创业额度，有效期至 2026-12-13。",
			},
			{
				Alias:       "C2",
				ClaimID:     "c-2",
				SourceID:    "s-2",
				Entities:    []string{"E3", "E4", "E2"},
				Date:        "2026-11-20",
				SourceAlias: "S2",
				Text:        "EchoApp 是 Acme Studio 旗下的实时语音应用，后端使用 VoiceLab 的流式识别接口。",
			},
		},
	}
	weaveJSON, _ := json.Marshal(weavePayload)
	resWeave, err := reg.Generate(ctx, dec.ProviderID, prompts.Must("graph-weave").Text(), string(weaveJSON))
	if err != nil {
		t.Fatalf("graph-weave real model call failed: %v", err)
	}
	rels, curations, ok := graphintel.ParseWeaveOutput(resWeave.Text, weavePayload)
	if !ok || len(rels) < 2 {
		t.Fatalf("ParseWeaveOutput failed or too few relations: ok=%v len=%d raw=%s", ok, len(rels), resWeave.Text)
	}
	t.Logf("graph-weave OK: %d relations, %d curations (tokens in=%d out=%d)", len(rels), len(curations), resWeave.InputTokens, resWeave.OutputTokens)
	for _, r := range rels {
		t.Logf("  woven: %s --%s(%s)--> %s (validTo=%v conf=%.2f)", r.FromEntityID, r.RelationType, r.Label, r.ToEntityID, r.ValidTo, r.Confidence)
	}

	// 2. Real-model sanity check for graph-detective prompt + ParseDetectiveOutput
	candidates := []graphintel.DetectiveCandidate{
		{
			Alias:               "K1",
			Kind:                graphintel.InsightSayDoGap,
			DedupeKey:           "say_do_gap:id-rust",
			EntityID:            "id-rust",
			EntityName:          "学习 Rust",
			EntityKind:          "project",
			Headline:            "反复计划学习 Rust 却零落地",
			SampleCount:         5,
			CounterexampleCount: 0,
			WindowDays:          45,
			Score:               8.5,
			Metrics:             map[string]any{"mention_count": 5, "done_count": 0, "span_days": 45},
			Evidence: []graphintel.InsightSource{
				{ClaimID: "c-r1", SourceID: "s-r1", At: "2026-10-25", Connector: "desk", Excerpt: "这周一定要开始系统学 Rust"},
				{ClaimID: "c-r2", SourceID: "s-r2", At: "2026-11-12", Connector: "desk", Excerpt: "打算周末把 Rust 官方书前三章看完"},
				{ClaimID: "c-r3", SourceID: "s-r3", At: "2026-12-06", Connector: "desk", Excerpt: "继续计划下周启动 Rust 小工具练习"},
			},
		},
		{
			Alias:               "K2",
			Kind:                graphintel.InsightSilenceCliff,
			DedupeKey:           "silence_cliff:id-alice",
			EntityID:            "id-alice",
			EntityName:          "Alice Tan",
			EntityKind:          "person",
			SecondaryEntityID:   "id-voicelab",
			SecondaryEntityName: "VoiceLab",
			SecondaryEntityKind: "organization",
			Headline:            "VoiceLab 2,000 credits 将于 2026-12-13 到期且近期使用量下降",
			SampleCount:         3,
			CounterexampleCount: 0,
			WindowDays:          90,
			Score:               9.1,
			Metrics:             map[string]any{"days_until_expiry": 2},
			Evidence: []graphintel.InsightSource{
				{ClaimID: "c-1", SourceID: "s-1", At: "2026-09-14", Connector: "gmail", Excerpt: "Alice Tan 发放 2,000 credits，有效至 2026-12-13"},
				{ClaimID: "c-3", SourceID: "s-3", At: "2026-12-10", Connector: "gmail", Excerpt: "Alice 询问近期 VoiceLab 用量下降原因"},
			},
		},
	}
	detPayload, _ := json.Marshal(map[string]any{"candidates": candidates})
	resDet, err := reg.Generate(ctx, dec.ProviderID, prompts.Must("graph-detective").Text(), string(detPayload))
	if err != nil {
		t.Fatalf("graph-detective real model call failed: %v", err)
	}
	verified, ok := graphintel.ParseDetectiveOutput(resDet.Text, candidates)
	if !ok || len(verified) < 1 {
		t.Fatalf("ParseDetectiveOutput failed: ok=%v len=%d raw=%s", ok, len(verified), resDet.Text)
	}
	t.Logf("graph-detective OK: %d verified insights (tokens in=%d out=%d)", len(verified), resDet.InputTokens, resDet.OutputTokens)
	for _, v := range verified {
		t.Logf("  insight [%s]: %s (conf=%.2f link=%v)", v.Candidate.Kind, v.Title, v.Confidence, v.LinkEntities)
	}

	// 3. Real-model sanity check for structured-extraction optional relations output
	srcText := "今天收到 Alice Tan 发来的邮件：她代表 VoiceLab 确认已向 Acme Studio 发放 2,000 credits，有效期至 2026-12-13；另外 EchoApp 是 Acme Studio 的子项目，后端正在使用 VoiceLab。"
	extInput, _ := json.Marshal(map[string]any{
		"source":       srcText,
		"connector":    "desk",
		"expressed_at": "2026-12-10T10:00:00+08:00",
		"timezone":     "Asia/Shanghai",
		"ideas":        []any{},
	})
	resExt, err := reg.Generate(ctx, dec.ProviderID, prompts.Must("structured-extraction").Text(), string(extInput))
	if err != nil {
		t.Fatalf("structured-extraction real model call failed: %v", err)
	}
	extOut, ok := extraction.ParseOutput(resExt.Text)
	if !ok {
		t.Fatalf("extraction.ParseOutput failed: raw=%s", resExt.Text)
	}
	normRels := extraction.NormalizeRelations(extOut.Relations, srcText)
	t.Logf("structured-extraction OK: %d items, %d raw relations -> %d grounded relations (tokens in=%d out=%d)",
		len(extOut.Items), len(extOut.Relations), len(normRels), resExt.InputTokens, resExt.OutputTokens)
	if len(extOut.Items) == 0 {
		t.Fatalf("expected >=1 extracted items, got 0")
	}
	if len(normRels) == 0 {
		t.Fatalf("expected >=1 grounded extracted relations, got 0 (raw=%+v)", extOut.Relations)
	}
}
