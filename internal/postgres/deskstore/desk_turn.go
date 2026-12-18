package deskstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/accessstore"
	"github.com/soaringjerry/PCAS/internal/postgres/actionlog"
	"github.com/soaringjerry/PCAS/internal/postgres/budgetstore"
	"github.com/soaringjerry/PCAS/internal/postgres/callstore"
	"github.com/soaringjerry/PCAS/internal/postgres/intakestore"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/postgres/usestore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/secretary"
)

// Persist only the exchange. Workspace state is always read at response time.
type StoredSecretaryResponse struct {
	ConversationID    string                  `json:"conversationId"`
	AttachmentContext string                  `json:"attachmentContext,omitempty"`
	Turn              workspace.SecretaryTurn `json:"turn"`
}

func StringPointer(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}
func PointerValue(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// SecretaryContextTx reads the context of a turn in the transaction tx.
func (s *Desk) SecretaryContextTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, req workspace.DeskTurnRequest, conversationID string) (secretary.Context, error) {
	return secretary.Gather(ctx, &inputUnit{store: s, tx: tx, scope: scope}, req, conversationID)
}
func (s *Desk) CheckDeskContextTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, agent string, dependencies []memory.Ref, items []workspace.Item, full bool) error {
	if err := accessstore.VerifyRunTx(ctx, tx, scope, workspace.Run{AgentID: agent, ContextVersions: dependencies}); err != nil {
		return err
	}
	for _, sent := range items {
		current, err := itemstore.GetItem(ctx, tx, scope, sent.ID)
		if err != nil {
			return memory.ErrConflict
		}
		current, _, err = accessstore.SanitizeItemTx(ctx, tx, scope, agent, current, s.DB)
		if err != nil {
			return err
		}
		if full {
			if !bytes.Equal(kernel.JSON(current), kernel.JSON(sent)) {
				return memory.ErrConflict
			}
		} else if current.Title != sent.Title || current.Status != sent.Status || current.Due != sent.Due {
			return memory.ErrConflict
		}
	}
	return nil
}

// SecretaryPrompt builds the model input of a turn in the transaction tx.
func (s *Desk) SecretaryPrompt(ctx context.Context, tx pgx.Tx, scope memory.Scope, req workspace.DeskTurnRequest, c *secretary.Context, search secretary.Recall) (string, map[string]workspace.Memory, error) {
	u := &inputUnit{store: s, tx: tx, scope: scope, agent: c.Agent.ID}
	return u.compose(ctx, req, c, search)
}

// DeskTurn holds request and conversation advisory locks across generation.
// Owner row locks are acquired only for the short budget/commit transactions.
// Contended callers release their connection before waiting to retry.
// DeskStore gives the secretary service the storage of its turns.
func (s *Desk) DeskStore() secretary.TurnStore { return deskStore{s} }

type deskStore struct{ store *Desk }

// SaveTurnCorrection completes a pending audit once. Erasure and duplicate
// completions cannot restore a private reply or trigger another delivery.
func (a deskStore) SaveTurnCorrection(ctx context.Context, scope memory.Scope, turnID, correction string) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	tag, err := a.store.Pool.Exec(ctx, `UPDATE desk_turns SET response=jsonb_set(response,'{turn}',
 (response->'turn') || jsonb_build_object('auditPending',false) ||
 CASE WHEN $3::text='' THEN '{}'::jsonb ELSE jsonb_build_object('correction',$3::text) END)
 WHERE owner_id=$1 AND id=$2 AND response #>> '{turn,auditPending}'='true'`, scope.OwnerID, turnID, correction)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return memory.ErrNotFound
	}
	return nil
}

