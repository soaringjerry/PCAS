package workspacestore

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/versioning"
)

func DocumentVersionTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, id string, version int) (workspace.DocumentVersion, error) {
	out := workspace.DocumentVersion{DocumentID: id, Version: version}
	var at time.Time
	err := tx.QueryRow(ctx, `SELECT v.document->>'title',v.document->>'body',v.written_at,v.author,v.based_on,v.run_id::text FROM document_versions v JOIN work_documents d ON(d.owner_id,d.id)=(v.owner_id,v.document_id) WHERE v.owner_id=$1 AND v.document_id=$2 AND v.version=$3`, string(scope.OwnerID), id, version).Scan(&out.Title, &out.Body, &at, &out.Author, &out.BasedOn, &out.RunID)
	if err == pgx.ErrNoRows {
		return out, memory.ErrNotFound
	}
	out.WrittenAt = at.UTC().Format(time.RFC3339Nano)
	return out, err
}
func (s *Workspace) ReadDocumentVersion(ctx context.Context, scope memory.Scope, id string, version int) (workspace.DocumentVersion, error) {
	var out workspace.DocumentVersion
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(id).Valid() || version < 1 {
		return out, memory.ErrInvalid
	}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		out, err = DocumentVersionTx(ctx, tx, scope, id, version)
		return err
	})
	return out, err
}
func (s *Workspace) ListDocumentVersions(ctx context.Context, scope memory.Scope, id string) (workspace.DocumentVersionList, error) {
	out := workspace.DocumentVersionList{Items: []workspace.DocumentVersionSummary{}}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(id).Valid() {
		return out, memory.ErrInvalid
	}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT (document->>'version')::integer FROM work_documents WHERE owner_id=$1 AND id=$2`, string(scope.OwnerID), id).Scan(&out.CurrentVersion); err == pgx.ErrNoRows {
			return memory.ErrNotFound
		} else if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT version,written_at,author,based_on,run_id::text FROM document_versions WHERE owner_id=$1 AND document_id=$2 ORDER BY written_at DESC,version DESC`, string(scope.OwnerID), id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			v := workspace.DocumentVersionSummary{DocumentID: id}
			var at time.Time
			if err := rows.Scan(&v.Version, &at, &v.Author, &v.BasedOn, &v.RunID); err != nil {
				return err
			}
			v.WrittenAt = at.UTC().Format(time.RFC3339Nano)
			out.Items = append(out.Items, v)
		}
		return rows.Err()
	})
	return out, err
}
func (s *Workspace) ReadDocumentDiff(ctx context.Context, scope memory.Scope, id string, from, to int) (workspace.DocumentDiff, error) {
	out := workspace.DocumentDiff{DocumentID: id, FromVersion: from, ToVersion: to, Changes: []workspace.ParagraphChange{}}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(id).Valid() || from < 0 || to < 0 || (from == 0) != (to == 0) {
		return out, memory.ErrInvalid
	}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if to == 0 {
			var current int
			if err := tx.QueryRow(ctx, `SELECT (document->>'version')::integer FROM work_documents WHERE owner_id=$1 AND id=$2`, string(scope.OwnerID), id).Scan(&current); err == pgx.ErrNoRows {
				return memory.ErrNotFound
			} else if err != nil {
				return err
			}
			to = current
			from = max(1, to-1)
		}
		a, err := DocumentVersionTx(ctx, tx, scope, id, from)
		if err != nil {
			return err
		}
		b, err := DocumentVersionTx(ctx, tx, scope, id, to)
		if err != nil {
			return err
		}
		out.FromVersion, out.ToVersion = from, to
		out.Changes = paragraphDiff(a.Body, b.Body)
		return nil
	})
	return out, err
}
func paragraphs(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	parts := []string{}
	var current []string
	flush := func() {
		if len(current) > 0 {
			parts = append(parts, strings.Join(current, "\n"))
			current = nil
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			flush()
		} else {
			current = append(current, line)
		}
	}
	flush()
	return parts
}

func paragraphDiff(before, after string) []workspace.ParagraphChange {
	return versioning.DiffLines(paragraphs(before), paragraphs(after), false)
}
func RestoreDocumentTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, doc workspace.Doc) error {
	if _, err := tx.Exec(ctx, `SELECT set_config('pcas.restore_document',$1,true)`, doc.ID); err != nil {
		return err
	}
	err := SaveDoc(ctx, tx, scope, doc)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `SELECT set_config('pcas.restore_document','',true)`)
	return err
}
