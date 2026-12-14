package main

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/cmd/pcas-eval/harvest"
)

// Never open the application store here. Its startup path may run migrations.
func harvestDatabase(ctx context.Context, dsn string, emit func(harvest.Trace)) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("cannot connect to harvest database")
	}
	defer conn.Close(context.Background())
	return harvestSnapshot(ctx, conn, emit)
}

func harvestSnapshot(ctx context.Context, conn *pgx.Conn, emit func(harvest.Trace)) error {
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())

	// The deployed schema uses training_samples. Some snapshots also have
	// owner-scoped record_exclusions. Never ignore an unreadable exclusion set.
	var extra bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('record_exclusions') IS NOT NULL").Scan(&extra); err != nil {
		return err
	}
	exclusions := `SELECT owner_id,memory_id AS id FROM training_samples WHERE state='excluded' OR stale
 UNION SELECT owner_id,run_id FROM training_samples WHERE state='excluded' OR stale
 UNION SELECT owner_id,memory_id FROM context_exclusions`
	if extra {
		exclusions += ` UNION SELECT owner_id,record_id FROM record_exclusions`
	}
	rows, err := tx.Query(ctx, "WITH excluded AS MATERIALIZED ("+exclusions+") "+harvestCalls)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var t harvest.Trace
		var claims []harvest.RecordedClaim
		if err := rows.Scan(&t, &claims); err != nil {
			return err
		}
		if t.Function == "extraction" {
			t.Complete = t.Complete && t.HasAdjacentLineage()
			t.MatchClaims(claims)
		}
		emit(t)
	}
	return rows.Err()
}

