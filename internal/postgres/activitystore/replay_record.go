package activitystore

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace/activity"
)

type replaySelection struct {
	ref                 memory.Ref
	key, drawer, source string
}

type replayIndex struct {
	owner, usage memory.ID
	inspect      bool
	entries      []replaySelection
}

// Row numbers can change after a correction or reclassification. This
// selector stays bound to the invocation, version, drawer and access path.
// It is only a lookup key into a freshly authorized set, never a capability.
func (idx *replayIndex) bind(ref memory.Ref, drawer, source string) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%s/%s/%d/%s/%s", idx.owner, idx.usage, ref.Kind, ref.ID, ref.Version, drawer, source)))
	key := fmt.Sprintf("%x", digest[:16])
	if idx.inspect {
		idx.entries = append(idx.entries, replaySelection{ref: ref, key: key, drawer: drawer, source: source})
	}
	return key
}

func replayGuardView(b activity.ObserveReplayBundle, entries []replaySelection, drawer string) activity.ReplayGuard {
	list := activity.ReplayGuard{Drawer: drawer, Items: []activity.ReplayGuardItem{}}
	for _, block := range b.PrivacyBlocks {
		if block.Drawer == drawer {
			list.RecordedCount, list.CurrentCount = block.RecordedCount, block.CurrentCount
		}
	}
	seen := make(map[string]bool)
	for _, entry := range entries {
		if entry.drawer != drawer || seen[entry.key] || entry.source == "" ||
			entry.source == "current" && list.CurrentCount == 0 || entry.source == "recorded" && list.RecordedCount == 0 {
			continue
		}
		list.Items = append(list.Items, activity.ReplayGuardItem{DetailKey: entry.key, Kind: string(entry.ref.Kind), Source: entry.source})
		seen[entry.key] = true
	}
	return list
}

func (s *Activity) UsageReplayGuard(ctx context.Context, scope memory.Scope, usageID, drawer string) (activity.ReplayGuard, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return activity.ReplayGuard{}, err
	}
	if drawer != "vault" && drawer != "private" {
		return activity.ReplayGuard{}, memory.ErrInvalid
	}
	var list activity.ReplayGuard
	err := s.withReplayInput(ctx, scope, usageID, true, func(_ pgx.Tx, in activity.ReplayInput, entries []replaySelection) error {
		list = replayGuardView(activity.BuildReplayBundle(in), entries, drawer)
		return nil
	})
	return list, err
}

func (s *Activity) UsageReplayMemory(ctx context.Context, scope memory.Scope, usageID string, req activity.ReplayRecordRequest) (activity.ReplayRecord, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return activity.ReplayRecord{}, err
	}
	if !req.Valid() {
		return activity.ReplayRecord{}, memory.ErrInvalid
	}
	var out activity.ReplayRecord
	err := s.withReplayInput(ctx, scope, usageID, true, func(tx pgx.Tx, in activity.ReplayInput, entries []replaySelection) error {
		i := slices.IndexFunc(entries, func(e replaySelection) bool { return e.key == req.DetailKey })
		if i < 0 {
			return memory.ErrNotFound
		}
		entry := entries[i]
		b := activity.BuildReplayBundle(in)
		if entry.drawer == "private" && !req.Reveal {
			return memory.ErrForbidden
		}
		if entry.source != "" {
			if !req.Reveal {
				return memory.ErrForbidden
			}
			items := replayGuardView(b, entries, entry.drawer).Items
			if !slices.ContainsFunc(items, func(item activity.ReplayGuardItem) bool { return item.DetailKey == entry.key }) {
				return memory.ErrNotFound
			}
		} else if !slices.ContainsFunc(b.WithGraphKeys().MemoryDetails, func(item activity.ReplayMemoryDetail) bool {
			return item.Status == "visible" && item.DetailKey == entry.key
		}) {
			return memory.ErrNotFound
		}
		var err error
		out, err = readReplayRecordTx(ctx, tx, scope.OwnerID, entry)
		return err
	})
	if err != nil {
		return activity.ReplayRecord{}, err
	}
	return out, nil
}

