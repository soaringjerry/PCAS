package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/actionlog"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/selfstore"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace/butler"
	sm "github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

const butlerSelect = `SELECT id::text,kind,state,revision,callback_token,dedup_key,
 coalesce(source_id::text,''),coalesce(source_version,0),coalesce(deadline_id::text,''),
 account_email,from_header,recipient,subject,thread_id,in_reply_to_message_id,references_header,
 revision_request,draft_body,rationale,expires_or_due_at,sent_message_id,last_error,telegram_chat_id,
 telegram_message_id,edit_prompt_id,created_at,updated_at,approved_at,executed_at
 FROM butler_actions b WHERE owner_id=$1`

// A pending card becomes obsolete when the source changes, its deadline
// closes, or the same account imports a newer message in that thread.
const vaultButlerInput = `(owner_has_vault_records(b.owner_id) AND EXISTS(SELECT 1 FROM owner_vault_refs v WHERE v.owner_id=b.owner_id AND v.id IN (b.source_id,b.claim_id)))`
const currentButlerInput = " NOT " + vaultButlerInput + ` AND (b.source_id IS NULL OR EXISTS(
 SELECT 1 FROM owner_memory_records r JOIN record_versions v
 ON (v.owner_id,v.record_id,v.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN source_contexts sc ON (sc.owner_id,sc.source_id,sc.source_version)=(r.owner_id,r.id,r.version)
 WHERE (r.owner_id,r.id,r.version)=(b.owner_id,b.source_id,b.source_version)
 AND r.state='active' AND v.state='active'
 AND (b.deadline_id IS NOT NULL OR NOT EXISTS(
 SELECT 1 FROM source_contexts newer JOIN owner_memory_records nr
 ON (nr.owner_id,nr.id,nr.version)=(newer.owner_id,newer.source_id,newer.source_version)
 JOIN record_versions nv ON (nv.owner_id,nv.record_id,nv.version)=(nr.owner_id,nr.id,nr.version)
 WHERE sc.conversation_key<>'' AND (newer.owner_id,newer.conversation_key,newer.branch)=(sc.owner_id,sc.conversation_key,sc.branch)
 AND nr.state='active' AND nv.state='active'
 AND (coalesce(nv.expressed_at,nv.recorded_at),nv.recorded_at,nr.id)>(coalesce(v.expressed_at,v.recorded_at),v.recorded_at,r.id)
 ))))
 AND (b.deadline_id IS NULL OR EXISTS(
 SELECT 1 FROM deadlines d JOIN owner_memory_records r ON (r.owner_id,r.id,r.version)=(d.owner_id,d.claim_id,d.claim_version)
 JOIN owner_claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id)
 JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
 WHERE (d.owner_id,d.id,d.at)=(b.owner_id,b.deadline_id,b.expires_or_due_at)
 AND r.state='active' AND cl.retired='' AND claim_source_is_current(r.owner_id,r.id,r.version,now())
 AND NOT(coalesce(c.scope->>'deadline_completed','false')='true' AND coalesce(c.scope->>'deadline_completed_version','')=c.version::text)
 ))`

func scanButler(row pgx.Row) (butler.Action, error) {
	var a butler.Action
	err := row.Scan(&a.ID, &a.Kind, &a.State, &a.Revision, &a.Token, &a.DedupKey, &a.SourceID, &a.SourceVersion, &a.DeadlineID,
		&a.AccountEmail, &a.From, &a.Recipient, &a.Subject, &a.ThreadID, &a.InReplyTo, &a.References, &a.Rewrite, &a.Body, &a.Rationale, &a.Due,
		&a.SentID, &a.LastError, &a.ChatID, &a.MessageID, &a.EditPrompt, &a.CreatedAt, &a.UpdatedAt, &a.ApprovedAt, &a.ExecutedAt)
	return a, err
}

func (s *Store) ListButler(ctx context.Context, scope memory.Scope) ([]butler.Action, error) {
	return s.butlerRows(ctx, scope, " ORDER BY (b.state IN ('draft','awaiting_approval','approved','sending','failed','uncertain')) DESC, b.created_at DESC, b.id LIMIT 200")
}

func (s *Store) PendingButler(ctx context.Context, scope memory.Scope) ([]butler.Action, error) {
	return s.butlerRows(ctx, scope, " AND "+currentButlerInput+" AND state=$2 AND telegram_message_id=0 ORDER BY created_at,id LIMIT 5", butler.Awaiting)
}

