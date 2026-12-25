package secretary

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

type reviewUnit struct {
	InputUnit
	anchor          roles.ContextAnchor
	proofRefs       []memory.Ref
	requested       []string
	use             contextbuilder.UseContext
	memories        []workspace.Memory
	excerpts        []memory.RecallExcerpt
	opened          []contextbuilder.Claim
	sourceSegments  int
	sourceCharLimit int
}

func (u *reviewUnit) Owner() memory.ID                                            { return "owner" }
func (u *reviewUnit) Tier(context.Context) string                                 { return "" }
func (u *reviewUnit) Studio(context.Context) (bool, error)                        { return false, nil }
func (u *reviewUnit) StartUse(context.Context) (contextbuilder.UseContext, error) { return u.use, nil }
func (u *reviewUnit) FinishUse(context.Context, workspace.Agent, *string, string, []workspace.Memory, *contextbuilder.UseContext) error {
	return nil
}
func (u *reviewUnit) Memories(_ context.Context, _ string, ids []string) ([]workspace.Memory, error) {
	u.requested = ids
	return u.memories, nil
}
func (u *reviewUnit) HistoryRequests(context.Context, string) ([]string, error) { return nil, nil }
func (u *reviewUnit) Overflow(context.Context, string, int) error               { return nil }
func (u *reviewUnit) ContextAnchor(context.Context, string, workspace.Agent, *string) (roles.ContextAnchor, error) {
	a := u.anchor
	a.Pin.FocusPin = "现场任务"
	return a, nil
}
func (u *reviewUnit) Sources(_ context.Context, _ string, _ *string, _ []memory.RecallExcerpt, _ []string, segments, characters int) ([]memory.RecallExcerpt, error) {
	u.sourceSegments = segments
	u.sourceCharLimit = characters
	return u.excerpts, nil
}
func (u *reviewUnit) Evidence(_ context.Context, _ string, _ *string, claims []contextbuilder.Claim, _ bool) ([]contextbuilder.EvidenceGroup, []string, error) {
	u.opened = claims
	w := memory.ConversationResult{ProofRefs: []memory.Ref{{ID: "proof"}}, Messages: []memory.ConversationMessage{
		{Text: strings.Repeat("邻", 900)},
		{Ref: memory.Ref{ID: "anchor", Kind: memory.SourceKind, Version: 1}, Text: strings.Repeat("证", 900), Anchor: true},
	}}
	w.ProofRefs = append(w.ProofRefs, u.proofRefs...)
	return []contextbuilder.EvidenceGroup{{Label: claims[0].Label, Window: w}}, nil, nil
}

