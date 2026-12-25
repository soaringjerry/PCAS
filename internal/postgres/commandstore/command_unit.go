package commandstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/accessstore"
	"github.com/soaringjerry/PCAS/internal/postgres/actionlog"
	"github.com/soaringjerry/PCAS/internal/postgres/claimstore"
	"github.com/soaringjerry/PCAS/internal/postgres/intakestore"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/ownerstore"
	"github.com/soaringjerry/PCAS/internal/postgres/versionstore"
	"github.com/soaringjerry/PCAS/internal/postgres/workspacestore"
	"github.com/soaringjerry/PCAS/internal/postgres/workstore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/command"
	"github.com/soaringjerry/PCAS/internal/workspace/itemcommand"
	"github.com/soaringjerry/PCAS/internal/workspace/versioning"
)

// commandUnit is the storage of one workspace command. command.Apply
// decides; commandUnit reads and writes in the transaction of the command.
type commandUnit struct {
	meta  versioning.VersionMeta
	store *Commands
	tx    pgx.Tx
	scope memory.Scope
}

var _ command.Unit = (*commandUnit)(nil)

func (u *commandUnit) owner() string { return string(u.scope.OwnerID) }

func (u *commandUnit) RestoreMemory(ctx context.Context, id string) error {
	return restoreMemoryTx(ctx, u.tx, u.scope, id)
}

func (u *commandUnit) UndoEntityMerge(ctx context.Context, id string) error {
	return u.store.undoEntityCommandTx(ctx, u.tx, u.scope, id)
}

func (u *commandUnit) UndoAction(ctx context.Context, id string) error {
	return u.store.UndoActionTx(ctx, u.tx, u.scope, id)
}

func (u *commandUnit) MemoryCommand(ctx context.Context, c workspace.Command) error {
	if c.Type == "saveMCPMemory" {
		return u.saveMCPMemory(ctx, c)
	}
	if c.Type == "editMemory" && (c.BaseVersion != 0 || c.ExpectedClaimVersion != 0) {
		if !memory.ID(c.ID).Valid() {
			return memory.ErrInvalid
		}
		if err := intakestore.ActiveClaim(ctx, u.tx, u.scope, c.ID); err != nil {
			return err
		}
		next, write, err := versionstore.MergeRecordTx(ctx, u.tx, u.scope, versioning.Claim, c.ID, c.BaseVersion, c.ExpectedClaimVersion, "", c.Text, u.meta)
		if err != nil || !write {
			return err
		}
		c.Text = next
	}
	return u.store.MemoryCommandTx(ctx, u.tx, u.scope, c)
}

func (u *commandUnit) RunCommand(ctx context.Context, c workspace.Command) error {
	return u.store.RunCommandTx(ctx, u.tx, u.scope, c)
}

func (u *commandUnit) Deadline(ctx context.Context, id string) (string, int, error) {
	var claim string
	var version int
	err := u.tx.QueryRow(ctx, "SELECT claim_id::text,claim_version FROM deadlines WHERE owner_id=$1 AND id=$2", u.owner(), id).Scan(&claim, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", 0, memory.ErrNotFound
	}
	return claim, version, err
}

func (u *commandUnit) ActiveMemory(ctx context.Context, id string) error {
	return intakestore.ActiveClaim(ctx, u.tx, u.scope, id)
}

func (u *commandUnit) CompleteDeadline(ctx context.Context, claim string, version int, reason string) error {
	return workstore.CompleteDeadlineTx(ctx, u.tx, u.scope, claim, version, reason)
}

func (u *commandUnit) Agent(ctx context.Context, id string) (workspace.Agent, error) {
	return kernel.QueryDocument[workspace.Agent](ctx, u.tx, "SELECT document FROM workspace_agents WHERE owner_id=$1 AND id=$2", u.owner(), id)
}

func (u *commandUnit) Available(agent string) bool { return u.store.ModelAvailable(agent) }

func (u *commandUnit) SaveAgent(ctx context.Context, agent workspace.Agent) error {
	_, err := u.tx.Exec(ctx, "UPDATE workspace_agents SET document=$3 WHERE owner_id=$1 AND id=$2", u.owner(), agent.ID, kernel.JSON(agent))
	if err != nil {
		return err
	}
	if agent.Channel != "manual" {
		if toggler, ok := u.store.Models.(interface{ SetProviderEnabled(string, bool) error }); ok {
			_ = toggler.SetProviderEnabled(agent.ID, agent.Enabled)
		}
	}
	return nil
}

func (u *commandUnit) InitializeAgentMemories(ctx context.Context, agent string) error {
	return ownerstore.InitializeAgentMemoriesTx(ctx, u.tx, u.scope.OwnerID, agent)
}

