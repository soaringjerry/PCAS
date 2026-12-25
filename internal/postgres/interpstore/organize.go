package interpstore

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/soaringjerry/PCAS/internal/interpretation/comparison"
	"github.com/soaringjerry/PCAS/internal/interpretation/organize"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/claimstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
	"github.com/soaringjerry/PCAS/internal/worker"
)

type (
	OrganizeMemory = organize.Memory
	OrganizeGroup  = organize.Group
)

// An area is a stable queue anchor; deleting/correcting any claim in a model
// batch cannot cascade-delete the job and prevent the other claims from writing.
func SeedOrganizeGroupsTx(ctx context.Context, tx pgx.Tx, owner memory.ID) (memory.Ref, error) {
	var anchor memory.Ref
	// Status and comparison schedules seed the same anchors. Fence user writes
	// first, then serialize only this owner's anchor initialization.
	if _, err := tx.Exec(ctx, "SELECT 1 FROM workspace_owners WHERE owner_id=$1 FOR KEY SHARE", string(owner)); err != nil {
		return anchor, err
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended(current_database() || ':' || current_schema() || ':background-anchor:' || $1::text,0))", string(owner)); err != nil {
		return anchor, err
	}
	mergeAvailable, err := memoryread.EntityMergeSchemaTx(ctx, tx)
	if err != nil {
		return anchor, err
	}
	notMergedSQL := ""
	if mergeAvailable {
		notMergedSQL = " AND NOT EXISTS(SELECT 1 FROM entity_merges m WHERE m.owner_id=r.owner_id AND m.merged_id=r.id AND m.undone_at IS NULL)"
	}

	// Fast batch check for already-seeded area entities via aliases_lookup_idx
	// so steady-state scheduler ticks hold :background-anchor for ~2ms instead
	// of issuing dozens of sequential entity lookups.
	areaNames := make([]string, len(organize.Areas))
	for i, name := range organize.Areas {
		areaNames[i] = strings.ToLower(strings.TrimSpace(name))
	}
	existingAreas := map[string]memory.Ref{}
	areaRows, err := tx.Query(ctx, `SELECT DISTINCT ON (lower(a.alias)) lower(a.alias), r.id::text, r.version
		FROM aliases a
		JOIN entity_versions e ON (e.owner_id, e.entity_id) = (a.owner_id, a.entity_id)
		JOIN owner_memory_records r ON (r.owner_id, r.id, r.version) = (e.owner_id, e.entity_id, e.version)
		WHERE a.owner_id=$1 AND lower(a.alias)=ANY($2::text[]) AND e.entity_type='area'
		  AND r.kind='entity' AND r.state='active'`+notMergedSQL+`
		ORDER BY lower(a.alias), r.created_at, r.id`, string(owner), areaNames)
	if err != nil {
		return anchor, err
	}
	for areaRows.Next() {
		var alias string
		var id memory.ID
		var version int
		if err := areaRows.Scan(&alias, &id, &version); err != nil {
			areaRows.Close()
			return anchor, err
		}
		existingAreas[alias] = memory.Ref{ID: id, Version: version, Kind: memory.EntityKind}
	}
	if err := areaRows.Err(); err != nil {
		areaRows.Close()
		return anchor, err
	}
	areaRows.Close()

	for i, name := range organize.Areas {
		if ref, ok := existingAreas[areaNames[i]]; ok {
			if anchor.ID == "" {
				anchor = ref
			}
			continue
		}
		id, err := claimstore.EntityTx(ctx, tx, owner, "area", name)
		if err != nil {
			return anchor, err
		}
		if anchor.ID == "" {
			anchor.ID, anchor.Kind = id, memory.EntityKind
			if err := tx.QueryRow(ctx, "SELECT version FROM owner_memory_records WHERE owner_id=$1 AND id=$2", string(owner), string(id)).Scan(&anchor.Version); err != nil {
				return anchor, err
			}
		}
	}

	// Only touch active projects that do not yet have an active, unmerged
	// project entity carrying work_item_id for their current title.
	rows, err := tx.Query(ctx, `SELECT w.id::text, w.title
		FROM work_items w
		WHERE w.owner_id=$1 AND w.kind='project' AND w.status<>'done'
		  AND NOT EXISTS (
		    SELECT 1
		    FROM aliases a
		    JOIN entity_versions e ON (e.owner_id, e.entity_id) = (a.owner_id, a.entity_id)
		    JOIN owner_memory_records r ON (r.owner_id, r.id, r.version) = (e.owner_id, e.entity_id, e.version)
		    WHERE a.owner_id=w.owner_id AND lower(a.alias)=lower(btrim(w.title, $2))
		      AND e.entity_type='project' AND r.kind='entity' AND r.state='active'
		      AND (e.disambiguation ? 'work_item_id')`+notMergedSQL+`
		  )
		ORDER BY w.created_at, w.id`, string(owner), claimstore.EntityWhitespace)
	if err != nil {
		return anchor, err
	}
	type project struct{ id, name string }
	projects := []project{}
	for rows.Next() {
		var p project
		if err := rows.Scan(&p.id, &p.name); err != nil {
			rows.Close()
			return anchor, err
		}
		projects = append(projects, p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return anchor, err
	}
	for _, p := range projects {
		id, err := claimstore.EntityTx(ctx, tx, owner, "project", p.name)
		if err != nil {
			return anchor, err
		}
		if _, err := tx.Exec(ctx, `UPDATE entity_versions ev SET disambiguation=ev.disambiguation || jsonb_build_object('work_item_id',$3::text)
 FROM owner_memory_records r WHERE (ev.owner_id,ev.entity_id,ev.version)=(r.owner_id,r.id,r.version)
 AND ev.owner_id=$1 AND ev.entity_id=$2 AND NOT(ev.disambiguation ? 'work_item_id')`, string(owner), string(id), p.id); err != nil {
			return anchor, err
		}
	}
	return anchor, nil
}

