package sourcestore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

func SourceKey(connector, externalID string) []byte {
	key, _ := json.Marshal([]string{connector, externalID})
	hash := sha256.Sum256(key)
	return hash[:]
}

func (s *Sources) Ingest(ctx context.Context, scope memory.Scope, in memory.IngestRequest) (memory.IngestResult, error) {
	var result memory.IngestResult
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var err error
		result, err = s.IngestTx(ctx, tx, scope, in)
		return err
	})
	return result, err
}

func (s *Sources) IngestTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, in memory.IngestRequest) (memory.IngestResult, error) {
	var result memory.IngestResult
	if !scope.Valid() || !scope.IsOwner {
		return result, memory.ErrForbidden
	}
	body, err := json.Marshal(in)
	if err != nil {
		return result, memory.ErrInvalid
	}
	hash := sha256.Sum256(body)
	key := SourceKey(in.Connector, in.ExternalID)
	err = func() error {
		// Serialize only this owner's source identity, including first insertion.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", fmt.Sprintf("%s:%x", scope.OwnerID, key)); err != nil {
			return err
		}
		var blocked bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM reimport_blocks WHERE owner_id=$1 AND source_key_hash=$2)", string(scope.OwnerID), key).Scan(&blocked); err != nil {
			return err
		}
		if blocked {
			return memory.ErrBlocked
		}
		var id string
		var version int
		var state string
		newSource := false
		err := tx.QueryRow(ctx, `SELECT s.id::text,r.version,r.state FROM sources s
			JOIN owner_memory_records r ON (r.owner_id,r.id)=(s.owner_id,s.id)
			WHERE s.owner_id=$1 AND s.connector=$2 AND s.external_id=$3 FOR UPDATE OF r`,
			string(scope.OwnerID), in.Connector, in.ExternalID).Scan(&id, &version, &state)
		if errors.Is(err, pgx.ErrNoRows) {
			newSource = true
			id = string(memory.NewID())
			pol, _, err := memoryread.ReadMemoryPolicyTx(ctx, tx, scope.OwnerID)
			if err != nil {
				return err
			}
			score, drawer, _ := memorypolicy.ScoreSensitivity(memorypolicy.SensitivityInput{
				Text:       in.Title + "\n" + in.Text,
				Connector:  in.Connector,
				Kind:       "source",
				Thresholds: pol.Sensitivity.DrawerThresholds,
			})
			if _, err := tx.Exec(ctx, "INSERT INTO memory_records(owner_id,id,kind,version,memory_origin,sensitivity_score,privacy_drawer) VALUES($1,$2,'source',1,$3,$4,$5)", string(scope.OwnerID), id, selfmemory.SourceOrigin(in.Connector), score, drawer); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO sources(owner_id,id,connector,external_id) VALUES($1,$2,$3,$4)", string(scope.OwnerID), id, in.Connector, in.ExternalID); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if state != "active" {
			return memory.ErrBlocked
		}
		if !newSource {
			var priorHash []byte
			var priorVersion int
			err = tx.QueryRow(ctx, "SELECT version,content_hash FROM source_versions WHERE owner_id=$1 AND source_id=$2 AND external_version=$3", string(scope.OwnerID), id, in.ExternalVersion).Scan(&priorVersion, &priorHash)
			if err == nil {
				if !bytes.Equal(priorHash, hash[:]) {
					return memory.ErrConflict
				}
				result = memory.IngestResult{Ref: memory.Ref{ID: memory.ID(id), Version: priorVersion, Kind: memory.SourceKind}, Duplicate: true}
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		version++
		actor := "user"
		if kernel.ActorFromContext(ctx) == "mcp" {
			actor = "mcp"
		}
		if _, err := tx.Exec(ctx, "INSERT INTO record_versions(owner_id,record_id,version,expressed_at,actor) VALUES($1,$2,$3,$4,$5)", string(scope.OwnerID), id, version, in.ExpressedAt, actor); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO source_versions(owner_id,source_id,version,external_version,content_hash,title,body,media_type)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, string(scope.OwnerID), id, version, in.ExternalVersion, hash[:], in.Title, in.Text, in.MediaType); err != nil {
			return err
		}
		if !newSource {
			if _, err := tx.Exec(ctx, "UPDATE owner_memory_records SET version=$3,updated_at=now() WHERE owner_id=$1 AND id=$2", string(scope.OwnerID), id, version); err != nil {
				return err
			}
			if err := ScoreRecordsTx(ctx, tx, scope.OwnerID, []string{id}); err != nil {
				return err
			}
		}
		if version > 1 {
			if err := InvalidateTx(ctx, tx, scope, id); err != nil {
				return err
			}
			// Invalidate outputs that consumed assertions extracted from an older
			// version. The canonical historical claims are retained, while the
			// current view requires evidence from the latest source version.
			rows, err := tx.Query(ctx, `SELECT DISTINCT k.claim_id::text FROM claim_source_keys k
				JOIN owner_memory_records r ON (r.owner_id,r.id)=(k.owner_id,k.claim_id)
				JOIN record_versions v ON (v.owner_id,v.record_id,v.version)=(r.owner_id,r.id,r.version)
				WHERE k.owner_id=$1 AND k.source_id=$2 AND v.actor='ai'`, string(scope.OwnerID), id)
			if err != nil {
				return err
			}
			claims := []string{}
			for rows.Next() {
				var claimID string
				if err := rows.Scan(&claimID); err != nil {
					rows.Close()
					return err
				}
				claims = append(claims, claimID)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			for _, claimID := range claims {
				if err := InvalidateTx(ctx, tx, scope, claimID); err != nil {
					return err
				}
			}
		}
		// MCP saves its statement in this transaction and needs no extraction.
		if in.Connector != "mcp" || actor != "mcp" {
			if err := kernel.Enqueue(ctx, tx, scope.OwnerID, memory.ID(id), version, "source.chunk"); err != nil {
				return err
			}
		}
		result = memory.IngestResult{Ref: memory.Ref{ID: memory.ID(id), Version: version, Kind: memory.SourceKind}}
		return nil
	}()
	return result, err
}

