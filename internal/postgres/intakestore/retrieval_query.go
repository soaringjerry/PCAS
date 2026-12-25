package intakestore

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
)

type recallQuerySpec struct {
	query         string
	dimensions    int
	half          bool
	vectorHit     string
	activityTerm  string
	rankFusion    bool
	hasStructured bool
	hasRefFilters bool
	team          bool
	hitOrder      string
	detailSQL     string
}

// buildRecallSQL constructs the RecallTx query. When query is non-empty, it
// narrows candidates to matching (id, version) pairs before running per-row
// version, grant, search, and applicable_claim_versions checks. The result
// set and ordering are identical to scanning all rows first.
func buildRecallSQL(spec recallQuerySpec) string {
	const vectorTerm = `+coalesce(vs.similarity,0)`
	const vectorMatch = `vs.similarity>0.50`
	const hitColumns = "id,version,kind,body,score,role,branch,gaps,excerpt,title,connector,external_id,expressed_at,recorded_at,readable,total_count,vector_hit,privacy_drawer,short_id"

	linkedCTE := `linked AS (SELECT m.member_id FROM episode_members m JOIN owner_memory_records e ON(e.owner_id,e.id,e.version)=(m.owner_id,m.episode_id,m.episode_version) JOIN episodes ep ON(ep.owner_id,ep.id,ep.version)=(e.owner_id,e.id,e.version) WHERE m.owner_id=$1 AND e.state='active' AND (m.episode_id=ANY($8::uuid[]) OR ($6='history' AND $4!='' AND position(lower($4) in lower(ep.title))>0)) AND ($2 OR ($17 AND e.kind='source') OR EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=e.owner_id AND g.record_id=e.id AND g.principal_id=$3)))`
	wordsCTE := `words AS MATERIALIZED (SELECT coalesce((SELECT array_agg('%'||replace(replace(replace(lower(token),'\','\\'),'%','\%'),'_','\_')||'%') FROM unnest($16::text[]) token WHERE length(token)>1),'{}'::text[]) AS patterns, lower($4) AS q, $7::text AS fallback_text)`

	var cteHeader, fromClause, matchFilter string
	if spec.query != "" {
		var branches []string
		branches = append(branches, `SELECT t.id,t.version
 FROM owner_memory_text t
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(t.owner_id,t.id)
 CROSS JOIN words
 CROSS JOIN LATERAL (SELECT lower(t.body) AS body OFFSET 0) lb
 WHERE t.owner_id=$1 AND r.state='active'
   AND (NOT $17 OR r.kind!='source' OR t.version=r.version)
   AND (lb.body LIKE ANY(words.patterns) OR position(words.q in lb.body)>0)`)
		branches = append(branches, `SELECT rs.record_id AS id,rs.record_version AS version
 FROM record_search rs
 WHERE rs.owner_id=$1 AND $5!='' AND rs.search_vector @@ to_tsquery('simple',$5)`)
		if spec.dimensions > 0 {
			branches = append(branches, `SELECT vs.id,vs.version FROM vector_scores vs WHERE `+vectorMatch)
		}
		refCTE := ""
		if spec.hasRefFilters {
			var idParts []string
			idParts = append(idParts, `SELECT member_id AS id FROM linked`)
			idParts = append(idParts, `SELECT unnest($8::uuid[]) AS id`)
			idParts = append(idParts, `SELECT claim_id AS id FROM claim_revisions WHERE owner_id=$1 AND (subject_id=ANY($8::uuid[]) OR scope->>'project_id'=ANY($8::text[]))`)
			if spec.hasStructured {
				idParts = append(idParts, `SELECT unnest($19::uuid[]) AS id`)
			}
			refCTE = `ref_ids AS MATERIALIZED (` + strings.Join(idParts, ` UNION `) + `), `
			branches = append(branches, `SELECT t.id,t.version
 FROM ref_ids rf
 JOIN LATERAL (SELECT om.id,om.version FROM owner_memory_text om WHERE om.owner_id=$1 AND om.id=rf.id) t ON true`)
		}
		matchedCTE := `matched AS MATERIALIZED (` + strings.Join(branches, ` UNION `) + `)`
		applicableCTE := `applicable AS MATERIALIZED (SELECT claim_id,version FROM applicable_claim_versions($1,coalesce($9,now()),coalesce($10,now())) WHERE $6!='history' AND claim_id=ANY(ARRAY(SELECT m.id FROM matched m)))`
		cteHeader = `WITH ` + vectorCandidates(spec.dimensions, spec.half) + `ranking_clock AS (SELECT coalesce($18::timestamptz,now()) AS at), ` + linkedCTE + `, ` + wordsCTE + `, ` + refCTE + matchedCTE + `, ` + applicableCTE + `, `
		fromClause = ` FROM matched m
		 JOIN LATERAL (SELECT om.owner_id,om.id,om.version,om.body FROM owner_memory_text om WHERE om.owner_id=$1 AND om.id=m.id AND om.version=m.version OFFSET 0) t ON true
		 JOIN LATERAL (SELECT mr.owner_id,mr.id,mr.kind,mr.version,mr.state,mr.privacy_drawer,mr.short_id FROM owner_memory_records mr WHERE mr.owner_id=$1 AND mr.id=m.id OFFSET 0) r ON true
		 LEFT JOIN vector_scores vs ON (vs.id,vs.version)=(t.id,t.version)
		 LEFT JOIN applicable av ON av.claim_id=t.id
		 CROSS JOIN LATERAL (SELECT lower(t.body) AS body OFFSET 0) lb
		 CROSS JOIN words
		 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(t.owner_id,t.id,t.version)
		 LEFT JOIN record_search rs ON (rs.owner_id,rs.record_id,rs.record_version)=(t.owner_id,t.id,t.version)
		 LEFT JOIN LATERAL (SELECT x.pinned,x.last_effective_use_at,x.half_life_seconds,x.stability FROM activity x WHERE x.owner_id=t.owner_id AND x.record_id=t.id OFFSET 0) a ON true
		 LEFT JOIN LATERAL (SELECT x.connector,x.external_id FROM sources x WHERE x.owner_id=t.owner_id AND x.id=t.id OFFSET 0) src ON true`
		matchFilter = ""
	} else {
		applicableCTE := `applicable AS MATERIALIZED (SELECT claim_id,version FROM applicable_claim_versions($1,coalesce($9,now()),coalesce($10,now())) WHERE $6!='history')`
		cteHeader = `WITH ` + vectorCandidates(spec.dimensions, spec.half) + `ranking_clock AS (SELECT coalesce($18::timestamptz,now()) AS at), ` + applicableCTE + `, ` + linkedCTE + `, ` + wordsCTE + `, `
		fromClause = ` FROM owner_memory_text t JOIN owner_memory_records r ON (r.owner_id,r.id)=(t.owner_id,t.id)
		 LEFT JOIN vector_scores vs ON (vs.id,vs.version)=(t.id,t.version)
		 LEFT JOIN applicable av ON av.claim_id=t.id
		 CROSS JOIN LATERAL (SELECT lower(t.body) AS body OFFSET 0) lb
		 CROSS JOIN words
		 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(t.owner_id,t.id,t.version)
		 LEFT JOIN record_search rs ON (rs.owner_id,rs.record_id,rs.record_version)=(t.owner_id,t.id,t.version)
		 LEFT JOIN LATERAL (SELECT x.pinned,x.last_effective_use_at,x.half_life_seconds,x.stability FROM activity x WHERE x.owner_id=t.owner_id AND x.record_id=t.id OFFSET 0) a ON true
		 LEFT JOIN LATERAL (SELECT x.connector,x.external_id FROM sources x WHERE x.owner_id=t.owner_id AND x.id=t.id OFFSET 0) src ON true`
		structuredPrefix := ""
		if spec.hasStructured {
			structuredPrefix = "t.id=ANY($19::uuid[]) OR "
		}
		matchFilter = ` AND (` + structuredPrefix + `$4='' OR lb.body LIKE ANY(words.patterns) OR position(words.q in lb.body)>0 OR ($5!='' AND (coalesce(rs.search_vector,to_tsvector('simple',$7)) @@ to_tsquery('simple',$5)))
		 OR t.id IN (SELECT member_id FROM linked) OR t.id=ANY($8::uuid[]) OR t.id IN (SELECT claim_id FROM claim_revisions WHERE owner_id=$1 AND (subject_id=ANY($8::uuid[]) OR scope->>'project_id'=ANY($8::text[])))
		 OR ` + vectorMatch + `)`
	}

	objectMatch := `t.id=ANY($8::uuid[]) OR t.id IN (SELECT claim_id FROM claim_revisions WHERE owner_id=$1 AND (subject_id=ANY($8::uuid[]) OR scope->>'project_id'=ANY($8::text[])))`
	var scoreExpr, explicitExpr, hitsName, fusionSuffix string
	if spec.rankFusion {
		scoreExpr = `(CASE WHEN $4='' THEN 0 WHEN position(words.q in lb.body)>0 THEN 5 ELSE 0 END
		 +CASE WHEN $5='' THEN 0 ELSE coalesce(ts_rank_cd(rs.search_vector,to_tsquery('simple',$5)),0) END
		 +(SELECT count(*) FROM unnest(words.patterns) pattern WHERE lb.body LIKE pattern)::float) AS lexical_score, ` + strings.TrimPrefix(vectorTerm, "+") + ` AS vector_score, ` + spec.activityTerm + ` AS activity_score,`
		explicitExpr = `(` + objectMatch + `) AS explicit`
		hitsName = `scored`
		fusionSuffix = `, hits AS (SELECT *, CASE WHEN lexical_score>0 THEN 1.0/(60+row_number() OVER (ORDER BY lexical_score DESC,uid,version)) ELSE 0 END + CASE WHEN vector_score>0 THEN 1.0/(60+row_number() OVER (ORDER BY vector_score DESC,uid,version)) ELSE 0 END + 0.002*activity_score AS score FROM scored)`
	} else {
		scoreExpr = `(CASE WHEN $4='' THEN 0 WHEN position(words.q in lb.body)>0 THEN 5 ELSE 0 END
		 +CASE WHEN $5='' THEN 0 ELSE coalesce(ts_rank_cd(rs.search_vector,to_tsquery('simple',$5)),0) END
		 +(SELECT count(*) FROM unnest(words.patterns) pattern WHERE lb.body LIKE pattern)::float
		 ` + vectorTerm + `
		 +CASE WHEN ` + objectMatch + ` THEN 10 ELSE 0 END
		 +0.2*(` + spec.activityTerm + `)) AS score,`
		explicitExpr = `t.id=ANY($8::uuid[]) AS explicit`
		hitsName = `hits`
	}

	querySQL := cteHeader + hitsName + ` AS (
 SELECT t.id::text AS id,t.id AS uid,t.version,r.kind,r.privacy_drawer,coalesce(r.short_id,0) AS short_id,` + spec.vectorHit + ` AS vector_hit,
		 ` + scoreExpr + `
		 coalesce(src.connector,'') AS connector,coalesce(src.external_id,'') AS external_id,
		 rv.expressed_at,rv.recorded_at,` + explicitExpr +
		fromClause + `
		 WHERE t.owner_id=$1 AND (r.kind<>'claim' OR ` + memoryread.CurrentMemorySQL("r.owner_id", "r.id") + `) AND r.state='active' AND rv.state='active'
		 AND ($2 OR ($17 AND r.kind='source') OR EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=t.owner_id AND g.record_id=t.id AND g.principal_id=$3))
		 AND (NOT $17 OR r.kind!='source' OR t.version=r.version)
		 AND ($6='history' OR (r.kind='claim' AND t.version=av.version) OR (r.kind!='claim' AND t.version=(SELECT max(v.version) FROM record_versions v WHERE v.owner_id=t.owner_id AND v.record_id=t.id AND v.recorded_at<=coalesce($10,now()))))
		 AND ($9::timestamptz IS NULL OR (rv.valid_from IS NULL OR rv.valid_from<=$9) AND (rv.valid_to IS NULL OR rv.valid_to>$9))
		 AND ($10::timestamptz IS NULL OR rv.recorded_at<=$10)` +
		matchFilter + `
 )` + fusionSuffix

	if spec.team {
		querySQL += ", ranked AS (SELECT *,row_number() OVER (PARTITION BY kind='source' ORDER BY " + spec.hitOrder + ") AS rank,count(*) OVER(PARTITION BY kind='source') AS total_count FROM hits), picked AS (SELECT * FROM ranked WHERE rank>$15 AND rank<=$15+$14)"
	} else {
		querySQL += ", picked AS (SELECT *,count(*) OVER() AS total_count FROM hits ORDER BY " + spec.hitOrder + " LIMIT $14 OFFSET $15)"
	}
	return querySQL + " SELECT " + hitColumns + " FROM (" + spec.detailSQL + ") shown ORDER BY " + spec.hitOrder
}

