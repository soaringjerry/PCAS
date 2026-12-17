-- Only the origin changes. Drain deferred project events before the next ALTER.
ALTER TABLE memory_records ADD COLUMN memory_origin text;
SET CONSTRAINTS ALL IMMEDIATE;

UPDATE memory_records r SET memory_origin='external'
FROM sources s WHERE (r.owner_id,r.id)=(s.owner_id,s.id)
 AND s.connector IN ('x','curiosity','web','rss');

UPDATE memory_records r SET memory_origin='external'
FROM chunks c JOIN memory_records s ON (s.owner_id,s.id)=(c.owner_id,c.source_id)
WHERE (r.owner_id,r.id)=(c.owner_id,c.id) AND s.memory_origin='external';

UPDATE memory_records r SET memory_origin='external'
FROM (
 SELECT e.owner_id,e.target_id FROM evidence e
 JOIN memory_records s ON (s.owner_id,s.id)=(e.owner_id,e.source_id)
 WHERE e.stance='supports'
 GROUP BY e.owner_id,e.target_id
 HAVING bool_and(s.memory_origin IS NOT DISTINCT FROM 'external')
) supported
WHERE r.kind='claim' AND (r.owner_id,r.id)=(supported.owner_id,supported.target_id);

UPDATE memory_records SET memory_origin='owner' WHERE memory_origin IS NULL;
ALTER TABLE memory_records
 ALTER COLUMN memory_origin SET NOT NULL,
 ADD CONSTRAINT memory_records_origin_check CHECK (memory_origin IN ('owner','external','system_self'));

CREATE FUNCTION reject_memory_origin_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.memory_origin IS DISTINCT FROM NEW.memory_origin THEN
  RAISE EXCEPTION 'memory_origin is immutable' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER memory_records_origin_immutable BEFORE UPDATE OF memory_origin ON memory_records
 FOR EACH ROW EXECUTE FUNCTION reject_memory_origin_change();

CREATE INDEX memory_records_owner_origin_idx ON memory_records(owner_id,memory_origin,kind,state);
CREATE INDEX memory_records_self_idx ON memory_records(owner_id,updated_at DESC,id) WHERE memory_origin='system_self';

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

CREATE OR REPLACE FUNCTION applicable_claim_versions(p_owner uuid,p_valid timestamptz,p_known timestamptz)
RETURNS TABLE(claim_id uuid,version integer)
LANGUAGE sql STABLE AS $$
 WITH known AS (
   SELECT c.claim_id,c.version,rv.valid_from,rv.valid_to,
     sum(CASE WHEN c.change_type IN ('initial','change') THEN 1 ELSE 0 END)
       OVER(PARTITION BY c.claim_id ORDER BY c.version) AS change_group
   FROM claim_revisions c JOIN record_versions rv
     ON (rv.owner_id,rv.record_id,rv.version)=(c.owner_id,c.claim_id,c.version)
   JOIN owner_memory_records r ON (r.owner_id,r.id)=(c.owner_id,c.claim_id)
   WHERE c.owner_id=p_owner AND rv.recorded_at<=p_known AND rv.state='active' AND r.state='active'
 ), corrected AS (
   SELECT DISTINCT ON(claim_id,change_group) * FROM known ORDER BY claim_id,change_group,version DESC
 )
 SELECT DISTINCT ON(claim_id) claim_id,version FROM corrected
 WHERE (valid_from IS NULL OR valid_from<=p_valid) AND (valid_to IS NULL OR valid_to>p_valid)
   AND claim_source_is_current(p_owner,claim_id,version,p_known)
 ORDER BY claim_id,version DESC
$$;

CREATE FUNCTION applicable_self_claim_versions(p_owner uuid,p_valid timestamptz,p_known timestamptz)
RETURNS TABLE(claim_id uuid,version integer)
LANGUAGE sql STABLE AS $$
 WITH known AS (
   SELECT c.claim_id,c.version,rv.valid_from,rv.valid_to,
     sum(CASE WHEN c.change_type IN ('initial','change') THEN 1 ELSE 0 END)
       OVER(PARTITION BY c.claim_id ORDER BY c.version) AS change_group
   FROM claim_revisions c JOIN record_versions rv
     ON (rv.owner_id,rv.record_id,rv.version)=(c.owner_id,c.claim_id,c.version)
   JOIN self_memory_records r ON (r.owner_id,r.id)=(c.owner_id,c.claim_id)
   WHERE c.owner_id=p_owner AND rv.recorded_at<=p_known AND rv.state='active' AND r.state='active'
 ), corrected AS (
   SELECT DISTINCT ON(claim_id,change_group) * FROM known ORDER BY claim_id,change_group,version DESC
 )
 SELECT DISTINCT ON(claim_id) claim_id,version FROM corrected
 WHERE (valid_from IS NULL OR valid_from<=p_valid) AND (valid_to IS NULL OR valid_to>p_valid)
   AND claim_source_is_current(p_owner,claim_id,version,p_known)
 ORDER BY claim_id,version DESC
$$;