// The replay projection already verified the effective drawer, dependency
// state and current version in this transaction. Never read stored prompt
// text, tool output, previous revisions or another record as a fallback.
func readReplayRecordTx(ctx context.Context, tx pgx.Tx, owner memory.ID, entry replaySelection) (activity.ReplayRecord, error) {
	ref := entry.ref
	out := activity.ReplayRecord{Kind: string(ref.Kind), Version: ref.Version, Drawer: entry.drawer}
	err := tx.QueryRow(ctx, `SELECT coalesce(sv.title,''),coalesce(CASE r.kind
    WHEN 'source' THEN sv.body
    WHEN 'claim' THEN cr.value #>> '{}'
    WHEN 'entity' THEN ev.name
    WHEN 'chunk' THEN ch.body
    WHEN 'episode' THEN ep.title
    WHEN 'summary' THEN dv.body
 END,'')
 FROM owner_memory_records r
 JOIN record_versions v ON (v.owner_id,v.record_id,v.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN source_versions sv ON (sv.owner_id,sv.source_id,sv.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN claim_revisions cr ON (cr.owner_id,cr.claim_id,cr.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN chunks ch ON (ch.owner_id,ch.id,ch.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN episodes ep ON (ep.owner_id,ep.id,ep.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN derived_views dv ON (dv.owner_id,dv.id,dv.version)=(r.owner_id,r.id,r.version) AND NOT dv.stale
 WHERE r.owner_id=$1 AND r.id=$2 AND r.kind=$3 AND r.version=$4 AND r.state='active' AND v.state='active'`,
		owner, ref.ID, ref.Kind, ref.Version).Scan(&out.Title, &out.Text)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && out.Title == "" && out.Text == "" {
		return activity.ReplayRecord{}, memory.ErrNotFound
	}
	if err != nil {
		return activity.ReplayRecord{}, err
	}
	out.Title, out.Text = contextbuilder.HideIdentifiers(out.Title), contextbuilder.HideIdentifiers(out.Text)
	if ref.Kind == memory.ClaimKind {
		out.Sources, err = replayRecordSourcesTx(ctx, tx, owner, ref)
	}
	return out, err
}

// Opening one record is not consent to reveal other protected documents.
// Only current, public/work sources from this exact claim revision qualify.
func replayRecordSourcesTx(ctx context.Context, tx pgx.Tx, owner memory.ID, claim memory.Ref) ([]activity.ReplayRecordSource, error) {
	rows, err := tx.Query(ctx, `SELECT sv.title,sv.version,e.stance,
 substring(sv.body FROM CASE WHEN e.locator->>'start_rune' ~ '^[0-9]{1,9}$'
   THEN (e.locator->>'start_rune')::int+1 ELSE 1 END FOR 400)
 FROM evidence e
 JOIN owner_sources s ON (s.owner_id,s.id,s.version)=(e.owner_id,e.source_id,e.source_version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(s.owner_id,s.id,s.version)
 JOIN source_versions sv ON (sv.owner_id,sv.source_id,sv.version)=(s.owner_id,s.id,s.version)
 WHERE e.owner_id=$1 AND e.target_id=$2 AND e.target_version=$3
   AND s.state='active' AND rv.state='active' AND s.privacy_drawer IN ('public','work')
   AND (NOT owner_has_vault_records(s.owner_id) OR NOT EXISTS
       (SELECT 1 FROM owner_vault_refs v WHERE (v.owner_id,v.id)=(s.owner_id,s.id)))
 ORDER BY rv.recorded_at DESC,e.id`, owner, claim.ID, claim.Version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sources []activity.ReplayRecordSource
	for rows.Next() {
		var source activity.ReplayRecordSource
		if err := rows.Scan(&source.Title, &source.Version, &source.Stance, &source.Excerpt); err != nil {
			return nil, err
		}
		source.Title, source.Excerpt = contextbuilder.HideIdentifiers(source.Title), contextbuilder.HideIdentifiers(source.Excerpt)
		if source.Title != "" || source.Excerpt != "" {
			sources = append(sources, source)
		}
	}
	return sources, rows.Err()
}