// One row per invocation. Follow versioned references from the entire
// execution, including reader:jev candidates omitted from the answer. UNION
// breaks dependency cycles without dropping different versions of a record.
const harvestCalls = `
SELECT jsonb_build_object(
 'turn_id',coalesce(d.id,u.turn_id,u.run_id,c.execution_id),
 'conversation_id',coalesce(d.conversation_id::text,nullif(sc.conversation_key,''),c.input_manifest->>'thingId'),
 'session_id',coalesce(j.record_id,u.run_id,c.execution_id),
 'function',c.function_name,'stage',c.stage,'outcome',c.outcome,
 'application',coalesce(c.actual_mode->>'applicationOutcome',
   CASE WHEN j.state='done' AND j.error_code='' AND x.state='done'
     AND c.result_receipt->>'kind'='background_model_results' THEN 'applied' END),
 'cost_usd',u.cost,'error_detail',p.error_detail,'truncated',p.truncated,
 'smoke_id',coalesce(sm.smoke_id::text,p.request_meta->>'smokeId',c.input_manifest->>'smokeId'),
 'prompt',jsonb_build_object('rawPrompt',coalesce(nullif(p.prompt_json->>'rawPrompt',''),p.model_input),
                           'jev',p.prompt_json->'jev'),
 'raw_output',p.raw_output,
 'toolTraces',coalesce(p.request_meta->'toolTraces',c.result_receipt->'toolTraces',
                       c.result_receipt#>'{billing,toolTraces}',p.prompt_json->'toolTraces'),
 'lineage_complete',lineage.complete AND (
   p.prompt_json->'jev' IS NULL OR p.prompt_json->'jev'='null'::jsonb
   OR EXISTS (SELECT FROM model_calls reader
     WHERE (reader.owner_id,reader.execution_id)=(c.owner_id,c.execution_id)
       AND reader.stage IN ('reader:jev','reader:jev:canary')
       AND jsonb_array_length(reader.input_manifest->'memoryRefs')>=jsonb_array_length(p.prompt_json#>'{jev,candidates}'))
 ),'lineage',lineage.refs,
 'training_exclusions',coalesce(lineage.blocked,'[]'::jsonb)
), matched.claims
FROM model_calls c
JOIN model_call_payloads p ON (p.owner_id,p.call_id)=(c.owner_id,c.id)
JOIN model_usage u ON (u.owner_id,u.id)=(c.owner_id,c.usage_id)
LEFT JOIN memory_jobs j ON (j.owner_id,j.id,j.stage)=(c.owner_id,c.execution_id,c.stage)
 AND c.function_name='extraction'
LEFT JOIN source_extractions x ON (x.owner_id,x.source_id,x.source_version)=(j.owner_id,j.record_id,j.record_version)
LEFT JOIN source_contexts sc ON (sc.owner_id,sc.source_id,sc.source_version)=(j.owner_id,j.record_id,j.record_version)
LEFT JOIN sources original ON (original.owner_id,original.id)=(j.owner_id,j.record_id)
LEFT JOIN desk_turns d ON d.owner_id=c.owner_id AND
 (d.request_id=CASE WHEN c.function_name='secretary' THEN c.execution_id
   WHEN original.connector='desk' AND original.external_id ~* '^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$' THEN original.external_id::uuid END)
LEFT JOIN desk_smoke_requests sm ON sm.owner_id=c.owner_id AND sm.request_id=coalesce(d.request_id,c.execution_id)
LEFT JOIN LATERAL (
 SELECT jsonb_agg(jsonb_build_object(
   'id',cl.id,'text',cr.value#>>'{}','subject_type',ev.entity_type,
   'compared',cl.compared>0,'retired',cl.retired,
   'quote',substring(sv.body FROM (e.locator->>'start_rune')::int+1
                      FOR (e.locator->>'end_rune')::int-(e.locator->>'start_rune')::int))) AS claims
 FROM evidence e
 JOIN source_versions sv ON (sv.owner_id,sv.source_id,sv.version)=(e.owner_id,e.source_id,e.source_version)
 JOIN claims cl ON (cl.owner_id,cl.id)=(e.owner_id,e.target_id)
 JOIN claim_revisions cr ON (cr.owner_id,cr.claim_id,cr.version)=(e.owner_id,e.target_id,e.target_version)
 JOIN memory_records subject ON (subject.owner_id,subject.id)=(cr.owner_id,cr.subject_id)
 JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(subject.owner_id,subject.id,subject.version)
 WHERE (e.owner_id,e.source_id,e.source_version)=(j.owner_id,j.record_id,j.record_version) AND e.stance='supports'
) matched ON true
CROSS JOIN LATERAL (
 WITH RECURSIVE history AS (
   SELECT h.id,h.request_id,h.dependencies,coalesce((to_jsonb(h)->>'training_excluded')::boolean,false) AS blocked
   FROM desk_turns h
   WHERE h.owner_id=c.owner_id AND (h.id=d.id OR
     (h.conversation_id=d.conversation_id AND h.created_at<=d.created_at))
 ), inputs AS (
   SELECT a.input_manifest->'memoryRefs' AS refs FROM model_calls a
    WHERE (a.owner_id,a.execution_id)=(c.owner_id,c.execution_id)
   UNION ALL SELECT au.memory_refs FROM model_calls a
    JOIN model_usage au ON (au.owner_id,au.id)=(a.owner_id,a.usage_id)
    WHERE (a.owner_id,a.execution_id)=(c.owner_id,c.execution_id)
   UNION ALL SELECT dependencies FROM history
 ), roots(id,version) AS (
   SELECT ref.id,ref.version FROM inputs,
     jsonb_to_recordset(nullif(inputs.refs,'null')) AS ref(id uuid,version int)
   UNION SELECT memory_id,memory_version FROM run_dependencies
     WHERE owner_id=c.owner_id AND run_id=u.run_id
   UNION SELECT s.id,1 FROM history h JOIN sources s ON s.owner_id=c.owner_id
     AND s.connector='desk' AND s.external_id=h.request_id::text
   UNION SELECT j.record_id,j.record_version WHERE j.id IS NOT NULL
   UNION SELECT e.target_id,e.target_version FROM evidence e
     WHERE (e.owner_id,e.source_id,e.source_version)=(j.owner_id,j.record_id,j.record_version) AND e.stance='supports'
   UNION SELECT a.source_id,a.source_version FROM source_contexts a
     WHERE a.owner_id=c.owner_id AND a.conversation_key=sc.conversation_key AND sc.conversation_key<>''
 ), refs(id,version) AS (
   SELECT * FROM roots
   UNION
   SELECT child.* FROM refs r CROSS JOIN LATERAL (
     SELECT source_id,source_version FROM evidence WHERE (owner_id,target_id,target_version)=(c.owner_id,r.id,r.version)
     UNION ALL SELECT source_id,source_version FROM chunks WHERE (owner_id,id,version)=(c.owner_id,r.id,r.version)
     UNION ALL SELECT derived_from_id,derived_from_version FROM source_versions
       WHERE (owner_id,source_id,version)=(c.owner_id,r.id,r.version) AND derived_from_id IS NOT NULL
     UNION ALL SELECT dependency_id,dependency_version FROM derived_dependencies WHERE (owner_id,view_id,view_version)=(c.owner_id,r.id,r.version)
     UNION ALL SELECT member_id,member_version FROM episode_members WHERE (owner_id,episode_id,episode_version)=(c.owner_id,r.id,r.version)
     UNION ALL SELECT from_id,from_version FROM relations WHERE (owner_id,id,version)=(c.owner_id,r.id,r.version)
     UNION ALL SELECT to_id,to_version FROM relations WHERE (owner_id,id,version)=(c.owner_id,r.id,r.version)
     UNION ALL SELECT cr.subject_id,sub.version FROM claim_revisions cr
       JOIN memory_records sub ON (sub.owner_id,sub.id)=(cr.owner_id,cr.subject_id)
       WHERE (cr.owner_id,cr.claim_id,cr.version)=(c.owner_id,r.id,r.version)
   ) child
 ), records AS (
   SELECT r.id,s.connector,ctx.role,
     (m.id IS NULL OR v.record_id IS NULL OR m.state<>'active' OR v.state<>'active'
       OR coalesce(cl.retired,'')<>'' OR coalesce(dv.stale,false)
       OR (m.kind='source' AND nullif(s.connector,'') IS NULL)) AS stale,
     (coalesce((to_jsonb(s)->>'training_excluded')::boolean,false)
       OR s.connector='desk-incomplete' OR (s.connector='desk' AND origin_turn.id IS NULL)
       OR starts_with(lower(s.external_id),'desk_smoke_')
       OR coalesce((to_jsonb(origin_turn)->>'training_excluded')::boolean,false)
       OR EXISTS (SELECT FROM excluded z WHERE z.owner_id=c.owner_id AND z.id IN (origin_turn.id,origin_turn.request_id))
       OR EXISTS (SELECT FROM desk_smoke_requests z WHERE z.owner_id=c.owner_id AND z.request_id=origin_turn.request_id)) AS blocked
   FROM refs r
   LEFT JOIN memory_records m ON (m.owner_id,m.id,m.version)=(c.owner_id,r.id,r.version)
   LEFT JOIN record_versions v ON (v.owner_id,v.record_id,v.version)=(c.owner_id,r.id,r.version)
   LEFT JOIN sources s ON (s.owner_id,s.id)=(c.owner_id,r.id)
   LEFT JOIN desk_turns origin_turn ON origin_turn.owner_id=c.owner_id AND origin_turn.request_id=
     CASE WHEN s.connector='desk' AND s.external_id ~* '^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$' THEN s.external_id::uuid END
   LEFT JOIN source_contexts ctx ON (ctx.owner_id,ctx.source_id,ctx.source_version)=(c.owner_id,r.id,r.version)
   LEFT JOIN claims cl ON (cl.owner_id,cl.id)=(c.owner_id,r.id)
   LEFT JOIN derived_views dv ON (dv.owner_id,dv.id,dv.version)=(c.owner_id,r.id,r.version)
   UNION ALL SELECT id,NULL,NULL,false,blocked FROM history
   UNION ALL SELECT request_id,NULL,NULL,false,blocked FROM history WHERE request_id IS NOT NULL
   UNION ALL SELECT c.execution_id,NULL,NULL,false,false
   UNION ALL SELECT c.id,NULL,NULL,false,false
 )
 SELECT jsonb_agg(jsonb_build_object('id',r.id,'connector',r.connector,'role',r.role,'stale',r.stale)) AS refs,
   bool_and(NOT r.stale) AS complete,
   jsonb_agg(r.id) FILTER(WHERE r.blocked OR b.id IS NOT NULL) AS blocked
 FROM records r LEFT JOIN excluded b ON b.owner_id=c.owner_id AND b.id=r.id
) lineage
WHERE c.outcome='returned' AND c.error_code='' AND c.recovery_state='active' AND c.accounting_state='settled'
 AND (c.function_name='extraction' OR p.prompt_json ? 'jev' OR p.request_meta ? 'toolTraces'
      OR c.result_receipt ? 'toolTraces' OR c.result_receipt#>'{billing,toolTraces}' IS NOT NULL
      OR p.prompt_json ? 'toolTraces')
 AND c.actual_mode->>'inputDeleted' IS DISTINCT FROM 'true'
 AND c.result_receipt#>>'{billing,notApplicable}' IS DISTINCT FROM 'true'
 AND c.result_receipt->>'kind' IS DISTINCT FROM 'late_response'
 AND c.result_receipt->>'availableForApplication' IS DISTINCT FROM 'false'
 AND ((c.function_name IN ('secretary','deputy') AND c.stage='answer'
       AND (c.function_name<>'secretary' OR d.id=u.turn_id))
   OR (c.function_name='extraction' AND c.prompt_name='structured-extraction'
       AND j.state='done' AND j.error_code='' AND x.state='done'))
ORDER BY c.owner_id,c.created_at,c.id`