var OrganizeEligible = ` FROM claims cl JOIN owner_memory_records r ON(r.owner_id,r.id)=(cl.owner_id,cl.id)
 JOIN claim_revisions c ON(c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
 JOIN record_versions rv ON(rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 WHERE r.state='active' AND rv.state='active' AND cl.organized<` + kernel.OrganizeRequiredSQL("c.category", "$1") + ` AND cl.organize_after<=now()
 AND (coalesce(to_jsonb(cl)->>'retired','')='' OR ($1::int>=3 AND c.category='rule' AND cl.organized>0 AND cl.organized<3))
 AND claim_source_is_current(r.owner_id,c.claim_id,c.version,now())`

func EnqueueOrganizeTx(ctx context.Context, tx pgx.Tx, owner memory.ID, now time.Time, version int) (bool, error) {
	var eligible, pending bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1"+OrganizeEligible+" AND cl.owner_id=$2)", version, string(owner)).Scan(&eligible); err != nil {
		return false, err
	}
	if !eligible {
		return false, nil
	}
	if err := tx.QueryRow(ctx, `SELECT EXISTS(
  SELECT 1 FROM memory_jobs j
  WHERE j.owner_id=$1 AND j.stage LIKE 'memory.organize:%'
    AND (j.state IN('queued','leased')
      OR (j.state IN('blocked','failed') AND j.updated_at > $2
        AND NOT EXISTS(SELECT 1 FROM owner_memory_records r WHERE r.owner_id=$1 AND r.kind='claim' AND r.updated_at > j.updated_at)))
)`, string(owner), now.Add(-30*time.Minute)).Scan(&pending); err != nil {
		return false, err
	}
	if pending {
		return false, nil
	}
	anchor, err := SeedOrganizeGroupsTx(ctx, tx, owner)
	if err != nil {
		return false, err
	}
	id := memory.NewID()
	_, err = tx.Exec(ctx, `INSERT INTO memory_jobs(id,owner_id,record_id,record_version,stage,priority,available_at)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, string(id), string(owner), string(anchor.ID), anchor.Version,
		fmt.Sprintf("%s:%d:%s", organize.Stage, version, id), kernel.OrganizePriority, now)
	return err == nil, err
}

// No progress table: pending work is always derived from active claim versions.
func (s *Interp) ScheduleOrganize(ctx context.Context, now time.Time) (int, error) {
	if now.IsZero() {
		return 0, memory.ErrInvalid
	}
	if _, ok := s.TextModel(); !ok {
		return 0, nil
	}
	count := 0
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended(current_database() || ':' || current_schema() || ':organize-schedule',0))"); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT DISTINCT cl.owner_id::text"+OrganizeEligible, organize.RuleVersion)
		if err != nil {
			return err
		}
		owners := []memory.ID{}
		for rows.Next() {
			var owner memory.ID
			if err := rows.Scan(&owner); err != nil {
				rows.Close()
				return err
			}
			owners = append(owners, owner)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, owner := range owners {
			scope := memory.Scope{OwnerID: owner, PrincipalID: "worker", IsOwner: true}
			if err := s.EnsureOwner(ctx, tx, scope); err != nil {
				return err
			}
			if err := kernel.OwnerLock(ctx, tx, owner); err != nil {
				return err
			}
			queued, err := EnqueueOrganizeTx(ctx, tx, owner, now, organize.RuleVersion)
			if err != nil {
				return err
			}
			if queued {
				count++
			}
		}
		return nil
	})
	return count, err
}

func (s *Interp) RunOrganize(ctx context.Context, logger *slog.Logger) {
	timer := time.NewTicker(kernel.OrganizeInterval)
	defer timer.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		if _, err := s.ScheduleOrganize(ctx, time.Now()); err != nil && ctx.Err() == nil {
			s.RecordScheduleFailure(ctx, organize.Stage, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

func organizeVocabularyTx(ctx context.Context, tx pgx.Tx, owner memory.ID) ([]OrganizeGroup, error) {
	groups, err := GroupCandidatesTx(ctx, tx, owner)
	if err != nil {
		return nil, err
	}
	return organize.FilterVocabulary(groups), nil
}

// Organizing, memory comparisons and same-person checks share one rolling-hour
// allowance. All three hold the organize-call session lock through reservation
// and generation, so checking this shared ledger cannot race another call.
// Count invocation reservations, including zero-cost and failed calls; other
// background stages and foreground calls have their own limits.
func (s *Interp) organizeCompareHourlyTx(ctx context.Context, tx pgx.Tx, code string) error {
	stage := organize.Stage
	if strings.HasPrefix(code, "compare") {
		stage = comparison.Stage
	}
	return s.HourlyLimit(ctx, tx, stage, code)
}

// OrganizeStore gives the organize service its reads and writes.
func (s *Interp) OrganizeStore() organize.Store { return organizeStore{s} }

type organizeStore struct{ store *Interp }

// Hold a dedicated session lock over generation, not the user's row lock:
// corrections/deletions can proceed, but a recovered lease cannot race a call.
func (a organizeStore) Session(ctx context.Context) (organize.Session, func(), error) {
	conn, release, err := a.store.OrganizeCallConnection(ctx, "organize_busy", kernel.OrganizeInterval)
	if err != nil {
		return nil, nil, err
	}
	return organizeSession{store: a.store, conn: conn}, release, nil
}

type organizeSession struct {
	store *Interp
	conn  *pgxpool.Conn
}

func (a organizeSession) Ready() error {
	if p, ok := a.store.TextModel(); !ok || !a.store.ModelAvailable(p.ID) {
		return &worker.JobError{Code: "provider_unavailable", Until: time.Now().Add(kernel.OrganizeInterval), NoAttempt: true}
	}
	return nil
}

func (a organizeSession) NextBatch(ctx context.Context, j worker.Job, version int) (organize.Batch, bool, error) {
	batch := organize.Batch{Memories: []OrganizeMemory{}}
	found := false
	err := pgx.BeginFunc(ctx, a.conn, func(tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, j.OwnerID); err != nil {
			return err
		}
		if err := kernel.LockJob(ctx, tx, j); err != nil {
			return err
		}
		if _, err := SeedOrganizeGroupsTx(ctx, tx, j.OwnerID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT r.id::text,r.version,c.value #>> '{}',rv.expressed_at`+OrganizeEligible+`
 AND cl.owner_id=$2 ORDER BY EXISTS(SELECT 1 FROM evidence e JOIN archive_entries ae ON(ae.owner_id,ae.source_id,ae.source_version)=(e.owner_id,e.source_id,e.source_version)
 WHERE (e.owner_id,e.target_id,e.target_version)=(c.owner_id,c.claim_id,c.version)),r.created_at DESC,r.id LIMIT $3`, version, string(j.OwnerID), organize.BatchLimit)
		if err != nil {
			return err
		}
		for rows.Next() {
			m := OrganizeMemory{N: len(batch.Memories) + 1, Ref: memory.Ref{Kind: memory.ClaimKind}}
			if err := rows.Scan(&m.Ref.ID, &m.Ref.Version, &m.Text, &m.ExpressedAt); err != nil {
				rows.Close()
				return err
			}
			batch.Memories = append(batch.Memories, m)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(batch.Memories) == 0 {
			return kernel.Acknowledge(ctx, tx, j)
		}
		// Enrich each claim with its source conversation title and sibling course/project entities
		// so organize can accurately disambiguate shorthand references (e.g. "A1", "作业", "报告").
		if err := enrichOrganizeContextTx(ctx, tx, j.OwnerID, batch.Memories); err != nil {
			return err
		}
		if err := a.store.organizeCompareHourlyTx(ctx, tx, "organize_hourly_limit"); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT settings->>'timezone' FROM workspace_owners WHERE owner_id=$1", string(j.OwnerID)).Scan(&batch.Timezone); err != nil {
			return err
		}
		batch.Groups, err = organizeVocabularyTx(ctx, tx, j.OwnerID)
		found = err == nil
		return err
	})
	return batch, found, err
}

