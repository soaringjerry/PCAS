package intakestore

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
)

// Keep the raw distance as the ordering expression so pgvector can use HNSW.
// LIMIT precedes source expansion. Scope and version checks still apply to hits.
func vectorCandidates(dim int, half bool) string {
	table, distance, where, order := "embeddings", "e.embedding <=> $11::text::vector", "e.dimensions=$13", ""
	switch {
	case dim == 1536:
		distance = "(e.embedding::halfvec(1536)) <=> $11::text::halfvec(1536)"
		where = "e.dimensions=1536 AND $13::int=1536"
		order = " ORDER BY " + distance + " LIMIT 120"
	case dim == 3072 && half:
		table = "embeddings_half"
		distance = "e.embedding <=> $11::text::halfvec(3072)"
		order = " ORDER BY " + distance + " LIMIT 120"
	}
	return `nearest AS MATERIALIZED (
 SELECT e.owner_id,e.record_id,e.record_version,1-(` + distance + `) AS similarity
 FROM ` + table + ` e WHERE $11::text IS NOT NULL AND e.owner_id=$1 AND e.model=$12 AND ` + where + order + `
 ), vector_scores AS MATERIALIZED (
 SELECT id,version,max(similarity) AS similarity FROM (
 SELECT record_id AS id,record_version AS version,similarity FROM nearest
 UNION ALL
 SELECT c.source_id,c.source_version,n.similarity FROM nearest n
 JOIN chunks c ON (c.owner_id,c.id,c.version)=(n.owner_id,n.record_id,n.record_version)
 JOIN owner_memory_records cr ON (cr.owner_id,cr.id,cr.version)=(c.owner_id,c.id,c.version) AND cr.state='active'
 ) expanded GROUP BY id,version), `
}

func useHalfVectors(ctx context.Context, tx pgx.Tx, owner memory.ID, model string) (bool, error) {
	var active bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM owner_embedding_state WHERE owner_id=$1 AND active_vector_store='halfvec3072' AND active_model=$2)`, string(owner), model).Scan(&active)
	return active, err
}
