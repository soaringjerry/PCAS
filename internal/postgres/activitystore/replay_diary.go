package activitystore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace/activity"
	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

// UsageReplayDiary resolves a private receipt without loading the prompt,
// graph, ordinary memory references, or any tool outputs.
func (s *Activity) UsageReplayDiary(ctx context.Context, scope memory.Scope, usageID string, round int) (activity.ReplayDiary, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return activity.ReplayDiary{}, err
	}
	if !memory.ID(usageID).Valid() || round < 1 {
		return activity.ReplayDiary{}, memory.ErrInvalid
	}
	var result activity.ReplayDiary
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var traces, reads json.RawMessage
		err := tx.QueryRow(ctx, `SELECT p.request_meta->'toolTraces', c.result_receipt->'diaryRefs'
 FROM model_usage u
 JOIN model_calls c ON (c.owner_id,c.usage_id)=(u.owner_id,u.id)
 JOIN model_call_payloads p ON (p.owner_id,p.call_id)=(c.owner_id,c.id)
 WHERE u.owner_id=$1 AND u.id=$2
 AND c.input_manifest->>'version'='interactive-input-v1'
 AND c.result_receipt->>'kind'='interactive_invocation'
 AND c.result_receipt->>'invocationId'=c.id::text
 AND c.result_receipt->>'availableForApplication'='true'
 AND coalesce(c.actual_mode->>'inputDeleted','false')='false'
 AND c.result_receipt->'billing'->'toolTraces'=p.request_meta->'toolTraces'
 AND jsonb_typeof(c.result_receipt->'diaryRefs')='array'`, string(scope.OwnerID), usageID).Scan(&traces, &reads)
		if errors.Is(err, pgx.ErrNoRows) {
			return memory.ErrNotFound
		}
		if err != nil {
			return err
		}
		refs, err := activity.ReplayDiaryRefs(round, traces, reads)
		if err != nil {
			return err
		}
		result = activity.ReplayDiary{Round: round, Items: make([]activity.ReplayDiaryItem, 0, len(refs))}
		if len(refs) == 0 {
			return nil
		}

		// Keep the exact order and require every recorded version to be
		// currently visible. A changed entry invalidates the whole response.
		rows, err := tx.Query(ctx, `SELECT r.version, coalesce(cr.scope->>'source_title',''), cr.value #>> '{}', coalesce(cr.scope->>'self_kind','')
 FROM jsonb_array_elements($2::jsonb) WITH ORDINALITY AS d(ref,pos)
 JOIN self_memory_records r ON r.owner_id=$1 AND r.id=(d.ref->>'id')::uuid AND r.version=(d.ref->>'version')::bigint
 JOIN claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id)
 JOIN claim_revisions cr ON (cr.owner_id,cr.claim_id,cr.version)=(r.owner_id,r.id,r.version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 WHERE r.kind='claim' AND r.state='active' AND rv.state='active' AND cl.retired=''
 AND cr.predicate='self_memory' AND jsonb_typeof(cr.value)='string'
 AND r.privacy_drawer IN ('public','work')
 ORDER BY d.pos`, string(scope.OwnerID), kernel.JSON(refs))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item activity.ReplayDiaryItem
			var kind selfmemory.SelfKind
			if err := rows.Scan(&item.Version, &item.Title, &item.Text, &kind); err != nil {
				return err
			}
			if !kind.Valid() || strings.TrimSpace(item.Text) == "" {
				return memory.ErrNotFound
			}
			item.Title = contextbuilder.HideIdentifiers(item.Title)
			item.Text = contextbuilder.HideIdentifiers(item.Text)
			result.Items = append(result.Items, item)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(result.Items) != len(refs) {
			return memory.ErrNotFound
		}
		return nil
	})
	if err != nil {
		return activity.ReplayDiary{}, err
	}
	return result, nil
}