func (s *Sources) GetSource(ctx context.Context, scope memory.Scope, id memory.ID, version int) (memory.SourceResult, error) {
	result := memory.SourceResult{Processing: make([]memory.Processing, 0), Derived: []memory.Ref{}}
	if !scope.Valid() {
		return result, memory.ErrForbidden
	}
	provider, known := s.Model(scope.PrincipalID)
	canReadVault := scope.IsOwner && !scope.Team || known && provider.LocalOrLAN
	var sourceID string
	var blobKey *string
	err := s.Pool.QueryRow(ctx, `SELECT s.id::text,v.version,s.connector,s.external_id,v.external_version,v.title,v.body,v.media_type,
		rv.valid_from,rv.valid_to,rv.time_precision,rv.expressed_at,rv.recorded_at,rv.state,v.representation,(v.blob_key IS NOT NULL OR v.attachment_redacted),v.blob_key,coalesce(to_jsonb(v)->'scope','{}'::jsonb),
		r.privacy_drawer,r.privacy_manual,r.sensitivity_score
		FROM owner_sources s JOIN owner_memory_records r ON (r.owner_id,r.id)=(s.owner_id,s.id)
		JOIN source_versions v ON (v.owner_id,v.source_id)=(s.owner_id,s.id) AND v.version=CASE WHEN $3=0 THEN r.version ELSE $3 END
		JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(v.owner_id,v.source_id,v.version)
		WHERE s.owner_id=$1 AND s.id=$2 AND r.state='active' AND rv.state='active'
		AND ($6 OR NOT owner_has_vault_records(r.owner_id) OR NOT EXISTS(SELECT 1 FROM owner_vault_refs blocked WHERE blocked.owner_id=r.owner_id AND blocked.id=r.id))
 AND ($4 OR EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=s.owner_id AND g.record_id=s.id AND g.principal_id=$5))`,
		string(scope.OwnerID), string(id), version, scope.IsOwner, scope.PrincipalID, canReadVault).Scan(&sourceID, &result.Source.Version,
		&result.Source.Connector, &result.Source.ExternalID, &result.Source.ExternalVersion, &result.Source.Title, &result.Source.Text, &result.Source.MediaType,
		&result.Source.ValidTime.From, &result.Source.ValidTime.To, &result.Source.ValidTime.Precision, &result.Source.ExpressedAt, &result.Source.RecordedAt, &result.Source.State, &result.Source.Representation, &result.Source.HasAttachment, &blobKey, &result.Source.Scope,
		&result.Source.PrivacyDrawer, &result.Source.PrivacyManual, &result.Source.SensitivityScore)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, memory.ErrNotFound
	}
	if err != nil {
		return result, err
	}
	result.Source.AttachmentMissing = result.Source.HasAttachment && blobKey == nil
	if blobKey != nil {
		result.Source.AttachmentMissing = s.Blobs == nil
		if s.Blobs != nil {
			file, err := s.Blobs.Open(ctx, scope, *blobKey)
			if err != nil {
				result.Source.AttachmentMissing = true
			} else {
				file.Close()
			}
		}
	}
	var sourceContext memory.SourceContext
	contextErr := s.Pool.QueryRow(ctx, "SELECT conversation_key,parent_key,role,branch,gaps,mail_headers FROM source_contexts WHERE owner_id=$1 AND source_id=$2 AND source_version=$3", string(scope.OwnerID), string(id), result.Source.Version).Scan(&sourceContext.Conversation, &sourceContext.Parent, &sourceContext.Role, &sourceContext.Branch, &sourceContext.Gaps, &sourceContext.Mail)
	if contextErr == nil {
		result.Context = &sourceContext
	} else if !errors.Is(contextErr, pgx.ErrNoRows) {
		return result, contextErr
	}
	result.Source.ID = memory.ID(sourceID)
	result.Source.Kind = memory.SourceKind
	rows, err := s.Pool.Query(ctx, `SELECT id::text,stage,state,attempts,error_code,CASE WHEN stage='source.parse' THEN coalesce((SELECT v.representation FROM source_versions v WHERE v.owner_id=memory_jobs.owner_id AND v.derived_from_id=memory_jobs.record_id AND v.derived_from_version=memory_jobs.record_version ORDER BY version DESC LIMIT 1),'') ELSE '' END FROM memory_jobs
		WHERE owner_id=$1 AND record_id=$2 AND record_version=$3 ORDER BY created_at,stage`, string(scope.OwnerID), string(id), result.Source.Version)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var item memory.Processing
		var jobID string
		if err := rows.Scan(&jobID, &item.Stage, &item.State, &item.Attempts, &item.ErrorCode, &item.Method); err != nil {
			return result, err
		}
		item.ID = memory.ID(jobID)
		result.Processing = append(result.Processing, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	rows, err = s.Pool.Query(ctx, "SELECT v.source_id::text,v.version FROM source_versions v JOIN owner_memory_records r ON (r.owner_id,r.id)=(v.owner_id,v.source_id) WHERE v.owner_id=$1 AND ((v.derived_from_id=$2 AND v.derived_from_version=$3) OR EXISTS(SELECT 1 FROM archive_entries ae WHERE ae.owner_id=v.owner_id AND ae.source_id=v.source_id AND ae.source_version=v.version AND ae.archive_id=$2 AND ae.archive_version=$3)) AND r.state='active' AND ($6 OR NOT owner_has_vault_records(r.owner_id) OR NOT EXISTS(SELECT 1 FROM owner_vault_refs blocked WHERE blocked.owner_id=r.owner_id AND blocked.id=r.id)) AND ($4 OR EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=v.owner_id AND g.record_id=v.source_id AND g.principal_id=$5))", string(scope.OwnerID), string(id), result.Source.Version, scope.IsOwner, scope.PrincipalID, canReadVault)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		ref := memory.Ref{Kind: memory.SourceKind}
		if err := rows.Scan(&ref.ID, &ref.Version); err != nil {
			return result, err
		}
		result.Derived = append(result.Derived, ref)
	}
	return result, rows.Err()
}

// ExistingExternalIDs returns the subset of externalIDs already stored as active
// sources for (owner, connector). Used by incremental sync connectors (e.g. Gmail)
// to skip redundant full-message API fetches.
func (s *Sources) ExistingExternalIDs(ctx context.Context, scope memory.Scope, connector string, externalIDs []string) (map[string]bool, error) {
	out := make(map[string]bool)
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	connector = strings.TrimSpace(connector)
	if connector == "" || len(externalIDs) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT s.external_id
		FROM sources s
		JOIN owner_memory_records r ON (r.owner_id,r.id)=(s.owner_id,s.id)
		WHERE s.owner_id=$1 AND s.connector=$2 AND s.external_id=ANY($3::text[]) AND r.state='active'`,
		string(scope.OwnerID), connector, externalIDs)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var ext string
		if err := rows.Scan(&ext); err != nil {
			return out, err
		}
		out[ext] = true
	}
	return out, rows.Err()
}