func (u *commandUnit) Capture(ctx context.Context, request memory.IngestRequest) (memory.Ref, error) {
	in, err := u.store.IngestTx(ctx, u.tx, u.scope, request)
	return memory.Ref{ID: in.ID, Version: in.Version, Kind: memory.SourceKind}, err
}

func (u *commandUnit) Candidate(ctx context.Context, id string) (workspace.Candidate, error) {
	return kernel.QueryDocument[workspace.Candidate](ctx, u.tx, "SELECT document FROM capture_candidates WHERE owner_id=$1 AND id=$2", u.owner(), id)
}

func (u *commandUnit) SaveCandidate(ctx context.Context, candidate workspace.Candidate) error {
	return intakestore.SaveCandidate(ctx, u.tx, u.scope, candidate)
}

func (u *commandUnit) Origin(ctx context.Context) itemcommand.Origin {
	origin := itemcommand.Origin{Actor: kernel.ActorFromContext(ctx), Collected: ctx.Value(kernel.SecretaryHistoryKey{}) != nil}
	if original, ok := ctx.Value(kernel.SecretaryCreationKey{}).(workspace.SourceRef); ok {
		origin.SecretarySource = &original
		if log, ok := ctx.Value(actionlog.ActionLogKey{}).(actionlog.ActionLog); ok {
			origin.ActionID = log.ID
		}
	}
	return origin
}

func (u *commandUnit) Actor(ctx context.Context) string { return kernel.ActorFromContext(ctx) }

func (u *commandUnit) ItemExists(ctx context.Context, id string) (bool, error) {
	var exists bool
	err := u.tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM work_items WHERE owner_id=$1 AND id=$2)", u.owner(), id).Scan(&exists)
	return exists, err
}

func (u *commandUnit) ItemBase(ctx context.Context, id string, base, expected int) (versioning.VersionEntry, error) {
	return versionstore.ItemBaseTx(ctx, u.tx, u.scope, id, base, expected)
}
func (u *commandUnit) MergeOrRecordConflict(ctx context.Context, base versioning.VersionEntry, current, incoming workspace.Item, summary string) (workspace.Item, error) {
	meta := u.meta
	if summary != "" {
		meta.Reason = summary
	}
	return versionstore.MergeOrRecordConflict(ctx, u.tx, u.scope, base, current, incoming, meta)
}

func (u *commandUnit) SaveAction(ctx context.Context, item workspace.Item, summary string) error {
	if u.meta.Actor == "mcp" {
		summary = u.meta.Reason
	}
	if summary != "" {
		if err := kernel.SetVersionMetaTx(ctx, u.tx, u.meta.Actor, summary, u.meta.TriggerQuote, u.meta.TriggerSourceID, u.meta.TriggerTurnID); err != nil {
			return err
		}
	}
	return u.store.SaveAction(ctx, u.tx, u.scope, item, summary)
}

