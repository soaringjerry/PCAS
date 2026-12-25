package secretary

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestParseOutputAndConstrainCheckPreserveBubbles(t *testing.T) {
	raw := `{"reply":"","bubbles":["刚帮你查到啦！","订单已由 DHL 发出，预计明天送达。"," ","第三条","第四条","第五条被截断"],"used":["M1"],"links":[],"show":[],"remember":false,"missingKeyInfo":false,"actions":[],"ask":null}`
	out, err := ParseOutput(raw)
	if err != nil {
		t.Fatalf("ParseOutput failed: %v", err)
	}
	if len(out.Bubbles) != 4 {
		t.Fatalf("expected 4 trimmed bubbles (max cap 4), got %+v", out.Bubbles)
	}
	if !strings.Contains(out.Reply, "刚帮你查到啦！") || !strings.Contains(out.Reply, "DHL") {
		t.Fatalf("expected blank reply auto-filled from bubbles, got %q", out.Reply)
	}
	// When a model supplies both a divergent reply and >=2 bubbles, canonicalize
	// Reply to the joined bubbles so stored history matches what channels send.
	divergent, err := ParseOutput(`{"reply":"旧版合稿措辞","bubbles":["第一条气泡","第二条气泡"],"used":[],"links":[],"show":[],"remember":false,"missingKeyInfo":false,"actions":[],"ask":null}`)
	if err != nil {
		t.Fatalf("ParseOutput divergent failed: %v", err)
	}
	if divergent.Reply != "第一条气泡\n\n第二条气泡" {
		t.Fatalf("expected Reply canonicalized to joined bubbles, got %q", divergent.Reply)
	}
	// Selfcheck preserving reply keeps bubbles intact.
	kept := ConstrainCheck(out, Output{Reply: out.Reply, Used: []string{"M1"}})
	if len(kept.Bubbles) != 4 {
		t.Fatalf("expected ConstrainCheck to preserve bubbles when reply unchanged, got %+v", kept.Bubbles)
	}
	// Selfcheck rewriting reply drops stale bubbles so user doesn't see contradictory text.
	rewritten := ConstrainCheck(out, Output{Reply: "修正后的回复", Used: []string{"M1"}})
	if len(rewritten.Bubbles) != 0 {
		t.Fatalf("expected ConstrainCheck to clear stale bubbles when reply changed, got %+v", rewritten.Bubbles)
	}
}

type fakeToolLoopModel struct {
	readerCalled bool
	checkTimeout time.Duration
	answerJSON   string
}

func (f *fakeToolLoopModel) HeavyRead(context.Context, time.Time, string, *Asking, string) ([]workspace.Memory, []memory.Ref, []string) {
	f.readerCalled = true
	return nil, nil, nil
}
func (*fakeToolLoopModel) Prepared()                             {}
func (*fakeToolLoopModel) Reading(time.Duration)                 {}
func (*fakeToolLoopModel) SetTier(context.Context, string) error { return nil }
func (f *fakeToolLoopModel) Generate(_ context.Context, st *Asking) (string, string, error, error) {
	st.ToolTraces = append(st.ToolTraces, ai.ToolTrace{
		Round:      1,
		Role:       "archivist",
		Tool:       "archivist_read_evidence",
		Summary:    "翻看 1 份原文",
		Count:      1,
		DurationMS: 60,
	})
	st.ToolFindings = "[司卷·archivist_read_evidence] 翻看 1 份原文\n订单包含硅胶配件"
	return f.answerJSON, "model", nil, nil
}
func (f *fakeToolLoopModel) Check(_ context.Context, timeout time.Duration, _ *Asking, before Output) (Output, error) {
	f.checkTimeout = timeout
	return before, nil
}

func TestToolFindingsNeedNoExtraReadingOrSelfcheck(t *testing.T) {
	m := &fakeToolLoopModel{
		answerJSON: `{"memoryPlan":{"depth":"heavy","groups":["G1"]},"reply":"已查到订单明细。","bubbles":["查到啦～","订单包含硅胶配件。"],"used":["M1"],"links":[],"show":[],"remember":false,"missingKeyInfo":false,"actions":[],"ask":null}`,
	}
	st := &Asking{
		Tier:    "light",
		Use:     contextbuilder.UseContext{Ready: true, Index: []workspace.StatusCardRef{{Key: "mail", Name: "邮箱"}}},
		Sent:    map[string]workspace.Memory{},
		Text:    "我买的玩具啥时候发货",
		Started: time.Now(),
	}
	asked, err := Ask(context.Background(), m, st, Limits{Model: ModelTimeout, HeavyReader: 20 * time.Second, Total: TurnTimeout})
	if err != nil || asked.Failure != nil {
		t.Fatalf("Ask failed: err=%v failure=%v", err, asked.Failure)
	}
	if m.readerCalled {
		t.Fatalf("expected legacy reader:plan skipped when multi-turn tools already ran")
	}
	if asked.Checked || m.checkTimeout != 0 || st.Tier != "heavy" {
		t.Fatalf("unexpected check or tier: checked=%v budget=%v tier=%s", asked.Checked, m.checkTimeout, st.Tier)
	}
	if len(asked.Answer.Bubbles) != 2 {
		t.Fatalf("expected 2 bubbles preserved, got %+v", asked.Answer.Bubbles)
	}
}

func TestRiskyActionAfterToolInvestigationKeepsSelfcheckBudget(t *testing.T) {
	m := &fakeToolLoopModel{answerJSON: `{"reply":"待确认","actions":[{"op":"send_email"}]}`}
	st := asking("light", true)
	got, err := Ask(context.Background(), m, st, Limits{Model: ModelTimeout, Total: TurnTimeout})
	if err != nil || !got.Checked || m.checkTimeout != 45*time.Second || m.readerCalled {
		t.Fatalf("checked=%v budget=%v reader=%v err=%v", got.Checked, m.checkTimeout, m.readerCalled, err)
	}
}
