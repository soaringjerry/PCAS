package statestore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
)

var _ persona.Store = (*State)(nil)

func (s *State) ReadPersona(ctx context.Context, owner memory.ID) (persona.Snapshot, error) {
	var row persona.Snapshot
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		f, err := LoadGraphSensitivityFilterTx(ctx, tx, owner)
		if err != nil {
			return err
		}
		row, err = ReadPersonaTx(ctx, tx, owner, f, PersonaQuery{})
		return err
	})
	return row, err
}

// ReadPersonaTx resolves the exact versions used by the mirror. An obsolete
// reference retains its identity but never supplies text from a new version.
func ReadPersonaTx(ctx context.Context, tx pgx.Tx, owner memory.ID, f GraphSensitivityFilter, q PersonaQuery) (persona.Snapshot, error) {
	var row persona.Snapshot
	var mirror persona.PersonaMirror
	err := tx.QueryRow(ctx, `SELECT mirror_json,dossier_stats,evidence_refs,input_hash,model,built_at,stale OR rule<>$2
 FROM owner_personas WHERE owner_id=$1`, string(owner), persona.RuleVersion).Scan(&mirror, &row.Stats, &row.Refs, &row.InputHash, &row.Model, &row.BuiltAt, &row.Stale)
	if errors.Is(err, pgx.ErrNoRows) {
		return persona.Snapshot{}, nil
	}
	if err != nil {
		return row, err
	}
	if row.BuiltAt == nil {
		return row, nil
	}
	aliases := mirror.EvidenceAliases()
	if len(row.Refs) == 0 || len(aliases) != len(row.Refs) || mirror.Headline == "" {
		row.Stale = true
		return row, nil
	}
	row.Mirror = &mirror
	row.Ready = true
	err = resolvePersonaTx(ctx, tx, owner, f, q, &row)
	return row, err
}

func resolvePersonaTx(ctx context.Context, tx pgx.Tx, owner memory.ID, f GraphSensitivityFilter, q PersonaQuery, row *persona.Snapshot) error {
	var claims, sources []string
	q.IDs = []string{}
	for _, ref := range row.Refs {
		if !ref.ID.Valid() {
			continue
		}
		id := string(ref.ID)
		q.IDs = append(q.IDs, id)
		if ref.Kind == memory.ClaimKind {
			claims = append(claims, id)
		} else {
			sources = append(sources, id)
		}
	}
	bc, err := BlockedEvidenceClaimsTx(ctx, tx, string(owner), claims, f)
	if err != nil {
		return err
	}
	bs, err := BlockedEvidenceSourcesTx(ctx, tx, string(owner), sources, f)
	if err != nil {
		return err
	}
	q.Limit = len(row.Refs)
	var ds persona.Dataset
	if err = PersonaRecordsTx(ctx, tx, owner, f, q, &ds); err != nil {
		return err
	}
	current := map[memory.Ref]persona.ObservationRecord{}
	for _, r := range ds.Records {
		if !bc[string(r.Ref.ID)] && !bs[string(r.Ref.ID)] {
			current[r.Ref] = r
		}
	}
	aliases := row.Mirror.EvidenceAliases()
	for i, ref := range row.Refs {
		r, ok := current[ref]
		preview := persona.PersonaEvidencePreview{Ref: ref, Alias: aliases[i], Kind: string(ref.Kind), Current: ok}
		if ok {
			preview.Connector = r.Connector
			preview.Title = r.Title
			preview.At = &r.At
			text := []rune(r.Text)
			preview.Excerpt = string(text[:min(280, len(text))])
		} else {
			row.Stale = true
		}
		row.Evidence = append(row.Evidence, preview)
	}
	if row.Stale {
		row.Mirror = nil
		row.Ready = false
	}
	return nil
}

