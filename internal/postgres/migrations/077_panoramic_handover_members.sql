-- The self keys of status_current_members map directly to claim categories.
-- Read current revisions once, without expanding unrelated entity memberships.
CREATE OR REPLACE FUNCTION library_handover_members(p_owner uuid)
RETURNS TABLE(claim_id uuid, claim_version integer) LANGUAGE sql STABLE AS $$
 SELECT r.id, r.version
 FROM memory_records r
 JOIN claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
 WHERE r.owner_id=p_owner AND r.state='active' AND rv.state='active' AND cl.retired=''
 AND claim_source_is_current(r.owner_id,r.id,r.version,now())
 AND (
   c.category='rule'
   OR (c.acquisition='direct' AND c.durable IS TRUE AND c.memory_layer='semantic'
       AND c.category IN ('identity','taste','goal','opinion','other_person','progress'))
   OR ((c.category IN ('identity','taste','goal')
        OR (c.acquisition='direct' AND c.category IN ('other_person','progress')))
       AND (rv.expressed_at >= now() - CASE WHEN c.category IN ('other_person','progress')
                                            THEN interval '90 days' ELSE interval '30 days' END
            OR (SELECT count(DISTINCT coalesce(nullif(sc.conversation_key,''),e.source_id::text))
                FROM evidence e LEFT JOIN source_contexts sc
                ON (sc.owner_id,sc.source_id,sc.source_version)=(e.owner_id,e.source_id,e.source_version)
                WHERE (e.owner_id,e.target_id,e.target_version)=(r.owner_id,r.id,r.version)
                AND e.stance='supports') >= 2))
 )
 UNION
 SELECT d.claim_id,d.claim_version
 FROM deadlines d JOIN memory_records r ON (r.owner_id,r.id,r.version)=(d.owner_id,d.claim_id,d.claim_version)
 JOIN claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id)
 WHERE d.owner_id=p_owner AND r.state='active' AND cl.retired=''
 AND claim_source_is_current(r.owner_id,r.id,r.version,now())
$$;