func (a organizeSession) Apply(ctx context.Context, j worker.Job, result organize.Result) (organize.Applied, error) {
	var applied organize.Applied
	err := kernel.BackgroundResultTx(ctx, a.conn, j.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := kernel.OwnerLock(ctx, tx, j.OwnerID); err != nil {
			return err
		}
		if err := kernel.LockJob(ctx, tx, j); err != nil {
			return err
		}
		var err error
		applied, err = organize.Apply(ctx, organizeUnit{tx: tx, job: j}, result)
		return err
	})
	if err != nil {
		return organize.Applied{}, err
	}
	return applied, nil
}

// organizeUnit is the storage of the result of one organize batch.
type organizeUnit struct {
	tx  pgx.Tx
	job worker.Job
}

func (u organizeUnit) owner() string { return string(u.job.OwnerID) }

// Current locks every still-current row before groups are made or labels change.
func (u organizeUnit) Current(ctx context.Context, ref memory.Ref, version int) (bool, error) {
	var id memory.ID
	err := u.tx.QueryRow(ctx, `SELECT r.id::text`+OrganizeEligible+` AND cl.owner_id=$2 AND cl.id=$3 AND r.version=$4 FOR UPDATE OF r,cl`, version, u.owner(), string(ref.ID), ref.Version).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (u organizeUnit) Groups(ctx context.Context, items map[int]organize.Item, declared []organize.Group, current map[int]bool) (map[int][]organize.Group, error) {
	return resolveOrganizeGroupsTx(ctx, u.tx, u.job.OwnerID, items, declared, current)
}

func (u organizeUnit) Defer(ctx context.Context, id memory.ID) error {
	var attempts int
	if err := u.tx.QueryRow(ctx, "UPDATE claims SET organize_attempts=organize_attempts+1 WHERE owner_id=$1 AND id=$2 RETURNING organize_attempts", u.owner(), string(id)).Scan(&attempts); err != nil {
		return err
	}
	_, err := u.tx.Exec(ctx, "UPDATE claims SET organize_after=clock_timestamp()+$3*interval '1 second' WHERE owner_id=$1 AND id=$2", u.owner(), string(id), kernel.RetryDelay(attempts).Seconds())
	return err
}

func (u organizeUnit) Count(ctx context.Context, outcome, reason string, n int) error {
	return kernel.StageEvent(ctx, u.tx, u.job.OwnerID, organize.Stage, outcome, reason, n)
}

func (u organizeUnit) Label(ctx context.Context, ref memory.Ref, category string, durable *bool) error {
	_, err := u.tx.Exec(ctx, "UPDATE claim_revisions SET category=$4,durable=$5 WHERE owner_id=$1 AND claim_id=$2 AND version=$3", u.owner(), string(ref.ID), ref.Version, category, durable)
	return err
}

func (u organizeUnit) SetLayer(ctx context.Context, ref memory.Ref, layer string) error {
	if !organize.ValidMemoryLayer(layer) {
		return nil
	}
	var supported bool
	if err := u.tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid='claim_revisions'::regclass AND attname='memory_layer' AND NOT attisdropped)").Scan(&supported); err != nil || !supported {
		return err
	}
	_, err := u.tx.Exec(ctx, "UPDATE claim_revisions SET memory_layer=$4 WHERE owner_id=$1 AND claim_id=$2 AND version=$3", u.owner(), string(ref.ID), ref.Version, layer)
	return err
}

