package memorystore

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
)

// Keep old vectors for rollback. Recall compares only the selected model.
func (s *Memory) QueueEmbeddingBackfill(ctx context.Context, scope memory.Scope) (int64, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return 0, err
	}
	if s.Models == nil || !s.ModelAvailable(s.Models.EmbeddingID()) {
		return 0, memory.ErrUnavailable
	}
	p, ok := s.Model(s.Models.EmbeddingID())
	if !ok {
		return 0, memory.ErrUnavailable
	}
	model := p.ID + ":" + p.Model
	stage := fmt.Sprintf("memory.embed:%x", sha256.Sum256([]byte(model)))
	tag, err := s.Pool.Exec(ctx, `INSERT INTO memory_jobs(id,owner_id,record_id,record_version,stage)
		SELECT gen_random_uuid(),cand.owner_id,cand.id,cand.version,$2
		FROM (
		 SELECT r.owner_id,r.id,r.version,r.kind
		 FROM owner_memory_records r JOIN owner_memory_text t ON (t.owner_id,t.id,t.version)=(r.owner_id,r.id,r.version)
		 WHERE r.owner_id=$1 AND r.state='active'
		 UNION ALL
		 SELECT sr.owner_id,sr.id,sr.version,sr.kind
		 FROM self_memory_records sr JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(sr.owner_id,sr.id,sr.version)
		 WHERE sr.owner_id=$1 AND sr.state='active' AND sr.kind='claim'
		) cand
		WHERE (cand.kind='claim' AND NOT EXISTS(SELECT 1 FROM embeddings e WHERE (e.owner_id,e.record_id,e.record_version)=(cand.owner_id,cand.id,cand.version) AND e.model=$3))
		 OR (cand.kind='source' AND EXISTS(SELECT 1 FROM chunks c WHERE (c.owner_id,c.source_id,c.source_version)=(cand.owner_id,cand.id,cand.version)
		  AND NOT EXISTS(SELECT 1 FROM embeddings e WHERE (e.owner_id,e.record_id,e.record_version)=(c.owner_id,c.id,c.version) AND e.model=$3)))
		ON CONFLICT(owner_id,record_id,record_version,stage) DO UPDATE SET state='queued',attempts=0,error_code='',available_at=now(),lease_token=NULL,lease_until=NULL,updated_at=now()
		WHERE memory_jobs.state IN ('done','blocked','failed')`, string(scope.OwnerID), stage, model)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
