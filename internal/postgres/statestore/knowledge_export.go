package statestore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func (s *State) ReadKnowledgeExport(ctx context.Context, scope memory.Scope) (workspace.KnowledgeExportBundle, error) {
	out := workspace.KnowledgeExportBundle{
		ExportedAt:   time.Now().UTC().Format(time.RFC3339),
		NodeMemories: map[string][]workspace.KnowledgeMemoryItem{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		if out.Handover, err = s.HandoverTx(ctx, tx, scope); err != nil {
			return err
		}
		reqs, err := s.AssistantRequirementsTx(ctx, tx, scope)
		if err != nil {
			return err
		}
		out.Requirements = reqs.Items

		dl, err := s.LibraryDeadlinesTx(ctx, tx, scope, workspace.DeadlineQuery{})
		if err != nil {
			return err
		}
		out.Deadlines = dl.Items

		tree, err := s.knowledgeTreeWithCachesTx(ctx, tx, scope, &dl, &reqs)
		if err != nil {
			return err
		}
		out.Tree = tree

		// Collect target node keys to export (bounded per category).
		wantKeys := map[string]bool{}
		addKeys := func(entries []workspace.KnowledgeTreeEntry, capNodes int) {
			for i, e := range entries {
				if capNodes > 0 && i >= capNodes {
					break
				}
				wantKeys[e.Key] = true
			}
		}
		addKeys(tree.Me, 0)
		addKeys(tree.Projects, 60)
		addKeys(tree.Organizations, 60)
		addKeys(tree.People, 60)
		addKeys(tree.Areas, 40)
		addKeys(tree.Places, 40)
		addKeys(tree.Topics, 60)

		if len(wantKeys) == 0 {
			return nil
		}

		// Single pass over active claims + memberships to build key -> top claim IDs without N+1 queries.
		owner := string(scope.OwnerID)
		mRows, err := tx.Query(ctx, `
WITH current_claims AS MATERIALIZED (
  SELECT r.id AS claim_id, r.version AS claim_version, c.category, c.memory_layer, c.subject_id, r.updated_at
  FROM owner_memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND rv.state = 'active' AND cl.retired = ''
    AND claim_source_is_current(r.owner_id, r.id, r.version, now())
),
pairs AS (
  SELECT 'self:' || c.category AS key, c.claim_id, c.memory_layer, c.updated_at
  FROM current_claims c
  WHERE c.category IN ('identity', 'taste', 'rule', 'goal')
  UNION
  SELECT 'entity:' || cm.entity_id::text AS key, c.claim_id, c.memory_layer, c.updated_at
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version)
  UNION
  SELECT 'entity:' || c.subject_id::text AS key, c.claim_id, c.memory_layer, c.updated_at
  FROM current_claims c
  WHERE c.subject_id IS NOT NULL
  UNION
  SELECT 'place:' || cm.entity_id::text AS key, c.claim_id, c.memory_layer, c.updated_at
  FROM current_claims c
  JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = ($1, c.claim_id, c.claim_version)
  WHERE cm.role = 'place'
)
SELECT key, claim_id::text, memory_layer
FROM pairs
ORDER BY updated_at DESC, claim_id::text`, owner)
		if err != nil {
			return err
		}
		keyClaimIDs := map[string][]string{}
		keyClaimSeen := map[string]map[string]bool{}
		layerByID := map[string]string{}
		uniqueIDs := []string{}
		uniqueSeen := map[string]bool{}
		for mRows.Next() {
			var k, cid, layer string
			if err := mRows.Scan(&k, &cid, &layer); err != nil {
				mRows.Close()
				return err
			}
			if !wantKeys[k] || len(keyClaimIDs[k]) >= 80 {
				continue
			}
			if keyClaimSeen[k] == nil {
				keyClaimSeen[k] = map[string]bool{}
			}
			if keyClaimSeen[k][cid] {
				continue
			}
			keyClaimSeen[k][cid] = true
			keyClaimIDs[k] = append(keyClaimIDs[k], cid)
			layerByID[cid] = layer
			if !uniqueSeen[cid] {
				uniqueSeen[cid] = true
				uniqueIDs = append(uniqueIDs, cid)
			}
		}
		if err := mRows.Err(); err != nil {
			mRows.Close()
			return err
		}
		mRows.Close()

		if len(uniqueIDs) == 0 {
			return nil
		}

		// Hydrate all unique exported claims in a single canonical ReadMemoriesTx call.
		var snap time.Time
		if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&snap); err != nil {
			return err
		}
		hydrated, err := s.ReadMemoriesTx(ctx, tx, scope, false, memoryread.MemoryReadOptions{
			IDs:      uniqueIDs,
			Snapshot: snap,
			Limit:    len(uniqueIDs),
		})
		if err != nil {
			return err
		}
		byID := make(map[string]workspace.KnowledgeMemoryItem, len(hydrated))
		for _, m := range hydrated {
			mentions := make([]string, 0, len(m.Mentions))
			for _, mn := range m.Mentions {
				mentions = append(mentions, mn.Name)
			}
			layer := layerByID[m.ID]
			if layer == "" {
				layer = "semantic"
			}
			byID[m.ID] = workspace.KnowledgeMemoryItem{
				ID:          m.ID,
				Text:        m.Text,
				Kind:        m.Kind,
				Category:    m.Category,
				MemoryLayer: layer,
				Trust:       m.Trust,
				Exposure:    m.Exposure,
				ExpressedAt: m.ExpressedAt,
				EventFrom:   m.EventFrom,
				SourceCount: len(m.Sources),
				Pinned:      m.Pinned,
				Mentions:    mentions,
			}
		}
		for k, cids := range keyClaimIDs {
			items := make([]workspace.KnowledgeMemoryItem, 0, len(cids))
			for _, cid := range cids {
				if item, ok := byID[cid]; ok {
					items = append(items, item)
				}
			}
			out.NodeMemories[k] = items
		}
		return nil
	})
	return out, err
}
