-- Reconcile databases that applied the rolled-back Wave 3.0 migrations (082/083)
-- so live instances and fresh schemas share an identical baseline.
SET CONSTRAINTS ALL IMMEDIATE;

DROP TRIGGER IF EXISTS retain_manual_drawer ON memory_records;

-- Drop dependent views in reverse dependency order without CASCADE.
DROP VIEW IF EXISTS owner_vault_refs;
DROP VIEW IF EXISTS owner_privacy_links;
DROP VIEW IF EXISTS status_current_members;
DROP VIEW IF EXISTS owner_memory_text;
DROP VIEW IF EXISTS owner_sources;
DROP VIEW IF EXISTS owner_claim_revisions;
DROP VIEW IF EXISTS owner_claims;
DROP VIEW IF EXISTS self_memory_records;
DROP VIEW IF EXISTS owner_memory_records;

-- Drop Wave 3.0 tables and indexes (children before parents).
DROP TABLE IF EXISTS mcp_keys;
DROP TABLE IF EXISTS embedding_backfill_batches;
DROP TABLE IF EXISTS owner_embedding_state;
DROP TABLE IF EXISTS embeddings_half;
DROP INDEX IF EXISTS embeddings_halfvec1536_hnsw_idx;
DROP INDEX IF EXISTS memory_records_owner_drawer_idx;

ALTER TABLE memory_records
 DROP COLUMN IF EXISTS sensitivity_score,
 DROP COLUMN IF EXISTS privacy_drawer,
 DROP COLUMN IF EXISTS privacy_manual;

-- Restore the Wave 2 (081) views over the clean memory_records layout.
CREATE VIEW owner_memory_records AS SELECT * FROM memory_records WHERE memory_origin <> 'system_self';
CREATE VIEW self_memory_records AS SELECT * FROM memory_records WHERE memory_origin = 'system_self';
CREATE VIEW owner_claims AS
 SELECT c.*,r.memory_origin,r.version,r.state FROM claims c
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(c.owner_id,c.id);
CREATE VIEW owner_claim_revisions AS
 SELECT c.*,r.memory_origin FROM claim_revisions c
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(c.owner_id,c.claim_id);
CREATE VIEW owner_sources AS
 SELECT s.*,r.memory_origin,r.version,r.state FROM sources s
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(s.owner_id,s.id);
CREATE VIEW owner_memory_text AS
 SELECT t.* FROM memory_text t
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(t.owner_id,t.id);

CREATE VIEW status_current_members AS
WITH current_claims AS (
 SELECT r.owner_id,r.id AS claim_id,r.version AS claim_version,c.category,c.subject_id
 FROM owner_memory_records r JOIN claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id)
 JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 WHERE r.state='active' AND rv.state='active' AND cl.retired=''
 AND claim_source_is_current(r.owner_id,r.id,r.version,now())
), entity_members AS (
 SELECT c.owner_id,c.claim_id,c.claim_version,cm.entity_id FROM current_claims c
 JOIN claim_mentions cm USING(owner_id,claim_id,claim_version)
 UNION SELECT owner_id,claim_id,claim_version,subject_id FROM current_claims WHERE subject_id IS NOT NULL
)
SELECT m.owner_id,'entity:'||m.entity_id::text AS key,ev.entity_type AS kind,m.entity_id,ev.name,m.claim_id,m.claim_version
 FROM entity_members m JOIN owner_memory_records er ON(er.owner_id,er.id)=(m.owner_id,m.entity_id) AND er.state='active'
 JOIN entity_versions ev ON(ev.owner_id,ev.entity_id,ev.version)=(er.owner_id,er.id,er.version)
 WHERE ev.entity_type IN('project','topic','area','person')
UNION ALL
SELECT c.owner_id,'self:'||c.category,'self',NULL::uuid,
 CASE c.category WHEN 'identity' THEN U&'\8EAB\4EFD' WHEN 'taste' THEN U&'\53E3\5473' WHEN 'rule' THEN U&'\5BF9\52A9\624B\7684\8981\6C42' ELSE U&'\76EE\6807' END,
 c.claim_id,c.claim_version FROM current_claims c WHERE c.category IN('identity','taste','rule','goal');

-- Clean any Wave 3.0 version rows/actors and restore 081 check constraints.
DELETE FROM object_versions WHERE object_kind = 'memory_privacy';
UPDATE object_versions SET actor = 'system' WHERE actor NOT IN ('user','secretary','deputy','system','import','ai');
UPDATE record_versions SET actor = 'system' WHERE actor NOT IN ('user','ai','import','system');

ALTER TABLE object_versions
 DROP CONSTRAINT IF EXISTS object_versions_actor_check,
 ADD CONSTRAINT object_versions_actor_check CHECK (actor IN ('user','secretary','deputy','system','import','ai')),
 DROP CONSTRAINT IF EXISTS object_versions_object_kind_check,
 ADD CONSTRAINT object_versions_object_kind_check CHECK (object_kind IN
  ('global_handover','project_handover','work_item','entity','claim','self_state'));

ALTER TABLE record_versions
 DROP CONSTRAINT IF EXISTS record_versions_actor_check,
 ADD CONSTRAINT record_versions_actor_check CHECK (actor IN ('user','ai','import','system'));