CREATE OR REPLACE VIEW status_current_members AS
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

-- The self keys of status_current_members map directly to claim categories.
-- Read current revisions once, without expanding unrelated entity memberships.
CREATE OR REPLACE FUNCTION library_handover_members(p_owner uuid)
RETURNS TABLE(claim_id uuid, claim_version integer) LANGUAGE sql STABLE AS $$
 SELECT r.id, r.version
 FROM owner_memory_records r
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
 FROM deadlines d JOIN owner_memory_records r ON (r.owner_id,r.id,r.version)=(d.owner_id,d.claim_id,d.claim_version)
 JOIN claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id)
 WHERE d.owner_id=p_owner AND r.state='active' AND cl.retired=''
 AND claim_source_is_current(r.owner_id,r.id,r.version,now())
$$;

-- Migration 055 added topic links but restored the per-project scans that 053
-- had removed. Keep both group types and all historical memberships while
-- starting from the changed claim's indexed scope, subject and mentions.
CREATE OR REPLACE FUNCTION project_claim_projects(p_owner uuid,p_claim uuid) RETURNS TABLE(project_id uuid) LANGUAGE sql STABLE AS $$
 SELECT DISTINCT w.id FROM work_items w
 WHERE EXISTS (SELECT 1 FROM owner_memory_records r WHERE r.owner_id=p_owner AND r.id=p_claim)
 AND w.owner_id=p_owner AND w.kind='project' AND w.id::text IN (
  SELECT c.scope->>'project_id' FROM claim_revisions c WHERE c.owner_id=p_owner AND c.claim_id=p_claim AND c.scope->>'project_id' IS NOT NULL
  UNION
  SELECT ev.disambiguation->>'work_item_id' FROM entity_versions ev
  WHERE ev.owner_id=p_owner AND ev.entity_type IN('project','topic') AND ev.disambiguation->>'work_item_id' IS NOT NULL AND ev.entity_id IN (
   SELECT c.subject_id FROM claim_revisions c WHERE c.owner_id=p_owner AND c.claim_id=p_claim AND c.subject_id IS NOT NULL
   UNION SELECT m.entity_id FROM claim_mentions m WHERE m.owner_id=p_owner AND m.claim_id=p_claim))
$$;

CREATE OR REPLACE FUNCTION status_claim_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE v jsonb; p uuid; old_key text;
BEGIN
 -- Compared is batch bookkeeping. The comparer invalidates affected groups
 -- once after its bulk update, rather than enqueueing for every input row.
 IF TG_OP='UPDATE' AND TG_TABLE_NAME='claims' AND current_setting('pcas.defer_compared_invalidation',true)='on' AND
    (to_jsonb(NEW)-'compared')=(to_jsonb(OLD)-'compared') THEN RETURN NULL; END IF;
 v=CASE WHEN TG_OP='DELETE' THEN to_jsonb(OLD) ELSE to_jsonb(NEW) END;
 p=coalesce((v->>'claim_id')::uuid,(v->>'id')::uuid);
 IF TG_TABLE_NAME='memory_records' AND v->>'kind'<>'claim' THEN RETURN NULL; END IF;
 IF v->>'memory_origin'='system_self' OR EXISTS (
  SELECT 1 FROM self_memory_records WHERE owner_id=(v->>'owner_id')::uuid AND id=p
 ) THEN
  IF TG_WHEN='BEFORE' THEN RETURN OLD; END IF;
  RETURN NULL;
 END IF;
 IF TG_TABLE_NAME='claim_revisions' THEN
  IF TG_OP<>'INSERT' THEN
   old_key='self:'||OLD.category; PERFORM status_invalidate(OLD.owner_id,OLD.claim_id,old_key);
   IF OLD.subject_id IS NOT NULL THEN PERFORM status_invalidate(OLD.owner_id,OLD.claim_id,'entity:'||OLD.subject_id::text); END IF;
  END IF;
 ELSIF TG_TABLE_NAME='claim_mentions' THEN
  IF TG_OP<>'INSERT' THEN PERFORM status_invalidate(OLD.owner_id,OLD.claim_id,'entity:'||OLD.entity_id::text); END IF;
 END IF;
 PERFORM status_invalidate((v->>'owner_id')::uuid,p,CASE WHEN TG_TABLE_NAME='claim_mentions' THEN 'entity:'||(v->>'entity_id') ELSE '' END);
 IF TG_WHEN='BEFORE' THEN RETURN OLD; END IF;
 RETURN NULL;
END $$;

ALTER TABLE object_versions DROP CONSTRAINT object_versions_object_kind_check,
 ADD CONSTRAINT object_versions_object_kind_check CHECK (object_kind IN
 ('global_handover','project_handover','work_item','entity','claim','self_state'));
ALTER TABLE version_conflicts DROP CONSTRAINT version_conflicts_object_kind_check,
 ADD CONSTRAINT version_conflicts_object_kind_check CHECK (object_kind IN
 ('global_handover','project_handover','work_item','entity','claim','self_state'));

