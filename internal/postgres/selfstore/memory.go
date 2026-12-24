// Package selfstore owns explicit, owner-authorized access to assistant memories.
package selfstore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/claimstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/ownerstore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	sm "github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

type Self struct {
	*kernel.DB
	Owners *ownerstore.Owners
}

var _ sm.API = (*Self)(nil)

// Serialize creation, reset, and version restoration on the same owner row.
func (s *Self) write(ctx context.Context, scope memory.Scope, fn func(pgx.Tx) error) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := s.Owners.EnsureOwner(ctx, tx, scope); err != nil {
			return err
		}
		if err := kernel.OwnerLock(ctx, tx, scope.OwnerID); err != nil {
			return err
		}
		return fn(tx)
	})
}

func (s *Self) CreateSelfMemory(ctx context.Context, scope memory.Scope, in sm.SelfMemory) (sm.SelfMemory, error) {
	err := s.write(ctx, scope, func(tx pgx.Tx) error {
		return createSelfMemoryTx(ctx, tx, scope.OwnerID, &in)
	})
	if err != nil {
		return sm.SelfMemory{}, err
	}
	return in, nil
}

func createSelfMemoryTx(ctx context.Context, tx pgx.Tx, ownerID memory.ID, in *sm.SelfMemory) error {
	if !in.Valid() {
		return memory.ErrInvalid
	}
	owner := string(ownerID)
	// claim_revisions requires a subject. Only explicit mentions are note links.
	subject, err := claimstore.SelfEntityTx(ctx, tx, ownerID)
	if err != nil {
		return err
	}
	in.ID, in.Version = memory.NewID(), 1
	if err = claimstore.CreateRecordWithOrigin(ctx, tx, ownerID, in.ID, memory.ClaimKind, "ai", sm.OriginSystemSelf); err != nil {
		return err
	}
	id := string(in.ID)
	if _, err = tx.Exec(ctx, "INSERT INTO claims(owner_id,id,organized) VALUES($1,$2,99)", owner, id); err != nil {
		return err
	}
	meta := map[string]any{
		"self_kind": in.Kind, "draft_excerpt": in.DraftExcerpt, "owner_revision": in.OwnerRevision, "lesson": in.Lesson,
		"source_url": in.SourceURL, "source_title": in.SourceTitle, "sanitized": in.Sanitized, "worldline_project_id": in.WorldlineProjectID,
	}
	if in.TasteKey != "" {
		meta["taste_key"] = in.TasteKey
	}
	if _, err = tx.Exec(ctx, `INSERT INTO claim_revisions(owner_id,claim_id,version,subject_id,predicate,value,scope,
   nature,acquisition,confirmation,change_type,category,memory_layer)
   VALUES($1,$2,1,$3,'self_memory',$4,$5,'fact','inferred','unknown','initial','event','episodic')`,
		owner, id, string(subject), kernel.JSON(in.Text), kernel.JSON(meta)); err != nil {
		return err
	}
	requested := append([]memory.ID(nil), in.EntityIDs...)
	autoIDs, err := autoMatchedEntitiesTx(ctx, tx, owner, in.Text+"\n"+in.SourceTitle+"\n"+in.Lesson, string(in.WorldlineProjectID))
	if err != nil {
		return err
	}
	requested = append(requested, autoIDs...)
	in.EntityIDs = nil
	in.Entities = nil
	seen := map[memory.ID]bool{}
	for _, entity := range requested {
		if seen[entity] {
			continue
		}
		seen[entity] = true
		var kind, name string
		err := tx.QueryRow(ctx, `SELECT e.entity_type, e.name FROM owner_memory_records r
    JOIN entity_versions e ON (e.owner_id,e.entity_id,e.version)=(r.owner_id,r.id,r.version)
    JOIN record_versions v ON (v.owner_id,v.record_id,v.version)=(r.owner_id,r.id,r.version)
    WHERE r.owner_id=$1 AND r.id=$2 AND r.kind='entity' AND r.state='active' AND v.state='active'
    AND e.entity_type<>'self'
    AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id=r.owner_id AND m.merged_id=r.id AND m.undone_at IS NULL)
    FOR SHARE OF r,v`, owner, string(entity)).Scan(&kind, &name)
		if err == pgx.ErrNoRows {
			continue
		}
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO claim_mentions(owner_id,claim_id,claim_version,entity_id,role) VALUES($1,$2,1,$3,$4) ON CONFLICT DO NOTHING`, owner, id, string(entity), workspace.RoleForEntityType(kind)); err != nil {
			return err
		}
		in.EntityIDs = append(in.EntityIDs, entity)
		in.Entities = append(in.Entities, sm.SelfEntityTag{ID: entity, Name: name, Kind: kind})
	}
	for _, stage := range []string{"memory.index", "memory.embed"} {
		if err = kernel.Enqueue(ctx, tx, ownerID, in.ID, 1, stage); err != nil {
			return err
		}
	}
	return tx.QueryRow(ctx, "SELECT created_at,updated_at FROM self_memory_records WHERE owner_id=$1 AND id=$2", owner, id).Scan(&in.CreatedAt, &in.UpdatedAt)
}

func (s *Self) SearchSelfMemories(ctx context.Context, scope memory.Scope, q sm.Query) ([]sm.SelfMemory, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return nil, err
	}
	if !q.Valid() {
		return nil, memory.ErrInvalid
	}
	if q.Limit == 0 {
		q.Limit = 50
	}
	text := strings.TrimSpace(q.Text)
	rawTokens := memory.SearchTokens(text)
	var orParts []string
	for _, tok := range rawTokens {
		clean := strings.Map(func(r rune) rune {
			if r == '\'' || r == ':' || r == '&' || r == '|' || r == '!' || r == '(' || r == ')' || r == '<' || r == '>' || r == '\\' || r == '*' {
				return -1
			}
			return r
		}, tok)
		if clean != "" {
			orParts = append(orParts, clean)
		}
	}
	orQuery := strings.Join(orParts, " | ")
	var vector any
	if len(q.Embedding.Values) > 0 {
		vector = string(kernel.JSON(q.Embedding.Values))
	}
	rows, err := s.Pool.Query(ctx, `
 WITH hits AS (
 SELECT r.id,r.version,r.created_at,r.updated_at,c.scope,c.value #>> '{}' AS body,
   CASE WHEN $7<>'' THEN ts_rank_cd(t.search_vector,to_tsquery('simple',$7)) ELSE 0 END AS rank,
   CASE WHEN e.dimensions=$10 AND $8::text IS NOT NULL THEN 1-(e.embedding <=> ($8::text)::vector) END AS similarity
 FROM self_memory_records r
 JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
 JOIN claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN record_search t ON (t.owner_id,t.record_id,t.record_version)=(r.owner_id,r.id,r.version)
 LEFT JOIN embeddings e ON (e.owner_id,e.record_id,e.record_version)=(r.owner_id,r.id,r.version) AND e.model=$9
 WHERE r.owner_id=$1 AND r.state='active' AND rv.state='active' AND cl.retired=''
 AND ($2='' OR c.scope->>'self_kind'=$2)
 AND ($3::uuid IS NULL OR EXISTS (SELECT 1 FROM claim_mentions m WHERE (m.owner_id,m.claim_id,m.claim_version)=(r.owner_id,r.id,r.version) AND m.entity_id=$3))
 AND ($4='' OR c.scope->>'worldline_project_id'=$4)
 AND ($5::timestamptz IS NULL OR r.created_at >= $5)
 )
 SELECT id::text,version,scope->>'self_kind',body,scope->>'draft_excerpt',scope->>'owner_revision',scope->>'lesson',
 scope->>'source_url',scope->>'source_title',(scope->>'sanitized')::boolean,scope->>'worldline_project_id',
 ARRAY(SELECT DISTINCT m.entity_id::text FROM claim_mentions m WHERE (m.owner_id,m.claim_id,m.claim_version)=($1,h.id,h.version) ORDER BY 1),
 coalesce((
   SELECT jsonb_agg(jsonb_build_object('id',er.id::text,'name',ev.name,'kind',ev.entity_type) ORDER BY ev.name,er.id)
   FROM (SELECT DISTINCT entity_id FROM claim_mentions m WHERE (m.owner_id,m.claim_id,m.claim_version)=($1,h.id,h.version)) dm
   JOIN owner_memory_records er ON (er.owner_id,er.id)=($1,dm.entity_id) AND er.state='active'
   JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(er.owner_id,er.id,er.version)
 ), '[]'::jsonb),
 created_at,updated_at FROM hits h
 WHERE ($6='' AND $8::text IS NULL)
   OR ($6<>'' AND (
     position(lower($6) in lower(body))>0
     OR position(lower($6) in lower(coalesce(scope->>'lesson','')))>0
     OR position(lower($6) in lower(coalesce(scope->>'draft_excerpt','')))>0
     OR position(lower($6) in lower(coalesce(scope->>'owner_revision','')))>0
     OR position(lower($6) in lower(coalesce(scope->>'source_title','')))>0
   ))
   OR rank>0 OR similarity>0.5
 ORDER BY coalesce(rank,0)+coalesce(similarity,0) DESC,created_at DESC,id LIMIT $11`,
		string(scope.OwnerID), string(q.Kind), kernel.NullString(string(q.EntityID)), string(q.ProjectID), q.Since, text, orQuery, vector, q.Embedding.Model, len(q.Embedding.Values), q.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []sm.SelfMemory{}
	for rows.Next() {
		var m sm.SelfMemory
		var rawEntities []byte
		if err := rows.Scan(&m.ID, &m.Version, &m.Kind, &m.Text, &m.DraftExcerpt, &m.OwnerRevision, &m.Lesson, &m.SourceURL, &m.SourceTitle, &m.Sanitized, &m.WorldlineProjectID, &m.EntityIDs, &rawEntities, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(rawEntities, &m.Entities)
		out = append(out, m)
	}
	return out, rows.Err()
}

func autoMatchedEntitiesTx(ctx context.Context, tx pgx.Tx, owner, haystack, worldlineProjectID string) ([]memory.ID, error) {
	var out []memory.ID
	if memory.ID(worldlineProjectID).Valid() {
		var projEntityID string
		err := tx.QueryRow(ctx, `SELECT r.id::text FROM owner_memory_records r
			JOIN entity_versions e ON (e.owner_id,e.entity_id,e.version)=(r.owner_id,r.id,r.version)
			WHERE r.owner_id=$1 AND r.kind='entity' AND r.state='active' AND e.entity_type='project'
			  AND (
			    e.disambiguation->>'work_item_id'=$2
			    OR lower(e.name)=lower(coalesce((SELECT title FROM work_items w WHERE w.owner_id=$1 AND w.id=$2::uuid AND w.kind='project'),''))
			  )
			  AND NOT EXISTS(SELECT 1 FROM entity_merges m WHERE m.owner_id=r.owner_id AND m.merged_id=r.id AND m.undone_at IS NULL)
			LIMIT 1`, owner, worldlineProjectID).Scan(&projEntityID)
		if err == nil && memory.ID(projEntityID).Valid() {
			out = append(out, memory.ID(projEntityID))
		}
	}
	if strings.TrimSpace(haystack) == "" {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT r.id::text, e.name, coalesce(ARRAY(
		SELECT a.alias FROM aliases a WHERE (a.owner_id,a.entity_id,a.entity_version)=(r.owner_id,r.id,r.version)
	), ARRAY[]::text[])
	FROM owner_memory_records r
	JOIN entity_versions e ON (e.owner_id,e.entity_id,e.version)=(r.owner_id,r.id,r.version)
	WHERE r.owner_id=$1 AND r.kind='entity' AND r.state='active' AND e.entity_type<>'self'
	  AND NOT EXISTS(SELECT 1 FROM entity_merges m WHERE m.owner_id=r.owner_id AND m.merged_id=r.id AND m.undone_at IS NULL)
	ORDER BY r.updated_at DESC, r.id LIMIT 250`, owner)
	if err != nil {
		return out, nil
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		var aliases []string
		if err := rows.Scan(&id, &name, &aliases); err != nil {
			continue
		}
		matched := sm.MatchEntityTerm(haystack, name)
		if !matched {
			for _, al := range aliases {
				if sm.MatchEntityTerm(haystack, al) {
					matched = true
					break
				}
			}
		}
		if matched {
			out = append(out, memory.ID(id))
			if len(out) >= 6 {
				break
			}
		}
	}
	return out, nil
}