func (u *reviewUnit) compose(t *testing.T, req workspace.DeskTurnRequest, judge EvidenceJudge) (string, Context, map[string]workspace.Memory) {
	t.Helper()
	c := Context{Judge: judge, Agent: workspace.Agent{ID: "secretary"}, Memories: map[string]workspace.Memory{},
		Aliases: map[string]workspace.Item{"THIS": {Title: "打开事项"}}, History: []workspace.SecretaryTurn{{Text: "历史问句"}},
		Tasks: []workspace.Item{{Title: "稳定任务"}}, Recent: []workspace.Item{{Title: "最近事项"}}}
	recall := func(context.Context, memory.Scope, memory.RecallRequest) (memory.RecallResult, error) {
		r := memory.RecallResult{Excerpts: u.excerpts}
		for _, m := range u.memories {
			r.Memories = append(r.Memories, claim("", m).Ref)
		}
		return r, nil
	}
	input, sent, err := Compose(t.Context(), u, req, &c, recall, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return input, c, sent
}

func reviewFixture() *reviewUnit {
	m := recalled("bill", "账单金额")
	m.Kind = "fact"
	m.Sources = []workspace.SourceRef{{SourceID: "anchor"}}
	return &reviewUnit{memories: []workspace.Memory{m}, excerpts: []memory.RecallExcerpt{
		{Ref: memory.Ref{ID: "first", Kind: memory.SourceKind, Version: 1}, Title: "促销", Text: "广告正文"},
		{Ref: memory.Ref{ID: "second", Kind: memory.SourceKind, Version: 1}, Title: "账单附件", Text: strings.Repeat("款", 600)},
	}}
}

func TestEvidenceReviewDependsOnDynamicCandidateCountAndOriginalTextLength(t *testing.T) {
	for _, tc := range []struct {
		name       string
		excerpts   int
		totalRunes int
		wantReview bool
	}{
		{"short memory and excerpt", 1, 0, false},
		{"exactly at the limit", 1, contextbuilder.JEVRunes, false},
		{"one rune over the limit", 1, contextbuilder.JEVRunes + 1, true},
		{"three short candidates", 2, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := reviewFixture()
			u.memories[0].ExpressedAt = "2026-03-01T08:00:00Z"
			u.excerpts = u.excerpts[:tc.excerpts]
			if tc.totalRunes > 0 {
				u.excerpts[0].Text = strings.Repeat("款", tc.totalRunes-utf8.RuneCountInString(u.memories[0].Text))
			}
			f := &fakeAsk{answer: `{"keep":["M1"],"open":[],"reason":"核对金额"}`}
			a := asker(f)
			input, c, sent := u.compose(t, workspace.DeskTurnRequest{Text: "核对账单"}, a.judgeEvidence)
			if tc.wantReview {
				if len(f.calls) != 1 || !strings.HasPrefix(f.calls[0], "secretary reader:jev ") || strings.Contains(input, u.excerpts[0].Text) {
					t.Fatal(f.calls, input)
				}
				return
			}
			if len(f.calls) != 0 || a.jev != nil {
				t.Fatalf("unexpected evidence review: %v", f.calls)
			}
			if !strings.Contains(input, "账单金额 / 说于 2026-03-01") || !strings.Contains(input, u.excerpts[0].Text) {
				t.Fatal("missing memory date or verbatim excerpt", input)
			}
			if sent["M1"].ID != "bill" || c.Sources["S1"].Text != u.excerpts[0].Text || !slices.Contains(c.Dependencies, u.excerpts[0].Ref) {
				t.Fatal(sent, c.Sources, c.Dependencies)
			}
		})
	}
}

func TestStableRulesDoNotTriggerEvidenceReview(t *testing.T) {
	u := reviewFixture()
	u.excerpts = u.excerpts[:1]
	rule := recalled("rule", strings.Repeat("规", contextbuilder.JEVRunes))
	u.use = contextbuilder.UseContext{Ready: true, Rules: []workspace.Memory{rule}, Supplemental: u.memories}
	f := &fakeAsk{}
	a := asker(f)
	input, _, sent := u.compose(t, workspace.DeskTurnRequest{Text: "核对账单"}, a.judgeEvidence)
	if len(f.calls) != 0 || sent["M2"].ID != "bill" || !strings.Contains(input, rule.Text) || !strings.Contains(input, u.excerpts[0].Text) {
		t.Fatal(f.calls, input)
	}
}

