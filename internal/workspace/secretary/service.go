package secretary

import (
	"context"

	"github.com/soaringjerry/PCAS/internal/contextbuilder/reader"
	"github.com/soaringjerry/PCAS/internal/input/attachment"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

// Unit is one turn in its transaction. Storage admitted the request and
// placed the turn in its conversation.
type Unit struct {
	Session Session
	Ask     AskStore
	// Request is the context of the caller's request. A model call ends
	// with it.
	Request context.Context
	TurnID  string
	// Thing is the open item of the checked request, or nil.
	Thing *string
	// Conducting has no limits yet. The service sets them.
	Conducting Conducting
}

// TurnStore conducts turns in storage.
type TurnStore interface {
	// Turn checks and admits the request, reads its attachments, and places
	// the turn in its conversation. It calls Conduct once in the transaction
	// of the turn, and saves what Conduct returns as the turn. A repeated
	// request returns its saved turn without a call of Conduct.
	Turn(ctx context.Context, scope memory.Scope, request workspace.DeskTurnRequest, steps Steps) (workspace.DeskTurnResponse, error)
}

// Steps are the steps of a turn that the service makes. Storage calls each
// step at its place.
type Steps struct {
	// ReadAttachment parses an attachment of the request under the lock of
	// its original file.
	ReadAttachment attachment.Read
	// Conduct conducts the turn in its transaction.
	Conduct func(ctx context.Context, unit Unit) (Conducted, error)
}

// Service answers the owner's sentences.
type Service struct {
	Store  TurnStore
	Calls  *modelcall.Gateway
	Stages StageCalls
	Reader Reader
	Tools  *teamtools.Dependencies
	Recall Recall
	// ReadAttachment parses an attachment of a request.
	ReadAttachment attachment.Read
}

// DeskTurn conducts one turn of the owner with the secretary.
func (s Service) DeskTurn(ctx context.Context, scope memory.Scope, request workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
	var snap *AuditSnapshot
	var auditCtx context.Context
	response, err := s.Store.Turn(ctx, scope, request, Steps{ReadAttachment: s.ReadAttachment, Conduct: func(ctx context.Context, unit Unit) (Conducted, error) {
		asker := Asker{Store: unit.Ask, Calls: s.Calls, Stages: s.Stages, Reader: s.Reader, Tools: s.Tools, Request: unit.Request, Scope: scope, Thing: unit.Thing, TurnID: unit.TurnID}
		in := unit.Conducting
		in.Limits, in.Recall = Limits{Model: ModelTimeout, HeavyReader: reader.Budget, Total: TurnTimeout}, s.Recall
		// Only tool-enabled turns can follow pointers to omitted originals.
		if s.Stages != nil && !in.CheckOnly && in.HasText {
			in.Judge = asker.judgeEvidence
			in.CanJudge = asker.canUseTools
		}
		out, err := Conduct(ctx, unit.Session, &asker, in)
		if err == nil && out.Audit != nil {
			if request.SmokeID != "" || !asker.hasIndependentAuditor(ctx, out.Audit.HasVault) {
				out.Audit, out.AuditPending = nil, false
				return out, nil
			}
			// Reserve capacity before storing pending=true. Under load, skip the
			// optional check without queuing work or leaving a pending turn.
			select {
			case auditSlots <- struct{}{}:
				snap = out.Audit
				snap.AgentID = unit.Ask.Agent().ID
				auditCtx = unit.Request
			default:
				out.AuditPending = false
				out.Audit = nil
			}
		}
		return out, err
	}})
	if snap != nil {
		if err != nil {
			<-auditSlots
		} else {
			go s.runAudit(auditCtx, scope, response.ConversationID, response.Turn.ID, *snap)
		}
	}
	return response, err
}