CREATE TABLE self_state_cards (
 owner_id uuid PRIMARY KEY REFERENCES workspace_owners ON DELETE CASCADE,
 mood text NOT NULL DEFAULT '' CHECK (length(mood)<=240),
 concerns jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(concerns)='array'),
 active_opinions jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(active_opinions)='array'),
 recent_spark text NOT NULL DEFAULT '' CHECK (length(recent_spark)<=320),
 bucket_summary text NOT NULL DEFAULT '' CHECK (length(bucket_summary)<=1000),
 bucket_frozen_at timestamptz,
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE owner_self_settings (
 owner_id uuid PRIMARY KEY REFERENCES workspace_owners ON DELETE CASCADE,
 mood_tail_enabled boolean NOT NULL DEFAULT false,
 dream_enabled boolean NOT NULL DEFAULT true,
 dream_hour integer NOT NULL DEFAULT 3 CHECK (dream_hour BETWEEN 0 AND 23),
 curiosity_enabled boolean NOT NULL DEFAULT false,
 curiosity_daily_budget numeric(10,4) NOT NULL DEFAULT 0.0500 CHECK (curiosity_daily_budget BETWEEN 0 AND 2.0000),
 curiosity_max_runs integer NOT NULL DEFAULT 2 CHECK (curiosity_max_runs BETWEEN 0 AND 10),
 active_skin_id text NOT NULL DEFAULT 'default-minimal' CHECK (active_skin_id<>'' AND length(active_skin_id)<=80),
 worldline_skins jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(worldline_skins)='object'),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE dream_reviews (
 owner_id uuid REFERENCES workspace_owners ON DELETE CASCADE,
 review_date date,
 status text NOT NULL CHECK (status IN ('running','done','skipped','failed')),
 input_hash text NOT NULL DEFAULT '',
 owner_summary_ref uuid,
 self_claim_ids jsonb NOT NULL DEFAULT '[]',
 contradiction_count int NOT NULL DEFAULT 0,
 started_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 completed_at timestamptz,
 error_code text NOT NULL DEFAULT '',
 PRIMARY KEY(owner_id,review_date)
);
CREATE TABLE dream_clarifications (
 owner_id uuid REFERENCES workspace_owners ON DELETE CASCADE,
 id uuid,
 review_date date NOT NULL,
 topic text NOT NULL,
 earlier_fact text NOT NULL DEFAULT '',
 today_statement text NOT NULL DEFAULT '',
 question text NOT NULL,
 state text NOT NULL DEFAULT 'open' CHECK (state IN ('open','resolved','dismissed')),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 resolved_at timestamptz,
 PRIMARY KEY(owner_id,id)
);
CREATE TABLE curiosity_runs (
 owner_id uuid REFERENCES workspace_owners ON DELETE CASCADE,
 id uuid,
 run_date date NOT NULL,
 query text NOT NULL DEFAULT '',
 fetched_urls jsonb NOT NULL DEFAULT '[]',
 note_claim_id uuid,
 cost numeric(12,6) NOT NULL DEFAULT 0,
 status text NOT NULL CHECK (status IN ('done','skipped','budget_exhausted','failed')),
 error_code text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(owner_id,id)
);
CREATE TABLE curiosity_nudges (
 owner_id uuid REFERENCES workspace_owners ON DELETE CASCADE,
 id uuid,
 claim_id uuid,
 title text NOT NULL,
 share_line text NOT NULL,
 source_url text NOT NULL DEFAULT '',
 relevance numeric(4,3) NOT NULL DEFAULT 0,
 state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','shown','liked','dismissed')),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 responded_at timestamptz,
 PRIMARY KEY(owner_id,id)
);

CREATE OR REPLACE FUNCTION version_claim_snapshot(r claim_revisions,c claims) RETURNS jsonb LANGUAGE sql STABLE AS $$
 SELECT jsonb_build_object('predicate',r.predicate,'value',r.value,'category',r.category,
    'durable',r.durable,'memoryLayer',r.memory_layer,'retired',c.retired,'retiredReason',c.retired_reason,
    'retiredBy',c.retired_by,'recordVersion',r.version,
    'memoryOrigin',coalesce((SELECT m.memory_origin FROM memory_records m
        WHERE (m.owner_id,m.id)=(r.owner_id,r.claim_id)),'owner'))
$$;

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

CREATE TRIGGER retain_self_state AFTER INSERT OR UPDATE ON self_state_cards
 FOR EACH ROW EXECUTE FUNCTION retain_object_version('self_state');

ALTER TABLE model_usage DROP CONSTRAINT IF EXISTS model_usage_purpose_check;
ALTER TABLE model_usage ADD CONSTRAINT model_usage_purpose_check CHECK (purpose IN (
 'secretary','deputy','specialist','answer','extraction','embedding','vision',
 'organize','compare','entity_compare','entity_candidates','card','handover',
 'selector','reader','selfcheck','alias_scan','alias_confirm','query_embedding',
 'transcription','project_handover','effort','topic_project','date_tidy',
 'graph_weave','graph_detective','butler','persona','probe','web_search','dream_review','curiosity'
));
