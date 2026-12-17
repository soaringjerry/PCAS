package interpstore

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/interpretation/comparison"
	"github.com/soaringjerry/PCAS/internal/interpretation/organize"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
)

const (
	comparisonBlockSize        = comparison.BatchLimit / 2
	comparisonCircuitThreshold = 3
	comparisonCircuitPause     = 24 * time.Hour
	areaSemanticMaxDistance    = 0.28 // cosine similarity >= 0.72 across non-adjacent area blocks
)

type ComparisonBatch struct {
	Rule        int             `json:"rule"`
	Group       CompareGroup    `json:"group"`
	A           int64           `json:"blockA"`
	B           int64           `json:"blockB"`
	Fingerprint string          `json:"fingerprint"`
	Memories    []CompareMemory `json:"memories"`
	Refs        []memory.Ref    `json:"refs"`
}

func SyncComparisonMembersTx(ctx context.Context, tx pgx.Tx, owner memory.ID) error {
	// Serialize allocation with scheduling. Existing positions are never rewritten.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended(current_database()||':'||current_schema()||':comparison-members:'||$1,0))", string(owner)); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO memory_comparison_members(owner_id,group_key,claim_id,position)
 SELECT m.owner_id,m.key,m.claim_id,
 coalesce((SELECT max(position)+1 FROM memory_comparison_members p WHERE p.owner_id=m.owner_id AND p.group_key=m.key),0)
 + row_number() OVER(PARTITION BY m.key ORDER BY rv.expressed_at NULLS FIRST,m.claim_id)-1
 FROM status_current_members m JOIN claims cl ON(cl.owner_id,cl.id)=(m.owner_id,m.claim_id)
 JOIN record_versions rv ON(rv.owner_id,rv.record_id,rv.version)=(m.owner_id,m.claim_id,m.claim_version)
 WHERE m.owner_id=$1 AND cl.organized>=`+kernel.OrganizeComparisonReadySQL("(SELECT ov.category FROM claim_revisions ov WHERE (ov.owner_id,ov.claim_id,ov.version)=(m.owner_id,m.claim_id,m.claim_version))", "$2")+` AND NOT EXISTS(
 SELECT 1 FROM memory_comparison_members p WHERE (p.owner_id,p.group_key,p.claim_id)=(m.owner_id,m.key,m.claim_id))
 ON CONFLICT(owner_id,group_key,claim_id) DO NOTHING`, string(owner), organize.RuleVersion)
	return err
}

func ComparisonPlanTx(ctx context.Context, tx pgx.Tx, owner memory.ID, version int) ([]ComparisonBatch, error) {
	rows, err := tx.Query(ctx, `SELECT m.key,m.kind,m.name,p.position/$3,r.id::text,r.version,c.value #>> '{}',rv.expressed_at,
 (c.confirmation='confirmed' OR EXISTS(SELECT 1 FROM record_versions edited WHERE edited.owner_id=r.owner_id AND edited.record_id=r.id AND edited.version>1 AND edited.actor='user') OR `+restoredMemorySQL("$4")+`)
 FROM status_current_members m JOIN memory_comparison_members p ON(p.owner_id,p.group_key,p.claim_id)=(m.owner_id,m.key,m.claim_id)
 JOIN owner_memory_records r ON(r.owner_id,r.id)=(m.owner_id,m.claim_id)
 JOIN claims cl ON(cl.owner_id,cl.id)=(r.owner_id,r.id)
 JOIN claim_revisions c ON(c.owner_id,c.claim_id,c.version)=(m.owner_id,m.claim_id,m.claim_version)
 JOIN record_versions rv ON(rv.owner_id,rv.record_id,rv.version)=(m.owner_id,m.claim_id,m.claim_version)
 WHERE m.owner_id=$1 AND cl.organized>=`+kernel.OrganizeComparisonReadySQL("(SELECT ov.category FROM claim_revisions ov WHERE (ov.owner_id,ov.claim_id,ov.version)=(m.owner_id,m.claim_id,m.claim_version))", "$2")+`
 ORDER BY CASE WHEN m.key='self:rule' THEN 0 WHEN m.kind='self' THEN 1 ELSE 2 END,m.key,p.position`, string(owner), organize.RuleVersion, comparisonBlockSize, version)
	if err != nil {
		return nil, err
	}
	groups := []CompareGroup{}
	blocks := map[string]map[int64][]CompareMemory{}
	blockIDs := map[string][]int64{}
	for rows.Next() {
		var g CompareGroup
		var block int64
		m := CompareMemory{OrganizeMemory: OrganizeMemory{Ref: memory.Ref{Kind: memory.ClaimKind}}}
		if err := rows.Scan(&g.Key, &g.Kind, &g.Name, &block, &m.Ref.ID, &m.Ref.Version, &m.Text, &m.ExpressedAt, &m.Protected); err != nil {
			rows.Close()
			return nil, err
		}
		if blocks[g.Key] == nil {
			groups = append(groups, g)
			blocks[g.Key] = map[int64][]CompareMemory{}
		}
		if blocks[g.Key][block] == nil {
			blockIDs[g.Key] = append(blockIDs[g.Key], block)
		}
		blocks[g.Key][block] = append(blocks[g.Key][block], m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	out := []ComparisonBatch{}
	for _, g := range groups {
		list := blockIDs[g.Key]
		for i, a := range list {
			for j, b := range list[i:] {
				// Avoid O(B^2) cross-month empty comparisons on broad top-level
				// areas (e.g. 885-claim "学业"): compare intra-block and adjacent
				// time blocks linearly; cross-month matches in broad areas are
				// covered by fine-grained topic/project/person groups plus
				// semantic neighbor buckets below.
				if g.Kind == "area" && j > 1 {
					continue
				}
				batch := buildComparisonBatch(version, g, a, b, blocks[g.Key][a], blocks[g.Key][b])
				if batch != nil {
					out = append(out, *batch)
				}
			}
		}
		if g.Kind == "area" && len(list) > 2 {
			semBatches, err := areaSemanticBatchesTx(ctx, tx, owner, version, g, blocks[g.Key])
			if err != nil {
				return nil, err
			}
			out = append(out, semBatches...)
		}
	}
	return out, nil
}

func buildComparisonBatch(version int, g CompareGroup, a, b int64, listA, listB []CompareMemory) *ComparisonBatch {
	batch := ComparisonBatch{Rule: version, Group: g, A: a, B: b, Memories: append([]CompareMemory{}, listA...)}
	if a != b {
		batch.Memories = append(batch.Memories, listB...)
	}
	if len(batch.Memories) < 2 {
		return nil
	}
	sort.SliceStable(batch.Memories, func(i, j int) bool {
		x, y := batch.Memories[i], batch.Memories[j]
		if x.ExpressedAt == nil {
			return y.ExpressedAt != nil
		}
		if y.ExpressedAt == nil {
			return false
		}
		if !x.ExpressedAt.Equal(*y.ExpressedAt) {
			return x.ExpressedAt.Before(*y.ExpressedAt)
		}
		return x.Ref.ID < y.Ref.ID
	})
	for i := range batch.Memories {
		batch.Memories[i].N = i + 1
		batch.Refs = append(batch.Refs, batch.Memories[i].Ref)
	}
	hash := sha256.Sum256(kernel.JSON([]any{batch.Refs, batch.Memories}))
	batch.Fingerprint = fmt.Sprintf("%x", hash)
	return &batch
}

// areaSemanticBatchesTx builds bounded cross-block semantic neighbor batches
// for broad top-level areas using existing claim embeddings, capturing genuine
// cross-month duplicates or state progressions in O(N) instead of O(B^2).
func areaSemanticBatchesTx(ctx context.Context, tx pgx.Tx, owner memory.ID, version int, g CompareGroup, byBlock map[int64][]CompareMemory) ([]ComparisonBatch, error) {
	byID := map[memory.ID]CompareMemory{}
	blockOf := map[memory.ID]int64{}
	ids := make([]string, 0, len(byBlock)*comparisonBlockSize)
	for blk, ms := range byBlock {
		for _, m := range ms {
			byID[m.Ref.ID] = m
			blockOf[m.Ref.ID] = blk
			ids = append(ids, string(m.Ref.ID))
		}
	}
	if len(ids) < 2 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `
WITH area_emb AS (
	SELECT DISTINCT ON (e.record_id) e.record_id, e.model, e.dimensions, e.embedding
	FROM embeddings e
	JOIN owner_memory_records r ON (r.owner_id, r.id, r.version) = (e.owner_id, e.record_id, e.record_version)
	WHERE e.owner_id = $1 AND e.record_id = ANY($2::uuid[]) AND r.state = 'active'
	ORDER BY e.record_id, e.model
)
SELECT a.record_id::text, b.record_id::text
FROM area_emb a
JOIN area_emb b ON a.model = b.model AND a.dimensions = b.dimensions AND a.record_id < b.record_id
WHERE (a.embedding <=> b.embedding) < $3
ORDER BY (a.embedding <=> b.embedding) ASC, a.record_id, b.record_id
LIMIT 400`, string(owner), ids, areaSemanticMaxDistance)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// Collect claims that have a high-similarity semantic neighbor in a
	// non-adjacent block (|blkA - blkB| > 1).
	seen := map[memory.ID]bool{}
	clustered := []CompareMemory{}
	for rows.Next() {
		var aID, bID memory.ID
		if err := rows.Scan(&aID, &bID); err != nil {
			return nil, err
		}
		diff := blockOf[aID] - blockOf[bID]
		if diff >= -1 && diff <= 1 {
			continue
		}
		for _, id := range []memory.ID{aID, bID} {
			if !seen[id] {
				if m, ok := byID[id]; ok {
					seen[id] = true
					clustered = append(clustered, m)
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(clustered) < 2 {
		return nil, nil
	}
	batches := []ComparisonBatch{}
	for idx, start := 0, 0; start < len(clustered); idx, start = idx+1, start+comparison.BatchLimit {
		end := min(start+comparison.BatchLimit, len(clustered))
		if b := buildComparisonBatch(version, g, -1, int64(idx+1), clustered[start:end], nil); b != nil {
			batches = append(batches, *b)
		}
	}
	return batches, nil
}

func nextComparisonBatchTx(ctx context.Context, tx pgx.Tx, owner memory.ID, version int) (*ComparisonBatch, error) {
	if err := SyncComparisonMembersTx(ctx, tx, owner); err != nil {
		return nil, err
	}
	plan, err := ComparisonPlanTx(ctx, tx, owner, version)
	if err != nil {
		return nil, err
	}
	type receipt struct {
		Fingerprint string
		Rule        int
		After       *time.Time
		Completed   *time.Time
	}
	receipts := map[string]receipt{}
	rows, err := tx.Query(ctx, "SELECT group_key,block_a,block_b,fingerprint,rule,nullif(retry_after,'-infinity'),completed_at FROM memory_comparison_batches WHERE owner_id=$1", string(owner))
	if err != nil {
		return nil, err
	}
	key := func(g string, a, b int64) string { return fmt.Sprintf("%s/%d/%d", g, a, b) }
	for rows.Next() {
		var g string
		var a, b int64
		var r receipt
		if err := rows.Scan(&g, &a, &b, &r.Fingerprint, &r.Rule, &r.After, &r.Completed); err != nil {
			rows.Close()
			return nil, err
		}
		receipts[key(g, a, b)] = r
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	// Completion is scoped to a memory and group. A row completes only when
	// every current batch containing it has a matching successful receipt.
	pending := map[string]bool{}
	for _, b := range plan {
		r := receipts[key(b.Group.Key, b.A, b.B)]
		if !comparisonRuleAccepted(r.Rule, version) || r.Fingerprint != b.Fingerprint || r.Completed == nil {
			for _, m := range b.Memories {
				pending[b.Group.Key+"/"+string(m.Ref.ID)] = true
			}
		}
	}
	rows, err = tx.Query(ctx, `SELECT m.key,m.claim_id::text,m.claim_version FROM status_current_members m
 JOIN claims cl ON(cl.owner_id,cl.id)=(m.owner_id,m.claim_id) WHERE m.owner_id=$1 AND cl.organized>=`+kernel.OrganizeComparisonReadySQL("(SELECT ov.category FROM claim_revisions ov WHERE (ov.owner_id,ov.claim_id,ov.version)=(m.owner_id,m.claim_id,m.claim_version))", "$2")+``, string(owner), organize.RuleVersion)
	if err != nil {
		return nil, err
	}
	groups, ids, versions, complete := []string{}, []string{}, []int{}, []bool{}
	for rows.Next() {
		var group, id string
		var v int
		if err := rows.Scan(&group, &id, &v); err != nil {
			rows.Close()
			return nil, err
		}
		groups = append(groups, group)
		ids = append(ids, id)
		versions = append(versions, v)
		complete = append(complete, !pending[group+"/"+id])
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO memory_group_progress(owner_id,group_key,claim_id,claim_version,rule,compared_at,completed)
 SELECT $1,x.g,x.id,x.v,$6,clock_timestamp(),x.done FROM unnest($2::text[],$3::uuid[],$4::int[],$5::boolean[]) x(g,id,v,done)
 ON CONFLICT(owner_id,group_key,claim_id) DO UPDATE SET claim_version=excluded.claim_version,rule=excluded.rule,completed=excluded.completed,compared_at=excluded.compared_at
 WHERE (memory_group_progress.claim_version,memory_group_progress.rule,memory_group_progress.completed) IS DISTINCT FROM (excluded.claim_version,excluded.rule,excluded.completed)`, string(owner), groups, ids, versions, complete, version); err != nil {
		return nil, err
	}
	for _, b := range plan {
		r := receipts[key(b.Group.Key, b.A, b.B)]
		if comparisonRuleAccepted(r.Rule, version) && r.Fingerprint == b.Fingerprint && (r.Completed != nil || r.After != nil && r.After.After(time.Now())) {
			continue
		}
		return &b, nil
	}
	return nil, nil
}