func (a deskStore) Turn(ctx context.Context, scope memory.Scope, req workspace.DeskTurnRequest, steps secretary.Steps) (out workspace.DeskTurnResponse, err error) {
	s := a.store
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	req, err = secretary.CheckRequest(req)
	if err != nil {
		return out, err
	}
	if req.SmokeID != "" {
		ctx = actionlog.WithSmoke(ctx, req.SmokeID)
	}
	text := strings.TrimSpace(req.Text)
	// Finish accepted input durably even when the caller disconnects. Model
	// generation still observes the caller cancellation below.
	requestCtx := modelcall.WithPrivacyTracking(ctx)
	turnStarted := time.Now()
	requestCtx, timing := budgetstore.NewExecutionTimer(requestCtx, "secretary", turnStarted)
	ctx = requestCtx
	defer s.FinishExecutionTiming(ctx, scope.OwnerID, timing)
	// The answer model may request heavy reading after its first response.
	persistTimeout := secretary.TurnTimeout
	if usestore.MemoryTier(ctx, req.Text, "light") == "heavy" {
		persistTimeout = secretary.TurnTimeout
		var generationCancel context.CancelFunc
		requestCtx, generationCancel = context.WithDeadline(requestCtx, turnStarted.Add(secretary.TurnTimeout-10*time.Second))
		defer generationCancel()
	}
	ctx, persistCancel := context.WithTimeout(context.WithoutCancel(ctx), persistTimeout)
	defer persistCancel()
	defer func() {
		// An existing result takes priority over cancellation of a replay.
		if err != nil && workspace.IsSuperseded(requestCtx) {
			if _, lookupErr := s.DeskTurnByRequest(ctx, scope, req.RequestID); errors.Is(lookupErr, memory.ErrNotFound) {
				err = workspace.ErrSuperseded
			}
		}
	}()
	hash := sha256.Sum256(kernel.JSON(req)) // The original body, before trimming, fences retries.
	ownerPrepStarted := time.Now()
	prepared, err := s.PrepareUseOwner(ctx, scope)
	if err != nil {
		return out, err
	}
	if !prepared {
		if _, err := s.Snapshot(ctx, scope); err != nil {
			return out, err
		}
	}
	timing.AddPrepare(time.Since(ownerPrepStarted))
	if req.SmokeID != "" {
		if err := s.RegisterSmokeRequest(ctx, scope, req); err != nil {
			return out, err
		}
	}
	conversationID := PointerValue(req.ConversationID)
	if conversationID == "" {
		conversationID = string(memory.NewID())
	}
	ticket, err := s.AdmitSecretaryTurn(ctx, requestCtx, string(scope.OwnerID), req.RequestID, conversationID, hash[:])
	if err != nil {
		return out, err
	}
	conversationID = ticket.Conversation
	execution := modelcall.Request{OwnerID: scope.OwnerID, ExecutionID: memory.ID(req.RequestID), RootExecutionID: memory.ID(req.RequestID), Function: "secretary", Policy: callstore.InteractiveCallPolicy{Kind: "secretary", Token: ticket.Creator, Origin: fmt.Sprintf("%x", hash), RequestHash: hash[:], ThingID: PointerValue(req.ThingID)}}
	requestCtx = modelcall.WithExecution(requestCtx, execution)
	ctx = modelcall.WithExecution(ctx, execution)
	var attachments []DeskAttachment
	if !ticket.Legacy && len(req.Attachments) > 0 {
		attachmentStarted := time.Now()
		attachments, err = s.PrepareDeskAttachments(requestCtx, scope, req, steps.ReadAttachment)
		timing.AddPrepare(time.Since(attachmentStarted))
		if err != nil {
			s.failSecretaryTicket(ctx, requestCtx, string(scope.OwnerID), req.RequestID, ticket)
			return out, err
		}
	}
	err = s.WithOrderedSecretaryTurn(ctx, requestCtx, string(scope.OwnerID), req.RequestID, ticket, func(tx pgx.Tx, captureOnly bool) error {
		var priorHash, prior []byte
		var refs []memory.Ref
		var priorAgent string
		var erased bool
		err := tx.QueryRow(ctx, "SELECT request_hash,response,dependencies,agent_id,question='' AND answer='' FROM desk_turns WHERE owner_id=$1 AND request_id=$2", string(scope.OwnerID), req.RequestID).Scan(&priorHash, &prior, &refs, &priorAgent, &erased)
		if err == nil {
			if !bytes.Equal(hash[:], priorHash) {
				return memory.ErrConflict
			}
			var saved StoredSecretaryResponse
			if err := json.Unmarshal(prior, &saved); err != nil {
				return err
			}
			out.ConversationID, out.Turn = saved.ConversationID, saved.Turn
			// Deleted request replays retain the already scrubbed response.
			if !erased {
				RefreshDeskTurnTx(ctx, tx, scope, &out.Turn, workspace.Run{AgentID: priorAgent, ContextVersions: refs}, false, false)
			}
			out.State, err = s.SnapshotTx(ctx, tx, scope)
			if err != nil {
				return err
			}
			return RefreshDeskReceiptUndoTx(ctx, tx, scope, []workspace.SecretaryTurn{out.Turn})
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		out.ConversationID = conversationID
		out.Turn = workspace.SecretaryTurn{ID: string(memory.NewID()), Text: req.Text, Cards: []workspace.DeskCard{}, Receipts: []workspace.DeskReceipt{}, CreatedAt: kernel.Stamp()}
		timing.ID = out.Turn.ID
		if req.ThingID != nil && !captureOnly {
			if _, err := itemstore.GetItem(ctx, tx, scope, *req.ThingID); err != nil {
				return err
			}
		}
		session := &secretarySession{
			secretaryAsk:  &secretaryAsk{store: s, tx: tx, scope: scope, req: req, turnID: out.Turn.ID, requestCtx: requestCtx, timing: timing},
			secretaryTurn: &secretaryTurn{store: s, tx: tx, scope: scope, req: req, turnID: out.Turn.ID},
			conversation:  conversationID, attachments: attachments, text: text, started: turnStarted,
			input: &inputUnit{store: s, tx: tx, scope: scope},
		}
		defer timing.FinishPrepare()
		conducted, err := steps.Conduct(ctx, secretary.Unit{Session: session, Ask: session.secretaryAsk, Request: requestCtx, TurnID: out.Turn.ID, Thing: req.ThingID,
			Conducting: secretary.Conducting{Unordered: captureOnly, HasText: text != "", CheckOnly: req.SmokeID != ""}})
		if err != nil {
			return err
		}
		c := *session.c
		out.Turn.Agent, out.Turn.Reply, out.Turn.Ask = conducted.Agent, conducted.Reply, conducted.Ask
		out.Turn.AuditPending = conducted.AuditPending
		out.Turn.Bubbles, out.Turn.TeamSummary, out.Turn.TeamSteps = conducted.Bubbles, conducted.TeamSummary, conducted.TeamSteps
		out.Turn.Receipts = append(out.Turn.Receipts, conducted.Receipts...)
		dependencies := []memory.Ref{}
		if conducted.Finished {
			out.Turn.Cards = conducted.Cards
			dependencies = c.Dependencies
		}
		for _, a := range attachments {
			receipt, err := s.DeskAttachmentReceiptTx(ctx, tx, scope, out.Turn.ID, a)
			if err != nil {
				return err
			}
			out.Turn.Receipts = append(out.Turn.Receipts, receipt)
			if a.Warning != "" {
				if out.Turn.Reply != "" {
					out.Turn.Reply += "\n"
				}
				out.Turn.Reply += a.Warning
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE workspace_owners SET revision=revision+1 WHERE owner_id=$1", string(scope.OwnerID)); err != nil {
			return err
		}
		out.State, err = s.SnapshotTx(ctx, tx, scope)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO desk_turns(owner_id,id,agent_id,question,answer,dependencies,conversation_id,thing_id,request_id,request_hash,response,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)", string(scope.OwnerID), out.Turn.ID, c.Agent.ID, req.Text, out.Turn.Reply, kernel.JSON(dependencies), conversationID, PointerValueOrNull(req.ThingID), req.RequestID, hash[:], kernel.JSON(StoredSecretaryResponse{ConversationID: out.ConversationID, Turn: out.Turn, AttachmentContext: c.AttachmentContext}), out.Turn.CreatedAt)
		return err
	})
	if req.SmokeID != "" && errors.Is(err, pgx.ErrNoRows) {
		err = memory.ErrConflict // Cleanup may retire a registered, still-pending ticket.
	}
	return out, err
}

func SecretaryReply(reply string) string { return strings.TrimSpace(reply) }

func PointerValueOrNull(v *string) any {
	if v == nil {
		return nil
	}
	return *v
}

// secretarySession is one turn in its place in the conversation. It holds
// the context of the turn and gives the turn its reads and its writes in the
// transaction of the turn.
type secretarySession struct {
	*secretaryAsk
	*secretaryTurn
	c            *secretary.Context
	conversation string
	attachments  []DeskAttachment
	text         string
	started      time.Time
	input        *inputUnit
}

func (t *secretarySession) Context(ctx context.Context) (secretary.View, error) {
	s := t.secretaryAsk
	s.timing.BeginPrepare()
	c, err := secretary.Gather(ctx, t.input, s.req, t.conversation)
	s.timing.Tier = c.Tier
	for _, a := range t.attachments {
		if a.Context != "" {
			c.AttachmentContext += a.Context + "\n"
			c.Dependencies = append(c.Dependencies, a.Ref)
		}
	}
	t.c, t.secretaryAsk.c, t.secretaryTurn.c = &c, &c, &c
	t.secretaryTurn.sent = map[string]workspace.Memory{}
	view := secretary.View{Agent: c.Agent.Name, Aliases: c.Aliases}
	if len(c.History) > 0 {
		view.Last = &c.History[len(c.History)-1]
	}
	return view, err
}

func (t *secretarySession) Input(ctx context.Context, recall secretary.Recall, judge secretary.EvidenceJudge) (*secretary.Asking, string, error) {
	s, c := t.secretaryAsk, t.c
	// Tier experiments and production-copy replay keep their original
	// embedding deadlines. The recall evaluator uses its own vector provider.
	if usestore.MemoryTier(ctx, "", "") == "" && !s.store.HasBusinessClock() &&
		ctx.Value(intakestore.ActivityRankingKey{}) == nil && s.store.Models.EmbeddingID() != "eval-vector" {
		ctx = intakestore.WithInteractiveRecall(ctx)
	}
	// The two local pcas-eval capture providers accept only the answer
	// call. Check both identities so a real agent can use the same name.
	if judge != nil && (c.Agent.ID == "eval" || c.Agent.ID == "v2-capture") {
		if info, ok := s.store.Model(c.Agent.ID); ok && (info.Model == "synthetic-reflector" || info.Model == "v2-capture") {
			judge = nil
		}
	}
	c.Judge = judge
	prompt, sent, err := t.input.compose(ctx, s.req, c, recall)
	if err != nil {
		return nil, "context", err
	}
	t.secretaryTurn.sent = sent
	if err := s.store.checkSecretaryUseContextTx(ctx, s.tx, s.scope, *c); err != nil {
		return nil, "verify", err
	}
	state := &secretary.Asking{Tier: c.Tier, Use: c.Use, Sent: sent, Clipped: c.Clipped, Sources: c.Sources, Projects: c.Projects, Input: prompt, CachePrefixBytes: c.CachePrefixBytes,
		StaticPrefixBytes:  c.StaticPrefixBytes,
		HistoryPrefixBytes: c.HistoryPrefixBytes,
		HistoryTurnOffsets: c.HistoryTurnOffsets,
		PromptSections:     c.PromptSections,
		Dependencies:       c.Dependencies, Text: s.req.Text, Location: c.Settings.Location(), Started: t.started}
	if item, ok := c.Aliases["THIS"]; ok {
		state.This = &item
	}
	return state, "verify", nil
}

func (t *secretarySession) Asked(state *secretary.Asking) {
	t.secretaryAsk.sync(state)
	if state != nil && state.Sent != nil {
		t.secretaryTurn.sent = state.Sent
	}
}

func (t *secretarySession) BeginWrite(ctx context.Context) error {
	if !workspace.CommitSupersedePoint(t.secretaryAsk.requestCtx) {
		return workspace.ErrSuperseded
	}
	s := t.secretaryAsk
	s.timing.BeginWrite(t.c.Tier)
	_, err := s.tx.Exec(ctx, "SELECT 1 FROM workspace_owners WHERE owner_id=$1 FOR UPDATE", string(s.scope.OwnerID))
	if err == nil && workspace.HasSupersede(s.requestCtx) {
		// Binding earlier would hold a foreign-key lock on the owner across
		// generation and block the model journal's separate transaction.
		for _, ref := range s.req.Attachments {
			if err := bindDeskAttachment(ctx, s.tx, s.scope, s.req, ref); err != nil {
				return err
			}
		}
	}
	return err
}

func (t *secretarySession) VerifyTargets(ctx context.Context, answer SecretaryOutput) error {
	s := t.secretaryAsk
	return s.store.checkSecretaryActionTargetsTx(ctx, s.tx, s.scope, *t.c, answer)
}

func (t *secretarySession) CheckFailed(ctx context.Context, reason string) error {
	s := t.secretaryAsk
	return kernel.StageEvent(ctx, s.tx, s.scope.OwnerID, "selfcheck", "failure", reason, 1)
}

func (t *secretarySession) RecordApplication(ctx context.Context, stage, application, reason string) error {
	s := t.secretaryAsk
	return s.store.Journal().RecordApplicationTx(ctx, s.tx, s.scope.OwnerID, memory.ID(s.req.RequestID), stage, application, reason)
}

// A check-only turn and a turn without text keep nothing.
func (t *secretarySession) KeepSentence(ctx context.Context, unordered bool) error {
	s := t.secretaryAsk
	if t.text == "" || s.req.SmokeID != "" {
		return nil
	}
	if unordered {
		return s.store.CaptureIncompleteSecretaryTurn(ctx, s.tx, s.scope, s.req.RequestID, s.req.Text)
	}
	return s.store.CommandTx(ctx, s.tx, s.scope, workspace.Command{Type: "capture", RequestID: s.req.RequestID, Text: s.req.Text})
}

func (t *secretarySession) SaveSentence(ctx context.Context) error {
	s := t.secretaryAsk
	original := workspace.SourceRef{Label: secretary.Original, Excerpt: s.req.Text, At: kernel.Stamp()}
	if t.text != "" && s.req.SmokeID == "" {
		ref, err := s.store.IngestTx(ctx, s.tx, s.scope, memory.IngestRequest{Connector: "desk", ExternalID: s.req.RequestID, ExternalVersion: "1", Title: secretary.Original, Text: s.req.Text, MediaType: "text/plain"})
		if err != nil {
			return err
		}
		original.SourceID = string(ref.ID)
		original.Version = ref.Version
	}
	t.secretaryTurn.original = original
	return nil
}

// secretaryAsk is what the asking of one turn reads and records. The
// secretary service makes the model calls.
type secretaryAsk struct {
	store      *Desk
	tx         pgx.Tx
	scope      memory.Scope
	req        workspace.DeskTurnRequest
	c          *secretary.Context
	turnID     string
	requestCtx context.Context
	timing     *budgetstore.ExecutionTimer
}

// sync gives the turn's context what the asking changed. The checks of a
// call read the context.
func (m *secretaryAsk) sync(state *secretary.Asking) {
	if state == nil {
		return
	}
	m.c.Tier, m.c.Use, m.c.Dependencies = state.Tier, state.Use, state.Dependencies
	if state.Sources != nil {
		m.c.Sources = state.Sources
	}
}

func (m *secretaryAsk) Agent() workspace.Agent { return m.c.Agent }

func (m *secretaryAsk) Verify(ctx context.Context, state *secretary.Asking) error {
	m.sync(state)
	return m.store.checkSecretaryUseContextTx(ctx, m.tx, m.scope, *m.c)
}

func (m *secretaryAsk) VerifyCurrent(ctx context.Context, state *secretary.Asking) error {
	m.sync(state)
	c := *m.c
	return pgx.BeginTxFunc(ctx, m.store.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return m.store.checkSecretaryUseContextTx(ctx, tx, m.scope, c)
	})
}

func (m *secretaryAsk) Prepared()               { m.timing.FinishPrepare() }
func (m *secretaryAsk) Reading(d time.Duration) { m.timing.AddPrepare(d) }

func (m *secretaryAsk) SetTier(ctx context.Context, tier string) error {
	_, err := m.tx.Exec(ctx, "UPDATE model_usage SET tier=$3 WHERE owner_id=$1 AND turn_id=$2 AND purpose='secretary'", string(m.scope.OwnerID), m.turnID, tier)
	return err
}

// secretaryTurn is the unit of work in which the answer of one turn is
// applied. Its writes are in the transaction of the turn.
type secretaryTurn struct {
	store    *Desk
	tx       pgx.Tx
	scope    memory.Scope
	req      workspace.DeskTurnRequest
	c        *secretary.Context
	turnID   string
	original workspace.SourceRef
	sent     map[string]workspace.Memory
}

// A memory that was deleted or changed since the turn showed it has no use
// to record.
func (t *secretaryTurn) RecordUse(ctx context.Context, m workspace.Memory, kind string) error {
	label := map[string]string{"adoption": ":adopt:", "user_mention": ":mention:"}[kind]
	err := usestore.RecordContextUseTx(ctx, t.tx, t.scope, memory.UseEvent{Ref: memory.Ref{ID: memory.ID(m.ID), Version: m.Version, Kind: memory.ClaimKind}, EventID: t.turnID + label + m.ID, Kind: kind, At: time.Now()})
	if errors.Is(err, memory.ErrConflict) || errors.Is(err, memory.ErrNotFound) {
		return nil
	}
	return err
}

func (t *secretaryTurn) Overflow(ctx context.Context, reason string, count int) error {
	return kernel.StageEvent(ctx, t.tx, t.scope.OwnerID, "secretary", "overflow", reason, count)
}

func (t *secretaryTurn) Item(ctx context.Context, id string) (workspace.Item, error) {
	return itemstore.GetItem(ctx, t.tx, t.scope, id)
}

func (t *secretaryTurn) Cards(ctx context.Context, answer SecretaryOutput, sent map[string]workspace.Memory) ([]workspace.DeskCard, error) {
	return t.store.SecretaryCardsTx(ctx, t.tx, t.scope, answer, sent, t.c.Sources, t.c.Aliases, t.c.Settings.Location(), t.c.Plan.Recall)
}

// Act does one action in a transaction of its own inside the turn, with its
// own action record, so that the owner can undo it alone.
func (t *secretaryTurn) Act(ctx context.Context, a SecretaryAction, aliases map[string]workspace.Item) (secretary.ActionOutcome, error) {
	s, c := t.store, t.c
	out := secretary.ActionOutcome{ActionID: string(memory.NewID())}
	actionCtx := actionlog.WithActionLog(kernel.WithActor(usestore.WithMemoryTier(ctx, c.Tier), "secretary"), out.ActionID, "desk", t.turnID, secretary.ActionSummary(a.Op))
	projectReceipts := []workspace.DeskReceipt{}
	actionCtx = context.WithValue(actionCtx, kernel.SecretaryCreationKey{}, t.original)
	actionCtx = context.WithValue(actionCtx, secretaryProjectReceiptsKey{}, &projectReceipts)
	actionCtx = context.WithValue(actionCtx, secretaryDocumentsKey{}, c.Documents)
	actionCtx = context.WithValue(actionCtx, secretaryMemoriesKey{}, t.sent)
	history := intakestore.DelegateHistoryContext{ConversationID: c.ConversationID}
	for _, turn := range c.History {
		history.IDs = append(history.IDs, turn.ID)
	}
	actionCtx = context.WithValue(actionCtx, kernel.DelegateHistoryKey{}, history)
	actionTx, err := t.tx.Begin(ctx)
	if err != nil {
		return out, err
	}
	if err = actionlog.BeginActionLogTx(actionCtx, actionTx); err != nil {
		_ = actionTx.Rollback(ctx)
		return out, err
	}
	if err = kernel.SetVersionMetaTx(actionCtx, actionTx, "secretary", secretary.ActionSummary(a.Op), t.req.Text, t.original.SourceID, t.turnID); err != nil {
		_ = actionTx.Rollback(ctx)
		return out, err
	}
	out.Receipt, out.Err = s.ExecuteSecretaryActionTx(actionCtx, actionTx, t.scope, a, aliases, c.Agent, c.Settings.Location(), PointerValue(t.req.ThingID))
	if !secretary.Done(out.Receipt, out.Err) {
		return out, actionTx.Rollback(ctx)
	}
	// The summary and receipt describe the actual persisted result.
	actionCtx = actionlog.WithActionLog(actionCtx, out.ActionID, "desk", t.turnID, out.Receipt.Text)
	if err = actionlog.FlushActionLog(actionCtx, actionTx, t.scope); err != nil {
		_ = actionTx.Rollback(ctx)
		return out, err
	}
	if err = actionTx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM action_log WHERE owner_id=$1 AND id=$2)", string(t.scope.OwnerID), out.ActionID).Scan(&out.Changed); err != nil {
		_ = actionTx.Rollback(ctx)
		return out, err
	}
	out.Companions = projectReceipts
	if err = actionTx.Commit(ctx); err != nil {
		return out, err
	}
	out.Committed = true
	return out, nil
}

