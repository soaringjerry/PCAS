package intakestore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/input/attachment"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/worker"
)

func (s *Intake) IngestAttachment(ctx context.Context, scope memory.Scope, in memory.IngestRequest, r io.Reader) (memory.IngestResult, error) {
	var result memory.IngestResult
	if err := kernel.RequireOwner(scope); err != nil {
		return result, err
	}
	if s.Blobs == nil {
		return result, memory.ErrUnavailable
	}
	if !kernel.OneOf(in.MediaType, "application/x-pcas-archive", "application/pdf", "image/png", "image/jpeg", "image/webp", "image/tiff", "audio/mpeg", "audio/wav", "audio/mp4", "audio/ogg") || kernel.RequireText(in.Title) != nil || len(in.Title) > 2000 || in.Connector == "" || in.ExternalID == "" || in.ExternalVersion == "" {
		return result, memory.ErrInvalid
	}
	key, err := s.Blobs.Put(ctx, scope, r)
	if err != nil {
		return result, err
	}
	in.Text = attachment.Placeholder(strings.Split(strings.Split(key, "/")[1], "-")[0])
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var err error
		result, err = s.IngestAttachmentTx(ctx, tx, scope, in, key)
		return err
	})
	if err != nil { // An uncommitted upload is cleaned only when no committed source uses it.
		_, _ = s.Pool.Exec(context.WithoutCancel(ctx), "INSERT INTO blob_cleanup_jobs(owner_id,blob_key) VALUES($1,$2) ON CONFLICT DO NOTHING", string(scope.OwnerID), key)
	}
	return result, err
}

// IngestDerivedAttachment stores a binary attachment linked to a parent source
// (e.g. a PDF or image attached to a synced Gmail email) and enqueues source.parse.
func (s *Intake) IngestDerivedAttachment(ctx context.Context, scope memory.Scope, in memory.IngestRequest, parent memory.Ref, r io.Reader) (memory.IngestResult, error) {
	res, err := s.IngestAttachment(ctx, scope, in, r)
	if err != nil || res.Duplicate || parent.ID == "" {
		return res, err
	}
	_, err = s.Pool.Exec(ctx, `UPDATE source_versions SET derived_from_id=$4, derived_from_version=$5
		WHERE owner_id=$1 AND source_id=$2 AND version=$3 AND derived_from_id IS NULL`,
		string(scope.OwnerID), string(res.ID), res.Version, string(parent.ID), parent.Version)
	return res, err
}