func (s *Store) butlerRows(ctx context.Context, scope memory.Scope, filter string, args ...any) ([]butler.Action, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, butlerSelect+filter, append([]any{string(scope.OwnerID)}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	actions := []butler.Action{}
	for rows.Next() {
		a, err := scanButler(rows)
		if err != nil {
			return nil, err
		}
		actions = append(actions, a)
	}
	return actions, rows.Err()
}

func (s *Store) ChangeButler(ctx context.Context, scope memory.Scope, k butler.Key, change butler.Mutation) (butler.Action, error) {
	var a butler.Action
	if err := kernel.RequireOwner(scope); err != nil {
		return a, err
	}
	owner := string(scope.OwnerID)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var err error
		if k.EditPrompt > 0 && k.ChatID != "" {
			a, err = scanButler(tx.QueryRow(ctx, butlerSelect+" AND "+currentButlerInput+` AND telegram_chat_id=$2 AND edit_prompt_id=$3 FOR UPDATE`, owner, k.ChatID, k.EditPrompt))
		} else {
			a, err = scanButler(tx.QueryRow(ctx, butlerSelect+` AND callback_token=$2 AND (state=$3 OR (`+currentButlerInput+`)) FOR UPDATE OF b`, owner, k.Token, butler.Sending))
		}
		if errors.Is(err, pgx.ErrNoRows) {
			if k.Token != "" {
				var blocked bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM butler_actions b WHERE owner_id=$1 AND callback_token=$2 AND `+vaultButlerInput+")", owner, k.Token).Scan(&blocked); err != nil {
					return err
				}
				if blocked {
					return butler.ErrVaultOutboundBlocked
				}
			}
			return memory.ErrConflict
		}
		if err != nil {
			return err
		}
		beforeBody := a.Body
		beforeRewrite := a.Rewrite
		beforeState := a.State
		item, err := change(&a)
		if err != nil {
			return err
		}
		if a.Rewrite != "" {
			if err := kernel.Enqueue(ctx, tx, scope.OwnerID, memory.ID(a.SourceID), a.SourceVersion, a.RewriteStage()); err != nil {
				return err
			}
		}
		if (a.Rewrite != "" && a.Rewrite != beforeRewrite) ||
			(a.State == butler.Approved && a.Body != beforeBody) ||
			(beforeState == butler.Awaiting && a.State == butler.Ignored) {
			rewriteNote := ""
			if a.Rewrite != beforeRewrite {
				rewriteNote = a.Rewrite
			}
			if note, ok := sm.BuildButlerTasteNote(a.ID, a.Subject, beforeBody, a.Body, rewriteNote, string(a.State)); ok {
				_ = selfstore.RecordFeedbackTasteTx(ctx, tx, scope.OwnerID, note)
			}
		}
		if item != nil {
			if _, err = tx.Exec(ctx, "UPDATE workspace_owners SET revision=revision+1 WHERE owner_id=$1", owner); err != nil {
				return err
			}
			logCtx := actionlog.WithActionLog(ctx, a.ID, "command", "", item.Title)
			if err = actionlog.BeginActionLogTx(logCtx, tx); err != nil {
				return err
			}
			if err = itemstore.SaveItem(logCtx, tx, scope, *item); err != nil {
				return err
			}
			if err = actionlog.FlushActionLog(logCtx, tx, scope); err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx, `UPDATE butler_actions SET state=$3,revision=$4,callback_token=$5,draft_body=$6,
 sent_message_id=$7,last_error=$8,telegram_chat_id=$9,telegram_message_id=$10,edit_prompt_id=$11,
 approved_at=$12,executed_at=$13,revision_request=$14,updated_at=now() WHERE owner_id=$1 AND id=$2 RETURNING updated_at`,
			owner, a.ID, a.State, a.Revision, a.Token, a.Body, a.SentID, a.LastError, a.ChatID, a.MessageID, a.EditPrompt, a.ApprovedAt, a.ExecutedAt, a.Rewrite).Scan(&a.UpdatedAt)
	})
	return a, err
}

func (s *Store) ReadRewrite(ctx context.Context, j worker.Job, id string) (butler.Action, error) {
	a, err := scanButler(s.Pool.QueryRow(ctx, butlerSelect+" AND "+currentButlerInput+` AND id=$2 AND source_id=$3 AND source_version=$4`, string(j.OwnerID), id, string(j.Record.ID), j.Record.Version))
	if errors.Is(err, pgx.ErrNoRows) {
		return butler.Action{}, nil
	}
	return a, err
}

func (s *Store) FinishRewrite(ctx context.Context, j worker.Job, expected butler.Key, a butler.Action) error {
	return kernel.BackgroundResultTx(ctx, s.Pool, j.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, j); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `WITH pending AS (
 SELECT id FROM butler_actions b WHERE owner_id=$1 AND id=$2 AND revision=$3 AND callback_token=$4 AND state=$5 AND `+currentButlerInput+` FOR UPDATE OF b)
 UPDATE butler_actions SET draft_body=$6,state=$7,revision_request=$10,last_error=$8,callback_token=$9,updated_at=now()
 WHERE owner_id=$1 AND id IN (SELECT id FROM pending)`, string(j.OwnerID), expected.ID, expected.Revision, expected.Token, butler.Draft, a.Body, a.State, a.LastError, a.Token, a.Rewrite)
		if err != nil {
			return err
		}
		return kernel.Acknowledge(ctx, tx, j)
	})
}