func TestReviewOpensOnlySelectedDynamicAliasesAndSharesTheBudget(t *testing.T) {
	u := reviewFixture()
	rule := recalled("r", "长期要求")
	u.use = contextbuilder.UseContext{Ready: true, Rules: []workspace.Memory{rule}, Handover: workspace.Handover{Body: "交接摘要"},
		DeadlineMemories: map[string]workspace.Memory{"d": recalled("d", "截止依据")}, Deadlines: []workspace.Deadline{{MemoryID: "d", Title: "截止提醒"}},
		Index: []workspace.StatusCardRef{{Name: "常驻目录"}, {Name: "候选细组"}}, ResidentIndexCount: 1,
		Supplemental: []workspace.Memory{rule, u.memories[0], recalled("noise", "索引噪声")}}
	f := &fakeAsk{answer: `{"keep":["S2","M3"],"open":["M1","S2","M3","M4"],"reason":"核对金额"}`}
	a := asker(f)
	input, c, sent := u.compose(t, workspace.DeskTurnRequest{Text: "核对账单原文"}, a.judgeEvidence)
	if len(f.calls) != 1 || !strings.HasPrefix(f.calls[0], "secretary reader:jev ") || f.instructions[0] != "jev-sieve" || f.usage.Purpose != "reader" || f.usage.Tier != "light" || f.usage.TurnID != "t1" || len(f.usage.MemoryRefs) != 4 {
		t.Fatal(f.calls, f.usage)
	}
	for _, phrase := range []string{"长期要求", "交接摘要", "截止依据", "常驻目录", "稳定任务", "历史问句", "最近事项", "打开事项", "现场任务", "候选细组"} {
		if strings.Contains(f.calls[0], phrase) || !strings.Contains(input, phrase) {
			t.Fatalf("protected content misplaced: %s", phrase)
		}
	}
	prefix := input[:c.CachePrefixBytes]
	if strings.Contains(prefix, "稳定任务") || !strings.Contains(prefix, "历史问句") || strings.Contains(prefix, "最近事项") {
		t.Fatal("misplaced workspace cache boundary", prefix)
	}
	if strings.Contains(input, "促销") || strings.Contains(input, "索引噪声") || strings.Contains(input, "邻邻") || strings.Count(input, "款") != 600 || c.Sources["S3"].Text != strings.Repeat("证", 799)+"…" {
		t.Fatal(input)
	}
	if len(u.opened) != 1 || u.opened[0].Label != "M3" || sent["M3"].ID != "bill" || c.Sources["S2"].SourceID != "second" || c.Sources["S3"].SourceID != "anchor" || !slices.Contains(c.Dependencies, memory.Ref{ID: "proof"}) {
		t.Fatal(u.opened, sent, c.Sources, c.Dependencies)
	}
	if a.jev == nil || !slices.Equal(a.jev.Dropped, []string{"S1", "M4"}) {
		t.Fatal(a.jev)
	}
}

func TestReviewKeepsPointersWithoutExpandingOnFailureOrEmptyOpen(t *testing.T) {
	for name, f := range map[string]*fakeAsk{
		"unavailable": {fail: memory.ErrUnavailable},
		"invalid":     {answer: `{"keep":["S2"],"open":["S2"]}`},
		"summary":     {answer: `{"keep":["M1","S2"],"open":[],"reason":"摘要足够"}`},
	} {
		t.Run(name, func(t *testing.T) {
			u := reviewFixture()
			a := asker(f)
			input, c, sent := u.compose(t, workspace.DeskTurnRequest{Text: "账单"}, a.judgeEvidence)
			if len(f.calls) != 1 || len(u.opened) != 0 || strings.Contains(input, "款") || strings.Contains(input, "广告正文") || !strings.Contains(input, "账单附件") || !strings.Contains(input, "账单金额") || c.Sources["S2"].SourceID != "second" || sent["M1"].ID != "bill" {
				t.Fatal(input, c.Sources, sent)
			}
			if (name == "summary") != (a.jev.Fallback == "") {
				t.Fatal(a.jev)
			}
		})
	}
}

func TestReviewSkipsSmokeAttachmentsAndMissingSources(t *testing.T) {
	for _, req := range []workspace.DeskTurnRequest{{Text: "检查", SmokeID: "smoke"}, {Text: "   "}, {Text: "无来源"}} {
		u := reviewFixture()
		if req.Text == "无来源" {
			u.excerpts = nil
			u.memories[0].Sources = nil
		}
		f := &fakeAsk{}
		a := asker(f)
		input, _, _ := u.compose(t, req, a.judgeEvidence)
		if len(f.calls) != 0 || len(u.opened) != 0 || strings.Contains(input, "款") || a.jev != nil {
			t.Fatal(input, f.calls)
		}
	}
}

