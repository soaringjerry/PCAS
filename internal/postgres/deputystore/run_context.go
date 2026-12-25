package deputystore

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/accessstore"
	"github.com/soaringjerry/PCAS/internal/postgres/intakestore"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/retrieval"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/deputy"
)

// RunContextKey holds the deputy.Prepared retrieval of a run request.
type RunContextKey struct{}

// Resolve references and perform semantic retrieval before Execute takes the
// owner lock. All selected versions and current documents are rechecked inside
// the transaction; this snapshot never grants access by itself.
func (s *Deputy) PrepareRunContext(ctx context.Context, scope memory.Scope, c workspace.Command, recall retrieval.QueryEmbed) (context.Context, error) {
	ctx = modelcall.IndependentRunContext(ctx)
	if len(c.DeskTurnIDs) > deputy.HistoryTurns {
		return ctx, memory.ErrInvalid
	}
	history := []deputy.Turn{}
	var query string
	projectID := c.ProjectID
	var plan memory.QueryPlan
	ready := false
	var thingID string
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		agent, err := kernel.QueryDocument[workspace.Agent](ctx, tx, "SELECT document FROM workspace_agents WHERE owner_id=$1 AND id=$2", string(scope.OwnerID), c.AgentID)
		if err != nil {
			return err
		}
		if !agent.Enabled {
			return memory.ErrForbidden
		}
		if c.Type == "delegateTask" && (agent.Channel == "manual" || !s.ModelAvailable(agent.ID)) {
			return memory.ErrUnavailable
		}
		item := workspace.Item{ID: c.ID, Kind: "task", ProjectID: c.ProjectID}
		if c.Type == "requestRun" {
			item, err = itemstore.GetItem(ctx, tx, scope, c.ThingID)
			if err != nil {
				return err
			}
		}
		thingID = item.ID
		settings, err := kernel.QueryDocument[workspace.Settings](ctx, tx, "SELECT settings FROM workspace_owners WHERE owner_id=$1", string(scope.OwnerID))
		if err != nil {
			return err
		}
		plan = memory.PlanQuery(c.Prompt, s.BusinessNow(), settings.Location())
		u, err := s.StartUseContextTx(ctx, tx, scope)
		if err != nil {
			return err
		}
		ready = u.Ready
		history, err = s.readRunHistoryTx(ctx, tx, scope, c, item)
		if err != nil {
			return err
		}
		var requested *workspace.Item
		var docs []workspace.Doc
		if c.Type == "requestRun" {
			item, _, err = accessstore.SanitizeItemTx(ctx, tx, scope, c.AgentID, item, s.DB)
			if err != nil {
				return err
			}
			projectID = item.ProjectID
			if item.Kind == "project" {
				projectID = item.ID
			}
			requested = &item
			docs, _, err = s.currentRunDocsTx(ctx, tx, scope, item, c.AgentID)
			if err != nil {
				return err
			}
		}
		query = deputy.PreparedQuery(c.Prompt, requested, docs, history)
		if err := overflowEvent(ctx, tx, scope, "retrieval_query_bytes", len(query)-len(contextbuilder.Tail(query, deputy.HistoryBytes))); err != nil {
			return err
		}
		query = contextbuilder.Tail(query, deputy.HistoryBytes)
		return nil
	}); err != nil {
		return ctx, err
	}
	request := memory.RecallRequest{Team: &memory.TeamRecall{Text: query, Plan: plan, ThingID: &thingID, ProjectID: &projectID, RankFusion: ready, SkipEvidence: true}, Query: query, Mode: memory.Continue, Budget: memory.Budget{Candidates: 100, Tokens: 10000, Edges: 30, Hops: 1}}
	if projectID != "" {
		request.Context.Objects = []memory.ID{memory.ID(projectID)}
	}
	result, err := s.RecallWith(ctx, memory.Scope{OwnerID: scope.OwnerID, PrincipalID: c.AgentID, Team: true}, request, recall)
	if err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, RunContextKey{}, deputy.Prepared{Plan: plan, Refs: result.Memories, Excerpts: result.Excerpts}), nil
}

