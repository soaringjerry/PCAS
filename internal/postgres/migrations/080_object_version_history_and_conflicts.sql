-- A live row can disappear during undo. Its history has an independent identity.
CREATE TABLE object_versions (
    owner_id uuid NOT NULL,
    object_kind text NOT NULL CHECK (object_kind IN ('global_handover','project_handover','work_item','entity','claim')),
    object_id uuid NOT NULL,
    version integer NOT NULL CHECK (version > 0),
    parent_version integer CHECK (parent_version IS NULL OR parent_version > 0),
    actor text NOT NULL DEFAULT 'system' CHECK (actor IN ('user','secretary','deputy','system','import','ai')),
    reason text NOT NULL DEFAULT '',
    trigger_source_id uuid,
    trigger_turn_id uuid,
    trigger_quote text NOT NULL DEFAULT '',
    snapshot jsonb NOT NULL CHECK (jsonb_typeof(snapshot) = 'object'),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (owner_id,object_kind,object_id,version)
);
CREATE INDEX object_versions_time_idx ON object_versions(owner_id,object_kind,object_id,created_at DESC,version DESC);

CREATE TABLE version_conflicts (
    owner_id uuid NOT NULL,
    id uuid NOT NULL,
    object_kind text NOT NULL CHECK (object_kind IN ('global_handover','project_handover','work_item','entity','claim')),
    object_id uuid NOT NULL,
    base_version integer NOT NULL CHECK (base_version > 0),
    current_version integer NOT NULL CHECK (current_version > 0),
    field_path text NOT NULL DEFAULT '',
    base_text text NOT NULL DEFAULT '',
    current_candidate jsonb NOT NULL CHECK (jsonb_typeof(current_candidate) = 'object'),
    incoming_candidate jsonb NOT NULL CHECK (jsonb_typeof(incoming_candidate) = 'object'),
    state text NOT NULL DEFAULT 'open' CHECK (state IN ('open','resolved_current','resolved_incoming','resolved_custom','dismissed')),
    resolved_version integer,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    resolved_at timestamptz,
    PRIMARY KEY (owner_id,id)
);
CREATE INDEX version_conflicts_open_idx ON version_conflicts(owner_id,object_kind,object_id,created_at DESC) WHERE state='open';

CREATE FUNCTION version_item_snapshot(w work_items) RETURNS jsonb LANGUAGE sql STABLE SET timezone='UTC' AS $$
 SELECT w.document || jsonb_build_object('kind',w.kind,'title',w.title,'status',w.status,
    'projectId',w.project_id,'due',w.due_at,'scheduled',w.scheduled_at)
$$;

-- A retired duplicate must keep the successor required by claims_retired_target_check.
CREATE FUNCTION version_claim_snapshot(r claim_revisions,c claims) RETURNS jsonb LANGUAGE sql STABLE AS $$
 SELECT jsonb_build_object('predicate',r.predicate,'value',r.value,'category',r.category,
    'durable',r.durable,'memoryLayer',r.memory_layer,'retired',c.retired,'retiredReason',c.retired_reason,
    'retiredBy',c.retired_by,'recordVersion',r.version)
$$;

CREATE FUNCTION retain_object_version() RETURNS trigger LANGUAGE plpgsql AS $$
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

-- Install before the seed queries so no writer can slip between backfill and capture.
CREATE TRIGGER retain_handover AFTER INSERT OR UPDATE OF body,rule,input_hash ON handovers
    FOR EACH ROW EXECUTE FUNCTION retain_object_version('global_handover');
CREATE TRIGGER retain_project_handover AFTER INSERT OR UPDATE OF body,input_hash ON project_handovers
    FOR EACH ROW EXECUTE FUNCTION retain_object_version('project_handover');
CREATE TRIGGER retain_work_item AFTER INSERT OR UPDATE ON work_items
    FOR EACH ROW EXECUTE FUNCTION retain_object_version('work_item');
CREATE TRIGGER retain_entity AFTER INSERT OR UPDATE ON entity_versions
    FOR EACH ROW EXECUTE FUNCTION retain_object_version('entity');
CREATE TRIGGER retain_claim AFTER INSERT OR UPDATE OF predicate,value,category,durable,memory_layer ON claim_revisions
    FOR EACH ROW EXECUTE FUNCTION retain_object_version('claim');
CREATE TRIGGER retain_claim_state AFTER INSERT OR UPDATE OF retired,retired_reason,retired_by ON claims
    FOR EACH ROW EXECUTE FUNCTION retain_object_version('claim');

INSERT INTO object_versions(owner_id,object_kind,object_id,version,reason,snapshot)
 SELECT owner_id,'global_handover',owner_id,1,'baseline',jsonb_build_object('body',body,'rule',rule,'inputHash',input_hash) FROM handovers
 UNION ALL
 SELECT owner_id,'project_handover',project_id,1,'baseline',jsonb_build_object('body',body,'inputHash',input_hash) FROM project_handovers
 UNION ALL
 SELECT owner_id,'work_item',id,1,'baseline',version_item_snapshot(w) FROM work_items w
 UNION ALL
 SELECT m.owner_id,'entity',m.id,1,'baseline',jsonb_build_object('entityType',e.entity_type,'name',e.name,
    'disambiguation',e.disambiguation,'recordVersion',e.version)
 FROM memory_records m JOIN entity_versions e ON (e.owner_id,e.entity_id,e.version)=(m.owner_id,m.id,m.version)
 UNION ALL
 SELECT m.owner_id,'claim',m.id,1,'baseline',version_claim_snapshot(r,c)
 FROM memory_records m JOIN claim_revisions r ON (r.owner_id,r.claim_id,r.version)=(m.owner_id,m.id,m.version)
 JOIN claims c ON (c.owner_id,c.id)=(m.owner_id,m.id);
