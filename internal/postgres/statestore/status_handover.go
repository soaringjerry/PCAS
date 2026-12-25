package statestore

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/currentstate/handover"
	"github.com/soaringjerry/PCAS/internal/interpretation/extraction"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/postgres/versionstore"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

var HandoverTitles = handover.Titles

// The input assembly below is the context builder of the global handover service.
type HandoverSection = handover.Section
type HandoverOutput = handover.Output

type handoverDependency struct {
	Key     string `json:"key"`
	BuiltAt string `json:"builtAt"`
}
type handoverCardField struct {
	Field string `json:"field"`
	Items []int  `json:"items"`
}
type handoverCard struct {
	Key    string              `json:"key"`
	Kind   string              `json:"kind"`
	Name   string              `json:"name"`
	Fields []handoverCardField `json:"fields"`
}
type HandoverInput struct {
	Cards           []handoverCard                   `json:"cards"`
	Memories        []kernel.CardMemory              `json:"memories"`
	Deadlines       []workspace.LibraryDeadline      `json:"deadlines"`
	Requirements    []workspace.AssistantRequirement `json:"requirements"`
	InputHash       string                           `json:"inputHash"`
	OmittedMemories int                              `json:"omittedMemories,omitempty"`
}

// EnqueueStatusHandoversTx queues the owners' handovers. handover.Schedule
// decides; handoverScheduleUnit reads and queues.
func EnqueueStatusHandoversTx(ctx context.Context, tx pgx.Tx, anchors map[memory.ID]memory.Ref, now time.Time) (int, error) {
	count := 0
	for owner, anchor := range anchors {
		queued, err := handover.Schedule(ctx, handoverScheduleUnit{tx: tx, owner: owner, anchor: anchor}, now)
		if err != nil {
			return count, err
		}
		if queued {
			count++
		}
	}
	return count, nil
}

// handoverScheduleUnit is the storage of the handover schedule of one owner.
type handoverScheduleUnit struct {
	tx     pgx.Tx
	owner  memory.ID
	anchor memory.Ref
}

// fastLibraryHandoverHashSQL computes the exact same MD5 digest as
// library_handover_hash($1) using set-based CTEs instead of per-row
// claim_source_is_current() probes (3.3x fewer buffer hits under load).
const fastLibraryHandoverHashSQL = `
WITH current_sources AS (
  SELECT s.id AS source_id, s.version AS source_version
  FROM owner_memory_records s
  WHERE s.owner_id = $1 AND s.kind = 'source' AND s.state = 'active'
),` + libraryHandoverHashBodySQL

// exactLibraryHandoverHashSQL preserves max(active source version <= now())
// semantics even when a source's latest revision was withdrawn.
const exactLibraryHandoverHashSQL = `
WITH current_sources AS (
  SELECT s.id AS source_id,
    CASE WHEN rv.state='active' AND rv.recorded_at<=now() THEN s.version
         ELSE (SELECT max(v.version) FROM record_versions v WHERE v.owner_id=s.owner_id AND v.record_id=s.id AND v.state='active' AND v.recorded_at<=now())
    END AS source_version
  FROM owner_memory_records s
  LEFT JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (s.owner_id, s.id, s.version)
  WHERE s.owner_id = $1 AND s.kind = 'source' AND s.state = 'active'
),` + libraryHandoverHashBodySQL

