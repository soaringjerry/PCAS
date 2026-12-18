package secretary

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

const auditTimeout = 10 * time.Second

var auditSlots = make(chan struct{}, 8)

// AuditSnapshot owns the request data. No mutable turn maps or transaction
// handles can cross the commit boundary.
type AuditSnapshot struct {
	Question, Reply string
	Input           json.RawMessage
	HasVault        bool
	Dependencies    []memory.Ref
	AgentID, Tier   string
}

func newAuditSnapshot(state *Asking, answer Output) *AuditSnapshot {
	input, vault, ok := BuildAuditInput(state, answer)
	if !ok {
		return nil
	}
	return &AuditSnapshot{Question: state.Text, Reply: replySummary(answer), Input: input, HasVault: vault, Dependencies: uniqueRefs(state.Dependencies), Tier: state.Tier}
}

type auditChecker interface {
	AuditCheck(context.Context, AuditSnapshot) (AuditVerdict, error)
}

func (m Asker) hasIndependentAuditor(ctx context.Context, requireLocal bool) bool {
	return m.Calls != nil && m.Calls.HasIndependentAuditor(ctx, m.Scope.OwnerID, m.Store.Agent().ID, requireLocal)
}

func auditRiskyActions(ctx context.Context, auditor auditChecker, state *Asking, asked *Asked) {
	answer := &asked.Answer
	snap := newAuditSnapshot(state, *answer)
	if snap == nil {
		return
	}
	// A second synchronous review must be independent of the draft.
	if router, ok := auditor.(interface {
		hasIndependentAuditor(context.Context, bool) bool
	}); asked.Checked && ok && !router.hasIndependentAuditor(ctx, snap.HasVault) {
		return
	}
	verdict, err := auditor.AuditCheck(ctx, *snap)
	if err != nil || !verdict.hardDefect() {
		return
	}

	removals := 0
	for _, a := range answer.Actions {
		if _, removal := actionRisk(a); removal {
			removals++
		}
	}
	for i, a := range answer.Actions {
		risky, removal := actionRisk(a)
		if risky || removal && removals > 1 {
			answer.Actions[i].SelfcheckDropped = true
		}
	}
}

// AuditCheck runs before BeginWrite, while the original admission is active.
func (m Asker) AuditCheck(_ context.Context, snap AuditSnapshot) (AuditVerdict, error) {
	ctx, cancel := context.WithTimeout(m.Request, auditTimeout)
	defer cancel()
	snap.AgentID = m.Store.Agent().ID
	return callAudit(ctx, m.Calls, m.Scope, m.TurnID, snap)
}

func callAudit(ctx context.Context, calls *modelcall.Gateway, scope memory.Scope, turnID string, snap AuditSnapshot) (AuditVerdict, error) {
	execution, ok := modelcall.Execution(ctx)
	policy, interactive := execution.Policy.(modelcall.InteractivePolicy)
	if !ok || !interactive || policy.Kind != "secretary" || execution.OwnerID != scope.OwnerID || calls == nil {
		return AuditVerdict{}, memory.ErrInvalid
	}
	policy.AgentID = snap.AgentID
	policy.Usage = modelcall.Usage{Purpose: "auditor_check", Tier: snap.Tier, TurnID: turnID, MemoryRefs: snap.Dependencies}
	paid, err := calls.Call(ctx, modelcall.Request{
		OwnerID: scope.OwnerID, ExecutionID: execution.ExecutionID, RootExecutionID: execution.RootExecutionID, CausationID: execution.CausationID,
		Function: "secretary", Stage: "auditor_check", ProviderID: snap.AgentID, Policy: policy,
		Instructions: prompts.Must("auditor-check"), Schema: prompts.MustSchema("auditor-check"), ModeFallback: true,
		CachePrefixBytes: 0, RequireLocal: snap.HasVault, Refs: snap.Dependencies,
		ContextBuilderVersion: "secretary-audit-v1", Prompt: snap.Input, ModelInput: string(snap.Input),
	})
	if err != nil {
		return AuditVerdict{}, err
	}
	if err := ctx.Err(); err != nil {
		return AuditVerdict{}, err
	}
	return ParseAuditVerdict(paid.Output)
}

type TurnCorrectionSaver interface {
	SaveTurnCorrection(context.Context, memory.Scope, string, string) error
}

func (s Service) runAudit(parent context.Context, scope memory.Scope, conversationID, turnID string, snap AuditSnapshot) {
	defer func() { <-auditSlots }()
	base := context.WithoutCancel(parent)
	ctx, cancel := context.WithTimeout(base, auditTimeout)
	verdict, err := callAudit(ctx, s.Calls, scope, turnID, snap)
	cancel()
	var correction string
	if err == nil {
		correction, _ = SanitizeAuditCorrection(snap.Question, snap.Reply, verdict)
	}
	// A timeout must still clear pending. Never send a correction for a
	// deleted turn or for one whose update could not be persisted.
	persist, finish := context.WithTimeout(base, modelcall.PersistenceTimeout)
	defer finish()
	if saver, ok := s.Store.(TurnCorrectionSaver); ok {
		if err := saver.SaveTurnCorrection(persist, scope, turnID, correction); err != nil {
			slog.WarnContext(persist, "secretary correction save failed", "error_type", ErrorType("audit", err))
			return
		}
	}
	if cb := CorrectionCallback(parent); cb != nil && correction != "" {
		cb(persist, conversationID, turnID, correction)
	}
}