func (u organizeUnit) RetireNoise(ctx context.Context, ref memory.Ref, reason string, version int) (bool, error) {
	// Re-verify all three protection shields inside the locked transaction:
	// never auto-retire confirmed, owner-edited, pinned, repeated, or
	// previously restored memories.
	var protected bool
	err := u.tx.QueryRow(ctx, `SELECT
		c.confirmation='confirmed'
		OR EXISTS(SELECT 1 FROM record_versions ed WHERE ed.owner_id=r.owner_id AND ed.record_id=r.id AND ed.version>1 AND ed.actor='user')
		OR EXISTS(SELECT 1 FROM activity a WHERE a.owner_id=r.owner_id AND a.record_id=r.id AND a.pinned)
		OR EXISTS(SELECT 1 FROM use_events ue WHERE ue.owner_id=r.owner_id AND ue.record_id=r.id AND ue.kind IN ('user_mention','confirmation','adoption'))
		OR EXISTS(SELECT 1 FROM background_markers bm WHERE bm.owner_id=r.owner_id AND bm.record_id=r.id AND bm.stage LIKE 'memory.organize:%:restored:%')
		OR (SELECT count(DISTINCT coalesce(nullif(sc.conversation_key,''),e.source_id::text)) FROM evidence e LEFT JOIN source_contexts sc ON(sc.owner_id,sc.source_id,sc.source_version)=(e.owner_id,e.source_id,e.source_version) WHERE e.owner_id=r.owner_id AND e.target_id=r.id AND e.target_version=r.version AND e.stance='supports')>=2
	 FROM owner_memory_records r
	 JOIN claim_revisions c ON(c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
	 WHERE r.owner_id=$1 AND r.id=$2 AND r.version=$3`, u.owner(), string(ref.ID), ref.Version).Scan(&protected)
	if err != nil || protected {
		return false, err
	}
	var hasReasonCol bool
	if err := u.tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid='claims'::regclass AND attname='retired_reason' AND NOT attisdropped)").Scan(&hasReasonCol); err != nil || !hasReasonCol {
		return false, err
	}
	type snapshot struct {
		Retired  string     `json:"retired"`
		Reason   string     `json:"reason,omitempty"`
		By       *string    `json:"by"`
		At       *time.Time `json:"at"`
		Compared int        `json:"compared"`
		Version  int        `json:"version"`
	}
	var before snapshot
	if err := u.tx.QueryRow(ctx, `SELECT cl.retired,coalesce(cl.retired_reason,''),cl.retired_by::text,cl.retired_at,cl.compared,r.version
	 FROM claims cl JOIN owner_memory_records r ON(r.owner_id,r.id)=(cl.owner_id,cl.id)
	 WHERE cl.owner_id=$1 AND cl.id=$2`, u.owner(), string(ref.ID)).Scan(&before.Retired, &before.Reason, &before.By, &before.At, &before.Compared, &before.Version); err != nil {
		return false, err
	}
	if before.Retired != "" {
		return false, nil
	}
	if _, err := u.tx.Exec(ctx, `UPDATE claims SET retired='noise',retired_reason=$3,retired_by=NULL,retired_at=now() WHERE owner_id=$1 AND id=$2`, u.owner(), string(ref.ID), reason); err != nil {
		return false, err
	}
	if _, err := u.tx.Exec(ctx, `DELETE FROM deadlines WHERE owner_id=$1 AND claim_id=$2`, u.owner(), string(ref.ID)); err != nil {
		return false, err
	}
	if _, err := u.tx.Exec(ctx, `DELETE FROM assistant_requirements WHERE owner_id=$1 AND claim_id=$2`, u.owner(), string(ref.ID)); err != nil {
		return false, err
	}
	var after snapshot
	if err := u.tx.QueryRow(ctx, `SELECT cl.retired,coalesce(cl.retired_reason,''),cl.retired_by::text,cl.retired_at,cl.compared,r.version
	 FROM claims cl JOIN owner_memory_records r ON(r.owner_id,r.id)=(cl.owner_id,cl.id)
	 WHERE cl.owner_id=$1 AND cl.id=$2`, u.owner(), string(ref.ID)).Scan(&after.Retired, &after.Reason, &after.By, &after.At, &after.Compared, &after.Version); err != nil {
		return false, err
	}
	afterHash := fmt.Sprintf("%x", sha256.Sum256(kernel.JSON(after)))
	actionID := string(memory.NewID())
	changes := kernel.JSON([]map[string]any{{"table": "claim_retirement", "id": string(ref.ID), "before": before, "afterHash": afterHash, "rule": version}})
	summary := organize.HygieneSummary(reason)
	if _, err := u.tx.Exec(ctx, "INSERT INTO action_log(owner_id,id,source,summary,changes) VALUES($1,$2,'background_tidy',$3,$4)", u.owner(), actionID, summary, changes); err != nil {
		return false, err
	}
	return true, nil
}