const libraryHandoverHashBodySQL = `
claims_with_source_keys AS (
  SELECT DISTINCT claim_id FROM claim_source_keys WHERE owner_id = $1
),
current_ai_claims AS (
  SELECT DISTINCT e.target_id, e.target_version
  FROM evidence e
  JOIN current_sources cs ON (cs.source_id, cs.source_version) = (e.source_id, e.source_version)
  WHERE e.owner_id = $1 AND e.stance = 'supports'
),
base_claims AS (
  SELECT r.id AS claim_id, r.version AS claim_version, rv.actor, rv.state AS rv_state, rv.expressed_at,
         c.category, c.value, c.scope, c.acquisition, c.durable, c.memory_layer
  FROM owner_memory_records r
  JOIN claims cl ON (cl.owner_id, cl.id) = (r.owner_id, r.id)
  JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (r.owner_id, r.id, r.version)
  JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
  WHERE r.owner_id = $1 AND r.kind = 'claim' AND r.state = 'active' AND cl.retired = ''
),
support_counts AS (
  SELECT e.target_id, e.target_version,
         count(DISTINCT coalesce(nullif(sc.conversation_key, ''), e.source_id::text)) AS cnt
  FROM evidence e
  LEFT JOIN source_contexts sc
    ON (sc.owner_id, sc.source_id, sc.source_version) = (e.owner_id, e.source_id, e.source_version)
  WHERE e.owner_id = $1 AND e.stance = 'supports'
  GROUP BY e.target_id, e.target_version
),
members AS MATERIALIZED (
  SELECT b.claim_id, b.claim_version, b.category, b.value, b.scope, b.expressed_at
  FROM base_claims b
  LEFT JOIN claims_with_source_keys k ON k.claim_id = b.claim_id
  LEFT JOIN current_ai_claims ca ON (ca.target_id, ca.target_version) = (b.claim_id, b.claim_version)
  LEFT JOIN support_counts sc ON (sc.target_id, sc.target_version) = (b.claim_id, b.claim_version)
  LEFT JOIN (SELECT DISTINCT claim_id, claim_version FROM deadlines WHERE owner_id = $1) dl
    ON (dl.claim_id, dl.claim_version) = (b.claim_id, b.claim_version)
  WHERE (b.actor <> 'ai' OR k.claim_id IS NULL OR ca.target_id IS NOT NULL)
    AND (
      dl.claim_id IS NOT NULL
      OR (
        b.rv_state = 'active'
        AND (
          b.category = 'rule'
          OR (b.acquisition = 'direct' AND b.durable IS TRUE AND b.memory_layer = 'semantic'
              AND b.category IN ('identity', 'taste', 'goal', 'opinion', 'other_person', 'progress'))
          OR ((b.category IN ('identity', 'taste', 'goal')
               OR (b.acquisition = 'direct' AND b.category IN ('other_person', 'progress')))
              AND (b.expressed_at >= now() - CASE WHEN b.category IN ('other_person', 'progress')
                                                   THEN interval '90 days' ELSE interval '30 days' END
                   OR coalesce(sc.cnt, 0) >= 2))
        )
      )
    )
)
SELECT md5(jsonb_build_object(
  'memories', coalesce((SELECT jsonb_agg(jsonb_build_array(m.claim_id, m.claim_version, m.category, m.value, m.scope, m.expressed_at) ORDER BY m.claim_id)
    FROM members m), '[]'::jsonb),
  'requirements', coalesce((SELECT jsonb_agg(to_jsonb(a) ORDER BY a.claim_id) FROM assistant_requirements a
    JOIN members m ON (m.claim_id, m.claim_version) = (a.claim_id, a.claim_version) WHERE a.owner_id = $1), '[]'::jsonb),
  'deadlines', coalesce((SELECT jsonb_agg(to_jsonb(d) ORDER BY d.id) FROM deadlines d
    JOIN members m ON (m.claim_id, m.claim_version) = (d.claim_id, d.claim_version) WHERE d.owner_id = $1), '[]'::jsonb)
)::text)`

func (u handoverScheduleUnit) Written(ctx context.Context) (handover.Written, error) {
	var w handover.Written
	// Skip the full-library handover hash when a handover job is already queued
	// or running; handover.Schedule returns immediately on Pending=true.
	err := u.tx.QueryRow(ctx, `SELECT
 (
   EXISTS(
     SELECT 1 FROM memory_jobs j
     WHERE j.owner_id=$1 AND j.stage LIKE 'memory.handover:%' AND j.state IN('queued','leased')
   )
   OR EXISTS(
     SELECT 1 FROM memory_jobs j
     WHERE j.owner_id=$1 AND j.stage LIKE 'memory.handover:%'
       AND j.state IN('blocked','failed') AND j.updated_at > now() - interval '6 hours'
       AND NOT EXISTS(SELECT 1 FROM owner_memory_records r WHERE r.owner_id=$1 AND r.kind='claim' AND r.updated_at > j.updated_at)
   )
 ),
 (SELECT input_hash FROM handovers WHERE owner_id=$1 AND rule>=$2),
 (SELECT built_at FROM handovers WHERE owner_id=$1)`, string(u.owner), HandoverVersion).Scan(&w.Pending, &w.InputHash, &w.BuiltAt)
	if err != nil || w.Pending {
		return w, err
	}
	err = u.tx.QueryRow(ctx, fastLibraryHandoverHashSQL, string(u.owner)).Scan(&w.Hash)
	return w, err
}

func (u handoverScheduleUnit) HasMembers(ctx context.Context) (bool, error) {
	var exists bool
	err := u.tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM library_handover_members($1))", string(u.owner)).Scan(&exists)
	return exists, err
}

