package commandstore

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/actionlog"
	"github.com/soaringjerry/PCAS/internal/postgres/claimstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/postgres/sourcestore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/command"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
)

type mcpContextKey struct{}

// MCPWrite carries a transaction-local authorization check and the ID of
// a newly saved memory. Neither is part of the public command wire format.
type MCPWrite struct {
	Check    func(context.Context, pgx.Tx) error
	MemoryID string
}

func WithMCPWrite(ctx context.Context, write *MCPWrite) context.Context {
	return context.WithValue(ctx, mcpContextKey{}, write)
}

func (u *commandUnit) saveMCPMemory(ctx context.Context, c workspace.Command) error {
	write, ok := ctx.Value(mcpContextKey{}).(*MCPWrite)
	if !ok || u.meta.Actor != "mcp" {
		return memory.ErrForbidden
	}
	pol, _, err := memoryread.ReadMemoryPolicyTx(ctx, u.tx, u.scope.OwnerID)
	if err != nil {
		return err
	}
	_, minimum, _ := memorypolicy.ScoreSensitivity(memorypolicy.SensitivityInput{Text: c.Text, Thresholds: pol.Sensitivity.DrawerThresholds})
	if memorypolicy.DrawerRank(c.Drawer) < memorypolicy.DrawerRank(minimum) {
		return memory.ErrForbidden
	}
	source, err := u.Capture(ctx, memory.IngestRequest{Connector: "mcp", ExternalID: c.RequestID, ExternalVersion: "1", Text: c.Text, MediaType: "text/plain"})
	if err != nil {
		return err
	}
	ref, err := u.store.RememberTx(ctx, u.tx, u.scope, claimstore.Statement{
		Source: source, Text: c.Text, ProjectID: c.ProjectID, Nature: c.Kind, Actor: "mcp", Structured: true, Subject: "owner", SubjectType: "self", Confirmation: "candidate",
	})
	if err != nil {
		return err
	}
	// A redirected or deduplicated claim belongs to an earlier action.
	var fresh bool
	if err := u.tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM evidence WHERE owner_id=$1 AND target_id=$2 AND source_id=$3 AND target_version=1)`, u.owner(), string(ref.ID), string(source.ID)).Scan(&fresh); err != nil {
		return err
	}
	if !fresh {
		return memory.ErrConflict
	}
	if _, err := u.tx.Exec(ctx, `UPDATE owner_memory_records SET privacy_drawer=$4
 WHERE owner_id=$1 AND id IN ($2,$3) AND NOT privacy_manual`, u.owner(), string(ref.ID), string(source.ID), c.Drawer); err != nil {
		return err
	}
	write.MemoryID = string(ref.ID)
	change := actionlog.ActionChange{Table: "mcp_memory", ID: string(ref.ID), Before: kernel.JSON(source)}
	_, err = u.tx.Exec(ctx, `SELECT set_config('pcas.action_changes',(current_setting('pcas.action_changes')::jsonb || $1::jsonb)::text,true)`, kernel.JSON([]actionlog.ActionChange{change}))
	return err
}

func (u undoUnit) UndoMCPMemory(ctx context.Context, c command.Change) error {
	var source memory.Ref
	if json.Unmarshal(c.Before, &source) != nil || !source.ID.Valid() || source.Kind != memory.SourceKind || source.Version != 1 {
		return memory.ErrInvalid
	}
	ids := []string{string(source.ID), c.ID}
	tag, err := u.tx.Exec(ctx, `UPDATE owner_memory_records r SET state='withdrawn',updated_at=now()
 WHERE r.owner_id=$1 AND r.id=ANY($2::uuid[]) AND r.version=1 AND r.state='active' AND NOT r.privacy_manual
 AND EXISTS(SELECT 1 FROM record_versions v WHERE v.owner_id=r.owner_id AND v.record_id=r.id AND v.version=1 AND v.actor='mcp')
 AND NOT EXISTS(SELECT 1 FROM evidence e WHERE e.owner_id=$1 AND e.source_id=$3 AND e.target_id<>$4)`, u.owner(), ids, string(source.ID), c.ID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 2 {
		return workspace.ErrChangedSince
	}
	for _, id := range ids {
		if err := sourcestore.InvalidateTx(ctx, u.tx, u.scope, id); err != nil {
			return err
		}
	}
	_, err = u.tx.Exec(ctx, `UPDATE record_versions SET state='withdrawn' WHERE owner_id=$1 AND record_id=ANY($2::uuid[])`, u.owner(), ids)
	return err
}