func (u organizeUnit) SetGroups(ctx context.Context, ref memory.Ref, groups []organize.Group) error {
	if _, err := u.tx.Exec(ctx, "DELETE FROM claim_mentions WHERE owner_id=$1 AND claim_id=$2 AND claim_version=$3 AND role IN('project','topic','area')", u.owner(), string(ref.ID), ref.Version); err != nil {
		return err
	}
	for _, g := range groups {
		if _, err := u.tx.Exec(ctx, "INSERT INTO claim_mentions(owner_id,claim_id,claim_version,entity_id,role) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING", u.owner(), string(ref.ID), ref.Version, string(g.ID), g.Type); err != nil {
			return err
		}
	}
	return nil
}

func (u organizeUnit) Dates(ctx context.Context, m organize.Memory, deadlines []organize.Deadline, timezone string) (int, error) {
	cm := kernel.CardMemory{N: 1, Text: m.Text, Ref: m.Ref}
	if m.ExpressedAt != nil {
		cm.ExpressedAt = m.ExpressedAt.Format(time.RFC3339Nano)
	}
	var previous []string
	if err := u.tx.QueryRow(ctx, "SELECT coalesce(array_agg(id::text),'{}') FROM deadlines WHERE owner_id=$1 AND claim_id=$2", u.owner(), string(m.Ref.ID)).Scan(&previous); err != nil {
		return 0, err
	}
	if err := statestore.WriteOrganizedDeadlinesTx(ctx, u.tx, u.job.OwnerID, cm, deadlines, timezone); err != nil {
		return 0, err
	}
	var withdrawn int
	err := u.tx.QueryRow(ctx, `SELECT count(*) FROM unnest($2::uuid[]) old(id) WHERE NOT EXISTS(SELECT 1 FROM deadlines d WHERE d.owner_id=$1 AND d.id=old.id)`, u.owner(), previous).Scan(&withdrawn)
	return withdrawn, err
}