type recallRefKey struct {
	id      memory.ID
	version int
}

// batchRecallBodiesTx fetches owner_memory_text bodies for a bounded list of
// graph-hop refs in a single query instead of one query per ref.
func batchRecallBodiesTx(ctx context.Context, tx pgx.Tx, owner memory.ID, refs []memory.Ref) (map[recallRefKey]string, error) {
	out := make(map[recallRefKey]string, len(refs))
	if len(refs) == 0 {
		return out, nil
	}
	seen := make(map[recallRefKey]bool, len(refs))
	unique := make([]memory.Ref, 0, len(refs))
	for _, ref := range refs {
		k := recallRefKey{ref.ID, ref.Version}
		if !seen[k] {
			seen[k] = true
			unique = append(unique, ref)
		}
	}
	rows, err := tx.Query(ctx, `SELECT q.id::text,q.version,t.body
 FROM jsonb_to_recordset($2::jsonb) AS q(id uuid,version integer)
 JOIN LATERAL (SELECT om.body FROM owner_memory_text om WHERE om.owner_id=$1 AND om.id=q.id AND om.version=q.version) t ON true`,
		string(owner), kernel.JSON(unique))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id memory.ID
		var version int
		var body string
		if err := rows.Scan(&id, &version, &body); err != nil {
			return nil, err
		}
		out[recallRefKey{id, version}] = body
	}
	return out, rows.Err()
}

