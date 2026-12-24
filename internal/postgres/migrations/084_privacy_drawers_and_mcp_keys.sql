ALTER TABLE memory_records
 ADD COLUMN sensitivity_score double precision NOT NULL DEFAULT 0.25 CHECK (sensitivity_score >= 0.0 AND sensitivity_score <= 1.0),
 ADD COLUMN privacy_drawer text NOT NULL DEFAULT 'work' CHECK (privacy_drawer IN ('public','work','private','vault')),
 ADD COLUMN privacy_manual boolean NOT NULL DEFAULT false;

CREATE OR REPLACE VIEW owner_memory_records AS SELECT * FROM memory_records WHERE memory_origin <> 'system_self';
CREATE OR REPLACE VIEW self_memory_records AS SELECT * FROM memory_records WHERE memory_origin = 'system_self';
CREATE OR REPLACE VIEW owner_sources AS
 SELECT s.*,r.memory_origin,r.version,r.state,r.sensitivity_score,r.privacy_drawer,r.privacy_manual FROM sources s
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(s.owner_id,s.id);

-- Drain deferred project events before creating indexes and triggers.
SET CONSTRAINTS ALL IMMEDIATE;
UPDATE owner_memory_records r SET sensitivity_score=0.65,privacy_drawer='private'
 FROM owner_sources s WHERE (r.owner_id,r.id)=(s.owner_id,s.id) AND NOT r.privacy_manual
 AND lower(s.connector) IN ('gmail','google_gmail','email','email-import','wechat','telegram','whatsapp','sms');

-- Each edge points from a record to material it may disclose.
CREATE VIEW owner_privacy_links AS
 SELECT e.owner_id,e.target_id AS id,e.source_id AS linked_id FROM evidence e
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(e.owner_id,e.target_id)
 JOIN owner_sources s ON (s.owner_id,s.id)=(e.owner_id,e.source_id)
 UNION ALL
 SELECT c.owner_id,c.id,c.source_id FROM chunks c
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(c.owner_id,c.id)
 JOIN owner_sources s ON (s.owner_id,s.id)=(c.owner_id,c.source_id)
 UNION ALL
 SELECT v.owner_id,v.source_id,v.derived_from_id FROM source_versions v
 JOIN owner_sources s ON (s.owner_id,s.id)=(v.owner_id,v.source_id)
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(v.owner_id,v.derived_from_id);

UPDATE owner_memory_records r SET sensitivity_score=0.65,privacy_drawer='private'
 FROM owner_privacy_links l JOIN owner_sources s ON (s.owner_id,s.id)=(l.owner_id,l.linked_id)
 WHERE (r.owner_id,r.id)=(l.owner_id,l.id) AND s.privacy_drawer='private' AND NOT r.privacy_manual;

CREATE INDEX IF NOT EXISTS memory_records_owner_drawer_idx ON memory_records (owner_id, privacy_drawer) WHERE state = 'active';

CREATE VIEW owner_vault_refs AS
 SELECT owner_id,id FROM owner_memory_records WHERE privacy_drawer='vault'
 UNION ALL
 SELECT l.owner_id,l.id FROM owner_privacy_links l JOIN owner_memory_records r
 ON (r.owner_id,r.id)=(l.owner_id,l.linked_id) WHERE r.privacy_drawer='vault'
 UNION ALL
 SELECT l.owner_id,l.linked_id FROM owner_privacy_links l JOIN owner_memory_records r
 ON (r.owner_id,r.id)=(l.owner_id,l.id) WHERE r.privacy_drawer='vault';

ALTER TABLE object_versions DROP CONSTRAINT object_versions_actor_check,
 ADD CONSTRAINT object_versions_actor_check CHECK (actor IN ('user','secretary','deputy','system','import','ai','mcp')),
 DROP CONSTRAINT object_versions_object_kind_check,
 ADD CONSTRAINT object_versions_object_kind_check CHECK (object_kind IN
 ('global_handover','project_handover','work_item','entity','claim','self_state','memory_privacy'));
ALTER TABLE record_versions DROP CONSTRAINT record_versions_actor_check,
 ADD CONSTRAINT record_versions_actor_check CHECK (actor IN ('user','secretary','deputy','system','import','ai','mcp'));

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
    WHEN 'memory_privacy' THEN
        obj := NEW.id;
        snap := jsonb_build_object('privacyDrawer',NEW.privacy_drawer,'privacyManual',NEW.privacy_manual,
            'sensitivityScore',NEW.sensitivity_score,'previousDrawer',OLD.privacy_drawer,'previousManual',OLD.privacy_manual);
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
        -- Serialize both tables before reading the other half of the snapshot.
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
    IF who IS NULL AND TG_TABLE_NAME IN ('entity_versions','claim_revisions') AND TG_OP='INSERT' THEN
        SELECT actor INTO source_actor FROM record_versions WHERE owner_id=NEW.owner_id AND record_id=obj AND version=NEW.version;
        who := source_actor;
    END IF;
    IF who='assistant' THEN who := 'deputy'; END IF;
    IF who IS NULL OR who NOT IN ('user','secretary','deputy','system','import','ai','mcp') THEN who := 'system'; END IF;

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

CREATE TRIGGER retain_manual_drawer AFTER UPDATE OF privacy_drawer,privacy_manual ON memory_records
 FOR EACH ROW WHEN (NEW.privacy_manual AND NEW.memory_origin <> 'system_self')
 EXECUTE FUNCTION retain_object_version('memory_privacy');

CREATE TABLE IF NOT EXISTS mcp_keys (
 owner_id uuid NOT NULL REFERENCES workspace_owners(owner_id) ON DELETE CASCADE,
 id uuid NOT NULL,
 name text NOT NULL,
 key_prefix text NOT NULL,
 key_hash text NOT NULL UNIQUE,
 allowed_drawers text[] NOT NULL CHECK (allowed_drawers <@ ARRAY['public','work','private','vault']::text[] AND cardinality(allowed_drawers) > 0),
 allow_write boolean NOT NULL DEFAULT false,
 revoked_at timestamptz,
 last_used_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (owner_id, id)
);
CREATE INDEX IF NOT EXISTS mcp_keys_owner_active_idx ON mcp_keys (owner_id, created_at DESC) WHERE revoked_at IS NULL;