func (u *commandUnit) ItemUse(ctx context.Context, id string) (children, running bool, err error) {
	err = u.tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_items WHERE owner_id=$1 AND project_id=$2),
		EXISTS(SELECT 1 FROM agent_runs WHERE owner_id=$1 AND thing_id=$2 AND status='running')`, u.owner(), id).Scan(&children, &running)
	return children, running, err
}

func (u *commandUnit) DeleteItem(ctx context.Context, item workspace.Item) error {
	return u.store.deleteItemTx(ctx, u.tx, u.scope, item)
}

func (u *commandUnit) Document(ctx context.Context, id string) (workspace.Doc, error) {
	return kernel.QueryDocument[workspace.Doc](ctx, u.tx, "SELECT document FROM work_documents WHERE owner_id=$1 AND id=$2", u.owner(), id)
}

func (u *commandUnit) DocumentExists(ctx context.Context, id string) (bool, error) {
	var exists bool
	err := u.tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM work_documents WHERE owner_id=$1 AND id=$2)", u.owner(), id).Scan(&exists)
	return exists, err
}

func (u *commandUnit) DeleteDocument(ctx context.Context, id string) error {
	_, err := u.tx.Exec(ctx, "DELETE FROM work_documents WHERE owner_id=$1 AND id=$2", u.owner(), id)
	return err
}

func (u *commandUnit) SaveDoc(ctx context.Context, doc workspace.Doc) error {
	return workspacestore.SaveDoc(ctx, u.tx, u.scope, doc)
}

func (u *commandUnit) Settings(ctx context.Context) (workspace.Settings, error) {
	return kernel.QueryDocument[workspace.Settings](ctx, u.tx, "SELECT settings FROM workspace_owners WHERE owner_id=$1", u.owner())
}

func (u *commandUnit) SaveSettings(ctx context.Context, settings workspace.Settings) error {
	_, err := u.tx.Exec(ctx, "UPDATE workspace_owners SET settings=$2 WHERE owner_id=$1", u.owner(), kernel.JSON(settings))
	return err
}

func (u *commandUnit) RefreshTaskPlans(ctx context.Context) error {
	return workstore.RefreshTaskPlansTx(ctx, u.tx, u.scope)
}

func (u *commandUnit) ToggleExclusion(ctx context.Context, item, memory string) error {
	tag, err := u.tx.Exec(ctx, "DELETE FROM context_exclusions WHERE owner_id=$1 AND thing_id=$2 AND memory_id=$3", u.owner(), item, memory)
	if err != nil || tag.RowsAffected() > 0 {
		return err
	}
	_, err = u.tx.Exec(ctx, "INSERT INTO context_exclusions(owner_id,thing_id,memory_id) VALUES($1,$2,$3)", u.owner(), item, memory)
	return err
}

func (u *commandUnit) SetSampleState(ctx context.Context, id, state string) (bool, error) {
	tag, err := u.tx.Exec(ctx, "UPDATE training_samples SET state=$3 WHERE owner_id=$1 AND id=$2 AND (NOT stale OR $3!='included')", u.owner(), id, state)
	return err == nil && tag.RowsAffected() > 0, err
}

func (u *commandUnit) RetryJob(ctx context.Context, id string) (bool, error) {
	// Jobs blocked before invalid results were discarded can still have a
	// cached response. Read the old code under the lock before clearing it.
	var code string
	err := u.tx.QueryRow(ctx, `SELECT error_code FROM memory_jobs
 WHERE owner_id=$1 AND id=$2 AND state IN ('failed','blocked') FOR UPDATE`, u.owner(), id).Scan(&code)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := u.store.Journal().DiscardInvalidResultTx(ctx, u.tx, u.scope.OwnerID, memory.ID(id), code); err != nil {
		return false, err
	}
	_, err = u.tx.Exec(ctx, "UPDATE memory_jobs SET state='queued',attempts=0,error_code='',available_at=now(),updated_at=now() WHERE owner_id=$1 AND id=$2", u.owner(), id)
	return err == nil, err
}

func (u *commandUnit) DismissJob(ctx context.Context, id string) (bool, error) {
	tag, err := u.tx.Exec(ctx, `UPDATE memory_jobs
 SET state='done',error_code='dismissed_by_user',lease_token=NULL,lease_until=NULL,updated_at=now()
 WHERE owner_id=$1 AND id=$2 AND (state IN ('failed','blocked') OR (state='queued' AND attempts>0 AND error_code<>''))`, u.owner(), id)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() > 0 {
		_, _ = u.tx.Exec(ctx, "DELETE FROM background_job_deferrals WHERE job_id=$1", id)
		return true, nil
	}
	return false, nil
}

func (u *commandUnit) AuthorizeRecovery(ctx context.Context, job, request string) error {
	return u.store.Journal().AuthorizeRecoveryTx(ctx, u.tx, u.scope.OwnerID, memory.ID(job), request)
}

func (w *commandUnit) Remember(ctx context.Context, text, nature, projectID string, source workspace.SourceRef) (string, error) {
	ref, err := w.store.RememberTx(ctx, w.tx, w.scope, claimstore.Statement{Text: text, Nature: nature, ProjectID: projectID, Source: memory.Ref{ID: memory.ID(source.SourceID), Version: source.Version, Kind: memory.SourceKind}})
	return string(ref.ID), err
}

func (w *commandUnit) Item(ctx context.Context, id string) (workspace.Item, error) {
	return itemstore.GetItem(ctx, w.tx, w.scope, id)
}

func (w *commandUnit) SaveItem(ctx context.Context, item workspace.Item) error {
	return itemstore.SaveItem(ctx, w.tx, w.scope, item)
}

func (e *commandUnit) Location(ctx context.Context) (*time.Location, error) {
	settings, err := kernel.QueryDocument[workspace.Settings](ctx, e.tx, "SELECT settings FROM workspace_owners WHERE owner_id=$1", string(e.scope.OwnerID))
	if err != nil {
		return nil, err
	}
	loc, err := time.LoadLocation(settings.Timezone)
	if err != nil {
		loc = time.UTC
	}
	return loc, nil
}

func (u *commandUnit) CopyFieldSources(ctx context.Context, id, from, to string) error {
	return accessstore.CopyArtifactFieldsTx(ctx, u.tx, u.scope, []string{id}, []string{id}, from, to)
}

func (u *commandUnit) DependentTasks(ctx context.Context, id string) ([]workspace.Item, error) {
	return kernel.QueryDocuments[workspace.Item](ctx, u.tx, `SELECT document FROM work_items WHERE owner_id=$1 AND kind='task' AND document->'dependsOn' ? $2 ORDER BY id`, u.owner(), id)
}
