package secretary

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestClassifyAuditTier(t *testing.T) {
	reply := Output{Reply: "OK"}
	action := []Action{{Op: "create_task"}}
	recalled := Asking{Tier: "light", Sources: map[string]workspace.DeskSourceItem{"S1": {Text: "fact"}}}
	for _, tc := range []struct {
		state  Asking
		answer Output
		added  bool
		want   AuditTier
	}{
		{Asking{Tier: "light"}, reply, false, AuditTierNone},
		{Asking{}, Output{Reply: "OK", Actions: action}, false, AuditTierNone},
		{Asking{Tier: "light"}, Output{Reply: "OK", Used: []string{"M1"}, Actions: action}, false, AuditTierNone},
		{Asking{Tier: "heavy"}, Output{Reply: "  "}, false, AuditTierNone},
		{Asking{Tier: "heavy"}, reply, false, AuditTierAsync},
		{Asking{ToolTraces: []ai.ToolTrace{{Tool: "read"}}}, reply, false, AuditTierAsync},
		{Asking{ToolFindings: "fact"}, Output{Bubbles: []string{"OK"}}, false, AuditTierAsync},
		{recalled, reply, false, AuditTierNone},
		{recalled, Output{Reply: "OK", Used: []string{"S1"}}, false, AuditTierAsync},
		{recalled, Output{Reply: "OK", Actions: action, Used: []string{"M1", "S1"}}, false, AuditTierAsync},
		{Asking{}, Output{Reply: "OK", Used: []string{"M1"}}, false, AuditTierAsync},
		{Asking{}, reply, true, AuditTierSync},
		{Asking{}, Output{MissingKeyInfo: true, Actions: action}, false, AuditTierSync},
		{Asking{Tier: "heavy"}, Output{Reply: "OK", Actions: []Action{{Op: "send_email"}}}, false, AuditTierSync},
	} {
		if got := ClassifyAuditTier(&tc.state, tc.answer, tc.added); got != tc.want {
			t.Errorf("%+v got %v", tc, got)
		}
	}
}

func TestBuildAuditInputExcludesPrivateContextAndBoundsEvidence(t *testing.T) {
	st := &Asking{Input: "private persona consciousness-core mood", Sent: map[string]workspace.Memory{
		"M1": {MemoryOrigin: "system_self", Text: "private diary", PrivacyDrawer: "vault"},
		"M2": {Category: "system_self", Text: "private category"},
		"M3": {AppliesTo: "system_self", Text: "private scope"},
	}, Text: strings.Repeat("字", 1500)}
	if _, vault, ok := BuildAuditInput(st, Output{}); vault || ok {
		t.Fatal("self memories counted as evidence")
	}
	st.ToolFindings = "private diary"
	st.ToolTraces = []ai.ToolTrace{{Tool: "self_read_diary"}}
	if _, _, ok := BuildAuditInput(st, Output{}); ok {
		t.Fatal("diary tool was forwarded")
	}
	st.ToolTraces = nil
	st.ToolFindings = strings.Repeat("facts", 1000)
	st.Sources = map[string]workspace.DeskSourceItem{}
	for i := 4; i < 54; i++ {
		st.Sent[fmt.Sprintf("M%d", i)] = workspace.Memory{Text: strings.Repeat("文", 500)}
		st.Sources[fmt.Sprintf("S%d", i)] = workspace.DeskSourceItem{Label: "mail", Text: strings.Repeat("文", 500)}
	}
	st.Sent["M99"] = workspace.Memory{Text: "confirmed date", PrivacyDrawer: "vault"}
	answer := Output{Used: []string{"M99", "S8"}, Reply: "Thursday", Bubbles: []string{strings.Repeat("字", 2000)}, Actions: []Action{{Op: "send_email", Ref: "T1", Prompt: "private prompt"}}}
	raw, vault, ok := BuildAuditInput(st, answer)
	if !ok || !vault || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "system_self") || utf8.RuneCount(raw) > 5000 {
		t.Fatal(ok, vault, utf8.RuneCount(raw))
	}
	var in auditInput
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	e := in.Evidence
	if utf8.RuneCountInString(in.Question) > 800 || utf8.RuneCountInString(in.Reply) > 1600 || !strings.HasPrefix(in.Reply, "Thursday") ||
		len(in.Actions) != 1 || in.Actions[0].Ref != "T1" || len(e.Memories) > 16 || e.Memories[0].Text != "confirmed date" ||
		len(e.Sources) > 8 || e.Sources[0].Alias != "S8" || utf8.RuneCountInString(e.Sources[0].Text) > 320 || len(e.ToolFindings) > 2400 {
		t.Fatal("unexpected evidence or limits")
	}
	if _, _, ok := BuildAuditInput(&Asking{}, answer); !ok {
		t.Fatal("action-only review skipped")
	}
}