func (s *State) SavePersona(ctx context.Context, owner memory.ID, row persona.Snapshot, job *worker.Job) error {
	if row.Mirror == nil || len(row.Refs) == 0 || len(row.Mirror.EvidenceAliases()) != len(row.Refs) || row.BuiltAt == nil {
		return memory.ErrInvalid
	}
	return kernel.BackgroundResultTx(ctx, s.Pool, owner, func(ctx context.Context, tx pgx.Tx) error {
		if job != nil {
			if job.OwnerID != owner {
				return memory.ErrForbidden
			}
			if err := kernel.LockJob(ctx, tx, *job); err != nil {
				return err
			}
		}
		f, err := LoadGraphSensitivityFilterTx(ctx, tx, owner)
		if err != nil {
			return err
		}
		checked := row
		if err = resolvePersonaTx(ctx, tx, owner, f, PersonaQuery{}, &checked); err != nil {
			return err
		}
		if !checked.Stale {
			_, err = tx.Exec(ctx, `INSERT INTO owner_personas(owner_id,rule,mirror_json,dossier_stats,evidence_refs,input_hash,model,built_at,stale)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,false) ON CONFLICT(owner_id) DO UPDATE SET
 rule=excluded.rule,mirror_json=excluded.mirror_json,dossier_stats=excluded.dossier_stats,evidence_refs=excluded.evidence_refs,
 input_hash=excluded.input_hash,model=excluded.model,built_at=excluded.built_at,stale=false,updated_at=now()
 WHERE owner_personas.built_at IS NULL OR owner_personas.built_at<=excluded.built_at`,
				string(owner), persona.RuleVersion, row.Mirror, row.Stats, row.Refs, row.InputHash, row.Model, row.BuiltAt)
			if err != nil {
				return err
			}
		} else if job == nil {
			return memory.ErrConflict
		}
		if job != nil {
			if err := kernel.DiscardPaidResult(ctx, tx, *job); err != nil {
				return err
			}
			return kernel.Acknowledge(ctx, tx, *job)
		}
		return nil
	})
}

func (s *State) FinishPersonaJob(ctx context.Context, job worker.Job, discard bool) error {
	return kernel.BackgroundResultTx(ctx, s.Pool, job.OwnerID, func(ctx context.Context, tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, job); err != nil {
			return err
		}
		if discard {
			return kernel.DiscardPaidResult(ctx, tx, job)
		}
		// Refresh built_at on unchanged-hash no-ops so EnqueuePersonaTx does not
		// re-run a full dataset scan on every scheduler window.
		_, _ = tx.Exec(ctx, "UPDATE owner_personas SET built_at=now(),updated_at=now() WHERE owner_id=$1 AND NOT stale", string(job.OwnerID))
		return kernel.Acknowledge(ctx, tx, job)
	})
}

func EnqueuePersonaTx(ctx context.Context, tx pgx.Tx, owner memory.ID, anchor memory.Ref, now time.Time) (int, error) {
	if !owner.Valid() || !anchor.ID.Valid() {
		return 0, nil
	}
	var installed bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('owner_personas') IS NOT NULL").Scan(&installed); err != nil || !installed {
		return 0, err
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", string(owner)+":persona"); err != nil {
		return 0, err
	}
	id := memory.NewID()
	tag, err := tx.Exec(ctx, `INSERT INTO memory_jobs(id,owner_id,record_id,record_version,stage,priority,available_at)
 SELECT $1,$2,$3,$4,$5,$6,$7
 WHERE NOT EXISTS(SELECT 1 FROM memory_jobs WHERE owner_id=$2 AND stage LIKE 'memory.persona:%'
 AND (state IN ('queued','leased') OR updated_at>$8))
 AND NOT EXISTS(SELECT 1 FROM owner_personas p WHERE p.owner_id=$2 AND (p.built_at>$8 OR (
 p.built_at IS NOT NULL AND NOT p.stale AND p.rule=$9
 AND NOT EXISTS(SELECT 1 FROM owner_memory_records r WHERE r.owner_id=$2 AND r.kind IN ('source','claim','entity') AND r.updated_at>p.built_at)
 AND NOT EXISTS(SELECT 1 FROM work_items WHERE owner_id=$2 AND updated_at>p.built_at)
 AND NOT EXISTS(SELECT 1 FROM owner_memory_policy WHERE owner_id=$2 AND updated_at>p.built_at)
 AND NOT EXISTS(SELECT 1 FROM action_log WHERE owner_id=$2 AND greatest(created_at,undone_at)>p.built_at)
 AND NOT EXISTS(SELECT 1 FROM memory_signals WHERE owner_id=$2 AND kind='location' AND created_at>p.built_at)
 AND NOT EXISTS(SELECT 1 FROM jsonb_to_recordset(p.evidence_refs) AS e(id uuid,version int)
 LEFT JOIN owner_memory_records r ON (r.owner_id,r.id,r.version)=($2,e.id,e.version)
 LEFT JOIN claims c ON (c.owner_id,c.id)=(r.owner_id,r.id)
 WHERE r.state IS DISTINCT FROM 'active' OR c.retired<>'')
 )))`, string(id), string(owner), string(anchor.ID), anchor.Version, persona.Stage+":"+string(id), graphDetectivePriority+1, now, now.Add(-persona.MinimumInterval), persona.RuleVersion)
	return int(tag.RowsAffected()), err
}