// batchEvidenceTx fetches visible evidence for multiple targets in one query,
// preserving the exact per-target ordering (ORDER BY e.id) of EvidenceTx.
func batchEvidenceTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, refs []memory.Ref) (map[recallRefKey][]memory.Evidence, error) {
	out := make(map[recallRefKey][]memory.Evidence, len(refs))
	if len(refs) == 0 {
		return out, nil
	}
	seen := make(map[recallRefKey]bool, len(refs))
	unique := make([]memory.Ref, 0, len(refs))
	refByKey := make(map[recallRefKey]memory.Ref, len(refs))
	for _, ref := range refs {
		k := recallRefKey{ref.ID, ref.Version}
		if !seen[k] {
			seen[k] = true
			unique = append(unique, ref)
			refByKey[k] = ref
		}
	}
	rows, err := tx.Query(ctx, `SELECT q.id::text,q.version,e.id::text,e.source_id::text,e.source_version,e.locator,e.acquisition,e.stance
 FROM jsonb_to_recordset($2::jsonb) AS q(id uuid,version integer)
 JOIN evidence e ON e.owner_id=$1 AND e.target_id=q.id AND e.target_version=q.version
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(e.owner_id,e.source_id)
 WHERE r.state='active'
   AND ($3 OR ($5 AND r.kind='source') OR EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=e.owner_id AND g.record_id=e.source_id AND g.principal_id=$4))
 ORDER BY q.id,q.version,e.id`,
		string(scope.OwnerID), kernel.JSON(unique), scope.IsOwner, scope.PrincipalID, scope.Team)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var tid memory.ID
		var tver int
		e := memory.Evidence{Source: memory.Ref{Kind: memory.SourceKind}}
		if err := rows.Scan(&tid, &tver, &e.ID, &e.Source.ID, &e.Source.Version, &e.Locator, &e.Acquisition, &e.Stance); err != nil {
			return nil, err
		}
		k := recallRefKey{tid, tver}
		e.Target = refByKey[k]
		out[k] = append(out[k], e)
	}
	return out, rows.Err()
}

func fmtHalfLifeSQL(epiSec, refSec, semSec, capVal float64) string {
	return fmt.Sprintf(
		`(CASE WHEN a.half_life_seconds IS NOT NULL AND abs(a.half_life_seconds-2592000)>60 THEN a.half_life_seconds ELSE COALESCE((SELECT CASE coalesce(to_jsonb(cr)->>'memory_layer','semantic') WHEN 'episodic' THEN %.0f WHEN 'reference' THEN %.0f ELSE %.0f END FROM claim_revisions cr WHERE cr.owner_id=t.owner_id AND cr.claim_id=t.id AND cr.version=t.version), coalesce(a.half_life_seconds,2592000)) END)*least(coalesce(a.stability,1),%.2f)`,
		epiSec, refSec, semSec, capVal,
	)
}