func (s *Desk) DeskTurns(ctx context.Context, scope memory.Scope, conversationID string) (workspace.DeskTurnsResponse, error) {
	out := workspace.DeskTurnsResponse{ConversationID: conversationID, Turns: []workspace.SecretaryTurn{}}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(conversationID).Valid() {
		return out, memory.ErrInvalid
	}
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var err error
		out, err = s.DeskTurnsTx(ctx, tx, scope, conversationID, 50, "", nil, nil)
		return err
	})
	return out, err
}
func (s *Desk) DeskTurnsTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, conversationID string, limit int, agentOverride string, thingID *string, dependencies *[]memory.Ref) (workspace.DeskTurnsResponse, error) {
	out := workspace.DeskTurnsResponse{ConversationID: conversationID, Turns: []workspace.SecretaryTurn{}}
	type storedTurn struct {
		Response     StoredSecretaryResponse `json:"response"`
		Dependencies []memory.Ref            `json:"dependencies"`
		AgentID      string                  `json:"agentId"`
		Erased       bool                    `json:"erased"`
		// The exchange's own original was deleted, as opposed to a memory it used.
		OriginalDeleted bool `json:"originalDeleted"`
	}
	turns, err := kernel.QueryDocuments[storedTurn](ctx, tx, `SELECT jsonb_build_object('response',response,'dependencies',dependencies,'agentId',agent_id,'erased',question='' AND answer='','originalDeleted',original_deleted) FROM
 (SELECT response,dependencies,agent_id,question,answer,created_at,id,
   request_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM sources s WHERE s.owner_id=t.owner_id AND s.connector IN ('desk','capture','desk-incomplete') AND lower(s.external_id)=t.request_id::text) AS original_deleted
  FROM desk_turns t WHERE owner_id=$1 AND conversation_id=$2 AND response IS NOT NULL ORDER BY created_at DESC,id DESC LIMIT $3) recent ORDER BY created_at,id`, string(scope.OwnerID), conversationID, limit)
	if err != nil {
		return out, err
	}
	var vault map[memory.ID]bool
	var allowed []bool
	if agentOverride != "" {
		var sets [][]memory.Ref
		for i, stored := range turns {
			if !stored.Erased && len(stored.Dependencies) > 0 {
				if sets == nil {
					sets = make([][]memory.Ref, len(turns))
				}
				sets[i] = stored.Dependencies
			}
		}
		if sets != nil {
			vault, err = memoryread.VaultRefsTx(ctx, tx, s.DB, scope.OwnerID, agentOverride, sets...)
			if err != nil {
				return out, err
			}
			// Grant checks can fall back to per-turn verification.
			allowed, _ = accessstore.VerifyReferenceSetsTx(ctx, tx, scope, agentOverride, PointerValue(thingID), sets)
		}
	}
	for i, stored := range turns {
		// A prior answer or receipt may quote any dependency. Withhold
		// the whole exchange from model history if its evidence is restricted.
		if len(memoryread.FilterVaultRefs(ctx, stored.Dependencies, vault)) != len(stored.Dependencies) {
			continue
		}
		turn := stored.Response.Turn
		agent := stored.AgentID
		if agentOverride != "" {
			agent = agentOverride
		}
		run := workspace.Run{AgentID: agent, ContextVersions: stored.Dependencies}
		if thingID != nil {
			run.ThingID = *thingID
		}
		if !stored.Erased && allowed != nil {
			turn.Outdated = len(stored.Dependencies) > 0 && !allowed[i]
		} else {
			RefreshDeskTurnTx(ctx, tx, scope, &turn, run, stored.Erased, stored.OriginalDeleted)
		}
		if !stored.Erased && !turn.Outdated && dependencies != nil {
			*dependencies = append(*dependencies, stored.Dependencies...)
		}
		out.Turns = append(out.Turns, turn)
	}
	if err := RefreshDeskReceiptUndoTx(ctx, tx, scope, out.Turns); err != nil {
		return out, err
	}
	return out, nil
}