func (u organizeUnit) Requirement(ctx context.Context, ref memory.Ref, rule, unrestricted bool, scope string) (int, error) {
	removed, err := u.tx.Exec(ctx, "DELETE FROM assistant_requirements WHERE owner_id=$1 AND claim_id=$2", u.owner(), string(ref.ID))
	if err != nil {
		return 0, err
	}
	if rule {
		if _, err := u.tx.Exec(ctx, "INSERT INTO assistant_requirements(owner_id,claim_id,claim_version,unrestricted,scope) VALUES($1,$2,$3,$4,$5)", u.owner(), string(ref.ID), ref.Version, unrestricted, scope); err != nil {
			return 0, err
		}
	}
	return int(removed.RowsAffected()), nil
}

func (u organizeUnit) Organized(ctx context.Context, id memory.ID, version int) error {
	_, err := u.tx.Exec(ctx, "UPDATE claims SET organized=$3,organize_attempts=0,organize_after='-infinity' WHERE owner_id=$1 AND id=$2", u.owner(), string(id), version)
	return err
}

func (u organizeUnit) Finish(ctx context.Context) error {
	if err := kernel.Acknowledge(ctx, u.tx, u.job); err != nil {
		return err
	}
	if err := kernel.DiscardPaidResult(ctx, u.tx, u.job); err != nil {
		return err
	}
	_, err := EnqueueOrganizeTx(ctx, u.tx, u.job.OwnerID, time.Now(), organize.RuleVersion)
	return err
}

func FindOrganizeGroupTx(ctx context.Context, tx pgx.Tx, owner memory.ID, kind, name string) (memory.ID, error) {
	var id memory.ID
	err := tx.QueryRow(ctx, `SELECT ev.entity_id::text FROM entity_versions ev JOIN owner_memory_records r ON(r.owner_id,r.id,r.version)=(ev.owner_id,ev.entity_id,ev.version)
 WHERE ev.owner_id=$1 AND ev.entity_type=$2 AND r.state='active' AND EXISTS(SELECT 1 FROM aliases a WHERE a.owner_id=ev.owner_id AND a.entity_id=ev.entity_id AND lower(btrim(a.alias,$4))=lower($3))
 ORDER BY r.created_at,r.id LIMIT 1`, string(owner), kind, strings.TrimSpace(name), claimstore.EntityWhitespace).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return memoryread.ResolveMergedEntityTx(ctx, tx, owner, id)
}

// declarations are the declared groups that a current statement uses.
func resolveOrganizeGroupsTx(ctx context.Context, tx pgx.Tx, owner memory.ID, items map[int]organize.Item, declarations []OrganizeGroup, eligible map[int]bool) (map[int][]OrganizeGroup, error) {
	out := map[int][]OrganizeGroup{}
	// Take the same alias-creation lock as entityTx before resolving any names.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", string(owner)+":entities"); err != nil {
		return nil, err
	}
	for _, g := range declarations {
		id, err := FindOrganizeGroupTx(ctx, tx, owner, g.Type, g.Name)
		if err != nil {
			return nil, err
		}
		if id != "" {
			continue
		}
		id, err = claimstore.EntityTx(ctx, tx, owner, g.Type, g.Name)
		if err != nil {
			return nil, err
		}
		if g.Description != "" {
			if _, err := tx.Exec(ctx, "UPDATE entity_versions SET disambiguation=disambiguation || jsonb_build_object('description',$3::text) WHERE owner_id=$1 AND entity_id=$2 AND version=1", string(owner), string(id), g.Description); err != nil {
				return nil, err
			}
		}
		if g.Parent != "" {
			if err := linkOrganizeParentTx(ctx, tx, owner, id, g.Parent); err != nil {
				return nil, err
			}
		}
	}
	for n, item := range items {
		if !eligible[n] {
			continue
		}
		for _, g := range item.Groups {
			id, err := FindOrganizeGroupTx(ctx, tx, owner, g.Type, g.Name)
			if err != nil {
				return nil, err
			}
			if id != "" {
				g.ID = id
				out[n] = append(out[n], g)
			}
		}
	}
	return out, nil
}