CREATE OR REPLACE FUNCTION retain_object_version() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    k text := TG_ARGV[0];
    obj uuid;
    snap jsonb;
    prev object_versions%ROWTYPE;
    who text := nullif(current_setting('pcas.version_actor',true),'');
    why text := nullif(current_setting('pcas.version_reason',true),'');
    ignored text[] := ARRAY[]::text[];
    item work_items%ROWTYPE;
    rev claim_revisions%ROWTYPE;
    cl claims%ROWTYPE;
    source_actor text;
BEGIN
    IF current_setting('pcas.skip_object_version',true) IN ('on','true','1') THEN RETURN NULL; END IF;
    CASE k
    WHEN 'self_state' THEN
        obj := NEW.owner_id;
        snap := jsonb_build_object('mood',NEW.mood,'concerns',NEW.concerns,'activeOpinions',NEW.active_opinions,
            'recentSpark',NEW.recent_spark,'bucketSummary',NEW.bucket_summary,'bucketFrozenAt',NEW.bucket_frozen_at);
        ignored := ARRAY['bucketFrozenAt'];
    WHEN 'global_handover' THEN
        obj := NEW.owner_id;
        snap := jsonb_build_object('body',NEW.body,'rule',NEW.rule,'inputHash',NEW.input_hash);
        ignored := ARRAY['inputHash'];
        why := coalesce(why,'handover_refresh');
    WHEN 'project_handover' THEN
        obj := NEW.project_id;
        snap := jsonb_build_object('body',NEW.body,'inputHash',NEW.input_hash);
        ignored := ARRAY['inputHash'];
        why := coalesce(why,'handover_refresh');
    WHEN 'work_item' THEN
        obj := NEW.id;
        item := NEW;
        snap := version_item_snapshot(item);
        ignored := ARRAY['recordVersion','updatedAt','history','evolution','sources','hasRetainedWriting','projectHandover'];
        IF TG_OP='INSERT' OR OLD.document->'history' IS DISTINCT FROM NEW.document->'history' THEN
            who := coalesce(who,NEW.document#>>'{history,-1,by}');
            why := coalesce(why,NEW.document#>>'{history,-1,summary}');
        END IF;
    WHEN 'entity' THEN
        obj := NEW.entity_id;
        IF TG_OP='UPDATE' AND EXISTS (SELECT 1 FROM memory_records WHERE owner_id=NEW.owner_id AND id=obj AND version>NEW.version) THEN RETURN NULL; END IF;
        snap := jsonb_build_object('entityType',NEW.entity_type,'name',NEW.name,
            'disambiguation',NEW.disambiguation,'recordVersion',NEW.version);
    WHEN 'claim' THEN
        obj := coalesce(to_jsonb(NEW)->>'claim_id',to_jsonb(NEW)->>'id')::uuid;
        PERFORM pg_advisory_xact_lock(hashtextextended(NEW.owner_id::text || k || obj::text,0));
        IF TG_TABLE_NAME='claims' THEN
            cl := NEW;
            SELECT r.* INTO rev FROM memory_records m JOIN claim_revisions r
                ON (r.owner_id,r.claim_id,r.version)=(m.owner_id,m.id,m.version)
                WHERE m.owner_id=NEW.owner_id AND m.id=obj;
            IF NOT FOUND THEN RETURN NULL; END IF;
            why := coalesce(why,nullif(cl.retired_reason,''),'retirement_change');
        ELSE
            IF TG_OP='UPDATE' AND EXISTS (SELECT 1 FROM memory_records WHERE owner_id=NEW.owner_id AND id=obj AND version>NEW.version) THEN RETURN NULL; END IF;
            rev := NEW;
            SELECT * INTO cl FROM claims WHERE owner_id=NEW.owner_id AND id=obj;
            why := coalesce(why,nullif(rev.reason,''));
        END IF;
        snap := version_claim_snapshot(rev,cl);
    END CASE;
    IF who IS NULL AND TG_TABLE_NAME IN ('entity_versions','claim_revisions') THEN
        SELECT actor INTO source_actor FROM record_versions WHERE owner_id=NEW.owner_id AND record_id=obj AND version=NEW.version;
        who := source_actor;
    END IF;
    IF who='assistant' THEN who := 'deputy'; END IF;
    IF who IS NULL OR who NOT IN ('user','secretary','deputy','system','import','ai') THEN who := 'system'; END IF;

    IF k<>'claim' THEN
        PERFORM pg_advisory_xact_lock(hashtextextended(NEW.owner_id::text || k || obj::text,0));
    END IF;
    SELECT * INTO prev FROM object_versions WHERE owner_id=NEW.owner_id AND object_kind=k AND object_id=obj
        ORDER BY version DESC LIMIT 1;
    IF prev.snapshot - ignored = snap - ignored AND
        current_setting('pcas.force_object_version',true) IS DISTINCT FROM obj::text THEN RETURN NULL; END IF;
    INSERT INTO object_versions(owner_id,object_kind,object_id,version,parent_version,actor,reason,
        trigger_quote,trigger_source_id,trigger_turn_id,snapshot)
    VALUES (NEW.owner_id,k,obj,coalesce(prev.version,0)+1,prev.version,who,coalesce(why,lower(TG_OP)),
        coalesce(current_setting('pcas.version_quote',true),''),
        nullif(current_setting('pcas.version_source_id',true),'')::uuid,
        nullif(current_setting('pcas.version_turn_id',true),'')::uuid,snap);
    RETURN NULL;
END $$;

DELETE FROM schema_migrations WHERE name IN (
    '082_multimodal_halfvec_embeddings.sql',
    '083_privacy_drawers_and_mcp_keys.sql'
);