func TestOfflineEvidenceFitsTheSameOriginalTextBudget(t *testing.T) {
	u := reviewFixture()
	input, _, _ := u.compose(t, workspace.DeskTurnRequest{Text: "账单"}, nil)
	if len(u.opened) != 1 || !strings.Contains(input, "广告正文") || strings.Count(input, "款") != 600 || strings.Count(input, "证") != 795 {
		t.Fatal(input)
	}
}

func TestCodexUsesBoundedExcerptsWithoutEvidencePointers(t *testing.T) {
	f := &fakeAsk{}
	a := asker(f)
	a.Tools = &teamtools.Dependencies{Store: struct{ teamtools.Store }{}}
	reg := &ai.Registry{Codex: &ai.Codex{}, Config: ai.Configuration{
		Providers: []ai.Provider{{ID: "secretary", Protocol: "codex"}},
	}}
	a.Calls = modelcall.New(reg, nil, nil, nil)
	s := session(`{"reply":"好"}`)
	conduct(s, Conducting{HasText: true, Judge: a.judgeEvidence, CanJudge: a.canUseTools})
	u := reviewFixture()
	input, _, _ := u.compose(t, workspace.DeskTurnRequest{Text: "核对账单"}, s.judge)
	if len(f.calls) != 0 || len(u.opened) != 1 || strings.Count(input, "款") != 600 || strings.Count(input, "证") != 795 {
		t.Fatal(f.calls, u.opened, input)
	}
}

func TestEvidenceReviewMarksOnlyShortenedMemoryAliases(t *testing.T) {
	u := reviewFixture()
	u.memories[0].Text = "账单\n编号 0f8fad5b-d9cb-469f-a165-70867728950e"
	long := recalled("details", strings.Repeat("商品", 50)+"合计")
	u.use = contextbuilder.UseContext{Ready: true, Supplemental: []workspace.Memory{u.memories[0], long}}
	a := asker(&fakeAsk{answer: `{"keep":["M1","M2"],"open":[],"reason":"核对明细"}`})
	input, c, sent := u.compose(t, workspace.DeskTurnRequest{Text: "核对账单"}, a.judgeEvidence)
	if len(c.Clipped) != 1 || !c.Clipped["M2"] || sent["M2"].ID != long.ID || strings.Contains(input, long.Text) {
		t.Fatal(c.Clipped, sent, input)
	}
}

func TestReaderPlanExpandsClippedMemoryOnceUnderItsAliasForSelfcheck(t *testing.T) {
	u := reviewFixture()
	long := recalled("details", strings.Repeat("商品", 50)+"合计 120 元")
	u.use = contextbuilder.UseContext{Ready: true, Supplemental: []workspace.Memory{u.memories[0], long}}
	a := asker(&fakeAsk{answer: `{"keep":["M1","M2"],"open":[],"reason":"核对明细"}`})
	input, c, sent := u.compose(t, workspace.DeskTurnRequest{Text: "核对账单"}, a.judgeEvidence)
	st := asking(c.Tier, true)
	st.Input, st.Sent, st.Clipped, st.Use = input, sent, c.Clipped, c.Use
	m := &fakeModel{text: `{"reply":"查到明细","memoryPlan":{"depth":"heavy"}}`, picked: []workspace.Memory{u.memories[0], long, long}}
	got, err := Ask(t.Context(), m, st, limits)
	if err != nil || !got.Checked || strings.Join(m.log, ",") != "prepared,generate,reader:plan,check" {
		t.Fatal(err, got, m.log)
	}
	if len(st.Sent) != 2 || st.Sent["M2"].ID != long.ID || st.Clipped["M2"] {
		t.Fatal(st.Sent, st.Clipped)
	}
	if strings.Contains(m.inputs[0], long.Text) || m.inputs[1] != input+"\n重读补充 [M2] "+long.Text+"\n" {
		t.Fatal(m.inputs)
	}
}

type slowReview struct{ release chan struct{} }

func (s slowReview) Call(_, _ context.Context, _ memory.Scope, _, _ string, _ prompts.Definition, _ string, _ prompts.Schema, _ modelcall.Usage) (ai.Result, error) {
	<-s.release
	return ai.Result{Text: `{"keep":["M1"],"open":["M1"],"reason":"late"}`}, nil
}