// RecordFeedbackTasteTx records or refreshes a 0-LLM feedback_taste note inside
// an existing transaction when self-memory is configured for the owner,
// coalescing repeated edits on the same taste_key within 12h.
func RecordFeedbackTasteTx(ctx context.Context, tx pgx.Tx, ownerID memory.ID, in sm.SelfMemory) error {
	if !ownerID.Valid() || !in.Valid() {
		return nil
	}
	return pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
		owner := string(ownerID)
		var configured bool
		if err := sp.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM owner_self_settings WHERE owner_id=$1)`, owner).Scan(&configured); err != nil || !configured {
			return nil
		}
		if in.TasteKey != "" {
			var existingID string
			var existingVer int
			err := sp.QueryRow(ctx, `SELECT r.id::text, r.version
				FROM self_memory_records r
				JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
				WHERE r.owner_id=$1 AND r.state='active' AND c.scope->>'self_kind'='feedback_taste'
				  AND c.scope->>'taste_key'=$2 AND r.created_at >= now() - interval '12 hours'
				ORDER BY r.created_at DESC LIMIT 1 FOR UPDATE OF r`, owner, in.TasteKey).Scan(&existingID, &existingVer)
			if err == nil && existingID != "" {
				meta := map[string]any{
					"self_kind": in.Kind, "draft_excerpt": in.DraftExcerpt, "owner_revision": in.OwnerRevision,
					"lesson": in.Lesson, "source_url": in.SourceURL, "source_title": in.SourceTitle,
					"sanitized": in.Sanitized, "worldline_project_id": in.WorldlineProjectID, "taste_key": in.TasteKey,
				}
				if _, uErr := sp.Exec(ctx, `UPDATE claim_revisions SET value=$4, scope=$5 WHERE owner_id=$1 AND claim_id=$2::uuid AND version=$3`,
					owner, existingID, existingVer, kernel.JSON(in.Text), kernel.JSON(meta)); uErr != nil {
					return uErr
				}
				_, _ = sp.Exec(ctx, `UPDATE memory_records SET updated_at=clock_timestamp() WHERE owner_id=$1 AND id=$2::uuid`, owner, existingID)
				for _, stage := range []string{"memory.index", "memory.embed"} {
					_ = kernel.Enqueue(ctx, sp, ownerID, memory.ID(existingID), existingVer, stage)
				}
				return nil
			}
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		return createSelfMemoryTx(ctx, sp, ownerID, &in)
	})
}