// IngestDerivedText stores a text attachment (e.g. .txt/.md/.csv from an email)
// linked to its parent source and enqueues normal chunking & extraction.
func (s *Intake) IngestDerivedText(ctx context.Context, scope memory.Scope, in memory.IngestRequest, parent memory.Ref) (memory.IngestResult, error) {
	var res memory.IngestResult
	if err := kernel.RequireOwner(scope); err != nil {
		return res, err
	}
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var err error
		res, err = s.IngestTx(ctx, tx, scope, in)
		if err != nil || res.Duplicate || parent.ID == "" {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE source_versions SET derived_from_id=$4, derived_from_version=$5
			WHERE owner_id=$1 AND source_id=$2 AND version=$3 AND derived_from_id IS NULL`,
			string(scope.OwnerID), string(res.ID), res.Version, string(parent.ID), parent.Version)
		return err
	})
	return res, err
}

// ingestAttachmentTx lets archive creation and its batch share one transaction.
func (s *Intake) IngestAttachmentTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, in memory.IngestRequest, key string) (memory.IngestResult, error) {
	result, err := s.IngestTx(ctx, tx, scope, in)
	if err != nil {
		return result, err
	}
	if result.Duplicate {
		_, err = tx.Exec(ctx, "INSERT INTO blob_cleanup_jobs(owner_id,blob_key) VALUES($1,$2) ON CONFLICT DO NOTHING", string(scope.OwnerID), key)
		return result, err
	}
	if _, err = tx.Exec(ctx, "UPDATE source_versions SET blob_key=$4,body='' WHERE owner_id=$1 AND source_id=$2 AND version=$3", string(scope.OwnerID), string(result.ID), result.Version, key); err != nil {
		return result, err
	}
	if _, err = tx.Exec(ctx, "DELETE FROM memory_jobs WHERE owner_id=$1 AND record_id=$2 AND record_version=$3 AND stage='source.chunk' AND state='queued'", string(scope.OwnerID), string(result.ID), result.Version); err != nil {
		return result, err
	}
	err = kernel.Enqueue(ctx, tx, scope.OwnerID, result.ID, result.Version, "source.parse")
	return result, err
}
func (s *Intake) OpenAttachment(ctx context.Context, scope memory.Scope, id memory.ID, version int) (io.ReadCloser, string, string, error) {
	if s.Blobs == nil {
		return nil, "", "", memory.ErrUnavailable
	}
	source, err := s.GetSource(ctx, scope, id, version)
	if err != nil {
		return nil, "", "", err
	}
	var key *string
	if err := s.Pool.QueryRow(ctx, "SELECT blob_key FROM source_versions WHERE owner_id=$1 AND source_id=$2 AND version=$3", string(scope.OwnerID), string(id), source.Source.Version).Scan(&key); err != nil {
		return nil, "", "", err
	}
	if key == nil {
		return nil, "", "", memory.ErrNotFound
	}
	file, err := s.Blobs.Open(ctx, scope, *key)
	if os.IsNotExist(err) {
		err = memory.ErrNotFound
	}
	return file, source.Source.Title, source.Source.MediaType, err
}

// ProcessAttachmentWith handles the job of one uploaded file.
func (s *Intake) ProcessAttachmentWith(ctx context.Context, j worker.Job, read attachment.Read) error {
	scope := memory.Scope{OwnerID: j.OwnerID, PrincipalID: "worker", IsOwner: true}
	file, title, media, err := s.OpenAttachment(ctx, scope, j.Record.ID, j.Record.Version)
	if err != nil {
		return s.recordImportFailure(ctx, j, err)
	}
	if media == "application/x-pcas-archive" {
		defer file.Close()
		return s.processArchiveImport(ctx, j, title, file)
	}
	file.Close()
	if _, err := s.ReadAttachmentWith(ctx, scope, j.Record, &j, read); err != nil {
		var specific *worker.JobError
		if errors.As(err, &specific) {
			return err
		}
		if errors.Is(err, memory.ErrVaultCloudBlocked) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, worker.ErrLeaseLost) {
			return err
		}
		return &worker.JobError{Code: "file_parse_failed", Retry: true}
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := kernel.LockJob(ctx, tx, j); err != nil {
			return err
		}
		return kernel.Acknowledge(ctx, tx, j)
	})
}

type ParsedAttachment = attachment.Parsed

// ReadAttachmentWith serializes local parses without holding a pool connection.
// Other processes may race the parse, so the writer checks again under lock.
func (s *Intake) ReadAttachmentWith(ctx context.Context, scope memory.Scope, ref memory.Ref, job *worker.Job, read attachment.Read) (ParsedAttachment, error) {
	var parsed ParsedAttachment
	key := fmt.Sprintf("attachment:%s:%s%d", scope.OwnerID, ref.ID, ref.Version)
	done := make(chan struct{})
	for {
		prior, busy := s.parsing.LoadOrStore(key, done)
		if !busy {
			break
		}
		select {
		case <-prior.(chan struct{}):
		case <-ctx.Done():
			return parsed, ctx.Err()
		}
	}
	defer close(done)
	defer s.parsing.Delete(key)

	original, err := s.GetSource(ctx, scope, ref.ID, ref.Version)
	if err != nil {
		return parsed, err
	}
	if !original.Source.HasAttachment || original.Source.State != "active" {
		return parsed, memory.ErrNotFound
	}
	parsed.Title, parsed.Media = original.Source.Title, original.Source.MediaType
	existing := func(q interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}) error {
		return q.QueryRow(ctx, `SELECT v.body,v.representation FROM source_versions v
 JOIN owner_memory_records r ON(r.owner_id,r.id,r.version)=(v.owner_id,v.source_id,v.version)
 JOIN record_versions rv ON(rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 WHERE v.owner_id=$1 AND v.derived_from_id=$2 AND v.derived_from_version=$3 AND r.state='active' AND rv.state='active'
 ORDER BY v.version DESC LIMIT 1`, string(scope.OwnerID), string(ref.ID), ref.Version).Scan(&parsed.Text, &parsed.Representation)
	}
	if err = existing(s.Pool); !errors.Is(err, pgx.ErrNoRows) {
		return parsed, err
	}
	parsed, err = s.parseAttachment(ctx, scope, ref, job, read)
	if err != nil {
		return ParsedAttachment{}, err
	}
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", key); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SELECT 1 FROM workspace_owners WHERE owner_id=$1 FOR UPDATE", string(scope.OwnerID)); err != nil {
			return err
		}
		// Deletion during the external call must not resurrect derived material.
		var active bool
		if err := tx.QueryRow(ctx, "SELECT state='active' AND version=$3 FROM owner_memory_records WHERE owner_id=$1 AND id=$2 FOR SHARE", string(scope.OwnerID), string(ref.ID), ref.Version).Scan(&active); errors.Is(err, pgx.ErrNoRows) {
			return memory.ErrNotFound
		} else if err != nil {
			return err
		}
		if !active {
			return memory.ErrNotFound
		}
		if job != nil {
			if err := kernel.LockJob(ctx, tx, *job); err != nil {
				return err
			}
		}
		if err := existing(tx); !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		derived, err := s.IngestTx(ctx, tx, scope, memory.IngestRequest{Connector: "attachment-text", ExternalID: fmt.Sprintf("%s:%d", ref.ID, ref.Version), ExternalVersion: "parser-1", Title: parsed.Title + " · " + parsed.Representation, Text: parsed.Text, MediaType: "text/plain"})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE source_versions SET representation=$4,derived_from_id=$5,derived_from_version=$6 WHERE owner_id=$1 AND source_id=$2 AND version=$3", string(scope.OwnerID), string(derived.ID), derived.Version, parsed.Representation, string(ref.ID), ref.Version); err != nil {
			return err
		}
		if raw := original.Source.Scope["project_id"]; raw != nil {
			if _, err = tx.Exec(ctx, `UPDATE source_versions SET scope=$4 WHERE owner_id=$1 AND source_id=$2 AND version=$3`, string(scope.OwnerID), string(derived.ID), derived.Version, kernel.JSON(original.Source.Scope)); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, "UPDATE workspace_owners SET revision=revision+1 WHERE owner_id=$1", string(scope.OwnerID))
		return err
	})
	if err != nil {
		return ParsedAttachment{}, err
	}
	return parsed, nil
}

func (s *Intake) parseAttachment(ctx context.Context, scope memory.Scope, ref memory.Ref, job *worker.Job, read attachment.Read) (ParsedAttachment, error) {
	file, title, media, err := s.OpenAttachment(ctx, scope, ref.ID, ref.Version)
	if err != nil {
		return ParsedAttachment{}, err
	}
	defer file.Close()
	return read(ctx, attachmentReceipts{store: s, scope: scope, ref: ref, job: job}, scope, ref, job, file, title, media)
}

// attachmentReceipts keeps the paid readings of one original file with the
// file.
type attachmentReceipts struct {
	store *Intake
	scope memory.Scope
	ref   memory.Ref
	job   *worker.Job
}

func (a attachmentReceipts) Saved(ctx context.Context, component, purpose string) (string, bool, error) {
	saved, err := a.store.AttachmentReceipt(ctx, a.scope, a.ref, component)
	if err != nil || saved == nil {
		return "", false, err
	}
	if err := a.store.AccountAttachmentReceipt(ctx, a.scope, a.ref, saved, purpose, a.job); err != nil {
		return "", false, err
	}
	return saved.Output, true, nil
}

func (a attachmentReceipts) Save(ctx context.Context, component string, paid *modelcall.PaidResult) error {
	return a.store.SaveAttachmentReceipt(ctx, a.scope, a.ref, component, paid)
}

func (s *Intake) CleanupBlobs(ctx context.Context) error {
	if s.Blobs == nil {
		return nil
	}
	rows, err := s.Pool.Query(ctx, "SELECT owner_id::text,blob_key FROM blob_cleanup_jobs ORDER BY created_at LIMIT 100")
	if err != nil {
		return err
	}
	type pending struct {
		Owner memory.ID
		Key   string
	}
	jobs := []pending{}
	for rows.Next() {
		var job pending
		if err := rows.Scan(&job.Owner, &job.Key); err != nil {
			rows.Close()
			return err
		}
		jobs = append(jobs, job)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, job := range jobs {
		var used bool
		if err := s.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM source_versions WHERE owner_id=$1 AND blob_key=$2)", string(job.Owner), job.Key).Scan(&used); err != nil {
			return err
		}
		if !used {
			if err := s.Blobs.Delete(ctx, memory.Scope{OwnerID: job.Owner, PrincipalID: "worker", IsOwner: true}, job.Key); err != nil {
				return err
			}
		}
		if _, err := s.Pool.Exec(ctx, "DELETE FROM blob_cleanup_jobs WHERE owner_id=$1 AND blob_key=$2", string(job.Owner), job.Key); err != nil {
			return err
		}
	}
	return nil
}