// Documents are read again inside runCommandTx. A prepared retrieval snapshot
// must never override the owner's current writing or the destination's grants.
func (s *Deputy) currentRunDocsTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, item workspace.Item, agent string) ([]workspace.Doc, []memory.Ref, error) {
	project := item.ProjectID
	if item.Kind == "project" {
		project = item.ID
	}
	docs, err := kernel.QueryDocuments[workspace.Doc](ctx, tx, "SELECT d.document FROM work_documents d JOIN work_items w ON(w.owner_id,w.id)=(d.owner_id,d.thing_id) WHERE d.owner_id=$1 AND (w.id=$2 OR w.id=nullif($3,'')::uuid OR w.project_id=nullif($3,'')::uuid) ORDER BY d.document->>'updatedAt' DESC,d.id", string(scope.OwnerID), item.ID, project)
	if err != nil {
		return nil, nil, err
	}
	permitted := []workspace.Doc{}
	refs := []memory.Ref{}
	for _, doc := range docs {
		if doc.RunID != "" {
			run, err := kernel.QueryDocument[workspace.Run](ctx, tx, "SELECT document FROM agent_runs WHERE owner_id=$1 AND id=$2", string(scope.OwnerID), doc.RunID)
			if err != nil {
				if err == memory.ErrNotFound {
					continue
				}
				return nil, nil, err
			}
			run.AgentID = agent
			if accessstore.VerifyRunForItemTx(ctx, tx, scope, run, &item) != nil {
				continue
			}
			vault, err := memoryread.VaultRefsTx(ctx, tx, s.DB, scope.OwnerID, agent, run.ContextVersions)
			if err != nil {
				return nil, nil, err
			}
			if len(memoryread.FilterVaultRefs(ctx, run.ContextVersions, vault)) != len(run.ContextVersions) {
				continue
			}
			refs = append(refs, run.ContextVersions...)
		}
		permitted = append(permitted, doc)
	}
	return permitted, kernel.UniqueRefs(refs), nil
}

// Automatic history is constrained to the server-selected conversation. Manual
// IDs retain their existing owner/agent boundary. Re-read under the owner lock
// so an earlier prepared snapshot cannot resurrect an erased answer.
func (s *Deputy) readRunHistoryTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, c workspace.Command, item workspace.Item) ([]deputy.Turn, error) {
	automatic, auto := ctx.Value(kernel.DelegateHistoryKey{}).(intakestore.DelegateHistoryContext)
	history := []deputy.Turn{}
	for _, id := range c.DeskTurnIDs {
		if !memory.ID(id).Valid() {
			return nil, memory.ErrInvalid
		}
		// The team shares the owner's conversation: a manual handoff may carry
		// turns held with any agent, as the automatic one does.
		boundary := "$3::text=$3::text"
		target := c.AgentID
		if auto {
			if !kernel.OneOf(id, automatic.IDs...) {
				return nil, memory.ErrForbidden
			}
			boundary = "conversation_id=$3"
			target = automatic.ConversationID
		}
		var turn deputy.Turn
		if err := tx.QueryRow(ctx, "SELECT question,answer,dependencies,coalesce(request_id::text,'') FROM desk_turns WHERE owner_id=$1 AND id=$2 AND "+boundary, string(scope.OwnerID), id, target).Scan(&turn.Question, &turn.Answer, &turn.Refs, &turn.RequestID); err != nil {
			return nil, memory.ErrNotFound
		}
		if turn.Question == "" && turn.Answer == "" {
			continue
		}
		vault, err := memoryread.VaultRefsTx(ctx, tx, s.DB, scope.OwnerID, c.AgentID, turn.Refs)
		if err != nil {
			return nil, err
		}
		if len(memoryread.FilterVaultRefs(ctx, turn.Refs, vault)) != len(turn.Refs) {
			continue
		}
		turn.Outdated = accessstore.VerifyRunForItemTx(ctx, tx, scope, workspace.Run{AgentID: c.AgentID, ContextVersions: turn.Refs}, &item) != nil
		if turn.Outdated {
			turn.Answer = intakestore.OutdatedDeskAnswer
		}
		history = append(history, turn)
	}
	return history, nil
}

// overflowEvent records the count of what did not fit in a run, by reason.
// A count of zero records nothing.
func overflowEvent(ctx context.Context, tx pgx.Tx, scope memory.Scope, reason string, count int) error {
	if count <= 0 {
		return nil
	}
	return kernel.StageEvent(ctx, tx, scope.OwnerID, "deputy", "overflow", reason, count)
}