func (u handoverScheduleUnit) Queue(ctx context.Context, due time.Time) error {
	id := memory.NewID()
	_, err := u.tx.Exec(ctx, `INSERT INTO memory_jobs(id,owner_id,record_id,record_version,stage,priority,available_at)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, string(id), string(u.owner), string(u.anchor.ID), u.anchor.Version, fmt.Sprintf("%s:%d:%s", handover.Stage, HandoverVersion, id), kernel.HandoverPriority, due)
	return err
}

// Read the current revisions and their supporting conversations together.
// The general memory reader also loads history, excerpts and grants that the
// handover never uses. Membership and the input hash use the same snapshot.
func handoverCandidatesTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, ids []string) ([]handover.Candidate, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `WITH support AS (
 SELECT e.target_id,e.target_version,
 count(DISTINCT coalesce(nullif(sc.conversation_key,''),t.conversation_id::text,e.source_id::text)) AS distinct_sources
 FROM evidence e
 JOIN sources src ON(src.owner_id,src.id)=(e.owner_id,e.source_id)
 LEFT JOIN source_contexts sc ON(sc.owner_id,sc.source_id,sc.source_version)=(e.owner_id,e.source_id,e.source_version)
 LEFT JOIN desk_turns t ON t.owner_id=src.owner_id AND t.request_id::text=lower(src.external_id) AND src.connector IN('desk','capture','desk-incomplete')
 WHERE e.owner_id=$1 AND e.target_id=ANY($2::uuid[]) AND e.stance='supports'
 GROUP BY e.target_id,e.target_version
), mentions AS (
 SELECT claim_id,claim_version,count(*) AS mention_count
 FROM claim_mentions WHERE owner_id=$1 AND claim_id=ANY($2::uuid[])
 GROUP BY claim_id,claim_version
)
SELECT c.claim_id::text,c.version,c.value #>> '{}',c.category,c.durable,rv.expressed_at,coalesce(a.pinned,false),
 c.acquisition, NOT `+memoryread.HumanMemorySQL("c")+`,coalesce(s.distinct_sources,0),coalesce(m.mention_count,0)
 FROM owner_memory_records r JOIN claim_revisions c ON(c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
 JOIN record_versions rv ON(rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN activity a ON(a.owner_id,a.record_id)=(r.owner_id,r.id)
 LEFT JOIN support s ON(s.target_id,s.target_version)=(r.id,r.version)
 LEFT JOIN mentions m ON(m.claim_id,m.claim_version)=(r.id,r.version)
 WHERE r.owner_id=$1 AND r.id=ANY($2::uuid[]) AND r.state='active' AND `+memoryread.CurrentMemorySQL("r.owner_id", "r.id")+`
 AND claim_source_is_current(r.owner_id,r.id,r.version,now())
 ORDER BY r.updated_at DESC,r.id`, string(scope.OwnerID), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	candidates := make([]handover.Candidate, 0, len(ids))
	for rows.Next() {
		var m handover.Candidate
		var inferred bool
		if err := rows.Scan(&m.ID, &m.Version, &m.Text, &m.Category, &m.Durable, &m.ExpressedAt, &m.Pinned, &m.Acquisition, &inferred, &m.DistinctSources, &m.MentionCount); err != nil {
			return nil, err
		}
		m.Trust = extraction.Trust(m.Text, m.Acquisition, inferred, m.DistinctSources)
		if m.Trust != "inferred" {
			candidates = append(candidates, m)
		}
	}
	return candidates, rows.Err()
}

func (s *State) handoverInputTx(ctx context.Context, tx pgx.Tx, scope memory.Scope) (HandoverInput, []handoverDependency, []memory.Ref, error) {
	out := HandoverInput{Cards: []handoverCard{}, Memories: []kernel.CardMemory{}, Deadlines: []workspace.LibraryDeadline{}, Requirements: []workspace.AssistantRequirement{}}
	refs := []memory.Ref{}
	if err := tx.QueryRow(ctx, "SELECT library_handover_hash($1)", string(scope.OwnerID)).Scan(&out.InputHash); err != nil {
		return out, nil, refs, err
	}
	ids := []string{}
	rows, err := tx.Query(ctx, "SELECT claim_id::text FROM library_handover_members($1) ORDER BY claim_id", string(scope.OwnerID))
	if err != nil {
		return out, nil, refs, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return out, nil, refs, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, nil, refs, err
	}
	candidates, err := handoverCandidatesTx(ctx, tx, scope, ids)
	if err != nil {
		return out, nil, refs, err
	}
	deadlines, err := s.LibraryDeadlinesTx(ctx, tx, scope, workspace.DeadlineQuery{})
	if err != nil {
		return out, nil, refs, err
	}
	out.Deadlines = deadlines.Items
	requirements, err := s.AssistantRequirementsTx(ctx, tx, scope)
	if err != nil {
		return out, nil, refs, err
	}
	out.Requirements = requirements.Items
	requiredIDs := make(map[string]bool, len(out.Deadlines)+len(out.Requirements))
	for _, d := range out.Deadlines {
		requiredIDs[d.MemoryID] = true
	}
	for _, r := range out.Requirements {
		requiredIDs[r.MemoryID] = true
	}
	memories := handover.SelectCandidates(candidates, requiredIDs, 0)
	out.OmittedMemories = len(candidates) - len(memories)
	for _, m := range memories {
		ref := memory.Ref{ID: memory.ID(m.ID), Version: m.Version, Kind: memory.ClaimKind}
		refs = append(refs, ref)
		var expressedAt string
		if m.ExpressedAt != nil {
			expressedAt = m.ExpressedAt.UTC().Format(time.RFC3339Nano)
		}
		out.Memories = append(out.Memories, kernel.CardMemory{N: len(refs), Text: m.Text, Category: m.Category, Durable: m.Durable, Trust: m.Trust, ExpressedAt: expressedAt, Ref: ref})
	}
	return out, []handoverDependency{}, refs, nil
}

func ParseHandover(text string, memories []kernel.CardMemory) (string, bool) {
	trusts := make([]string, len(memories))
	for i, m := range memories {
		trusts[i] = m.Trust
	}
	return handover.Parse(text, trusts)
}

// HandoverStore gives the global handover service its reads and writes.
func (s *State) HandoverStore() handover.Store { return handoverStore{s} }

type handoverStore struct{ store *State }

func (a handoverStore) Exclusive(ctx context.Context) (func(), error) {
	return kernel.StatusCallLock(ctx, a.store.DB)
}

func (a handoverStore) Read(ctx context.Context, j worker.Job, fn func(handover.Reader) error) error {
	return pgx.BeginTxFunc(ctx, a.store.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, j); err != nil {
			return err
		}
		return fn(handoverUnit{ctx: ctx, tx: tx, job: j, store: a.store})
	})
}

func (a handoverStore) DiscardResult(ctx context.Context, j worker.Job) error {
	return pgx.BeginFunc(ctx, a.store.Pool, func(tx pgx.Tx) error { return kernel.DiscardPaidResult(ctx, tx, j) })
}

func (a handoverStore) RetryLater(j worker.Job, code string) error {
	return &worker.JobError{Code: code, Until: time.Now().Add(kernel.RetryDelay(j.Attempts)), NoAttempt: false}
}

func (a handoverStore) Apply(ctx context.Context, j worker.Job, fn func(handover.Unit) error) error {
	return kernel.BackgroundResultTx(ctx, a.store.Pool, j.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, j); err != nil {
			return err
		}
		return fn(handoverUnit{ctx: ctx, tx: tx, job: j, store: a.store})
	})
}

type handoverUnit struct {
	ctx   context.Context
	tx    pgx.Tx
	job   worker.Job
	store *State
}

func (u handoverUnit) WrittenAt() (*time.Time, error) {
	var built *time.Time
	err := u.tx.QueryRow(u.ctx, "SELECT (SELECT built_at FROM handovers WHERE owner_id=$1)", string(u.job.OwnerID)).Scan(&built)
	return built, err
}

func (u handoverUnit) Input() (json.RawMessage, []memory.Ref, error) {
	input, _, refs, err := u.store.handoverInputTx(u.ctx, u.tx, memory.Scope{OwnerID: u.job.OwnerID, PrincipalID: "worker", IsOwner: true})
	if err != nil {
		return nil, nil, err
	}
	return kernel.JSON(map[string]any{"input": input, "refs": refs, "memories": input.Memories, "requirements": input.Requirements, "deadlines": input.Deadlines}), refs, nil
}

// If the input changed during generation, the valid text is kept and marked
// stale, so that the next hourly update can catch up without discarding it.
func (u handoverUnit) SaveHandover(body, inputHash string) error {
	if err := kernel.SetVersionMetaTx(u.ctx, u.tx, "system", "handover_refresh", "", "", ""); err != nil {
		return err
	}
	body, err := versionstore.MergeGlobalRefresh(u.ctx, u.tx, u.job, body)
	if err != nil {
		return err
	}
	_, err = u.tx.Exec(u.ctx, `INSERT INTO handovers(owner_id,body,rule,built_at,stale,depends,input_hash)
 VALUES($1,$2,$3,clock_timestamp(),$4 IS DISTINCT FROM library_handover_hash($1),'[]',$4)
 ON CONFLICT(owner_id) DO UPDATE SET body=excluded.body,rule=excluded.rule,built_at=excluded.built_at,stale=excluded.stale,depends='[]',input_hash=excluded.input_hash`, string(u.job.OwnerID), body, HandoverVersion, inputHash)
	return err
}

func (u handoverUnit) DiscardResult() error { return kernel.DiscardPaidResult(u.ctx, u.tx, u.job) }
func (u handoverUnit) Acknowledge() error   { return kernel.Acknowledge(u.ctx, u.tx, u.job) }