func TestEvidenceReviewTimeoutLeavesTheAnswerRequestAlive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := reviewFixture()
		a := asker(&fakeAsk{})
		release := make(chan struct{})
		defer close(release)
		a.Stages = slowReview{release}
		a.Request = t.Context()
		input, _, _ := u.compose(t, workspace.DeskTurnRequest{Text: "账单"}, a.judgeEvidence)
		if a.Request.Err() != nil || a.jev.Fallback != "timeout" || a.jev.DurationMS != 2500 || len(u.opened) != 0 || strings.Contains(input, "款") {
			t.Fatal(a.jev)
		}
	})
}

type capturedAnswer struct {
	modelcall.Results
	request modelcall.Request
}

func (c *capturedAnswer) Load(_ context.Context, r modelcall.Request) (*modelcall.PaidResult, error) {
	c.request = r
	return nil, errors.New("stop after capturing the gateway request")
}

func TestAnswerJournalContainsReviewLabelsOutsideModelInput(t *testing.T) {
	a := asker(&fakeAsk{answer: `{"keep":["M1"],"open":[],"reason":"保留账单"}`})
	a.Request = modelcall.WithExecution(t.Context(), modelcall.Request{OwnerID: "owner", ExecutionID: "request", RootExecutionID: "request", Function: "secretary", Policy: modelcall.InteractivePolicy{Kind: "secretary"}})
	a.Scope.OwnerID = "owner"
	capture := &capturedAnswer{}
	a.Calls = modelcall.New(nil, nil, capture, nil)
	input, c, sent := reviewFixture().compose(t, workspace.DeskTurnRequest{Text: "查账"}, a.judgeEvidence)
	_, _, _, _ = a.Generate(t.Context(), &Asking{Input: input, Sent: sent, Sources: c.Sources, Dependencies: c.Dependencies})
	var record struct {
		JEV contextbuilder.JEVTrace `json:"jev"`
	}
	if err := json.Unmarshal(capture.request.Prompt, &record); err != nil || record.JEV.Reason != "保留账单" || !slices.Equal(record.JEV.Dropped, []string{"S1", "S2"}) || len(record.JEV.Candidates) != 3 || capture.request.ModelInput != input || strings.Contains(input, "保留账单") || strings.Contains(input, "促销") {
		t.Fatal(err, record, input)
	}
}

func TestReviewDoesNotAuthorizeDroppedOrUnreviewedAliases(t *testing.T) {
	u := reviewFixture()
	for range 18 {
		u.memories = append(u.memories, recalled(string(memory.NewID()), "other"))
	}
	u.use = contextbuilder.UseContext{Ready: true, Rules: []workspace.Memory{recalled("rule", "always")}, Supplemental: u.memories}
	for _, m := range u.memories {
		u.use.Dependencies = append(u.use.Dependencies, claim("", m).Ref)
	}
	a := asker(&fakeAsk{answer: `{"keep":["S2","M3"],"open":[],"reason":"selected"}`})
	_, c, sent := u.compose(t, workspace.DeskTurnRequest{Text: "review"}, a.judgeEvidence)
	if len(sent) != 2 || sent["M1"].ID != "rule" || sent["M3"].ID != u.memories[1].ID || len(c.Sources) != 1 || c.Sources["S2"].SourceID != "second" {
		t.Fatal(sent, c.Sources)
	}
	if len(c.Use.Dependencies) != 2 || slices.Contains(c.Use.Dependencies, claim("", u.memories[0]).Ref) {
		t.Fatal(c.Use.Dependencies)
	}
	if len(c.Dependencies) != 3 || slices.Contains(c.Dependencies, u.excerpts[0].Ref) || slices.Contains(c.Dependencies, claim("", u.memories[0]).Ref) {
		t.Fatal(c.Dependencies)
	}
}