func enrichOrganizeContextTx(ctx context.Context, tx pgx.Tx, owner memory.ID, memories []OrganizeMemory) error {
	if len(memories) == 0 {
		return nil
	}
	claimIDs := make([]string, 0, len(memories))
	idxByClaim := make(map[string]int, len(memories))
	for i, m := range memories {
		id := string(m.Ref.ID)
		claimIDs = append(claimIDs, id)
		idxByClaim[id] = i
	}
	rows, err := tx.Query(ctx, `
SELECT DISTINCT ON (e.target_id) e.target_id::text, coalesce(sv.title, ''), coalesce(sc.conversation_key, ''), coalesce(s.connector, '')
FROM evidence e
LEFT JOIN sources s ON (s.owner_id, s.id) = (e.owner_id, e.source_id)
LEFT JOIN source_versions sv ON (sv.owner_id, sv.source_id, sv.version) = (e.owner_id, e.source_id, e.source_version)
LEFT JOIN source_contexts sc ON (sc.owner_id, sc.source_id, sc.source_version) = (e.owner_id, e.source_id, e.source_version)
WHERE e.owner_id = $1 AND e.target_id = ANY($2::uuid[])
ORDER BY e.target_id, (coalesce(sc.conversation_key, '') = ''), e.id`, string(owner), claimIDs)
	if err != nil {
		return err
	}
	convByClaim := map[string]string{}
	convKeys := []string{}
	seenConv := map[string]bool{}
	for rows.Next() {
		var cid, title, ckey, connector string
		if err := rows.Scan(&cid, &title, &ckey, &connector); err != nil {
			rows.Close()
			return err
		}
		if idx, ok := idxByClaim[cid]; ok {
			if strings.TrimSpace(title) != "" {
				memories[idx].SourceTitle = strings.TrimSpace(title)
			}
			if strings.TrimSpace(connector) != "" {
				memories[idx].SourceConnector = strings.TrimSpace(connector)
			}
		}
		if ckey != "" {
			convByClaim[cid] = ckey
			if !seenConv[ckey] {
				seenConv[ckey] = true
				convKeys = append(convKeys, ckey)
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	// Populate protection shields so the model and Apply know which claims are
	// owner-confirmed, edited, pinned, user-adopted, repeated, or user-restored.
	protRows, err := tx.Query(ctx, `
SELECT r.id::text,
	(c.confirmation='confirmed'
	 OR EXISTS(SELECT 1 FROM record_versions ed WHERE ed.owner_id=r.owner_id AND ed.record_id=r.id AND ed.version>1 AND ed.actor='user')
	 OR EXISTS(SELECT 1 FROM activity a WHERE a.owner_id=r.owner_id AND a.record_id=r.id AND a.pinned)
	 OR EXISTS(SELECT 1 FROM use_events ue WHERE ue.owner_id=r.owner_id AND ue.record_id=r.id AND ue.kind IN ('user_mention','confirmation','adoption'))
	 OR EXISTS(SELECT 1 FROM background_markers bm WHERE bm.owner_id=r.owner_id AND bm.record_id=r.id AND bm.stage LIKE 'memory.organize:%:restored:%')
	 OR (SELECT count(DISTINCT coalesce(nullif(sc.conversation_key,''),e.source_id::text)) FROM evidence e LEFT JOIN source_contexts sc ON(sc.owner_id,sc.source_id,sc.source_version)=(e.owner_id,e.source_id,e.source_version) WHERE e.owner_id=r.owner_id AND e.target_id=r.id AND e.target_version=r.version AND e.stance='supports')>=2)
FROM owner_memory_records r
JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, r.version)
WHERE r.owner_id = $1 AND r.id = ANY($2::uuid[])`, string(owner), claimIDs)
	if err != nil {
		return err
	}
	for protRows.Next() {
		var cid string
		var prot bool
		if err := protRows.Scan(&cid, &prot); err != nil {
			protRows.Close()
			return err
		}
		if idx, ok := idxByClaim[cid]; ok {
			memories[idx].Protected = prot
		}
	}
	if err := protRows.Err(); err != nil {
		protRows.Close()
		return err
	}
	protRows.Close()

	if len(convKeys) == 0 {
		return nil
	}
	sibRows, err := tx.Query(ctx, `
SELECT sc.conversation_key, ev.name, count(DISTINCT e.target_id) AS cnt
FROM source_contexts sc
JOIN evidence e ON (e.owner_id, e.source_id, e.source_version) = (sc.owner_id, sc.source_id, sc.source_version)
JOIN claim_mentions cm ON (cm.owner_id, cm.claim_id, cm.claim_version) = (e.owner_id, e.target_id, e.target_version)
JOIN owner_memory_records er ON (er.owner_id, er.id) = (cm.owner_id, cm.entity_id) AND er.state = 'active'
JOIN entity_versions ev ON (ev.owner_id, ev.entity_id, ev.version) = (er.owner_id, er.id, er.version)
WHERE sc.owner_id = $1 AND sc.conversation_key = ANY($2::text[])
  AND ev.entity_type IN ('project', 'area')
GROUP BY sc.conversation_key, ev.entity_type, ev.name
ORDER BY sc.conversation_key, (ev.entity_type <> 'project'), count(DISTINCT e.target_id) DESC, ev.name`, string(owner), convKeys)
	if err != nil {
		return err
	}
	sibByConv := map[string][]string{}
	for sibRows.Next() {
		var ckey, name string
		var cnt int
		if err := sibRows.Scan(&ckey, &name, &cnt); err != nil {
			sibRows.Close()
			return err
		}
		if len(sibByConv[ckey]) < 4 {
			sibByConv[ckey] = append(sibByConv[ckey], name)
		}
	}
	if err := sibRows.Err(); err != nil {
		sibRows.Close()
		return err
	}
	sibRows.Close()

	for i, m := range memories {
		if ckey := convByClaim[string(m.Ref.ID)]; ckey != "" {
			if sibs := sibByConv[ckey]; len(sibs) > 0 {
				memories[i].ContextEntities = sibs
			}
		}
	}
	return nil
}

func linkOrganizeParentTx(ctx context.Context, tx pgx.Tx, owner, childID memory.ID, parentName string) error {
	parentName = strings.TrimSpace(parentName)
	if parentName == "" || childID == "" {
		return nil
	}
	var parentID memory.ID
	for _, kind := range []string{"project", "area", "topic"} {
		id, err := FindOrganizeGroupTx(ctx, tx, owner, kind, parentName)
		if err != nil {
			return err
		}
		if id != "" && id != childID {
			parentID = id
			break
		}
	}
	if parentID == "" {
		return nil
	}
	_, err := tx.Exec(ctx, `
INSERT INTO entity_relations (owner_id, from_entity_id, to_entity_id, relation_type, origin, evidence_note, undone_at, updated_at)
VALUES ($1, $2::uuid, $3::uuid, 'belongs_to', 'organize', 'organize_declared_parent', NULL, now())
ON CONFLICT (owner_id, from_entity_id, to_entity_id, relation_type)
DO UPDATE SET undone_at = NULL, updated_at = now()`, string(owner), string(childID), string(parentID))
	return err
}

// GroupCandidatesTx counts current mentions only. A subject alone does not
// make a statement a member of a group.
func GroupCandidatesTx(ctx context.Context, tx pgx.Tx, owner memory.ID) ([]OrganizeGroup, error) {
	rows, err := tx.Query(ctx, `
SELECT ev.entity_id::text,ev.entity_type,ev.name,coalesce(ev.disambiguation->>'description',''),
 (SELECT count(*) FROM claim_mentions cm
  JOIN claims cl ON (cl.owner_id,cl.id)=(cm.owner_id,cm.claim_id)
  JOIN owner_memory_records mr ON (mr.owner_id,mr.id,mr.version)=(cm.owner_id,cm.claim_id,cm.claim_version)
  WHERE cm.owner_id=ev.owner_id AND cm.entity_id=ev.entity_id AND cl.retired='' AND mr.state='active'),
 ev.entity_type='project' AND (ev.disambiguation ? 'work_item_id' OR EXISTS (
  SELECT 1 FROM work_items w WHERE w.owner_id=ev.owner_id AND w.kind='project'
   AND w.status<>'done' AND lower(btrim(w.title))=lower(btrim(ev.name))))
FROM entity_versions ev JOIN owner_memory_records r ON(r.owner_id,r.id,r.version)=(ev.owner_id,ev.entity_id,ev.version)
WHERE ev.owner_id=$1 AND r.state='active' AND ev.entity_type IN('project','topic','area')
 AND NOT EXISTS(SELECT 1 FROM entity_merges m WHERE m.owner_id=ev.owner_id AND m.merged_id=ev.entity_id AND m.undone_at IS NULL)
ORDER BY ev.entity_type,ev.name,ev.entity_id`, string(owner))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (OrganizeGroup, error) {
		var g OrganizeGroup
		err := row.Scan(&g.ID, &g.Type, &g.Name, &g.Description, &g.Mentions, &g.Official)
		return g, err
	})
}