// Erasure keeps its existing placeholders; changed dependencies preserve the
// owner's exchange and are replaced only when assembling model history.
func RefreshDeskTurnTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, turn *workspace.SecretaryTurn, run workspace.Run, erased, originalDeleted bool) {
	turn.Outdated = false
	if erased {
		turn.Reply = secretary.ErasedReply
		if originalDeleted {
			turn.Reply = secretary.DeletedReply
		}
		turn.Cards = []workspace.DeskCard{}
		return
	}
	turn.Outdated = len(run.ContextVersions) > 0 && accessstore.VerifyRunTx(ctx, tx, scope, run) != nil
}

// Receipts retain their original action metadata in storage. Undo is a live
// workspace property, resolved in one owner-scoped query for the whole read.
func RefreshDeskReceiptUndoTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, turns []workspace.SecretaryTurn) error {
	ids := []string{}
	seen := map[string]bool{}
	for _, turn := range turns {
		for i := range turn.Receipts {
			receipt := &turn.Receipts[i]
			receipt.Undone = false
			if receipt.ActionID != nil && !seen[*receipt.ActionID] {
				seen[*receipt.ActionID] = true
				ids = append(ids, *receipt.ActionID)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	undone, err := kernel.QueryDocuments[string](ctx, tx, "SELECT to_jsonb(id::text) FROM action_log WHERE owner_id=$1 AND id=ANY($2::uuid[]) AND undone_at IS NOT NULL", string(scope.OwnerID), ids)
	if err != nil {
		return err
	}
	byID := map[string]bool{}
	for _, id := range undone {
		byID[id] = true
	}
	for _, turn := range turns {
		for i := range turn.Receipts {
			receipt := &turn.Receipts[i]
			if receipt.ActionID != nil {
				receipt.Undone = byID[*receipt.ActionID]
			}
		}
	}
	return nil
}