const hardAudit = `{"pass":false,"severity":"hard","issue":"date","correction":" Thursday. "}`

func TestOnlyHardNaturalAuditCorrectionsSurvive(t *testing.T) {
	verdict, err := ParseAuditVerdict("\x60\x60\x60json\n" + hardAudit + "\n\x60\x60\x60")
	if err != nil {
		t.Fatal(err)
	}
	verdict.Severity = " HARD "
	if got, ok := SanitizeAuditCorrection("", "", verdict); !ok || got != "Thursday." {
		t.Fatal(got, ok)
	}
	for _, raw := range []string{"", hardAudit + " {}", `{"severity":"hard","issue":"date","correction":"wrong"}`, `null`} {
		if _, err := ParseAuditVerdict(raw); err == nil {
			t.Fatal(raw)
		}
	}
	for _, text := range []string{" ", "bad\x00", "审核", "审核模型", "提示词", "自查", "审稿", "原草稿", "上一版", "初稿", "复核", "模型", "明察"} {
		verdict.Correction = text
		if _, ok := SanitizeAuditCorrection("", "", verdict); ok {
			t.Fatal(text)
		}
	}
	verdict.Correction = strings.Repeat("字", 500)
	if got, ok := SanitizeAuditCorrection("", "", verdict); !ok || utf8.RuneCountInString(got) > 240 {
		t.Fatal(got)
	}
	for _, v := range []AuditVerdict{{Pass: true, Severity: "hard", Correction: "no"}, {Severity: "soft", Correction: "no"}, {Severity: "none", Correction: "no"}} {
		if _, ok := SanitizeAuditCorrection("", "", v); ok {
			t.Fatal(v)
		}
	}
}

type syncAuditor struct {
	*fakeSession
	audited bool
}

func (m *syncAuditor) AuditCheck(_ context.Context, snap AuditSnapshot) (AuditVerdict, error) {
	m.audited = len(m.calls) == 0 && len(m.timeouts) == 1 && strings.Contains(string(snap.Input), "send_email")
	return AuditVerdict{Severity: "hard"}, nil
}

func TestAuditBlocksRiskySlotsBeforeWriteAndKeepsUnrelatedActions(t *testing.T) {
	m := &syncAuditor{fakeSession: session(`{"reply":"OK","actions":[{"op":"send_email"},{"op":"create_task","title":"safe"},{"op":"close_date","as":"dropped"},{"op":"update","set":{"status":"cancelled"}}]}`)}
	out, err := Conduct(t.Context(), m, m, Conducting{HasText: true, Limits: limits})
	if err != nil || !m.audited || m.actions != 1 || len(m.desk.items) != 1 || !out.Finished || out.AuditPending || out.Audit != nil {
		t.Fatal(out, err, m.actions, m.calls)
	}
}

type auditFixture struct {
	modelcall.Results
	modelcall.Accounting
	modelcall.Journal
	committed, early bool
	release          chan struct{}
	verdict          string
	requests         []modelcall.Request
	saved            []string
	rollback, replay bool
}

type sourceSession struct{ *fakeSession }

func (s sourceSession) Input(context.Context, Recall, EvidenceJudge) (*Asking, string, error) {
	st := asking("medium", true)
	st.Sent["M1"] = workspace.Memory{Text: "Thursday", PrivacyDrawer: "vault"}
	st.Dependencies = []memory.Ref{{ID: memory.NewID(), Version: 1}}
	return st, "", nil
}
func (f *auditFixture) Turn(ctx context.Context, scope memory.Scope, req workspace.DeskTurnRequest, steps Steps) (workspace.DeskTurnResponse, error) {
	out := workspace.DeskTurnResponse{ConversationID: "conversation", Turn: workspace.SecretaryTurn{ID: "turn", AuditPending: true}}
	if f.replay {
		return out, nil
	}
	ctx = modelcall.WithExecution(ctx, modelcall.Request{OwnerID: scope.OwnerID, ExecutionID: "exec", RootExecutionID: "exec", Function: "secretary", Policy: modelcall.InteractivePolicy{Kind: "secretary"}})
	conducted, err := steps.Conduct(ctx, Unit{Session: sourceSession{session("")}, Request: ctx, TurnID: out.Turn.ID, Ask: &fakeAsk{}, Conducting: Conducting{HasText: true}})
	if err != nil {
		return out, err
	}
	out.Turn.Reply, out.Turn.AuditPending = conducted.Reply, conducted.AuditPending
	if f.rollback {
		return out, memory.ErrConflict
	}
	f.committed = true
	return out, nil
}
func (f *auditFixture) Load(ctx context.Context, r modelcall.Request) (*modelcall.PaidResult, error) {
	f.requests = append(f.requests, r)
	if r.Stage == "answer" {
		return &modelcall.PaidResult{Output: `{"reply":"Wednesday","used":["M1"]}`}, nil
	}
	f.early = !f.committed
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-f.release:
	}
	return &modelcall.PaidResult{Output: f.verdict}, nil
}
func (*auditFixture) Save(context.Context, modelcall.Request, *modelcall.PaidResult) error {
	return nil
}
func (*auditFixture) Record(context.Context, modelcall.Request, *modelcall.PaidResult) error {
	return nil
}
func (*auditFixture) Settle(context.Context, modelcall.Request, *modelcall.PaidResult) error {
	return nil
}
func (*auditFixture) AccountingState(context.Context, modelcall.Request, *modelcall.PaidResult, string) error {
	return nil
}
func (f *auditFixture) SaveTurnCorrection(ctx context.Context, scope memory.Scope, turnID, correction string) error {
	if turnID != "turn" || ctx.Err() != nil {
		return memory.ErrInvalid
	}
	f.saved = append(f.saved, correction)
	return nil
}