func TestEvidenceReviewUsesExpandedSourceExcerptBudgetForJEV(t *testing.T) {
	u := reviewFixture()
	a := asker(&fakeAsk{answer: `{"keep":["M1"],"open":[],"reason":"核对账单"}`})
	_, _, _ = u.compose(t, workspace.DeskTurnRequest{Text: "核对账单"}, a.judgeEvidence)
	if u.sourceSegments != jevSourceSegments || u.sourceCharLimit != jevSourceCharacters {
		t.Fatalf("expected JEV source budget (%d, %d), got (%d, %d)", jevSourceSegments, jevSourceCharacters, u.sourceSegments, u.sourceCharLimit)
	}

	uDirect := reviewFixture()
	_, _, _ = uDirect.compose(t, workspace.DeskTurnRequest{Text: "核对账单"}, nil)
	if uDirect.sourceSegments != sourceSegments || uDirect.sourceCharLimit != contextbuilder.JEVRunes {
		t.Fatalf("expected direct non-JEV source budget (%d, %d), got (%d, %d)", sourceSegments, contextbuilder.JEVRunes, uDirect.sourceSegments, uDirect.sourceCharLimit)
	}

	uSmoke := reviewFixture()
	_, _, _ = uSmoke.compose(t, workspace.DeskTurnRequest{Text: "核对账单", SmokeID: "smoke"}, a.judgeEvidence)
	if uSmoke.sourceSegments != sourceSegments || uSmoke.sourceCharLimit != sourceCharacters {
		t.Fatalf("expected skipped-review source budget (%d, %d), got (%d, %d)", sourceSegments, sourceCharacters, uSmoke.sourceSegments, uSmoke.sourceCharLimit)
	}
}

func TestEvidenceReviewPurifiesDynamicDirectoryAfterJEV(t *testing.T) {
	u := reviewFixture()
	keptMem := recalled("m-ai", "多模型架构对比结论")
	keptMem.ShortID = 1001
	keptMem.Groups = []workspace.MemoryGroup{{EntityID: "tp-ai", Name: "AI"}}
	noiseMem := recalled("m-noise", "一条毫不相干的旧娱乐记录")
	noiseMem.ShortID = 1002
	noiseMem.Groups = []workspace.MemoryGroup{{EntityID: "tp-noise", Name: "无关娱乐"}}
	u.memories = []workspace.Memory{keptMem, noiseMem}
	u.use = contextbuilder.UseContext{
		Ready:              true,
		Installed:          true,
		ResidentIndexCount: 1,
		Index: []workspace.StatusCardRef{
			{Key: "entity:ar-tech", Kind: "area", Name: "技术", Count: 80, ShortID: 12, ShortCode: "AR12"},
			{Key: "entity:tp-ai", Kind: "topic", Name: "AI", Count: 50, ShortID: 78, ShortCode: "TP78"},
			{Key: "entity:tp-noise", Kind: "topic", Name: "无关娱乐", Count: 1, ShortID: 87, ShortCode: "TP87"},
		},
		Supplemental: []workspace.Memory{keptMem, noiseMem},
	}
	f := &fakeAsk{answer: `{"keep":["M1001"],"open":[],"reason":"仅保留 AI 架构记忆"}`}
	a := asker(f)
	input, c, _ := u.compose(t, workspace.DeskTurnRequest{Text: "比较几个主流 AI 模型"}, a.judgeEvidence)
	if !strings.Contains(input, "AR12：技术") {
		t.Fatalf("missing resident area AR12 in prompt:\n%s", input)
	}
	if !strings.Contains(input, "TP78：AI（topic，50条）") {
		t.Fatalf("missing kept topic TP78 in refined L4a:\n%s", input)
	}
	if strings.Contains(input, "TP87") || strings.Contains(input, "无关娱乐") {
		t.Fatalf("JEV-dropped noise topic TP87 leaked into prompt:\n%s", input)
	}
	if len(c.Use.Index) != 2 || c.Use.Index[1].ShortCode != "TP78" {
		t.Fatalf("expected c.Use.Index to keep only AR12 + TP78, got %+v", c.Use.Index)
	}
}