func writeComparisonReceiptTx(ctx context.Context, tx pgx.Tx, owner memory.ID, version int, b ComparisonBatch, valid bool) error {
	if !valid {
		if err := kernel.StageEvent(ctx, tx, owner, comparison.Stage, "failure", "compare_invalid_output", 1); err != nil {
			return err
		}
		var attempts int
		if err := tx.QueryRow(ctx, `INSERT INTO memory_comparison_batches(owner_id,group_key,block_a,block_b,fingerprint,rule,attempts,retry_after)
 VALUES($1,$2,$3,$4,$5,$6,1,now()+interval '1 minute')
 ON CONFLICT(owner_id,group_key,block_a,block_b) DO UPDATE SET fingerprint=excluded.fingerprint,rule=excluded.rule,
 attempts=CASE WHEN memory_comparison_batches.fingerprint=excluded.fingerprint THEN memory_comparison_batches.attempts+1 ELSE 1 END,
 completed_at=NULL RETURNING attempts`, string(owner), b.Group.Key, b.A, b.B, b.Fingerprint, version).Scan(&attempts); err != nil {
			return err
		}
		delay := kernel.RetryDelay(attempts)
		if attempts >= comparisonCircuitThreshold {
			extra := min(attempts-comparisonCircuitThreshold+1, 7)
			delay = time.Duration(extra) * comparisonCircuitPause
			if err := kernel.StageEvent(ctx, tx, owner, comparison.Stage, "deferred", "compare_circuit_open", 1); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, "UPDATE memory_comparison_batches SET retry_after=clock_timestamp()+$5*interval '1 second' WHERE owner_id=$1 AND group_key=$2 AND block_a=$3 AND block_b=$4", string(owner), b.Group.Key, b.A, b.B, delay.Seconds())
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO memory_comparison_batches(owner_id,group_key,block_a,block_b,fingerprint,rule,completed_at)
 VALUES($1,$2,$3,$4,$5,$6,clock_timestamp()) ON CONFLICT(owner_id,group_key,block_a,block_b)
 DO UPDATE SET fingerprint=excluded.fingerprint,rule=excluded.rule,completed_at=excluded.completed_at,attempts=0,retry_after='-infinity'`, string(owner), b.Group.Key, b.A, b.B, b.Fingerprint, version); err != nil {
		return err
	}
	// Per-memory/per-group receipts record participation, never replace the batch
	// coverage ledger that must finish every cross-block comparison.
	_, err := tx.Exec(ctx, `INSERT INTO memory_group_progress(owner_id,group_key,claim_id,claim_version,rule,compared_at)
 SELECT $1,$2,input.id,input.version,$3,clock_timestamp() FROM jsonb_to_recordset($4::jsonb) input(id uuid,version integer)
 JOIN claims cl ON(cl.owner_id,cl.id)=($1::uuid,input.id)
 ON CONFLICT(owner_id,group_key,claim_id) DO UPDATE SET claim_version=excluded.claim_version,rule=excluded.rule,compared_at=excluded.compared_at,completed=false
 WHERE (memory_group_progress.claim_version,memory_group_progress.rule) IS DISTINCT FROM (excluded.claim_version,excluded.rule)`, string(owner), b.Group.Key, version, kernel.JSON(b.Refs))
	return err
}

func (s *Interp) NextComparisonBatch(ctx context.Context, owner memory.ID, version int) (*ComparisonBatch, error) {
	var batch *ComparisonBatch
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var e error
		batch, e = nextComparisonBatchTx(ctx, tx, owner, version)
		return e
	})
	return batch, err
}

// Version 2 changes future judgments and explicitly selected superseded pairs.
// Successful, unchanged version-1 batches retain their original receipt;
// upgrading the prompt must not schedule a library-wide comparison.
func comparisonRuleAccepted(rule, current int) bool {
	return rule >= current || rule == 1 && current == 2
}