func TestDeskTurnSkipsAsyncAuditForSmokeAndSingleProvider(t *testing.T) {
	for _, smoke := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			f := &auditFixture{}
			req := workspace.DeskTurnRequest{}
			var providers modelcall.Providers
			if smoke {
				req.SmokeID = string(memory.NewID())
			} else {
				providers = &ai.Registry{Config: ai.Configuration{Providers: []ai.Provider{
					{ID: "secretary", Protocol: "openai", BaseURL: "http://model.lan/v1"},
				}}}
			}
			svc := Service{Store: f, Calls: modelcall.New(providers, f, f, f)}
			out, err := svc.DeskTurn(t.Context(), memory.Scope{OwnerID: memory.NewID()}, req)
			synctest.Wait()
			if err != nil || out.Turn.Reply != "Wednesday" || out.Turn.AuditPending || len(f.requests) != 1 {
				t.Fatalf("smoke=%t: turn=%+v err=%v calls=%d", smoke, out.Turn, err, len(f.requests))
			}
		})
	}
}

func TestAuditRunsOnceAfterCommitAndClearsPendingEvenAfterTimeout(t *testing.T) {
	for _, mode := range []string{"hard", "pass", "timeout", "invalid", "rollback", "replay"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &auditFixture{release: make(chan struct{}), verdict: hardAudit, rollback: mode == "rollback", replay: mode == "replay"}
				if mode == "pass" {
					f.verdict = `{"pass":true,"severity":"none","issue":"","correction":""}`
				}
				if mode == "invalid" {
					f.verdict = "invalid"
				}
				svc := Service{Store: f, Calls: modelcall.New(nil, f, f, f)}
				var delivered []string
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				ctx = WithCorrectionCallback(ctx, func(_ context.Context, conversation, turn, text string) {
					if len(f.saved) != 1 {
						t.Error("callback before save")
					}
					delivered = append(delivered, conversation+"/"+turn+"/"+text)
				})
				start := time.Now()
				out, err := svc.DeskTurn(ctx, memory.Scope{OwnerID: memory.NewID()}, workspace.DeskTurnRequest{})
				cancel()
				synctest.Wait()
				if f.rollback || f.replay {
					if (err != nil) != f.rollback || len(f.requests) > 1 || len(f.saved) > 0 {
						t.Fatal(err, len(f.requests), f.saved)
					}
					return
				}
				if err != nil || !out.Turn.AuditPending || out.Turn.Reply != "Wednesday" || f.early || len(f.requests) != 2 || time.Since(start) != 0 {
					t.Fatal(out, err, len(f.requests))
				}
				r := f.requests[1]
				usage := r.Policy.(modelcall.InteractivePolicy).Usage
				if !r.IsAuditorCheck() || r.Function != "secretary" || r.ProviderID != "secretary" || r.CachePrefixBytes != 0 || !r.RequireLocal || r.Instructions.Name() != "auditor-check" || r.Schema.Name() != "auditor-check" || usage.Purpose != "auditor_check" || usage.TurnID != "turn" || len(usage.MemoryRefs) != 1 || !json.Valid([]byte(r.ModelInput)) {
					t.Fatal("incorrect gateway request")
				}
				if mode == "timeout" {
					time.Sleep(11 * time.Second)
				} else {
					close(f.release)
				}
				synctest.Wait()
				if len(f.saved) != 1 {
					t.Fatal(f.saved)
				}
				if mode == "hard" {
					if f.saved[0] != "Thursday." || len(delivered) != 1 || delivered[0] != "conversation/turn/Thursday." {
						t.Fatal(f.saved, delivered)
					}
				} else if f.saved[0] != "" || len(delivered) != 0 {
					t.Fatal(f.saved, delivered)
				}
			})
		})
	}
}
